package notifier

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"miSchedule/internal/config"
	"miSchedule/internal/hostutil"
	"miSchedule/internal/model"
	"miSchedule/internal/netguard"
	"miSchedule/internal/repository"

	"github.com/google/uuid"
)

const (
	maxNotificationAttempts = 5
	maxNotificationBackoff  = 30 * time.Minute
	minNotificationInterval = 30 * time.Second
)

type reminderAction int

const (
	reminderSkip reminderAction = iota
	reminderSend
	reminderMarkOnly
)

func reminderActionFor(now, deadline time.Time, timingMin int, alreadyNotified bool, grace time.Duration) reminderAction {
	if alreadyNotified || !now.Before(deadline) {
		return reminderSkip
	}
	notifyAt := deadline.Add(-time.Duration(timingMin) * time.Minute)
	if now.Before(notifyAt) {
		return reminderSkip
	}
	if now.Sub(notifyAt) > grace {
		return reminderMarkOnly
	}
	return reminderSend
}

type retryState struct {
	attempts int
	nextAt   time.Time
}

type NotificationScheduler struct {
	cfg              *config.Config
	eventRepo        *repository.EventRepo
	participantRepo  *repository.ParticipantRepo
	availabilityRepo *repository.AvailabilityRepo
	userRepo         *repository.UserRepo
	auditRepo        *repository.AuditLogRepo

	mu           sync.Mutex
	interval     time.Duration
	retry        map[string]*retryState
	suppressed   map[string]bool
	dayNotifier  *EventDayNotifier
	iconProvider func() string
}

func (ns *NotificationScheduler) SetNotificationIconProvider(provider func() string) {
	ns.iconProvider = provider
}

func NewNotificationScheduler(
	cfg *config.Config,
	eventRepo *repository.EventRepo,
	participantRepo *repository.ParticipantRepo,
	availabilityRepo *repository.AvailabilityRepo,
	userRepo *repository.UserRepo,
	auditRepo *repository.AuditLogRepo,
) *NotificationScheduler {
	ns := &NotificationScheduler{
		cfg: cfg, eventRepo: eventRepo, participantRepo: participantRepo,
		availabilityRepo: availabilityRepo, userRepo: userRepo, auditRepo: auditRepo,
		retry:      make(map[string]*retryState),
		suppressed: make(map[string]bool),
	}
	ns.dayNotifier = NewEventDayNotifier(
		eventRepo,
		userRepo,
		senderFunc(ns.sendNotification),
		EventDayNotifierOptions{PublicURL: cfg.PublicURL},
	)
	return ns
}

func (ns *NotificationScheduler) effectiveInterval() time.Duration {
	interval := time.Duration(ns.cfg.NotificationInterval) * time.Second
	if interval < minNotificationInterval {
		return minNotificationInterval
	}
	return interval
}

func (ns *NotificationScheduler) Run() {
	interval := ns.effectiveInterval()
	ns.interval = interval

	go func() {
		for {
			ns.cycle(interval)
		}
	}()
	log.Printf("notification scheduler started with %s interval", interval)
	if ns.cfg.PublicURL == "" {
		log.Printf("warning: PUBLIC_URL is not set; notifications will omit the event link")
	}
}

func (ns *NotificationScheduler) canAttempt(key string, now time.Time) bool {
	ns.mu.Lock()
	defer ns.mu.Unlock()
	if ns.suppressed[key] {
		return false
	}
	if st := ns.retry[key]; st != nil && now.Before(st.nextAt) {
		return false
	}
	return true
}

func (ns *NotificationScheduler) clearAttempt(key string) {
	ns.mu.Lock()
	delete(ns.retry, key)
	ns.mu.Unlock()
}

func (ns *NotificationScheduler) suppress(key string) {
	ns.mu.Lock()
	delete(ns.retry, key)
	ns.suppressed[key] = true
	ns.mu.Unlock()
}

func (ns *NotificationScheduler) markFailure(key string, now time.Time) bool {
	ns.mu.Lock()
	defer ns.mu.Unlock()
	st := ns.retry[key]
	if st == nil {
		st = &retryState{}
		ns.retry[key] = st
	}
	st.attempts++
	if st.attempts >= maxNotificationAttempts {
		delete(ns.retry, key)
		ns.suppressed[key] = true
		return true
	}
	backoff := time.Duration(st.attempts) * ns.interval
	if backoff > maxNotificationBackoff {
		backoff = maxNotificationBackoff
	}
	st.nextAt = now.Add(backoff)
	return false
}

