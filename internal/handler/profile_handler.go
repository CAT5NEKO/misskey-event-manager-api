package handler

import (
	"errors"
	"net/http"
	"strconv"

	"miSchedule/internal/service"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type ProfileHandler struct {
	profileService *service.ProfileService
}

func NewProfileHandler(profileService *service.ProfileService) *ProfileHandler {
	return &ProfileHandler{profileService: profileService}
}

func parseProfileEventOffset(raw string) int {
	offset, err := strconv.Atoi(raw)
	if err != nil || offset < 0 {
		return 0
	}
	return offset
}

func (h *ProfileHandler) Get(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "ユーザーIDが不正です")
		return
	}
	profile, err := h.profileService.GetProfile(targetID)
	if err != nil {
		if errors.Is(err, service.ErrProfileNotFound) {
			respondError(w, http.StatusNotFound, "プロフィールが見つかりません")
			return
		}
		respondError(w, http.StatusInternalServerError, "プロフィールの取得に失敗しました")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	respondJSON(w, http.StatusOK, profile)
}

func (h *ProfileHandler) GetEvents(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "ユーザーIDが不正です")
		return
	}
	eventType := r.URL.Query().Get("type")
	offset := parseProfileEventOffset(r.URL.Query().Get("offset"))
	page, err := h.profileService.GetProfileEvents(targetID, eventType, offset)
	if err != nil {
		if errors.Is(err, service.ErrProfileNotFound) {
			respondError(w, http.StatusNotFound, "プロフィールが見つかりません")
			return
		}
		var ve *service.ValidationError
		if errors.As(err, &ve) {
			respondError(w, http.StatusBadRequest, ve.Error())
			return
		}
		respondError(w, http.StatusInternalServerError, "予定の取得に失敗しました")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	respondJSON(w, http.StatusOK, page)
}
