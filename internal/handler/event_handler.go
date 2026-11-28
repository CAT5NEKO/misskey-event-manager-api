package handler

import (
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"miSchedule/internal/middleware"
	"miSchedule/internal/model"
	"miSchedule/internal/service"
	"miSchedule/internal/web"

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

	userID, _ := middleware.GetUserID(r)

	event, err := h.eventService.GetByID(eventID, userID)
	if err != nil {
		respondError(w, http.StatusNotFound, err.Error())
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

var ogpTemplate = template.Must(template.New("ogp").Parse(`<!DOCTYPE html>
<html lang="ja">
<head>
  <meta charset="UTF-8">
  <meta property="og:title" content="{{.Title}} - {{.SiteName}}">
  <meta property="og:description" content="{{.Description}}">
  <meta property="og:type" content="article">
  <meta property="og:url" content="{{.URL}}">
  <meta property="og:site_name" content="{{.SiteName}}">
  <meta name="twitter:card" content="summary">
  <title>{{.Title}} - {{.SiteName}}</title>
</head>
<body>
  <h1>{{.Title}}</h1>
  <p>{{.Description}}</p>
</body>
</html>`))

type ogpData struct {
	Title       string
	Description string
	URL         string
	SiteName    string
}

func (h *EventHandler) GetOGP(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid event id", http.StatusBadRequest)
		return
	}

	title, err := h.eventService.EventTitle(eventID)
	if err != nil || title == "" {
		http.Error(w, "event not found", http.StatusNotFound)
		return
	}

	data := ogpData{
		Title:       title,
		Description: web.OGPDescription,
		URL:         web.AbsoluteURL(r),
		SiteName:    web.SiteName,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	ogpTemplate.Execute(w, data)
}
