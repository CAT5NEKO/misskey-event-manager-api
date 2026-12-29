package model

import "time"

const AccentColorSettingKey = "theme.accent_color"

type InstanceBranding struct {
	LogoPNG     []byte
	OGImageJPEG []byte
	UpdatedAt   time.Time
}
