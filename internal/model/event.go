package model

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type Event struct {
	ID                  uuid.UUID      `json:"id"`
	CreatorID           uuid.UUID      `json:"creator_id"`
	Title               string         `json:"title"`
	Description         *string        `json:"description"`
	Location            *string        `json:"location"`
	Notes               *string        `json:"notes"`
	ContactURL          *string        `json:"contact_url,omitempty"`
	EventDate           *time.Time     `json:"event_date"`
	Deadline            *time.Time     `json:"deadline"`
	NotificationTiming  []int          `json:"notification_timing"`
	NotifiedAt          TimeArray      `json:"-"`
	Status              string         `json:"status"`
	LinkOnly            bool           `json:"link_only"`
	LoginRequired       bool           `json:"login_required"`
	ScheduleMode        string         `json:"schedule_mode"`
	CandidateDates      pq.StringArray `json:"candidate_dates"`
	HasOGPImage         bool           `json:"has_ogp_image,omitempty"`
	FinalizedAt         *time.Time     `json:"finalized_at"`
	DecisionNotifiedAt  *time.Time     `json:"-"`
	FinalizeNotifiedAt  *time.Time     `json:"-"`
	PostponedNotifiedAt *time.Time     `json:"-"`
	PostponedBy         *uuid.UUID     `json:"-"`
	CreatedAt           time.Time      `json:"created_at"`
	UpdatedAt           time.Time      `json:"updated_at"`
	Creator             *User          `json:"creator,omitempty"`
	Participants        []Participant  `json:"participants,omitempty"`
	Availability        []Availability `json:"availability,omitempty"`
	BestDates           []string       `json:"best_dates,omitempty"`
	CurrentUserStatus   *string        `json:"current_user_status,omitempty"`
}

type PublicUser struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	AvatarURL *string   `json:"avatar_url"`
}

type PublicParticipant struct {
	ID      uuid.UUID   `json:"id"`
	EventID uuid.UUID   `json:"event_id"`
	UserID  uuid.UUID   `json:"user_id"`
	Status  string      `json:"status"`
	User    *PublicUser `json:"user,omitempty"`
}

type PublicEvent struct {
	ID             uuid.UUID           `json:"id"`
	CreatorID      uuid.UUID           `json:"creator_id"`
	Title          string              `json:"title"`
	Description    *string             `json:"description"`
	Location       *string             `json:"location"`
	Notes          *string             `json:"notes"`
	EventDate      *time.Time          `json:"event_date"`
	Deadline       *time.Time          `json:"deadline"`
	Status         string              `json:"status"`
	LinkOnly       bool                `json:"link_only"`
	LoginRequired  bool                `json:"login_required"`
	ScheduleMode   string              `json:"schedule_mode"`
	CandidateDates pq.StringArray      `json:"candidate_dates"`
	HasOGPImage    bool                `json:"has_ogp_image,omitempty"`
	FinalizedAt    *time.Time          `json:"finalized_at"`
	CreatedAt      time.Time           `json:"created_at"`
	UpdatedAt      time.Time           `json:"updated_at"`
	Creator        *PublicUser         `json:"creator,omitempty"`
	Participants   []PublicParticipant `json:"participants,omitempty"`
	Availability   []Availability      `json:"availability,omitempty"`
	BestDates      []string            `json:"best_dates,omitempty"`
}

func publicUser(u *User) *PublicUser {
	if u == nil {
		return nil
	}
	return &PublicUser{ID: u.ID, Name: u.Name, AvatarURL: u.AvatarURL}
}

func (e *Event) Public() *PublicEvent {
	out := &PublicEvent{
		ID: e.ID, CreatorID: e.CreatorID, Title: e.Title, Description: e.Description,
		Location: e.Location, Notes: e.Notes, EventDate: e.EventDate, Deadline: e.Deadline,
		Status: e.Status, LinkOnly: e.LinkOnly,
		LoginRequired: e.LoginRequired, ScheduleMode: e.ScheduleMode,
		CandidateDates: e.CandidateDates, HasOGPImage: e.HasOGPImage,
		FinalizedAt: e.FinalizedAt, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
		Creator: publicUser(e.Creator), Availability: e.Availability, BestDates: e.BestDates,
	}
	if len(e.Participants) > 0 {
		out.Participants = make([]PublicParticipant, 0, len(e.Participants))
		for _, p := range e.Participants {
			out.Participants = append(out.Participants, PublicParticipant{
				ID: p.ID, EventID: p.EventID, UserID: p.UserID, Status: p.Status,
				User: publicUser(p.User),
			})
		}
	}
	return out
}

