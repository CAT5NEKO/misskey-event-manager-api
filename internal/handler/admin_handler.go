package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"miSchedule/internal/middleware"
	"miSchedule/internal/model"
	"miSchedule/internal/service"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type AdminHandler struct {
	adminService *service.AdminService
}

func NewAdminHandler(adminService *service.AdminService) *AdminHandler {
	return &AdminHandler{adminService: adminService}
}

func (h *AdminHandler) ListUsers(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if page < 1 {
		page = 1
	}
	if limit <= 0 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}
	search := r.URL.Query().Get("search")
	if runes := []rune(search); len(runes) > 100 {
		search = string(runes[:100])
	}

	result, err := h.adminService.ListUsers(page, limit, search)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	respondJSON(w, http.StatusOK, result)
}

func (h *AdminHandler) GetUser(w http.ResponseWriter, r *http.Request) {
	userID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "ユーザーIDが不正です")
		return
	}

	user, err := h.adminService.GetUser(userID)
	if err != nil || user == nil {
		respondError(w, http.StatusNotFound, "ユーザーが見つかりません")
		return
	}
	respondJSON(w, http.StatusOK, user)
}

func (h *AdminHandler) DeleteUser(w http.ResponseWriter, r *http.Request) {
	userID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "ユーザーIDが不正です")
		return
	}

	adminID, _ := middleware.GetUserID(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	if err := h.adminService.DeleteUser(userID, adminID, ipAddress, userAgent); err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"message": "user deleted"})
}

func (h *AdminHandler) DeactivateUser(w http.ResponseWriter, r *http.Request) {
	userID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "ユーザーIDが不正です")
		return
	}

	adminID, _ := middleware.GetUserID(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	if err := h.adminService.DeactivateUser(userID, adminID, ipAddress, userAgent); err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"message": "user deactivated"})
}

func (h *AdminHandler) ActivateUser(w http.ResponseWriter, r *http.Request) {
	userID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "ユーザーIDが不正です")
		return
	}

	adminID, _ := middleware.GetUserID(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	if err := h.adminService.ActivateUser(userID, adminID, ipAddress, userAgent); err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"message": "user activated"})
}

func (h *AdminHandler) ListEvents(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if page < 1 {
		page = 1
	}
	if limit <= 0 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}

	result, err := h.adminService.ListEvents(page, limit)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	respondJSON(w, http.StatusOK, result)
}

func (h *AdminHandler) DeleteEvent(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "イベントIDが不正です")
		return
	}

	adminID, _ := middleware.GetUserID(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	if err := h.adminService.DeleteEvent(eventID, adminID, ipAddress, userAgent); err != nil {
		if errors.Is(err, service.ErrEventNotFound) {
			respondError(w, http.StatusNotFound, err.Error())
			return
		}
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"message": "event deleted"})
}

func parseInstancePagination(r *http.Request) (int, int) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if page < 1 {
		page = 1
	}
	if limit <= 0 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}
	return page, limit
}

func (h *AdminHandler) ListInstances(w http.ResponseWriter, r *http.Request) {
	page, limit := parseInstancePagination(r)
	result, err := h.adminService.ListInstances(page, limit)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "許可リストの取得に失敗しました")
		return
	}
	if result.Instances == nil {
		result.Instances = []model.InstanceAllow{}
	}
	respondJSON(w, http.StatusOK, result)
}

