package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"miSchedule/internal/model"
	"miSchedule/internal/repository"

	"github.com/google/uuid"
)

var (
	ErrEventNotFound    = errors.New("event not found")
	ErrPermissionDenied = errors.New("permission denied")
	ErrInvalidInput     = errors.New("invalid input")
)

type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string { return e.Message }
func (e *ValidationError) Unwrap() error { return ErrInvalidInput }

func sameMinuteTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Truncate(time.Minute).Equal(b.Truncate(time.Minute))
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

type EventService struct {
	eventRepo       *repository.EventRepo
	participantRepo *repository.ParticipantRepo
	userRepo        *repository.UserRepo
	auditRepo       *repository.AuditLogRepo
	settingRepo     *repository.SettingRepo
}

func NewEventService(
	eventRepo *repository.EventRepo,
	participantRepo *repository.ParticipantRepo,
	userRepo *repository.UserRepo,
	auditRepo *repository.AuditLogRepo,
	settingRepo *repository.SettingRepo,
) *EventService {
	return &EventService{
		eventRepo: eventRepo, participantRepo: participantRepo,
		userRepo: userRepo, auditRepo: auditRepo, settingRepo: settingRepo,
	}
}

func (s *EventService) EventTitle(id uuid.UUID) (string, error) {
	event, err := s.eventRepo.FindByID(id)
	if err != nil {
		return "", err
	}
	if event == nil {
		return "", nil
	}
	return event.Title, nil
}

func (s *EventService) Create(input model.CreateEventInput, creatorID uuid.UUID, ipAddress, userAgent string) (*model.Event, error) {
	if len(input.NotificationTiming) == 0 {
		setting, _ := s.settingRepo.Get("notification.default_timing")
		if setting != nil && len(setting.Value) > 0 {
			var defaults []int
			if err := json.Unmarshal(setting.Value, &defaults); err == nil && len(defaults) > 0 {
				input.NotificationTiming = defaults
			} else {
				input.NotificationTiming = []int{1440, 180}
			}
		} else {
			input.NotificationTiming = []int{1440, 180}
		}
	}

	setting, _ := s.settingRepo.Get("events.max_per_user")
	maxPerUser := 0
	if setting != nil && len(setting.Value) > 0 {
		var v int
		if err := json.Unmarshal(setting.Value, &v); err == nil {
			maxPerUser = v
		}
	}
	if maxPerUser > 0 {
		current, err := s.eventRepo.CountActiveByUser(creatorID)
		if err != nil {
			return nil, err
		}
		log.Printf("[limit] user=%s max=%d current=%d", creatorID, maxPerUser, current)
		if current >= maxPerUser {
			return nil, fmt.Errorf("イベント数の上限に達しています（最大 %d 件）", maxPerUser)
		}
	}

	event := &model.Event{
		CreatorID:          creatorID,
		Title:              input.Title,
		Description:        input.Description,
		Location:           input.Location,
		Notes:              input.Notes,
		EventDate:          input.EventDate,
		Deadline:           input.Deadline,
		NotificationTiming: input.NotificationTiming,
		Status:             model.EventStatusActive,
		LinkOnly:           input.LinkOnly != nil && *input.LinkOnly,
	}

	if err := s.eventRepo.Create(event); err != nil {
		return nil, err
	}

	s.participantRepo.Create(&model.Participant{
		EventID: event.ID,
		UserID:  creatorID,
		Status:  model.ParticipantStatusAttending,
	})

	s.logAudit(creatorID, "event.create", "event", &event.ID, ipAddress, userAgent, nil)
	return event, nil
}

func (s *EventService) GetLimitInfo(userID uuid.UUID) (*model.EventLimitInfo, error) {
	info := s.getLimitInfo(userID)
	if info == nil {
		return nil, fmt.Errorf("イベント数の取得に失敗しました")
	}
	return info, nil
}