type Availability struct {
	ID        uuid.UUID      `json:"id"`
	EventID   uuid.UUID      `json:"event_id"`
	UserID    uuid.UUID      `json:"user_id"`
	Marks     pq.StringArray `json:"marks"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

func RemapMarks(oldDates, oldMarks, newDates []string) []string {
	index := make(map[string]int, len(oldDates))
	for i, d := range oldDates {
		index[d] = i
	}
	out := make([]string, len(newDates))
	for i, d := range newDates {
		if j, ok := index[d]; ok && j < len(oldMarks) {
			out[i] = oldMarks[j]
		}
	}
	return out
}

type Participant struct {
	ID        uuid.UUID `json:"id"`
	EventID   uuid.UUID `json:"event_id"`
	UserID    uuid.UUID `json:"user_id"`
	Status    string    `json:"status"`
	Comment   *string   `json:"comment"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	User      *User     `json:"user,omitempty"`
}

type CreateEventInput struct {
	Title              string     `json:"title"`
	Description        *string    `json:"description"`
	Location           *string    `json:"location"`
	Notes              *string    `json:"notes"`
	ContactURL         *string    `json:"contact_url"`
	EventDate          *time.Time `json:"event_date"`
	Deadline           *time.Time `json:"deadline"`
	NotificationTiming []int      `json:"notification_timing"`
	LinkOnly           *bool      `json:"link_only"`
	LoginRequired      *bool      `json:"login_required"`
	ScheduleMode       string     `json:"schedule_mode"`
	CandidateDates     []string   `json:"candidate_dates"`
	Marks              []string   `json:"marks"`

	present map[string]bool
}

func recordPresent(data []byte) (map[string]bool, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return nil, err
	}
	present := make(map[string]bool, len(keys))
	for k := range keys {
		present[k] = true
	}
	return present, nil
}

func (c *CreateEventInput) UnmarshalJSON(data []byte) error {
	type alias CreateEventInput
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	present, err := recordPresent(data)
	if err != nil {
		return err
	}
	*c = CreateEventInput(a)
	c.present = present
	return nil
}

func (c CreateEventInput) Has(field string) bool {
	return c.present[field]
}

type UpdateEventInput struct {
	Title              *string    `json:"title"`
	Description        *string    `json:"description"`
	Location           *string    `json:"location"`
	Notes              *string    `json:"notes"`
	ContactURL         *string    `json:"contact_url"`
	EventDate          *time.Time `json:"event_date"`
	Deadline           *time.Time `json:"deadline"`
	NotificationTiming *[]int     `json:"notification_timing"`
	Status             *string    `json:"status"`
	LinkOnly           *bool      `json:"link_only"`
	LoginRequired      *bool      `json:"login_required"`
	CandidateDates     []string   `json:"candidate_dates"`
	Marks              []string   `json:"marks"`

	present map[string]bool
}

func (u *UpdateEventInput) UnmarshalJSON(data []byte) error {
	type alias UpdateEventInput
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	present, err := recordPresent(data)
	if err != nil {
		return err
	}
	*u = UpdateEventInput(a)
	u.present = present
	return nil
}

func (u UpdateEventInput) Has(field string) bool {
	return u.present[field]
}

type JoinEventInput struct {
	Status  string  `json:"status"`
	Comment *string `json:"comment"`
}

type PaginatedEvents struct {
	Events               []Event         `json:"events"`
	TotalCount           int             `json:"total_count"`
	Page                 int             `json:"page"`
	Limit                int             `json:"limit"`
	EventLimit           *EventLimitInfo `json:"event_limit,omitempty"`
	PendingFinalizeCount int             `json:"pending_finalize_count"`
}

type EventLimitInfo struct {
	Max     int `json:"max"`
	Current int `json:"current"`
}

type EventDayNotificationTarget struct {
	EventID   uuid.UUID
	Title     string
	EventDate time.Time
	UserID    uuid.UUID
}
