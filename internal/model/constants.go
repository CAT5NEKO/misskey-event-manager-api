package model

const (
	EventStatusActive    = "active"
	EventStatusCancelled = "cancelled"
	EventStatusCompleted = "completed"
	EventStatusPostponed = "postponed"

	EventScheduleModeNormal    = "normal"
	EventScheduleModeAmbiguous = "ambiguous"

	ParticipantStatusAttending = "attending"
	ParticipantStatusDeclined  = "declined"
	ParticipantStatusPending   = "pending"

	MarkYes   = "o"
	MarkMaybe = "t"
	MarkNo    = "x"
)
