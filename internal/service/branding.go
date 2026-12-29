package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	imgproc "miSchedule/internal/image"
	"miSchedule/internal/model"
	"miSchedule/internal/repository"

	"github.com/google/uuid"
)

type BrandingInfo struct {
	AccentColor    string
	HasCustomImage bool
	Revision       string
	ThemeRevision  string
}

type AdminBranding struct {
	AppName        string `json:"app_name"`
	AccentColor    string `json:"accent_color"`
	HasCustomImage bool   `json:"has_custom_image"`
	Version        string `json:"version"`
	IconURL        string `json:"icon_url"`
	OGImageURL     string `json:"og_image_url"`
}

type BrandingUpdateInput struct {
	AppName     string
	AccentColor string
	IconData    []byte
	OGImageData []byte
	RemoveImage bool
}

type AppConfig struct {
	AllowSelfDelete   bool   `json:"allow_self_delete"`
	AppName           string `json:"app_name"`
	AccentColor       string `json:"accent_color"`
	HasCustomBranding bool   `json:"has_custom_branding"`
	BrandingVersion   string `json:"branding_version"`
	ThemeVersion      string `json:"theme_version"`
	IconURL           string `json:"icon_url"`
	OGImageURL        string `json:"og_image_url"`
	ThemeURL          string `json:"theme_url"`
}

func LoadBrandingSnapshot(settingRepo *repository.SettingRepo, brandingRepo *repository.BrandingRepo) (BrandingInfo, *model.InstanceBranding) {
	accent := ResolveAccentColor(settingRepo)
	var row *model.InstanceBranding
	if brandingRepo != nil {
		if found, err := brandingRepo.Get(); err == nil {
			row = found
		}
	}
	hasCustom := row != nil
	var updatedAt time.Time
	if hasCustom {
		updatedAt = row.UpdatedAt
	}
	imageRev := "default"
	if hasCustom {
		imageRev = fmt.Sprintf("%d", updatedAt.UnixNano())
	}
	accentPart := strings.TrimPrefix(accent, "#")
	return BrandingInfo{
		AccentColor:    accent,
		HasCustomImage: hasCustom,
		Revision:       imageRev + "-" + accentPart,
		ThemeRevision:  accentPart,
	}, row
}

func ResolveBrandingInfo(settingRepo *repository.SettingRepo, brandingRepo *repository.BrandingRepo) BrandingInfo {
	info, _ := LoadBrandingSnapshot(settingRepo, brandingRepo)
	return info
}

func BrandingIconURL(version string) string {
	return "/branding/icon?v=" + version
}

func BrandingOGImageURL(version string) string {
	return "/branding/og-image?v=" + version
}

func BrandingThemeURL(version string) string {
	return "/branding/theme.css?v=" + version
}

func BuildAppConfig(settingRepo *repository.SettingRepo, brandingRepo *repository.BrandingRepo) AppConfig {
	allowSelfDelete := true
	if settingRepo != nil {
		if setting, _ := settingRepo.Get("users.allow_self_delete"); setting != nil {
			var v bool
			if err := json.Unmarshal(setting.Value, &v); err == nil {
				allowSelfDelete = v
			} else {
				allowSelfDelete = false
			}
		}
	}
	info := ResolveBrandingInfo(settingRepo, brandingRepo)
	return AppConfig{
		AllowSelfDelete:   allowSelfDelete,
		AppName:           ResolveAppName(settingRepo),
		AccentColor:       info.AccentColor,
		HasCustomBranding: info.HasCustomImage,
		BrandingVersion:   info.Revision,
		ThemeVersion:      info.ThemeRevision,
		IconURL:           BrandingIconURL(info.Revision),
		OGImageURL:        BrandingOGImageURL(info.Revision),
		ThemeURL:          BrandingThemeURL(info.ThemeRevision),
	}
}

func (s *AdminService) GetBranding() (*AdminBranding, error) {
	info := ResolveBrandingInfo(s.settingRepo, s.brandingRepo)
	return &AdminBranding{
		AppName:        ResolveAppName(s.settingRepo),
		AccentColor:    info.AccentColor,
		HasCustomImage: info.HasCustomImage,
		Version:        info.Revision,
		IconURL:        BrandingIconURL(info.Revision),
		OGImageURL:     BrandingOGImageURL(info.Revision),
	}, nil
}

func (s *AdminService) UpdateBranding(input BrandingUpdateInput, adminID uuid.UUID, ipAddress, userAgent string) (*AdminBranding, error) {
	appNameRaw, err := json.Marshal(input.AppName)
	if err != nil {
		return nil, err
	}
	normalizedName, err := normalizeSettingValue("app.name", appNameRaw)
	if err != nil {
		return nil, err
	}
	normalizedAccent, ok := NormalizeAccentColor(input.AccentColor)
	if !ok {
		return nil, &ValidationError{Message: "アクセントカラーは#RRGGBB形式で指定してください"}
	}
	hasIcon := len(input.IconData) > 0
	hasOG := len(input.OGImageData) > 0
	if hasIcon != hasOG {
		return nil, &ValidationError{Message: "ロゴ画像とOGP画像は両方指定してください"}
	}
	if input.RemoveImage && hasIcon {
		return nil, &ValidationError{Message: "画像の変更と削除は同時に指定できません"}
	}

	var iconPNG, ogJPEG []byte
	if hasIcon {
		iconPNG, err = imgproc.ProcessBrandingIcon(input.IconData)
		if err != nil {
			return nil, brandingImageError(err, "ロゴ画像")
		}
		ogJPEG, err = imgproc.ProcessBrandingOGP(input.OGImageData)
		if err != nil {
			return nil, brandingImageError(err, "OGP画像")
		}
	}

	accentRaw, err := json.Marshal(normalizedAccent)
	if err != nil {
		return nil, err
	}
	if err := s.brandingRepo.Save(repository.BrandingSave{
		AppName:     normalizedName,
		AccentColor: accentRaw,
		UpdatedBy:   adminID,
		HasImage:    hasIcon,
		LogoPNG:     iconPNG,
		OGImageJPEG: ogJPEG,
		RemoveImage: input.RemoveImage,
	}); err != nil {
		return nil, err
	}
	details := map[string]interface{}{
		"accent_color":  normalizedAccent,
		"image_updated": hasIcon,
		"image_removed": input.RemoveImage,
	}
	s.logAudit(adminID, "branding.update", "setting", nil, ipAddress, userAgent, details)
	return s.GetBranding()
}

func brandingImageError(err error, label string) error {
	switch {
	case errors.Is(err, imgproc.ErrEmptyImage):
		return &ValidationError{Message: label + "を選択してください"}
	case errors.Is(err, imgproc.ErrTooLarge):
		return &ValidationError{Message: label + "は5MB以内で指定してください"}
	case errors.Is(err, imgproc.ErrUnsupportedFormat):
		return &ValidationError{Message: label + "はPNGまたはJPEGで指定してください"}
	default:
		return &ValidationError{Message: label + "を読み込めませんでした"}
	}
}
