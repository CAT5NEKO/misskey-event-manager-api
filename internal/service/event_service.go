package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"miSchedule/internal/image"
	"miSchedule/internal/model"
	"miSchedule/internal/repository"

	"github.com/google/uuid"
)

var (
	ErrEventNotFound    = errors.New("event not found")
	ErrPermissionDenied = errors.New("permission denied")
	ErrLoginRequired    = errors.New("login required")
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

const maxTimingMinutes = 10 * 365 * 24 * 60

func normalizeTimings(t []int) ([]int, error) {
	out := make([]int, 0, len(t))
	seen := make(map[int]bool, len(t))
	for _, v := range t {
		if v <= 0 {
			return nil, &ValidationError{Message: "通知タイミングは正の値で指定してください"}
		}
		if v > maxTimingMinutes {
			return nil, &ValidationError{Message: "通知タイミングが大きすぎます"}
		}
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out, nil
}

func validEventStatus(status string) bool {
	switch status {
	case model.EventStatusActive, model.EventStatusCancelled, model.EventStatusCompleted, model.EventStatusPostponed:
		return true
	}
	return false
}

func scheduleFixed(event *model.Event) bool {
	if event.ScheduleMode == model.EventScheduleModeAmbiguous {
		return event.FinalizedAt != nil
	}
	return event.EventDate != nil
}

func inactiveEventMessage(status string) string {
	if status == model.EventStatusPostponed {
		return "このイベントは延期されています"
	}
	return "このイベントは終了しています"
}

func validParticipantStatus(status string) bool {
	switch status {
	case model.ParticipantStatusAttending, model.ParticipantStatusDeclined, model.ParticipantStatusPending:
		return true
	}
	return false
}

func validScheduleMode(mode string) bool {
	switch mode {
	case model.EventScheduleModeNormal, model.EventScheduleModeAmbiguous:
		return true
	}
	return false
}

func remapNotified(oldTiming []int, oldNotified model.TimeArray, newTiming []int) model.TimeArray {
	used := make([]bool, len(oldTiming))
	out := make(model.TimeArray, len(newTiming))
	for i, nt := range newTiming {
		for j, ot := range oldTiming {
			if used[j] || ot != nt {
				continue
			}
			used[j] = true
			if j < len(oldNotified) {
				out[i] = oldNotified[j]
			}
			break
		}
	}
	return out
}

type EventService struct {
	eventRepo        *repository.EventRepo
	participantRepo  *repository.ParticipantRepo
	availabilityRepo *repository.AvailabilityRepo
	userRepo         *repository.UserRepo
	auditRepo        *repository.AuditLogRepo
	settingRepo      *repository.SettingRepo
}

func NewEventService(
	eventRepo *repository.EventRepo,
	participantRepo *repository.ParticipantRepo,
	availabilityRepo *repository.AvailabilityRepo,
	userRepo *repository.UserRepo,
	auditRepo *repository.AuditLogRepo,
	settingRepo *repository.SettingRepo,
) *EventService {
	return &EventService{
		eventRepo: eventRepo, participantRepo: participantRepo, availabilityRepo: availabilityRepo,
		userRepo: userRepo, auditRepo: auditRepo, settingRepo: settingRepo,
	}
}

func (s *EventService) OGPMeta(id uuid.UUID) (string, bool, time.Time, int, int, error) {
	return s.eventRepo.FindOGPMeta(id)
}

func (s *EventService) SetEventImage(eventID uuid.UUID, userID uuid.UUID, isAdmin bool, raw []byte, ipAddress, userAgent string) error {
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

	sanitized, width, height, err := image.SanitizeOGP(raw)
	if err != nil {
		return err
	}

	if err := s.eventRepo.SetOGPImage(eventID, sanitized, width, height); err != nil {
		return err
	}

	s.logAudit(userID, "event.image.set", "event", &eventID, ipAddress, userAgent, nil)
	return nil
}

func (s *EventService) DeleteEventImage(eventID uuid.UUID, userID uuid.UUID, isAdmin bool, ipAddress, userAgent string) error {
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

	if err := s.eventRepo.ClearOGPImage(eventID); err != nil {
		return err
	}

	s.logAudit(userID, "event.image.delete", "event", &eventID, ipAddress, userAgent, nil)
	return nil
}

func (s *EventService) GetEventImage(eventID uuid.UUID) ([]byte, error) {
	return s.eventRepo.GetOGPImage(eventID)
}

func (s *EventService) GetPublicEventImage(eventID uuid.UUID) ([]byte, error) {
	return s.eventRepo.GetPublicOGPImage(eventID)
}

func (s *EventService) Create(input model.CreateEventInput, creatorID uuid.UUID, ipAddress, userAgent string) (*model.Event, error) {
	timings := input.NotificationTiming
	if !input.Has("notification_timing") {
		timings = s.defaultNotificationTiming()
	}
	normalized, err := normalizeTimings(timings)
	if err != nil {
		return nil, err
	}
	input.NotificationTiming = normalized

	scheduleMode := input.ScheduleMode
	if scheduleMode == "" {
		scheduleMode = model.EventScheduleModeNormal
	}
	if !validScheduleMode(scheduleMode) {
		return nil, &ValidationError{Message: "スケジュールモードが不正です"}
	}

	contactURL, _, err := s.validateContactURL(input.ContactURL)
	if err != nil {
		return nil, err
	}

	candidateDates := []string{}
	var creatorMarks []string
	if scheduleMode == model.EventScheduleModeAmbiguous {
		dates, err := normalizeCandidateDates(input.CandidateDates)
		if err != nil {
			return nil, err
		}
		if !allCandidateDatesFuture(dates) {
			return nil, &ValidationError{Message: "候補日は現在より未来の日付を指定してください"}
		}
		if input.Deadline == nil {
			return nil, &ValidationError{Message: "曖昧日程モードでは回答期限を指定してください"}
		}
		earliestDate, ok := earliestCandidateDate(dates)
		if !ok {
			return nil, &ValidationError{Message: "候補日を指定してください"}
		}
		earliest, _ := time.ParseInLocation("2006-01-02", earliestDate, time.Local)
		if !input.Deadline.Before(earliest) {
			return nil, &ValidationError{Message: "回答期限は候補日の開始日より前に設定してください"}
		}
		marks, err := normalizeMarks(input.Marks, len(dates))
		if err != nil {
			return nil, err
		}
		candidateDates = dates
		creatorMarks = marks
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

	var contactURLPtr *string
	if contactURL != "" {
		contactURLPtr = &contactURL
	}
	event := &model.Event{
		CreatorID:          creatorID,
		Title:              input.Title,
		Description:        input.Description,
		Location:           input.Location,
		Notes:              input.Notes,
		ContactURL:         contactURLPtr,
		EventDate:          input.EventDate,
		Deadline:           input.Deadline,
		NotificationTiming: input.NotificationTiming,
		Status:             model.EventStatusActive,
		LinkOnly:           input.LinkOnly != nil && *input.LinkOnly,
		LoginRequired:      input.LoginRequired != nil && *input.LoginRequired,
		ScheduleMode:       scheduleMode,
		CandidateDates:     candidateDates,
	}

	if err := s.eventRepo.Create(event); err != nil {
		return nil, err
	}

	if err := s.participantRepo.Create(&model.Participant{
		EventID: event.ID,
		UserID:  creatorID,
		Status:  model.ParticipantStatusAttending,
	}); err != nil {
		return nil, err
	}

	if scheduleMode == model.EventScheduleModeAmbiguous {
		if err := s.availabilityRepo.Upsert(event.ID, creatorID, creatorMarks); err != nil {
			return nil, err
		}
	}

	if event.Deadline != nil && len(event.NotificationTiming) > 0 {
		now := nowFunc()
		notified := make(model.TimeArray, len(event.NotificationTiming))
		anySet := false
		for i, timing := range event.NotificationTiming {
			notifyAt := event.Deadline.Add(-time.Duration(timing) * time.Minute)
			if !notifyAt.After(now) {
				notified[i] = now
				anySet = true
			}
		}
		if anySet {
			if err := s.eventRepo.SetNotifiedAt(event.ID, notified); err != nil {
				return nil, err
			}
			event.NotifiedAt = notified
		}
	}

	s.logAudit(creatorID, "event.create", "event", &event.ID, ipAddress, userAgent, nil)
	return event, nil
}

func (s *EventService) defaultNotificationTiming() []int {
	setting, _ := s.settingRepo.Get("notification.default_timing")
	if setting != nil && len(setting.Value) > 0 {
		var defaults []int
		if err := json.Unmarshal(setting.Value, &defaults); err == nil {
			if normalized, err := normalizeTimings(defaults); err == nil {
				return normalized
			}
		}
	}
	return []int{1440, 180}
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
	if event.LoginRequired && currentUserID == uuid.Nil {
		return nil, ErrLoginRequired
	}

	creator, _ := s.userRepo.FindByID(event.CreatorID)
	if creator != nil {
		event.Creator = creator
	}

	if event.CandidateDates == nil {
		event.CandidateDates = []string{}
	}

	participants, _ := s.participantRepo.ListByEventWithUsers(eventID)
	for i, p := range participants {
		u, _ := s.userRepo.FindByID(p.UserID)
		if u != nil {
			participants[i].User = u
		}
		if currentUserID != uuid.Nil && p.UserID == currentUserID {
			status := p.Status
			event.CurrentUserStatus = &status
		}
	}
	event.Participants = participants

	if event.ScheduleMode == model.EventScheduleModeAmbiguous {
		availabilities, _ := s.availabilityRepo.ListByEvent(eventID)
		event.Availability = availabilities
		marksList := make([][]string, 0, len(availabilities))
		for _, a := range availabilities {
			marksList = append(marksList, a.Marks)
		}
		event.BestDates = bestDates(event.CandidateDates, marksList)
	}
	if event.ContactURL != nil && !s.contactURLVisibleForUser(event, currentUserID) {
		event.ContactURL = nil
	}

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
	pendingFinalize, err := s.eventRepo.CountNeedsFinalizeByUser(userID)
	if err != nil {
		return nil, err
	}

	for i := range events {
		creator, _ := s.userRepo.FindByID(events[i].CreatorID)
		if creator != nil {
			events[i].Creator = creator
		}
	}

	if len(events) > 0 {
		ids := make([]uuid.UUID, 0, len(events))
		for i := range events {
			ids = append(ids, events[i].ID)
		}
		statuses, err := s.participantRepo.ListStatusesByUser(userID, ids)
		if err != nil {
			return nil, err
		}
		for i := range events {
			if status, ok := statuses[events[i].ID]; ok {
				current := status
				events[i].CurrentUserStatus = &current
			}
		}
	}

	return &model.PaginatedEvents{
		Events:               events,
		TotalCount:           total,
		Page:                 page,
		Limit:                limit,
		EventLimit:           s.getLimitInfo(userID),
		PendingFinalizeCount: pendingFinalize,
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
	origTiming := append([]int{}, event.NotificationTiming...)
	origNotified := append(model.TimeArray{}, event.NotifiedAt...)
	origCandidates := append([]string{}, event.CandidateDates...)
	origStatus := event.Status

	candidateDatesChanged := false
	if input.Has("candidate_dates") {
		if event.ScheduleMode != model.EventScheduleModeAmbiguous {
			return nil, &ValidationError{Message: "曖昧日程モードではありません"}
		}
		if input.CandidateDates == nil {
			return nil, &ValidationError{Message: "候補日を指定してください"}
		}
		dates, err := normalizeCandidateDates(input.CandidateDates)
		if err != nil {
			return nil, err
		}
		candidateDatesChanged = !slices.Equal(dates, origCandidates)
		event.CandidateDates = dates
	}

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
	if input.Has("contact_url") {
		contactURL, _, err := s.validateContactURL(input.ContactURL)
		if err != nil {
			return nil, err
		}
		if contactURL == "" {
			event.ContactURL = nil
		} else {
			event.ContactURL = &contactURL
		}
	}
	if input.Has("event_date") && event.ScheduleMode != model.EventScheduleModeAmbiguous {
		event.EventDate = input.EventDate
	}
	if input.Has("deadline") {
		event.Deadline = input.Deadline
	}
	if input.Has("notification_timing") && input.NotificationTiming != nil {
		normalized, err := normalizeTimings(*input.NotificationTiming)
		if err != nil {
			return nil, err
		}
		event.NotificationTiming = normalized
	}
	if input.Status != nil {
		if !validEventStatus(*input.Status) {
			return nil, &ValidationError{Message: "ステータスが不正です"}
		}
		if *input.Status == model.EventStatusPostponed && origStatus != model.EventStatusPostponed {
			if origStatus == model.EventStatusCancelled {
				return nil, &ValidationError{Message: "中止済みのイベントは延期に変更できません"}
			}
			if !scheduleFixed(event) {
				return nil, &ValidationError{Message: "予定が確定してから延期に設定できます"}
			}
		}
		event.Status = *input.Status
	}
	if input.LinkOnly != nil {
		event.LinkOnly = *input.LinkOnly
	}
	if input.LoginRequired != nil {
		event.LoginRequired = *input.LoginRequired
	}

	eventDateChanged := input.Has("event_date") && event.ScheduleMode != model.EventScheduleModeAmbiguous && !sameMinuteTime(origEventDate, event.EventDate)
	deadlineChanged := input.Has("deadline") && !sameMinuteTime(origDeadline, event.Deadline)
	timingChanged := input.Has("notification_timing") && input.NotificationTiming != nil && !equalInts(origTiming, event.NotificationTiming)
	now := nowFunc()
	if eventDateChanged && event.EventDate != nil && event.EventDate.Before(now) {
		return nil, &ValidationError{Message: "予定日は現在より未来の日時を指定してください"}
	}
	if deadlineChanged && event.Deadline != nil && event.Deadline.Before(now) {
		return nil, &ValidationError{Message: "回答期限は現在より未来の日時を指定してください"}
	}
	if (eventDateChanged || deadlineChanged) && event.EventDate != nil && event.Deadline != nil && event.Deadline.After(*event.EventDate) {
		return nil, &ValidationError{Message: "回答期限は予定日より前に設定してください"}
	}
	if event.ScheduleMode == model.EventScheduleModeAmbiguous {
		if candidateDatesChanged {
			if event.Status != model.EventStatusActive {
				return nil, &ValidationError{Message: inactiveEventMessage(event.Status)}
			}
			if event.FinalizedAt != nil {
				return nil, &ValidationError{Message: "日程が確定済みのため候補日を変更できません"}
			}
		}
		if event.Deadline == nil {
			return nil, &ValidationError{Message: "曖昧日程モードでは回答期限を指定してください"}
		}
		if candidateDatesChanged && !event.Deadline.After(now) {
			return nil, &ValidationError{Message: "回答期限を過ぎているため候補日を変更できません。先に回答期限を延長してください"}
		}
		if candidateDatesChanged && !allCandidateDatesFuture(event.CandidateDates) {
			return nil, &ValidationError{Message: "候補日は現在より未来の日付を指定してください"}
		}
		if earliestDate, ok := earliestCandidateDate(event.CandidateDates); ok {
			earliest, _ := time.ParseInLocation("2006-01-02", earliestDate, time.Local)
			if !event.Deadline.Before(earliest) {
				return nil, &ValidationError{Message: "回答期限は候補日の開始日より前に設定してください"}
			}
		}
	}

	var creatorMarks []string
	marksProvided := false
	if input.Has("marks") {
		if event.ScheduleMode != model.EventScheduleModeAmbiguous {
			return nil, &ValidationError{Message: "曖昧日程モードではありません"}
		}
		if event.CreatorID != userID {
			return nil, &ValidationError{Message: "作成者の回答のみ更新できます"}
		}
		if event.FinalizedAt != nil {
			return nil, &ValidationError{Message: "日程が確定済みのため回答を変更できません"}
		}
		if event.Status != model.EventStatusActive {
			return nil, &ValidationError{Message: inactiveEventMessage(event.Status)}
		}
		if event.Deadline == nil || !event.Deadline.After(now) {
			return nil, &ValidationError{Message: "回答期限を過ぎたため変更できません"}
		}
		if input.Marks == nil {
			return nil, &ValidationError{Message: "回答が不正です"}
		}
		marks, err := normalizeMarks(input.Marks, len(event.CandidateDates))
		if err != nil {
			return nil, err
		}
		creatorMarks = marks
		marksProvided = true
	}

	if err := s.eventRepo.Update(event, candidateDatesChanged, creatorMarks, marksProvided, userID); err != nil {
		switch {
		case errors.Is(err, repository.ErrEventFinalized):
			return nil, &ValidationError{Message: "日程が確定済みのため変更できません"}
		case errors.Is(err, repository.ErrCandidateDatesChanged):
			return nil, &ValidationError{Message: "候補日が更新されました。もう一度お試しください"}
		case errors.Is(err, repository.ErrMarksLengthMismatch):
			return nil, &ValidationError{Message: "回答の長さが候補日と一致しません"}
		case errors.Is(err, repository.ErrDeadlineConflict):
			return nil, &ValidationError{Message: "回答期限は候補日の開始日より前に設定してください"}
		}
		return nil, err
	}
	if deadlineChanged {
		if err := s.eventRepo.ResetDeadlineNotificationState(eventID); err != nil {
			return nil, err
		}
		event.NotifiedAt = nil
		event.DecisionNotifiedAt = nil
	} else if timingChanged {
		event.NotifiedAt = remapNotified(origTiming, origNotified, event.NotificationTiming)
		if err := s.eventRepo.SetNotifiedAt(eventID, event.NotifiedAt); err != nil {
			return nil, err
		}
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
	if err != nil {
		return nil, err
	}
	if event == nil {
		return nil, ErrEventNotFound
	}
	if event.Status != model.EventStatusActive {
		return nil, &ValidationError{Message: inactiveEventMessage(event.Status)}
	}

	isSurvey := event.ScheduleMode == model.EventScheduleModeAmbiguous && event.FinalizedAt == nil
	expiry := event.Deadline
	if event.ScheduleMode == model.EventScheduleModeAmbiguous && event.FinalizedAt != nil {
		expiry = event.EventDate
	}
	if expiry != nil && !expiry.After(nowFunc()) {
		return nil, &ValidationError{Message: "このイベントは終了しています"}
	}
	if input.Status != "" && !validParticipantStatus(input.Status) {
		return nil, &ValidationError{Message: "参加ステータスが不正です"}
	}

	existing, err := s.participantRepo.FindByEventAndUser(eventID, userID)
	if err != nil {
		return nil, err
	}

	if existing != nil {
		status := existing.Status
		if isSurvey {
			status = model.ParticipantStatusPending
		} else if input.Status != "" {
			status = input.Status
		}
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

	status := input.Status
	if isSurvey {
		status = model.ParticipantStatusPending
	} else if status == "" {
		status = model.ParticipantStatusAttending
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

	if isSurvey {
		marks := make([]string, len(event.CandidateDates))
		if err := s.availabilityRepo.UpsertWithCandidateCount(eventID, userID, marks); err != nil {
			if delErr := s.participantRepo.Delete(p.ID); delErr != nil {
				log.Printf("failed to roll back participant %s after availability error: %v", p.ID, delErr)
			}
			if errors.Is(err, repository.ErrMarksLengthMismatch) {
				return nil, &ValidationError{Message: "候補日が更新されました。もう一度お試しください"}
			}
			return nil, err
		}
	}

	s.logAudit(userID, "participant.join", "event", &eventID, ipAddress, userAgent, nil)
	return p, nil
}

func (s *EventService) Leave(eventID uuid.UUID, userID uuid.UUID, ipAddress, userAgent string) error {
	event, err := s.eventRepo.FindByID(eventID)
	if err != nil {
		return err
	}
	if event == nil {
		return ErrEventNotFound
	}
	if event.CreatorID == userID {
		return &ValidationError{Message: "作成者は参加を取り消せません"}
	}
	if event.ScheduleMode == model.EventScheduleModeAmbiguous && event.FinalizedAt == nil {
		if event.Deadline != nil && !event.Deadline.After(nowFunc()) {
			return &ValidationError{Message: "回答期限を過ぎたため取り消せません"}
		}
	}

	existing, err := s.participantRepo.FindByEventAndUser(eventID, userID)
	if err != nil {
		return err
	}
	if existing == nil {
		return &ValidationError{Message: "参加していません"}
	}

	if err := s.participantRepo.Delete(existing.ID); err != nil {
		return err
	}
	if event.ScheduleMode == model.EventScheduleModeAmbiguous {
		s.availabilityRepo.DeleteByEventAndUser(eventID, userID)
	}

	s.logAudit(userID, "participant.leave", "event", &eventID, ipAddress, userAgent, nil)
	return nil
}

func (s *EventService) SaveAvailability(eventID uuid.UUID, userID uuid.UUID, marks []string, ipAddress, userAgent string) (*model.Availability, error) {
	event, err := s.eventRepo.FindByID(eventID)
	if err != nil {
		return nil, err
	}
	if event == nil {
		return nil, ErrEventNotFound
	}
	if event.ScheduleMode != model.EventScheduleModeAmbiguous {
		return nil, &ValidationError{Message: "曖昧日程モードではありません"}
	}
	if event.Status != model.EventStatusActive {
		return nil, &ValidationError{Message: inactiveEventMessage(event.Status)}
	}
	if event.FinalizedAt != nil {
		return nil, &ValidationError{Message: "日程が確定済みのため回答を変更できません"}
	}
	if marks == nil {
		return nil, &ValidationError{Message: "回答が不正です"}
	}

	isCreator := event.CreatorID == userID
	if !isCreator {
		p, err := s.participantRepo.FindByEventAndUser(eventID, userID)
		if err != nil {
			return nil, err
		}
		if p == nil {
			return nil, &ValidationError{Message: "参加していません"}
		}
		if event.Deadline != nil && !event.Deadline.After(nowFunc()) {
			return nil, &ValidationError{Message: "回答期限を過ぎたため変更できません"}
		}
	}

	normalized, err := normalizeMarks(marks, len(event.CandidateDates))
	if err != nil {
		return nil, err
	}
	if err := s.availabilityRepo.UpsertWithCandidateCount(eventID, userID, normalized); err != nil {
		if errors.Is(err, repository.ErrMarksLengthMismatch) {
			return nil, &ValidationError{Message: "回答の長さが候補日と一致しません"}
		}
		return nil, err
	}

	s.logAudit(userID, "participant.availability", "event", &eventID, ipAddress, userAgent, nil)
	a, _ := s.availabilityRepo.FindByEventAndUser(eventID, userID)
	return a, nil
}

func (s *EventService) Finalize(eventID uuid.UUID, date string, userID uuid.UUID, isAdmin bool, ipAddress, userAgent string) (*model.Event, error) {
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
	if event.ScheduleMode != model.EventScheduleModeAmbiguous {
		return nil, &ValidationError{Message: "曖昧日程モードではありません"}
	}
	if event.Status != model.EventStatusActive {
		return nil, &ValidationError{Message: inactiveEventMessage(event.Status)}
	}
	if event.FinalizedAt != nil {
		return nil, &ValidationError{Message: "日程はすでに確定済みです"}
	}

	idx := candidateDateIndex(event.CandidateDates, date)
	if idx < 0 {
		return nil, &ValidationError{Message: "候補日に含まれない日程です"}
	}
	if date < nowFunc().Format("2006-01-02") {
		return nil, &ValidationError{Message: "過去の日程には確定できません"}
	}

	parsedDate, err := time.ParseInLocation("2006-01-02", date, time.Local)
	if err != nil {
		return nil, &ValidationError{Message: "日程の形式が不正です"}
	}
	eventDate := time.Date(parsedDate.Year(), parsedDate.Month(), parsedDate.Day(), 23, 59, 59, 0, time.Local)

	finalized, err := s.eventRepo.FinalizeTx(eventID, date, eventDate, event.CreatorID)
	if errors.Is(err, repository.ErrCandidateNotFound) {
		return nil, &ValidationError{Message: "候補日に含まれない日程です"}
	}
	if err != nil {
		return nil, err
	}
	if !finalized {
		return nil, &ValidationError{Message: "日程はすでに確定済みです"}
	}

	now := nowFunc()
	event.EventDate = &eventDate
	event.FinalizedAt = &now

	s.logAudit(userID, "event.finalize", "event", &eventID, ipAddress, userAgent, map[string]interface{}{"date": date})
	return event, nil
}

func (s *EventService) logAudit(actorID uuid.UUID, action, targetType string, targetID *uuid.UUID, ipAddress, userAgent string, details map[string]interface{}) {
	var detailsBytes []byte
	if details != nil {
		detailsBytes, _ = json.Marshal(details)
	}
	s.auditRepo.Create(&model.AuditLog{
		ActorID:    &actorID,
		Action:     action,
		TargetType: &targetType,
		TargetID:   targetID,
		Details:    json.RawMessage(detailsBytes),
		IPAddress:  &ipAddress,
		UserAgent:  &userAgent,
	})
}
