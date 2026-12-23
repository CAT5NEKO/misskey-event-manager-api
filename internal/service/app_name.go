package service

import (
	"encoding/json"
	"strings"
	"unicode"

	"miSchedule/internal/repository"
)

const DefaultAppName = "miSchedule"

func ResolveAppName(settingRepo *repository.SettingRepo) string {
	if settingRepo == nil {
		return DefaultAppName
	}
	setting, err := settingRepo.Get("app.name")
	if err != nil || setting == nil {
		return DefaultAppName
	}
	if setting == nil {
		return DefaultAppName
	}
	return resolveAppNameValue(setting.Value)
}

func resolveAppNameValue(raw []byte) string {
	var name string
	if err := json.Unmarshal(raw, &name); err != nil {
		return DefaultAppName
	}
	name = strings.TrimSpace(name)
	if name == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return DefaultAppName
	}
	return name
}
