package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"

	imgproc "miSchedule/internal/image"
	"miSchedule/internal/middleware"
	"miSchedule/internal/model"
	"miSchedule/internal/repository"
	"miSchedule/internal/service"
	"miSchedule/internal/web"
)

const brandingCacheLimit = 64

var allowedIconSizes = map[int]bool{
	64:  true,
	192: true,
	512: true,
}

type brandingAssetCache struct {
	mu      sync.Mutex
	entries map[string][]byte
	order   []string
	limit   int
}

func newBrandingAssetCache(limit int) *brandingAssetCache {
	return &brandingAssetCache{
		entries: make(map[string][]byte),
		limit:   limit,
	}
}

func (c *brandingAssetCache) get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, ok := c.entries[key]
	return data, ok
}

func (c *brandingAssetCache) set(key string, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; exists {
		c.entries[key] = data
		return
	}
	for len(c.entries) >= c.limit && len(c.order) > 0 {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
	c.entries[key] = data
	c.order = append(c.order, key)
}

type BrandingHandler struct {
	settingRepo  *repository.SettingRepo
	brandingRepo *repository.BrandingRepo
	cache        *brandingAssetCache
}

func NewBrandingHandler(settingRepo *repository.SettingRepo, brandingRepo *repository.BrandingRepo) *BrandingHandler {
	return &BrandingHandler{
		settingRepo:  settingRepo,
		brandingRepo: brandingRepo,
		cache:        newBrandingAssetCache(brandingCacheLimit),
	}
}

func (h *BrandingHandler) Icon(w http.ResponseWriter, r *http.Request) {
	info, row := service.LoadBrandingSnapshot(h.settingRepo, h.brandingRepo)
	size := imgproc.BrandingIconSize
	if rawSize := r.URL.Query().Get("size"); rawSize != "" {
		parsed, err := strconv.Atoi(rawSize)
		if err != nil || !allowedIconSizes[parsed] {
			respondError(w, http.StatusBadRequest, "画像サイズが不正です")
			return
		}
		size = parsed
	}
	forceDefault := r.URL.Query().Get("default") == "1"
	data, err := h.iconBytes(info, row, size, forceDefault)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "画像の生成に失敗しました")
		return
	}
	writeAsset(w, r, "image/png", imageCacheControl(r), data)
}

func (h *BrandingHandler) Favicon(w http.ResponseWriter, r *http.Request) {
	info, row := service.LoadBrandingSnapshot(h.settingRepo, h.brandingRepo)
	data, err := h.iconBytes(info, row, 64, false)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "画像の生成に失敗しました")
		return
	}
	writeAsset(w, r, "image/png", "no-cache", data)
}

func (h *BrandingHandler) OGImage(w http.ResponseWriter, r *http.Request) {
	info, row := service.LoadBrandingSnapshot(h.settingRepo, h.brandingRepo)
	forceDefault := r.URL.Query().Get("default") == "1"
	data, err := h.ogBytes(info, row, forceDefault)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "画像の生成に失敗しました")
		return
	}
	writeAsset(w, r, "image/jpeg", imageCacheControl(r), data)
}

func (h *BrandingHandler) iconBytes(info service.BrandingInfo, row *model.InstanceBranding, size int, forceDefault bool) ([]byte, error) {
	if info.HasCustomImage && row != nil && !forceDefault {
		cacheKey := fmt.Sprintf("custom-icon-%s-%d", info.Revision, size)
		if cached, ok := h.cache.get(cacheKey); ok {
			return cached, nil
		}
		if size == imgproc.BrandingIconSize {
			h.cache.set(cacheKey, row.LogoPNG)
			return row.LogoPNG, nil
		}
		resized, err := imgproc.ResizeBrandingIcon(row.LogoPNG, size)
		if err != nil {
			return nil, err
		}
		h.cache.set(cacheKey, resized)
		return resized, nil
	}
	color := service.IconColorFor(info.AccentColor)
	cacheKey := fmt.Sprintf("default-icon-%s-%d", color, size)
	if cached, ok := h.cache.get(cacheKey); ok {
		return cached, nil
	}
	generated, err := imgproc.DefaultBrandingIcon(color, size)
	if err != nil {
		return nil, err
	}
	h.cache.set(cacheKey, generated)
	return generated, nil
}

func (h *BrandingHandler) ogBytes(info service.BrandingInfo, row *model.InstanceBranding, forceDefault bool) ([]byte, error) {
	if info.HasCustomImage && row != nil && !forceDefault {
		cacheKey := "custom-og-" + info.Revision
		if cached, ok := h.cache.get(cacheKey); ok {
			return cached, nil
		}
		h.cache.set(cacheKey, row.OGImageJPEG)
		return row.OGImageJPEG, nil
	}
	cacheKey := "default-og-" + info.AccentColor
	if cached, ok := h.cache.get(cacheKey); ok {
		return cached, nil
	}
	generated, err := imgproc.DefaultBrandingOGP(info.AccentColor)
	if err != nil {
		return nil, err
	}
	h.cache.set(cacheKey, generated)
	return generated, nil
}

func (h *BrandingHandler) ThemeCSS(w http.ResponseWriter, r *http.Request) {
	accent := service.ResolveAccentColor(h.settingRepo)
	css := service.ThemeCSS(service.DeriveTheme(accent))
	cacheControl := "no-cache"
	if r.URL.Query().Get("v") != "" {
		cacheControl = "public, max-age=31536000, immutable"
	}
	writeAsset(w, r, "text/css; charset=utf-8", cacheControl, []byte(css))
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
	data, err := json.Marshal(manifest)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "マニフェストの生成に失敗しました")
		return
	}
	writeAsset(w, r, "application/manifest+json; charset=utf-8", "no-cache", data)
}

func (h *BrandingHandler) AppConfig(w http.ResponseWriter, r *http.Request) {
	data, err := json.Marshal(service.BuildAppConfig(h.settingRepo, h.brandingRepo))
	if err != nil {
		respondError(w, http.StatusInternalServerError, "設定の取得に失敗しました")
		return
	}
	writeAsset(w, r, "application/json", "no-cache", data)
}

func (h *BrandingHandler) AppHead(w http.ResponseWriter, r *http.Request) {
	info := service.ResolveBrandingInfo(h.settingRepo, h.brandingRepo)
	meta := web.BrandingMeta{
		Accent:         info.AccentColor,
		Revision:       info.Revision,
		HasCustomImage: info.HasCustomImage,
	}
	head := web.BuildAppHead(r, service.ResolveAppName(h.settingRepo), meta)
	writeAsset(w, r, "text/html; charset=utf-8", "no-cache", []byte(head))
}

func imageCacheControl(r *http.Request) string {
	if r.URL.Query().Get("v") != "" {
		return "public, max-age=31536000, immutable"
	}
	return "no-cache"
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
