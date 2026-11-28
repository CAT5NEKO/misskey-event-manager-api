package notifier

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"miSchedule/internal/config"
	"miSchedule/internal/model"
	"miSchedule/internal/repository"

	"github.com/google/uuid"
)

type NotificationScheduler struct {
	cfg             *config.Config
	eventRepo       *repository.EventRepo
	participantRepo *repository.ParticipantRepo
	userRepo        *repository.UserRepo
	auditRepo       *repository.AuditLogRepo
}

func NewNotificationScheduler(
	cfg *config.Config,
	eventRepo *repository.EventRepo,
	participantRepo *repository.ParticipantRepo,
	userRepo *repository.UserRepo,
	auditRepo *repository.AuditLogRepo,
) *NotificationScheduler {
	return &NotificationScheduler{
		cfg: cfg, eventRepo: eventRepo, participantRepo: participantRepo,
		userRepo: userRepo, auditRepo: auditRepo,
	}
}

func (ns *NotificationScheduler) Run() {
	interval := time.Duration(ns.cfg.NotificationInterval) * time.Second
	if interval < 30*time.Second {
		interval = 30 * time.Second
	}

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

func (ns *NotificationScheduler) cycle(interval time.Duration) {
	events, err := ns.eventRepo.FindEventsNeedingNotification()
	if err != nil {
		log.Printf("notification check error: %v", err)
		time.Sleep(interval)
		return
	}
	ns.notifyDue(events, interval)
	time.Sleep(nextNotifyDelay(events, interval, time.Now()))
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
		if !now.Before(*event.Deadline) {
			continue
		}

		for i, timingMin := range event.NotificationTiming {
			if len(event.NotifiedAt) > i && !event.NotifiedAt[i].IsZero() {
				continue
			}

			notifyAt := event.Deadline.Add(-time.Duration(timingMin) * time.Minute)
			if now.Before(notifyAt) {
				continue
			}

			if now.Sub(notifyAt) > grace {
				ns.markNotified(event, i, timingMin)
				continue
			}

			ns.sendNotifications(event, i, timingMin)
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

func buildNotificationBody(title string, eventID uuid.UUID, timingMin int, eventURLBase string) string {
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
	if eventURLBase != "" {
		body += fmt.Sprintf("\n%s/events/%s", eventURLBase, eventID.String())
	}
	return body
}

func (ns *NotificationScheduler) sendNotifications(event model.Event, timingIndex, timingMin int) {
	handled := make(map[uuid.UUID]bool)
	attempted := 0
	succeeded := 0

	send := func(host, token string) {
		attempted++
		if ns.sendSingleNotification(host, token, event.Title, event.ID, timingMin) {
			succeeded++
		}
	}

	creator, err := ns.userRepo.FindByID(event.CreatorID)
	if err == nil && creator != nil && creator.IsActive {
		token, err := ns.userRepo.DecryptToken(creator)
		if err == nil {
			handled[creator.ID] = true
			send(creator.MisskeyHost, token)
		}
	}

	participants, err := ns.participantRepo.ListByEvent(event.ID)
	if err != nil {
		log.Printf("failed to get participants for event %s: %v", event.ID, err)
		return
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
		send(user.MisskeyHost, token)
	}

	switch {
	case attempted == 0:
		ns.markNotified(event, timingIndex, timingMin)
	case succeeded == attempted:
		log.Printf("notification sent for event %s (timing %d min): %d/%d recipients", event.Title, timingMin, succeeded, attempted)
		ns.markNotified(event, timingIndex, timingMin)
	default:
		log.Printf("notification delivery failed for event %s (timing %d min): %d/%d recipients; will retry", event.Title, timingMin, succeeded, attempted)
	}
}

func (ns *NotificationScheduler) markNotified(event model.Event, timingIndex, timingMin int) {
	if err := ns.eventRepo.UpdateNotifiedAt(event.ID, timingIndex, time.Now()); err != nil {
		log.Printf("failed to persist notified_at for event %s (timing %d min): %v", event.ID, timingMin, err)
	}
}

func (ns *NotificationScheduler) sendSingleNotification(host, token, title string, eventID uuid.UUID, timingMin int) bool {
	body := buildNotificationBody(title, eventID, timingMin, ns.cfg.PublicURL)

	payload := map[string]interface{}{
		"body": body,
	}
	payloadBytes, _ := json.Marshal(payload)

	resolvedHost := ns.cfg.ResolveHost(host)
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