func (ns *NotificationScheduler) finish(key string, persist func() error) {
	if err := persist(); err != nil {
		log.Printf("failed to persist notification marker for %s: %v; suppressing further sends", key, err)
		ns.suppress(key)
		return
	}
	ns.clearAttempt(key)
}

func (ns *NotificationScheduler) fail(key string, persist func() error) {
	if ns.markFailure(key, time.Now()) {
		log.Printf("notification %s: giving up after %d attempts", key, maxNotificationAttempts)
		if err := persist(); err != nil {
			log.Printf("failed to persist give-up marker for %s: %v", key, err)
		}
	}
}

func (ns *NotificationScheduler) cycle(interval time.Duration) {
	events := ns.processDue(interval)
	time.Sleep(nextNotifyDelay(events, interval, time.Now()))
}

func (ns *NotificationScheduler) ProcessDueOnce() {
	ns.interval = ns.effectiveInterval()
	ns.processDue(ns.interval)
}

func (ns *NotificationScheduler) processDue(interval time.Duration) []model.Event {
	events, err := ns.eventRepo.FindEventsNeedingNotification()
	if err != nil {
		log.Printf("notification check error: %v", err)
		return nil
	}
	ns.notifyDue(events, interval)
	ns.notifyDecisionsDue()
	ns.notifyFinalizeDue()
	if ns.dayNotifier != nil {
		ns.dayNotifier.NotifyDue()
	}
	ns.notifyPostponedDue()
	return events
}

func claimAndSend(claim func() (bool, error), send func() bool) (int, int, error) {
	claimed, err := claim()
	if err != nil {
		return 1, 0, err
	}
	if !claimed {
		return 0, 0, nil
	}
	if send() {
		return 1, 1, nil
	}
	return 1, 0, nil
}

func (ns *NotificationScheduler) notifyDecisionsDue() {
	events, err := ns.eventRepo.FindEventsNeedingDecisionNotification()
	if err != nil {
		log.Printf("decision notification check error: %v", err)
		return
	}
	now := time.Now()
	for _, event := range events {
		key := "d:" + event.ID.String()
		if !ns.canAttempt(key, now) {
			continue
		}
		persist := func() error { return ns.eventRepo.SetDecisionNotifiedAt(event.ID, time.Now()) }

		creator, err := ns.userRepo.FindByID(event.CreatorID)
		if err != nil || creator == nil || !creator.IsActive {
			ns.finish(key, persist)
			continue
		}
		token, err := ns.userRepo.DecryptToken(creator)
		if err != nil {
			ns.fail(key, persist)
			continue
		}
		body := buildDecisionNotificationBody(event.Title, event.ID, ns.cfg.PublicURL, creator.MisskeyHost)
		attempted, succeeded, err := claimAndSend(
			func() (bool, error) {
				return ns.eventRepo.ClaimEventNotification(event.ID, creator.ID, "decision", 0)
			},
			func() bool {
				return ns.sendNotification(creator.MisskeyHost, token, body)
			},
		)
		if err != nil {
			log.Printf("failed to claim decision notification for event %s: %v", event.ID, err)
			ns.fail(key, persist)
			continue
		}
		if attempted == 0 || succeeded == 1 {
			ns.finish(key, persist)
		} else {
			ns.fail(key, persist)
		}
	}
}