func (s *EventService) getLimitInfo(userID uuid.UUID) *model.EventLimitInfo {
	current, err := s.eventRepo.CountActiveByUser(userID)
	if err != nil {
		return nil
	}

	info := &model.EventLimitInfo{Max: 0, Current: current}

	setting, _ := s.settingRepo.Get("events.max_per_user")
	if setting != nil && len(setting.Value) > 0 {
		var v int
		if err := json.Unmarshal(setting.Value, &v); err == nil {
			info.Max = v
		}
	}

	return info
}

func (s *EventService) GetByID(eventID uuid.UUID, currentUserID uuid.UUID) (*model.Event, error) {
	event, err := s.eventRepo.FindByID(eventID)
	if err != nil || event == nil {
		return nil, fmt.Errorf("イベントが見つかりません")
	}

	creator, _ := s.userRepo.FindByID(event.CreatorID)
	if creator != nil {
		event.Creator = creator
	}

	participants, _ := s.participantRepo.ListByEventWithUsers(eventID)
	for i, p := range participants {
		u, _ := s.userRepo.FindByID(p.UserID)
		if u != nil {
			participants[i].User = u
		}
		if p.UserID == currentUserID {
			status := p.Status
			event.CurrentUserStatus = &status
		}
	}
	event.Participants = participants

	return event, nil
}

func (s *EventService) List(filterStatus, filter string, userID uuid.UUID, participating bool, page, limit int) (*model.PaginatedEvents, error) {
	if limit <= 0 {
		limit = 20
	}
	if page <= 0 {
		page = 1
	}

	events, total, err := s.eventRepo.List(filterStatus, filter, userID, participating, page, limit)
	if err != nil {
		return nil, err
	}

	for i := range events {
		creator, _ := s.userRepo.FindByID(events[i].CreatorID)
		if creator != nil {
			events[i].Creator = creator
		}
	}

	return &model.PaginatedEvents{
		Events:     events,
		TotalCount: total,
		Page:       page,
		Limit:      limit,
		EventLimit: s.getLimitInfo(userID),
	}, nil
}

func (s *EventService) Update(eventID uuid.UUID, input model.UpdateEventInput, userID uuid.UUID, isAdmin bool, ipAddress, userAgent string) (*model.Event, error) {
	event, err := s.eventRepo.FindByID(eventID)
	if err != nil {
		return nil, err
	}
	if event == nil {
		return nil, ErrEventNotFound
	}

	if event.CreatorID != userID && !isAdmin {
		return nil, ErrPermissionDenied
	}

	origEventDate := event.EventDate
	origDeadline := event.Deadline

	if input.Title != nil {
		event.Title = *input.Title
	}
	if input.Has("description") {
		event.Description = input.Description
	}
	if input.Has("location") {
		event.Location = input.Location
	}
	if input.Has("notes") {
		event.Notes = input.Notes
	}
	if input.Has("event_date") {
		event.EventDate = input.EventDate
	}

	resetNotified := false
	if input.Has("deadline") {
		if !sameMinuteTime(origDeadline, input.Deadline) {
			resetNotified = true
		}
		event.Deadline = input.Deadline
	}
	if input.Has("notification_timing") && input.NotificationTiming != nil {
		if !equalInts(event.NotificationTiming, *input.NotificationTiming) {
			resetNotified = true
		}
		event.NotificationTiming = *input.NotificationTiming
	}
	if input.Status != nil {
		event.Status = *input.Status
	}
	if input.LinkOnly != nil {
		event.LinkOnly = *input.LinkOnly
	}

	eventDateChanged := input.Has("event_date") && !sameMinuteTime(origEventDate, event.EventDate)
	deadlineChanged := input.Has("deadline") && !sameMinuteTime(origDeadline, event.Deadline)
	now := time.Now()
	if eventDateChanged && event.EventDate != nil && event.EventDate.Before(now) {
		return nil, &ValidationError{Message: "予定日は現在より未来の日時を指定してください"}
	}
	if deadlineChanged && event.Deadline != nil && event.Deadline.Before(now) {
		return nil, &ValidationError{Message: "回答期限は現在より未来の日時を指定してください"}
	}
	if (eventDateChanged || deadlineChanged) && event.EventDate != nil && event.Deadline != nil && event.Deadline.After(*event.EventDate) {
		return nil, &ValidationError{Message: "回答期限は予定日より前に設定してください"}
	}

	if err := s.eventRepo.Update(event); err != nil {
		return nil, err
	}
	if resetNotified {
		if err := s.eventRepo.ResetNotifiedAt(eventID); err != nil {
			return nil, err
		}
		event.NotifiedAt = nil
	}

	s.logAudit(userID, "event.update", "event", &eventID, ipAddress, userAgent, nil)
	return event, nil
}

