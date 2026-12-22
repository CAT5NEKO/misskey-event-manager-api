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

func parseProfileEventPage(raw string) int {
	page, err := strconv.Atoi(raw)
	if err != nil || page < 1 {
		return 1
	}
	return page
}

func (h *ProfileHandler) Get(w http.ResponseWriter, r *http.Request) {
	targetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "ユーザーIDが不正です")
		return
	}
	upcomingPage := parseProfileEventPage(r.URL.Query().Get("upcoming_page"))
	pastPage := parseProfileEventPage(r.URL.Query().Get("past_page"))
	profile, err := h.profileService.GetProfile(targetID, upcomingPage, pastPage)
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