func (ns *NotificationScheduler) notifyFinalizeDue() {
	events, err := ns.eventRepo.FindEventsNeedingFinalizeNotification()
	if err != nil {
		log.Printf("finalize notification check error: %v", err)
		return
	}
	now := time.Now()
	for _, event := range events {
		key := "f:" + event.ID.String()
		if !ns.canAttempt(key, now) {
			continue
		}
		persist := func() error { return ns.eventRepo.SetFinalizeNotifiedAt(event.ID, time.Now()) }

		if event.EventDate == nil {
			ns.finish(key, persist)
			continue
		}
		idx := finalizedDateIndex(event.CandidateDates, *event.EventDate)
		if idx < 0 {
			ns.finish(key, persist)
			continue
		}

		availabilities, err := ns.availabilityRepo.ListByEvent(event.ID)
		if err != nil {
			ns.fail(key, persist)
			continue
		}

		attempted := 0
		succeeded := 0
		for _, a := range availabilities {
			if a.UserID == event.CreatorID {
				continue
			}
			if idx >= len(a.Marks) {
				continue
			}
			user, err := ns.userRepo.FindByID(a.UserID)
			if err != nil || user == nil || !user.IsActive {
				continue
			}
			token, err := ns.userRepo.DecryptToken(user)
			if err != nil {
				continue
			}
			var body string
			switch a.Marks[idx] {
			case model.MarkYes:
				body = buildFinalizeAttendingBody(event.Title, event.ID, *event.EventDate, ns.cfg.PublicURL, user.MisskeyHost)
			case model.MarkMaybe:
				body = buildFinalizeMaybeBody(event.Title, event.ID, *event.EventDate, ns.cfg.PublicURL, user.MisskeyHost)
			default:
				continue
			}

			recipientAttempted, recipientSucceeded, err := claimAndSend(
				func() (bool, error) {
					return ns.eventRepo.ClaimEventNotification(event.ID, user.ID, "finalize", 0)
				},
				func() bool {
					return ns.sendNotification(user.MisskeyHost, token, body)
				},
			)
			if err != nil {
				log.Printf("failed to claim finalize notification for event %s user %s: %v", event.ID, user.ID, err)
			}
			attempted += recipientAttempted
			succeeded += recipientSucceeded
		}

		if attempted == 0 || succeeded == attempted {
			ns.finish(key, persist)
		} else {
			ns.fail(key, persist)
		}
	}
}

func finalizedDateIndex(candidateDates []string, finalized time.Time) int {
	target := finalized.In(time.Local).Format("2006-01-02")
	for i, d := range candidateDates {
		if d == target {
			return i
		}
	}
	return -1
}

func (ns *NotificationScheduler) notifyDue(events []model.Event, interval time.Duration) {
	now := time.Now()
	grace := 2 * interval
	if grace < 5*time.Minute {
		grace = 5 * time.Minute
	}
	for _, event := range events {
		if event.Deadline == nil {
			continue
		}

		for i, timingMin := range event.NotificationTiming {
			already := len(event.NotifiedAt) > i && !event.NotifiedAt[i].IsZero()
			action := reminderActionFor(now, *event.Deadline, timingMin, already, grace)
			if action == reminderSkip {
				continue
			}

			key := fmt.Sprintf("r:%s:%d", event.ID, i)
			timingIndex := i
			persist := func() error {
				return ns.eventRepo.UpdateNotifiedAt(event.ID, timingIndex, time.Now())
			}

			if action == reminderMarkOnly {
				ns.finish(key, persist)
				continue
			}

			if !ns.canAttempt(key, now) {
				continue
			}

			attempted, succeeded := ns.trySendNotifications(event, timingMin)
			if attempted == 0 || succeeded == attempted {
				if attempted > 0 {
					log.Printf("notification sent for event %s (timing %d min): %d/%d recipients", event.Title, timingMin, succeeded, attempted)
				}
				ns.finish(key, persist)
			} else {
				log.Printf("notification delivery failed for event %s (timing %d min): %d/%d recipients", event.Title, timingMin, succeeded, attempted)
				ns.fail(key, persist)
			}
		}
	}
}

func (ns *NotificationScheduler) postponedRecipients(event model.Event) ([]*model.User, error) {
	users := make([]*model.User, 0)
	handled := make(map[uuid.UUID]bool)
	add := func(userID uuid.UUID) {
		if handled[userID] {
			return
		}
		handled[userID] = true
		if event.PostponedBy != nil && *event.PostponedBy == userID {
			return
		}
		user, err := ns.userRepo.FindByID(userID)
		if err != nil || user == nil || !user.IsActive {
			return
		}
		users = append(users, user)
	}
	add(event.CreatorID)
	participants, err := ns.participantRepo.ListByEvent(event.ID)
	if err != nil {
		return nil, err
	}
	for _, participant := range participants {
		if participant.Status == model.ParticipantStatusDeclined {
			continue
		}
		add(participant.UserID)
	}
	return users, nil
}

