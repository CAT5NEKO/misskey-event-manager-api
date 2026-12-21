package handler

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"miSchedule/internal/image"
	"miSchedule/internal/middleware"
	"miSchedule/internal/model"
	"miSchedule/internal/service"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type EventHandler struct {
	eventService *service.EventService
}

func NewEventHandler(eventService *service.EventService) *EventHandler {
	return &EventHandler{eventService: eventService}
}

func handleEventError(w http.ResponseWriter, err error) {
	var ve *service.ValidationError
	switch {
	case errors.Is(err, service.ErrEventNotFound):
		respondError(w, http.StatusNotFound, "イベントが見つかりません")
	case errors.Is(err, service.ErrPermissionDenied):
		respondError(w, http.StatusForbidden, "権限がありません")
	case errors.As(err, &ve):
		respondError(w, http.StatusBadRequest, ve.Error())
	default:
		respondError(w, http.StatusInternalServerError, err.Error())
	}
}

func (h *EventHandler) List(w http.ResponseWriter, r *http.Request) {
	userID, _ := middleware.GetUserID(r)
	status := r.URL.Query().Get("status")
	filter := r.URL.Query().Get("filter")
	participating := r.URL.Query().Get("participating") == "true"
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))

	result, err := h.eventService.List(status, filter, userID, participating, page, limit)
	if err != nil {
		log.Printf("event list error: %v", err)
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}

	respondJSON(w, http.StatusOK, result)
}

func (h *EventHandler) GetLimitInfo(w http.ResponseWriter, r *http.Request) {
	userID, _ := middleware.GetUserID(r)

	info, err := h.eventService.GetLimitInfo(userID)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}

	respondJSON(w, http.StatusOK, info)
}

func (h *EventHandler) Create(w http.ResponseWriter, r *http.Request) {
	userID, _ := middleware.GetUserID(r)
	var input model.CreateEventInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		respondError(w, http.StatusBadRequest, "リクエスト形式が不正です")
		return
	}
	if input.Title == "" {
		respondError(w, http.StatusBadRequest, "タイトルを入力してください")
		return
	}

	now := time.Now()
	if input.EventDate != nil && input.EventDate.Before(now) {
		respondError(w, http.StatusBadRequest, "予定日は現在より未来の日時を指定してください")
		return
	}
	if input.Deadline != nil && input.Deadline.Before(now) {
		respondError(w, http.StatusBadRequest, "回答期限は現在より未来の日時を指定してください")
		return
	}
	if input.EventDate != nil && input.Deadline != nil && input.Deadline.After(*input.EventDate) {
		respondError(w, http.StatusBadRequest, "回答期限は予定日より前に設定してください")
		return
	}

	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	event, err := h.eventService.Create(input, userID, ipAddress, userAgent)
	if err != nil {
		var ve *service.ValidationError
		if errors.As(err, &ve) || strings.HasPrefix(err.Error(), "イベント数の上限に達しています") {
			respondError(w, http.StatusBadRequest, err.Error())
		} else {
			respondError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}

	respondJSON(w, http.StatusCreated, event)
}

func (h *EventHandler) Get(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "イベントIDが不正です")
		return
	}

	userID, err := middleware.GetUserID(r)
	if err != nil {
		userID = uuid.Nil
	}

	event, err := h.eventService.GetByID(eventID, userID)
	if err != nil {
		if errors.Is(err, service.ErrLoginRequired) {
			respondError(w, http.StatusUnauthorized, "このイベントの閲覧にはログインが必要です")
			return
		}
		respondError(w, http.StatusNotFound, err.Error())
		return
	}

	if userID == uuid.Nil {
		respondJSON(w, http.StatusOK, event.Public())
		return
	}

	respondJSON(w, http.StatusOK, event)
}

func (h *EventHandler) Update(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "イベントIDが不正です")
		return
	}

	userID, _ := middleware.GetUserID(r)
	isAdmin := middleware.IsAdmin(r)

	var input model.UpdateEventInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		respondError(w, http.StatusBadRequest, "リクエスト形式が不正です")
		return
	}

	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	event, err := h.eventService.Update(eventID, input, userID, isAdmin, ipAddress, userAgent)
	if err != nil {
		handleEventError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, event)
}

func (h *EventHandler) Delete(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "イベントIDが不正です")
		return
	}

	userID, _ := middleware.GetUserID(r)
	isAdmin := middleware.IsAdmin(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	if err := h.eventService.Delete(eventID, userID, isAdmin, ipAddress, userAgent); err != nil {
		handleEventError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, map[string]string{"message": "event deleted"})
}

