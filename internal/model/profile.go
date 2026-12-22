package model

import (
	"time"

	"github.com/google/uuid"
)

type ProfileSettings struct {
	Bio            string `json:"bio"`
	HidePastEvents bool   `json:"hide_past_events"`
}

type UpdateProfileInput struct {
	Bio            *string `json:"bio"`
	HidePastEvents *bool   `json:"hide_past_events"`
}

type ProfileEvent struct {
	ID           uuid.UUID  `json:"id"`
	Title        string     `json:"title"`
	EventDate    *time.Time `json:"event_date"`
	Deadline     *time.Time `json:"deadline"`
	Status       string     `json:"status"`
	ScheduleMode string     `json:"schedule_mode"`
	FinalizedAt  *time.Time `json:"finalized_at"`
}

type UserProfile struct {
	ID                uuid.UUID      `json:"id"`
	Name              string         `json:"name"`
	AvatarURL         *string        `json:"avatar_url"`
	MisskeyUsername   string         `json:"misskey_username"`
	MisskeyHost       string         `json:"misskey_host"`
	Bio               string         `json:"bio"`
	MisskeyProfileURL string         `json:"misskey_profile_url"`
	UpcomingEvents    []ProfileEvent `json:"upcoming_events"`
	PastEvents        []ProfileEvent `json:"past_events"`
	UpcomingTotal     int            `json:"upcoming_total"`
	PastTotal         int            `json:"past_total"`
	PageSize          int            `json:"page_size"`
}

type ProfileEventPage struct {
	Events  []ProfileEvent `json:"events"`
	Total   int            `json:"total"`
	HasMore bool           `json:"has_more"`
}