func (h *AdminHandler) AddInstance(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Host        string `json:"host"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		respondError(w, http.StatusBadRequest, "リクエスト形式が不正です")
		return
	}

	adminID, _ := middleware.GetUserID(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	inst, err := h.adminService.AddInstance(input.Host, input.Description, adminID, ipAddress, userAgent)
	if err != nil {
		var ve *service.ValidationError
		if errors.As(err, &ve) {
			respondError(w, http.StatusBadRequest, ve.Error())
			return
		}
		respondError(w, http.StatusInternalServerError, "許可リストへの追加に失敗しました")
		return
	}
	respondJSON(w, http.StatusCreated, inst)
}

func (h *AdminHandler) UpdateInstance(w http.ResponseWriter, r *http.Request) {
	instanceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "インスタンスIDが不正です")
		return
	}

	var input struct {
		Enabled     *bool   `json:"enabled"`
		Description *string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		respondError(w, http.StatusBadRequest, "リクエスト形式が不正です")
		return
	}

	adminID, _ := middleware.GetUserID(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	inst, err := h.adminService.UpdateInstance(instanceID, input.Enabled, input.Description, adminID, ipAddress, userAgent)
	if err != nil {
		respondInstanceError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, inst)
}

func (h *AdminHandler) DeleteInstance(w http.ResponseWriter, r *http.Request) {
	instanceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "インスタンスIDが不正です")
		return
	}

	adminID, _ := middleware.GetUserID(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	if err := h.adminService.DeleteInstance(instanceID, adminID, ipAddress, userAgent); err != nil {
		respondInstanceError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"message": "instance deleted"})
}

func respondInstanceError(w http.ResponseWriter, err error) {
	var ve *service.ValidationError
	if errors.As(err, &ve) {
		respondError(w, http.StatusBadRequest, ve.Error())
		return
	}
	if errors.Is(err, service.ErrInstanceNotFound) {
		respondError(w, http.StatusNotFound, err.Error())
		return
	}
	respondError(w, http.StatusInternalServerError, "インスタンスの操作に失敗しました")
}

func (h *AdminHandler) GetInstanceMode(w http.ResponseWriter, r *http.Request) {
	mode, err := h.adminService.GetInstanceMode()
	if err != nil {
		respondError(w, http.StatusInternalServerError, "インスタンス設定の取得に失敗しました")
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"mode": mode})
}

func (h *AdminHandler) UpdateInstanceMode(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		respondError(w, http.StatusBadRequest, "リクエスト形式が不正です")
		return
	}

	adminID, _ := middleware.GetUserID(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	mode, err := h.adminService.UpdateInstanceMode(input.Mode, adminID, ipAddress, userAgent)
	if err != nil {
		var ve *service.ValidationError
		if errors.As(err, &ve) {
			respondError(w, http.StatusBadRequest, ve.Error())
			return
		}
		respondError(w, http.StatusInternalServerError, "インスタンス設定の更新に失敗しました")
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"mode": mode})
}

func (h *AdminHandler) ListBlockedInstances(w http.ResponseWriter, r *http.Request) {
	page, limit := parseInstancePagination(r)
	result, err := h.adminService.ListBlockedInstances(page, limit)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "拒否リストの取得に失敗しました")
		return
	}
	if result.Instances == nil {
		result.Instances = []model.InstanceBlock{}
	}
	respondJSON(w, http.StatusOK, result)
}

func (h *AdminHandler) AddBlockedInstance(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Host        string `json:"host"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		respondError(w, http.StatusBadRequest, "リクエスト形式が不正です")
		return
	}

	adminID, _ := middleware.GetUserID(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	inst, err := h.adminService.AddBlockedInstance(input.Host, input.Description, adminID, ipAddress, userAgent)
	if err != nil {
		var ve *service.ValidationError
		if errors.As(err, &ve) {
			respondError(w, http.StatusBadRequest, ve.Error())
			return
		}
		respondError(w, http.StatusInternalServerError, "拒否リストへの追加に失敗しました")
		return
	}
	respondJSON(w, http.StatusCreated, inst)
}

func (h *AdminHandler) UpdateBlockedInstance(w http.ResponseWriter, r *http.Request) {
	instanceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "インスタンスIDが不正です")
		return
	}

	var input struct {
		Enabled     *bool   `json:"enabled"`
		Description *string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		respondError(w, http.StatusBadRequest, "リクエスト形式が不正です")
		return
	}

	adminID, _ := middleware.GetUserID(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	inst, err := h.adminService.UpdateBlockedInstance(instanceID, input.Enabled, input.Description, adminID, ipAddress, userAgent)
	if err != nil {
		respondInstanceError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, inst)
}

func (h *AdminHandler) DeleteBlockedInstance(w http.ResponseWriter, r *http.Request) {
	instanceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "インスタンスIDが不正です")
		return
	}

	adminID, _ := middleware.GetUserID(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	if err := h.adminService.DeleteBlockedInstance(instanceID, adminID, ipAddress, userAgent); err != nil {
		respondInstanceError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"message": "instance deleted"})
}

func (h *AdminHandler) ListAuditLogs(w http.ResponseWriter, r *http.Request) {
	params := model.AuditLogListParams{
		Page:  1,
		Limit: 50,
	}

	if v := r.URL.Query().Get("page"); v != "" {
		params.Page, _ = strconv.Atoi(v)
	}
	if v := r.URL.Query().Get("limit"); v != "" {
		params.Limit, _ = strconv.Atoi(v)
	}
	if v := r.URL.Query().Get("actor_id"); v != "" {
		id, _ := uuid.Parse(v)
		params.ActorID = &id
	}
	if v := r.URL.Query().Get("action"); v != "" {
		params.Action = &v
	}
	if v := r.URL.Query().Get("target_type"); v != "" {
		params.TargetType = &v
	}
	if v := r.URL.Query().Get("from"); v != "" {
		t, _ := time.Parse(time.RFC3339, v)
		params.From = &t
	}
	if v := r.URL.Query().Get("to"); v != "" {
		t, _ := time.Parse(time.RFC3339, v)
		params.To = &t
	}

	if params.Page < 1 {
		params.Page = 1
	}
	if params.Limit <= 0 {
		params.Limit = 50
	} else if params.Limit > 100 {
		params.Limit = 100
	}

	result, err := h.adminService.ListAuditLogs(params)
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	respondJSON(w, http.StatusOK, result)
}

func (h *AdminHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := h.adminService.GetSettings()
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	respondJSON(w, http.StatusOK, settings)
}

func (h *AdminHandler) UpdateSetting(w http.ResponseWriter, r *http.Request) {
	var input map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		respondError(w, http.StatusBadRequest, "リクエスト形式が不正です")
		return
	}

	adminID, _ := middleware.GetUserID(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()

	if err := h.adminService.UpdateSettings(input, adminID, ipAddress, userAgent); err != nil {
		var ve *service.ValidationError
		if errors.As(err, &ve) {
			respondError(w, http.StatusBadRequest, ve.Error())
			return
		}
		if errors.Is(err, service.ErrInvalidInput) {
			respondError(w, http.StatusBadRequest, err.Error())
			return
		}
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"message": "settings updated"})
}