func (ns *NotificationScheduler) notifyPostponedDue() {
	events, err := ns.eventRepo.FindEventsNeedingPostponedNotification()
	if err != nil {
		log.Printf("postponed notification check error: %v", err)
		return
	}
	now := time.Now()
	for _, event := range events {
		key := "p:" + event.ID.String()
		if !ns.canAttempt(key, now) {
			continue
		}
		persist := func() error { return ns.eventRepo.SetPostponedNotifiedAt(event.ID, time.Now()) }
		recipients, err := ns.postponedRecipients(event)
		if err != nil {
			log.Printf("failed to get recipients for postponed event %s: %v", event.ID, err)
			ns.fail(key, persist)
			continue
		}
		attempted := 0
		succeeded := 0
		for _, user := range recipients {
			token, err := ns.userRepo.DecryptToken(user)
			if err != nil {
				log.Printf("failed to decrypt token for user %s: %v", user.ID, err)
				continue
			}
			claimed, err := ns.eventRepo.ClaimEventNotification(event.ID, user.ID, "postponed", 0)
			if err != nil {
				log.Printf("failed to claim postponed notification for event %s user %s: %v", event.ID, user.ID, err)
				continue
			}
			if !claimed {
				continue
			}
			attempted++
			body := buildPostponedNotificationBody(event.Title, event.ID, ns.cfg.PublicURL, user.MisskeyHost)
			if ns.sendNotification(user.MisskeyHost, token, body) {
				succeeded++
				continue
			}
			if err := ns.eventRepo.ReleaseEventNotificationClaim(event.ID, user.ID, "postponed", 0); err != nil {
				log.Printf("failed to release postponed notification claim for event %s user %s: %v", event.ID, user.ID, err)
			}
		}
		if attempted == 0 || succeeded == attempted {
			ns.finish(key, persist)
		} else {
			ns.fail(key, persist)
		}
	}
}

func nextNotifyDelay(events []model.Event, interval time.Duration, now time.Time) time.Duration {
	next := interval
	for _, event := range events {
		if event.Deadline == nil {
			continue
		}
		for i, timingMin := range event.NotificationTiming {
			if len(event.NotifiedAt) > i && !event.NotifiedAt[i].IsZero() {
				continue
			}
			notifyAt := event.Deadline.Add(-time.Duration(timingMin) * time.Minute)
			if !now.Before(notifyAt) {
				continue
			}
			if d := notifyAt.Sub(now); d < next {
				next = d
			}
		}
	}
	if next < time.Second {
		next = time.Second
	}
	return next
}

func buildNotificationBody(title string, eventID uuid.UUID, timingMin int, eventURLBase, recipientHost string) string {
	var timingDesc string
	switch {
	case timingMin >= 1440:
		timingDesc = fmt.Sprintf("あと%d日", timingMin/1440)
	case timingMin >= 60:
		timingDesc = fmt.Sprintf("あと%d時間", timingMin/60)
	default:
		timingDesc = fmt.Sprintf("あと%d分", timingMin)
	}

	body := fmt.Sprintf("[期限] %s（%s）", title, timingDesc)
	body += eventLink(eventURLBase, eventID, recipientHost)
	return body
}

func eventLink(eventURLBase string, eventID uuid.UUID, recipientHost string) string {
	if eventURLBase == "" {
		return ""
	}
	link := fmt.Sprintf("%s/events/%s", strings.TrimRight(eventURLBase, "/"), eventID.String())
	if normalizedHost, err := hostutil.ValidateAndNormalize(recipientHost); err == nil {
		link += "?from=" + url.QueryEscape(normalizedHost)
	}
	return "\n" + link
}

func buildPostponedNotificationBody(title string, eventID uuid.UUID, eventURLBase, recipientHost string) string {
	return fmt.Sprintf("[延期] %s\nイベントが延期になりました。詳細をご確認ください。%s", title, eventLink(eventURLBase, eventID, recipientHost))
}

func buildDecisionNotificationBody(title string, eventID uuid.UUID, eventURLBase, recipientHost string) string {
	return fmt.Sprintf("[日程決定のお願い] %s\n回答期限を迎えました。日程を確定してください。%s", title, eventLink(eventURLBase, eventID, recipientHost))
}

func formatFinalizedDate(t time.Time) string {
	return t.In(time.Local).Format("2006年1月2日")
}

func buildFinalizeAttendingBody(title string, eventID uuid.UUID, finalized time.Time, eventURLBase, recipientHost string) string {
	return fmt.Sprintf("[日程確定] %s\n日程が決まりました：%s\nあなたは「参加」で登録されました。%s", title, formatFinalizedDate(finalized), eventLink(eventURLBase, eventID, recipientHost))
}

