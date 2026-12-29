package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	imgproc "miSchedule/internal/image"
	"miSchedule/internal/middleware"
	"miSchedule/internal/repository"
	"miSchedule/internal/service"
)

type BrandingHandler struct {
	settingRepo  *repository.SettingRepo
	brandingRepo *repository.BrandingRepo
}

func NewBrandingHandler(settingRepo *repository.SettingRepo, brandingRepo *repository.BrandingRepo) *BrandingHandler {
	return &BrandingHandler{settingRepo: settingRepo, brandingRepo: brandingRepo}
}

func (h *BrandingHandler) Icon(w http.ResponseWriter, r *http.Request) {
	info := service.ResolveBrandingInfo(h.settingRepo, h.brandingRepo)
	size := imgproc.BrandingIconSize
	if rawSize := r.URL.Query().Get("size"); rawSize != "" {
		parsed, err := strconv.Atoi(rawSize)
		if err != nil || parsed < 16 || parsed > imgproc.BrandingIconSize {
			respondError(w, http.StatusBadRequest, "画像サイズが不正です")
			return
		}
		size = parsed
	}
	var data []byte
	var err error
	if info.HasCustomImage {
		row, getErr := h.brandingRepo.Get()
		if getErr != nil {
			respondError(w, http.StatusInternalServerError, "画像の取得に失敗しました")
			return
		}
		if row == nil {
			info.HasCustomImage = false
		} else if size == imgproc.BrandingIconSize {
			data = row.LogoPNG
		} else {
			data, err = imgproc.ResizeBrandingIcon(row.LogoPNG, size)
		}
	}
	if len(data) == 0 && err == nil && !info.HasCustomImage {
		data, err = imgproc.DefaultBrandingIcon(info.AccentColor, size)
	}
	if err != nil {
		respondError(w, http.StatusInternalServerError, "画像の生成に失敗しました")
		return
	}
	writeBrandingImage(w, r, "image/png", data)
}

func (h *BrandingHandler) Favicon(w http.ResponseWriter, r *http.Request) {
	info := service.ResolveBrandingInfo(h.settingRepo, h.brandingRepo)
	var data []byte
	if info.HasCustomImage {
		if row, err := h.brandingRepo.Get(); err == nil && row != nil {
			data, _ = imgproc.ResizeBrandingIcon(row.LogoPNG, 64)
		}
	}
	if len(data) == 0 {
		generated, err := imgproc.DefaultBrandingIcon(info.AccentColor, 64)
		if err != nil {
			respondError(w, http.StatusInternalServerError, "画像の生成に失敗しました")
			return
		}
		data = generated
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(data)
}

func (h *BrandingHandler) OGImage(w http.ResponseWriter, r *http.Request) {
	info := service.ResolveBrandingInfo(h.settingRepo, h.brandingRepo)
	var data []byte
	if info.HasCustomImage {
		if row, err := h.brandingRepo.Get(); err == nil && row != nil {
			data = row.OGImageJPEG
		}
	}
	if len(data) == 0 {
		generated, err := imgproc.DefaultBrandingOGP(info.AccentColor)
		if err != nil {
			respondError(w, http.StatusInternalServerError, "画像の生成に失敗しました")
			return
		}
		data = generated
	}
	writeBrandingImage(w, r, "image/jpeg", data)
}

func (h *BrandingHandler) ThemeCSS(w http.ResponseWriter, r *http.Request) {
	accent := service.ResolveAccentColor(h.settingRepo)
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	setBrandingCache(w, r)
	w.Write([]byte(service.ThemeCSS(service.DeriveTheme(accent))))
}

func (h *BrandingHandler) Manifest(w http.ResponseWriter, r *http.Request) {
	info := service.ResolveBrandingInfo(h.settingRepo, h.brandingRepo)
	appName := service.ResolveAppName(h.settingRepo)
	iconBase := "/branding/icon?v=" + info.Revision
	manifest := map[string]interface{}{
		"name":             appName,
		"short_name":       appName,
		"start_url":        "/",
		"display":          "standalone",
		"background_color": "#f9f9f9",
		"theme_color":      info.AccentColor,
		"icons": []map[string]string{
			{"src": iconBase + "&size=192", "sizes": "192x192", "type": "image/png"},
			{"src": iconBase + "&size=512", "sizes": "512x512", "type": "image/png"},
		},
	}
	w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	json.NewEncoder(w).Encode(manifest)
}

func writeBrandingImage(w http.ResponseWriter, r *http.Request, contentType string, data []byte) {
	w.Header().Set("Content-Type", contentType)
	setBrandingCache(w, r)
	w.Write(data)
}

func setBrandingCache(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("v") != "" {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
}

func (h *AdminHandler) GetBranding(w http.ResponseWriter, r *http.Request) {
	branding, err := h.adminService.GetBranding()
	if err != nil {
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	respondJSON(w, http.StatusOK, branding)
}

func (h *AdminHandler) UpdateBranding(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		respondError(w, http.StatusBadRequest, "リクエスト形式が不正です")
		return
	}
	input := service.BrandingUpdateInput{
		AppName:     r.FormValue("app_name"),
		AccentColor: r.FormValue("accent_color"),
		RemoveImage: r.FormValue("remove_image") == "1",
	}
	iconData, iconSet, err := readBrandingFile(r, "icon")
	if err != nil {
		respondError(w, http.StatusBadRequest, "ロゴ画像を読み込めませんでした")
		return
	}
	ogData, ogSet, err := readBrandingFile(r, "og_image")
	if err != nil {
		respondError(w, http.StatusBadRequest, "OGP画像を読み込めませんでした")
		return
	}
	if iconSet || ogSet {
		if !iconSet || !ogSet {
			respondError(w, http.StatusBadRequest, "ロゴ画像とOGP画像は両方指定してください")
			return
		}
		input.IconData = iconData
		input.OGImageData = ogData
	}
	adminID, _ := middleware.GetUserID(r)
	ipAddress := middleware.GetIPAddress(r)
	userAgent := r.UserAgent()
	branding, err := h.adminService.UpdateBranding(input, adminID, ipAddress, userAgent)
	if err != nil {
		var ve *service.ValidationError
		if errors.As(err, &ve) {
			respondError(w, http.StatusBadRequest, ve.Error())
			return
		}
		respondError(w, http.StatusInternalServerError, err.Error())
		return
	}
	respondJSON(w, http.StatusOK, branding)
}

func readBrandingFile(r *http.Request, key string) ([]byte, bool, error) {
	file, _, err := r.FormFile(key)
	if err != nil {
		if errors.Is(err, http.ErrMissingFile) {
			return nil, false, nil
		}
		return nil, false, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, imgproc.BrandingMaxInputBytes+1))
	if err != nil {
		return nil, true, err
	}
	return data, true, nil
}