func (h *EventHandler) Join(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "イベントIDが不正です")
		return
	}

	userID, _ := middleware.GetUserID(r)

	var input model.JoinEventInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		respondError(w, http.StatusBadRequest, "リクエスト形式が不正です")
		return
	}

	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	p, err := h.eventService.Join(eventID, userID, input, ipAddress, userAgent)
	if err != nil {
		handleEventError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, p)
}

func (h *EventHandler) Leave(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "イベントIDが不正です")
		return
	}

	userID, _ := middleware.GetUserID(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	if err := h.eventService.Leave(eventID, userID, ipAddress, userAgent); err != nil {
		handleEventError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, map[string]string{"message": "left event"})
}

func (h *EventHandler) SaveAvailability(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "イベントIDが不正です")
		return
	}

	userID, _ := middleware.GetUserID(r)

	var input struct {
		Marks []string `json:"marks"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		respondError(w, http.StatusBadRequest, "リクエスト形式が不正です")
		return
	}

	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	a, err := h.eventService.SaveAvailability(eventID, userID, input.Marks, ipAddress, userAgent)
	if err != nil {
		handleEventError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, a)
}

func (h *EventHandler) Finalize(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "イベントIDが不正です")
		return
	}

	userID, _ := middleware.GetUserID(r)
	isAdmin := middleware.IsAdmin(r)

	var input struct {
		Date string `json:"date"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		respondError(w, http.StatusBadRequest, "リクエスト形式が不正です")
		return
	}

	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	event, err := h.eventService.Finalize(eventID, input.Date, userID, isAdmin, ipAddress, userAgent)
	if err != nil {
		handleEventError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, event)
}

func (h *EventHandler) UploadImage(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "イベントIDが不正です")
		return
	}

	userID, _ := middleware.GetUserID(r)
	isAdmin := middleware.IsAdmin(r)

	file, _, err := r.FormFile("image")
	if err != nil {
		if errors.Is(err, http.ErrMissingFile) {
			respondError(w, http.StatusBadRequest, "画像ファイルを選択してください")
			return
		}
		respondError(w, http.StatusRequestEntityTooLarge, "画像が大きすぎるか不正です")
		return
	}
	defer file.Close()

	raw, err := io.ReadAll(file)
	if err != nil {
		respondError(w, http.StatusRequestEntityTooLarge, "画像が大きすぎます")
		return
	}

	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	if err := h.eventService.SetEventImage(eventID, userID, isAdmin, raw, ipAddress, userAgent); err != nil {
		handleImageError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, map[string]bool{"has_ogp_image": true})
}

func (h *EventHandler) DeleteImage(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "イベントIDが不正です")
		return
	}

	userID, _ := middleware.GetUserID(r)
	isAdmin := middleware.IsAdmin(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	if err := h.eventService.DeleteEventImage(eventID, userID, isAdmin, ipAddress, userAgent); err != nil {
		handleImageError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, map[string]bool{"has_ogp_image": false})
}

func (h *EventHandler) GetEventImage(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid event id", http.StatusBadRequest)
		return
	}

	img, err := h.eventService.GetEventImage(eventID)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(img) == 0 {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	w.Write(img)
}

func (h *EventHandler) GetOGPImage(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid event id", http.StatusBadRequest)
		return
	}

	img, err := h.eventService.GetPublicEventImage(eventID)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(img) == 0 {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	w.Write(img)
}

func handleImageError(w http.ResponseWriter, err error) {
	var ve *service.ValidationError
	switch {
	case errors.Is(err, service.ErrEventNotFound):
		respondError(w, http.StatusNotFound, "イベントが見つかりません")
	case errors.Is(err, service.ErrPermissionDenied):
		respondError(w, http.StatusForbidden, "権限がありません")
	case errors.Is(err, image.ErrUnsupportedFormat):
		respondError(w, http.StatusBadRequest, "JPGまたはPNGのみアップロードできます")
	case errors.Is(err, image.ErrTooLarge):
		respondError(w, http.StatusRequestEntityTooLarge, "画像が大きすぎます")
	case errors.Is(err, image.ErrInvalidImage), errors.Is(err, image.ErrEmptyImage):
		respondError(w, http.StatusBadRequest, "画像が破損しているか不正です")
	case errors.As(err, &ve):
		respondError(w, http.StatusBadRequest, ve.Error())
	default:
		respondError(w, http.StatusInternalServerError, err.Error())
	}
}
