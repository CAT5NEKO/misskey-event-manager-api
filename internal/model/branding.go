package model

import "time"

type InstanceBranding struct {
	LogoPNG     []byte
	OGImageJPEG []byte
	UpdatedAt   time.Time
}