func buildFinalizeMaybeBody(title string, eventID uuid.UUID, finalized time.Time, eventURLBase, recipientHost string) string {
	return fmt.Sprintf("[日程確定] %s\n日程が決まりました：%s\n参加する場合は、イベントページから「参加」を押してください。%s", title, formatFinalizedDate(finalized), eventLink(eventURLBase, eventID, recipientHost))
}

func (ns *NotificationScheduler) trySendNotifications(event model.Event, timingMin int) (int, int) {
	handled := make(map[uuid.UUID]bool)
	attempted := 0
	succeeded := 0

	send := func(user *model.User, token string) {
		recipientAttempted, recipientSucceeded, err := claimAndSend(
			func() (bool, error) {
				return ns.eventRepo.ClaimEventNotification(event.ID, user.ID, "reminder", timingMin)
			},
			func() bool {
				return ns.sendSingleNotification(user.MisskeyHost, token, event.Title, event.ID, timingMin)
			},
		)
		if err != nil {
			log.Printf("failed to claim reminder notification for event %s user %s: %v", event.ID, user.ID, err)
		}
		attempted += recipientAttempted
		succeeded += recipientSucceeded
	}

	creator, err := ns.userRepo.FindByID(event.CreatorID)
	if err == nil && creator != nil && creator.IsActive {
		token, err := ns.userRepo.DecryptToken(creator)
		if err == nil {
			handled[creator.ID] = true
			send(creator, token)
		}
	}

	participants, err := ns.participantRepo.ListByEvent(event.ID)
	if err != nil {
		log.Printf("failed to get participants for event %s: %v", event.ID, err)
		return attempted, succeeded
	}

	for _, p := range participants {
		if p.Status == model.ParticipantStatusDeclined {
			continue
		}
		if handled[p.UserID] {
			continue
		}

		user, err := ns.userRepo.FindByID(p.UserID)
		if err != nil || user == nil || !user.IsActive {
			continue
		}

		token, err := ns.userRepo.DecryptToken(user)
		if err != nil {
			log.Printf("failed to decrypt token for user %s: %v", user.ID, err)
			continue
		}

		handled[user.ID] = true
		send(user, token)
	}

	return attempted, succeeded
}

func (ns *NotificationScheduler) sendSingleNotification(host, token, title string, eventID uuid.UUID, timingMin int) bool {
	body := buildNotificationBody(title, eventID, timingMin, ns.cfg.PublicURL, host)
	return ns.sendNotification(host, token, body)
}

func (ns *NotificationScheduler) sendNotification(host, token, body string) bool {
	payload := map[string]interface{}{
		"body": body,
	}
	if ns.iconProvider != nil {
		if icon := strings.TrimSpace(ns.iconProvider()); icon != "" {
			payload["icon"] = icon
		}
	}
	payloadBytes, _ := json.Marshal(payload)

	resolvedHost := ns.cfg.ResolveHost(host)
	if !ns.cfg.IsDev() && hostutil.IsLocalOrPrivateHost(resolvedHost) {
		log.Printf("notification target rejected: local or private host")
		return false
	}
	scheme := "https://"
	if strings.Contains(resolvedHost, "localhost") || strings.Contains(resolvedHost, "docker.internal") || strings.Contains(resolvedHost, "127.0.0.1") {
		scheme = "http://"
	}
	var baseURL string
	if strings.HasPrefix(resolvedHost, "http") {
		baseURL = fmt.Sprintf("%s/api/notifications/create", resolvedHost)
	} else if len(resolvedHost) > 0 && resolvedHost[len(resolvedHost)-1] == '/' {
		baseURL = fmt.Sprintf("%s%sapi/notifications/create", scheme, resolvedHost)
	} else {
		baseURL = fmt.Sprintf("%s%s/api/notifications/create", scheme, resolvedHost)
	}

	req, err := http.NewRequest("POST", baseURL, bytes.NewReader(payloadBytes))
	if err != nil {
		log.Printf("notification request error: %v", err)
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", token))

	client := &http.Client{Timeout: 10 * time.Second}
	if !ns.cfg.IsDev() {
		client.Transport = netguard.PrivateBlockedTransport(10 * time.Second)
	}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("notification send error: %v", err)
		return false
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 && resp.StatusCode != 204 {
		log.Printf("notification returned status %d for event", resp.StatusCode)
		return false
	}
	return true
}