func (s *EventService) Delete(eventID uuid.UUID, userID uuid.UUID, isAdmin bool, ipAddress, userAgent string) error {
	event, err := s.eventRepo.FindByID(eventID)
	if err != nil {
		return err
	}
	if event == nil {
		return ErrEventNotFound
	}

	if event.CreatorID != userID && !isAdmin {
		return ErrPermissionDenied
	}

	if err := s.eventRepo.Delete(eventID); err != nil {
		return err
	}

	s.logAudit(userID, "event.delete", "event", &eventID, ipAddress, userAgent, nil)
	return nil
}

func (s *EventService) Join(eventID uuid.UUID, userID uuid.UUID, input model.JoinEventInput, ipAddress, userAgent string) (*model.Participant, error) {
	event, err := s.eventRepo.FindByID(eventID)
	if err != nil || event == nil {
		return nil, fmt.Errorf("イベントが見つかりません")
	}
	if event.Status != model.EventStatusActive {
		return nil, fmt.Errorf("このイベントは終了しています")
	}

	existing, err := s.participantRepo.FindByEventAndUser(eventID, userID)
	if err != nil {
		return nil, err
	}

	status := input.Status
	if status == "" {
		status = model.ParticipantStatusAttending
	}

	if existing != nil {
		if err := s.participantRepo.UpdateStatus(existing.ID, status, input.Comment); err != nil {
			return nil, err
		}
		existing.Status = status
		if input.Comment != nil {
			existing.Comment = input.Comment
		}
		s.logAudit(userID, "participant.update", "event", &eventID, ipAddress, userAgent, nil)
		return existing, nil
	}

	p := &model.Participant{
		EventID: eventID,
		UserID:  userID,
		Status:  status,
		Comment: input.Comment,
	}
	if err := s.participantRepo.Create(p); err != nil {
		return nil, err
	}

	s.logAudit(userID, "participant.join", "event", &eventID, ipAddress, userAgent, nil)
	return p, nil
}

func (s *EventService) Leave(eventID uuid.UUID, userID uuid.UUID, ipAddress, userAgent string) error {
	existing, err := s.participantRepo.FindByEventAndUser(eventID, userID)
	if err != nil {
		return err
	}
	if existing == nil {
		return fmt.Errorf("参加していません")
	}

	s.logAudit(userID, "participant.leave", "event", &eventID, ipAddress, userAgent, nil)
	return s.participantRepo.Delete(existing.ID)
}

func (s *EventService) logAudit(actorID uuid.UUID, action, targetType string, targetID *uuid.UUID, ipAddress, userAgent string, details map[string]interface{}) {
	var detailsBytes []byte
	if details != nil {
		detailsBytes, _ = json.Marshal(details)
	}
	s.auditRepo.Create(&model.AuditLog{
		ActorID:    actorID,
		Action:     action,
		TargetType: &targetType,
		TargetID:   targetID,
		Details:    json.RawMessage(detailsBytes),
		IPAddress:  &ipAddress,
		UserAgent:  &userAgent,
	})
}
