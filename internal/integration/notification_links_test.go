package integration

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"miSchedule/internal/auth"
	"miSchedule/internal/config"
	"miSchedule/internal/notifier"
	"miSchedule/internal/repository"

	"github.com/google/uuid"
)

type capturedNotification struct {
	token string
	body  string
}

type notificationReceiver struct {
	host  string
	mu    sync.Mutex
	calls []capturedNotification
	fail  bool
}

func (r *notificationReceiver) setFailing(fail bool) {
	r.mu.Lock()
	r.fail = fail
	r.mu.Unlock()
}

func newNotificationReceiver(t *testing.T) *notificationReceiver {
	t.Helper()
	receiver := &notificationReceiver{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/notifications/create" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var payload struct {
			Body string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		receiver.mu.Lock()
		if receiver.fail {
			receiver.mu.Unlock()
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		receiver.calls = append(receiver.calls, capturedNotification{
			token: strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "),
			body:  payload.Body,
		})
		receiver.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	receiver.host = strings.TrimPrefix(server.URL, "http://")
	t.Cleanup(server.Close)
	return receiver
}

func (r *notificationReceiver) snapshot() []capturedNotification {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]capturedNotification(nil), r.calls...)
}

func seedNotificationRecipient(t *testing.T, db *sql.DB, username, host, token string, tc *auth.TokenCrypto) uuid.UUID {
	t.Helper()
	encrypted, err := tc.Encrypt(token)
	if err != nil {
		t.Fatalf("encrypt token for %s: %v", username, err)
	}
	var id uuid.UUID
	err = db.QueryRow(
		`INSERT INTO users (misskey_user_id, misskey_username, misskey_host, misskey_token, name, is_active)
		VALUES ($1, $2, $3, $4, $2, true) RETURNING id`,
		"mid-"+username, username, host, encrypted,
	).Scan(&id)
	if err != nil {
		t.Fatalf("seed user %s: %v", username, err)
	}
	return id
}

func assertNotificationLink(t *testing.T, body string, eventID uuid.UUID, wantHost string) {
	t.Helper()
	const base = "https://calendar.example/events/"
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, base) {
			continue
		}
		parsed, err := url.Parse(line)
		if err != nil {
			t.Fatalf("parse link %q: %v", line, err)
		}
		if parsed.Path != "/events/"+eventID.String() {
			t.Errorf("link path = %q, want /events/%s", parsed.Path, eventID.String())
		}
		if got := parsed.Query().Get("from"); got != wantHost {
			t.Errorf("link from = %q, want %q (body=%q)", got, wantHost, body)
		}
		return
	}
	t.Fatalf("notification body has no event link: %q", body)
}

func TestNotificationLinksIncludeRecipientHostForAllNotificationTypes(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)

	tc, err := auth.NewTokenCrypto(integrationEncryptionKey)
	if err != nil {
		t.Fatalf("crypto: %v", err)
	}
	creatorReceiver := newNotificationReceiver(t)
	memberReceiver := newNotificationReceiver(t)
	creatorID := seedNotificationRecipient(t, db, "notify-creator", creatorReceiver.host, "token-creator", tc)
	memberID := seedNotificationRecipient(t, db, "notify-member", memberReceiver.host, "token-member", tc)

	now := time.Now()
	var reminderEventID uuid.UUID
	if err := db.QueryRow(
		`INSERT INTO events (creator_id, title, status, schedule_mode, deadline, notification_timing, notified_at)
		VALUES ($1, 'リマインダー予定', 'active', 'normal', $2, ARRAY[60], '{}') RETURNING id`,
		creatorID, now.Add(59*time.Minute),
	).Scan(&reminderEventID); err != nil {
		t.Fatalf("seed reminder event: %v", err)
	}
	insertPhaseParticipant(t, db, reminderEventID, creatorID)
	insertPhaseParticipant(t, db, reminderEventID, memberID)

	var decisionEventID uuid.UUID
	if err := db.QueryRow(
		`INSERT INTO events (creator_id, title, status, schedule_mode, deadline, notification_timing, candidate_dates)
		VALUES ($1, '日程決定予定', 'active', 'ambiguous', $2, '{}', ARRAY['2026-12-28']::date[]) RETURNING id`,
		creatorID, now.Add(-time.Hour),
	).Scan(&decisionEventID); err != nil {
		t.Fatalf("seed decision event: %v", err)
	}

	eventDate := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local).AddDate(0, 0, 2)
	var finalizeEventID uuid.UUID
	if err := db.QueryRow(
		`INSERT INTO events (creator_id, title, status, schedule_mode, candidate_dates, event_date, finalized_at, notification_timing)
		VALUES ($1, '日程確定予定', 'active', 'ambiguous', ARRAY[$2]::date[], $3, $4, '{}') RETURNING id`,
		creatorID, eventDate.Format("2006-01-02"), eventDate, now,
	).Scan(&finalizeEventID); err != nil {
		t.Fatalf("seed finalize event: %v", err)
	}
	seedDayAvailability(t, db, finalizeEventID, creatorID, []string{"o"})
	seedDayAvailability(t, db, finalizeEventID, memberID, []string{"o"})

	cfg := &config.Config{
		PublicURL:            "https://calendar.example",
		NotificationInterval: 60,
		DevMode:              true,
	}
	scheduler := notifier.NewNotificationScheduler(
		cfg,
		repository.NewEventRepo(db),
		repository.NewParticipantRepo(db),
		repository.NewAvailabilityRepo(db),
		repository.NewUserRepo(db, tc),
		repository.NewAuditLogRepo(db),
	)
	scheduler.ProcessDueOnce()

	creatorCalls := creatorReceiver.snapshot()
	memberCalls := memberReceiver.snapshot()
	if len(creatorCalls) != 2 {
		t.Fatalf("creator notification count = %d, want 2: %+v", len(creatorCalls), creatorCalls)
	}
	if len(memberCalls) != 2 {
		t.Fatalf("member notification count = %d, want 2: %+v", len(memberCalls), memberCalls)
	}

	creatorByPrefix := map[string]capturedNotification{}
	for _, call := range creatorCalls {
		if call.token != "token-creator" {
			t.Errorf("creator receiver token = %q", call.token)
		}
		switch {
		case strings.HasPrefix(call.body, "[期限]"):
			creatorByPrefix["reminder"] = call
		case strings.HasPrefix(call.body, "[日程決定のお願い]"):
			creatorByPrefix["decision"] = call
		default:
			t.Errorf("unexpected creator notification body: %q", call.body)
		}
	}
	assertNotificationLink(t, creatorByPrefix["reminder"].body, reminderEventID, creatorReceiver.host)
	assertNotificationLink(t, creatorByPrefix["decision"].body, decisionEventID, creatorReceiver.host)

	memberByPrefix := map[string]capturedNotification{}
	for _, call := range memberCalls {
		if call.token != "token-member" {
			t.Errorf("member receiver token = %q", call.token)
		}
		switch {
		case strings.HasPrefix(call.body, "[期限]"):
			memberByPrefix["reminder"] = call
		case strings.HasPrefix(call.body, "[日程確定]"):
			memberByPrefix["finalize"] = call
		default:
			t.Errorf("unexpected member notification body: %q", call.body)
		}
	}
	assertNotificationLink(t, memberByPrefix["reminder"].body, reminderEventID, memberReceiver.host)
	assertNotificationLink(t, memberByPrefix["finalize"].body, finalizeEventID, memberReceiver.host)
}
