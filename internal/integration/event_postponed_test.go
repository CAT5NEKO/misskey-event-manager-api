package integration

import (
	"errors"
	"strings"
	"testing"
	"time"

	"miSchedule/internal/auth"
	"miSchedule/internal/config"
	"miSchedule/internal/model"
	"miSchedule/internal/notifier"
	"miSchedule/internal/repository"
	"miSchedule/internal/service"

	"github.com/google/uuid"
)

func updateStatusInput(status string) model.UpdateEventInput {
	return model.UpdateEventInput{Status: &status}
}

func TestPostponedStatusEligibilityAndEffects(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "postpone-creator")
	member := seedUser(t, db, "postpone-member")
	svc := newService(t, db)
	repo := repository.NewEventRepo(db)

	unfixed, err := svc.Create(makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "日程未定",
		"notification_timing": []any{},
	}), creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("create unfixed event: %v", err)
	}
	if _, err := svc.Update(unfixed.ID, updateStatusInput(model.EventStatusPostponed), creator, false, "127.0.0.1", "ua"); err == nil {
		t.Fatal("unfixed event postponement succeeded")
	} else {
		var ve *service.ValidationError
		if !errors.As(err, &ve) || ve.Message != "予定が確定してから延期に設定できます" {
			t.Fatalf("unfixed postponement error = %v", err)
		}
	}

	eventDate := time.Now().Add(48 * time.Hour)
	normal, err := svc.Create(makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "延期対象",
		"event_date":          eventDate,
		"notification_timing": []any{},
	}), creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("create normal event: %v", err)
	}
	if _, err := svc.Update(normal.ID, updateStatusInput(model.EventStatusPostponed), member, false, "127.0.0.1", "ua"); !errors.Is(err, service.ErrPermissionDenied) {
		t.Fatalf("non-owner postponement error = %v, want permission denied", err)
	}
	postponed, err := svc.Update(normal.ID, updateStatusInput(model.EventStatusPostponed), creator, false, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("postpone normal event: %v", err)
	}
	if postponed.Status != model.EventStatusPostponed {
		t.Fatalf("status = %q, want postponed", postponed.Status)
	}
	var postponedBy *uuid.UUID
	var postponedNotifiedAt *time.Time
	if err := db.QueryRow(
		`SELECT postponed_by, postponed_notified_at FROM events WHERE id=$1`, normal.ID,
	).Scan(&postponedBy, &postponedNotifiedAt); err != nil {
		t.Fatalf("query postponed columns: %v", err)
	}
	if postponedBy == nil || *postponedBy != creator || postponedNotifiedAt != nil {
		t.Fatalf("postponed columns = by:%v notified:%v", postponedBy, postponedNotifiedAt)
	}

	if _, err := svc.Join(normal.ID, member, model.JoinEventInput{Status: model.ParticipantStatusAttending}, "127.0.0.1", "ua"); err == nil {
		t.Fatal("join on postponed event succeeded")
	} else {
		var ve *service.ValidationError
		if !errors.As(err, &ve) || ve.Message != "このイベントは延期されています" {
			t.Fatalf("postponed join error = %v", err)
		}
	}

	activeCount, err := repo.CountActiveByUser(creator)
	if err != nil {
		t.Fatalf("CountActiveByUser: %v", err)
	}
	if activeCount != 1 {
		t.Fatalf("active count = %d, want 1 (only unfixed active event)", activeCount)
	}

	pastResult, err := svc.List("", "past", creator, false, 1, 20)
	if err != nil {
		t.Fatalf("List past: %v", err)
	}
	if len(pastResult.Events) != 1 || pastResult.Events[0].ID != normal.ID {
		t.Errorf("past events = %+v, want postponed event", pastResult.Events)
	}
	recruiting, err := svc.List("", "recruiting", creator, false, 1, 20)
	if err != nil {
		t.Fatalf("List recruiting: %v", err)
	}
	for _, event := range recruiting.Events {
		if event.ID == normal.ID {
			t.Fatal("postponed event appeared in recruiting")
		}
	}
	pastProfile, err := repo.CountProfileEvents(creator, true)
	if err != nil || pastProfile != 1 {
		t.Errorf("profile past count = %d err=%v, want 1", pastProfile, err)
	}

	if _, err := db.Exec(
		`UPDATE events SET event_date = NOW() - INTERVAL '1 day', deadline = NOW() - INTERVAL '1 day' WHERE id=$1`,
		normal.ID,
	); err != nil {
		t.Fatalf("age postponed event: %v", err)
	}
	if _, err := repo.MarkExpired(); err != nil {
		t.Fatalf("MarkExpired: %v", err)
	}
	stored, err := repo.FindByID(normal.ID)
	if err != nil || stored == nil {
		t.Fatalf("FindByID postponed: %v %v", stored, err)
	}
	if stored.Status != model.EventStatusPostponed {
		t.Fatalf("postponed status after MarkExpired = %q", stored.Status)
	}

	if _, err := db.Exec(
		`UPDATE events SET event_date = NOW() WHERE id=$1`, normal.ID,
	); err != nil {
		t.Fatalf("set event date today: %v", err)
	}
	if _, err := db.Exec(`UPDATE users SET notify_on_event_day = TRUE WHERE id=$1`, creator); err != nil {
		t.Fatalf("enable event day notification: %v", err)
	}
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).UTC()
	dayEnd := dayStart.Add(24 * time.Hour)
	targets, err := repo.ListEventDayNotificationTargets(dayStart, dayEnd, now.Format("2006-01-02"))
	if err != nil {
		t.Fatalf("ListEventDayNotificationTargets: %v", err)
	}
	for _, target := range targets {
		if target.EventID == normal.ID {
			t.Fatal("postponed event appeared in event-day targets")
		}
	}
	claimed, err := repo.ClaimEventDayNotification(normal.ID, creator, now.Format("2006-01-02"), dayStart, dayEnd)
	if err != nil {
		t.Fatalf("ClaimEventDayNotification: %v", err)
	}
	if claimed {
		t.Fatal("postponed event claimed event-day notification")
	}

	ambiguousDate := time.Now().Add(72 * time.Hour)
	ambiguousUnfixed := insertPhaseEvent(t, db, creator, "候補日未確定", model.EventStatusActive, model.EventScheduleModeAmbiguous, &ambiguousDate, nil, nil, false)
	if _, err := svc.Update(ambiguousUnfixed, updateStatusInput(model.EventStatusPostponed), creator, false, "127.0.0.1", "ua"); err == nil {
		t.Fatal("unfinalized ambiguous event postponement succeeded")
	}
	if _, err := db.Exec(`UPDATE events SET finalized_at = NOW(), deadline = $2 WHERE id=$1`, ambiguousUnfixed, ambiguousDate.Add(-time.Hour)); err != nil {
		t.Fatalf("finalize ambiguous event: %v", err)
	}
	if _, err := svc.Update(ambiguousUnfixed, updateStatusInput(model.EventStatusPostponed), creator, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("postpone finalized ambiguous event: %v", err)
	}

	cancelled, err := svc.Create(makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "中止から延期",
		"event_date":          eventDate,
		"notification_timing": []any{},
	}), creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("create cancelled source event: %v", err)
	}
	if _, err := svc.Update(cancelled.ID, updateStatusInput(model.EventStatusCancelled), creator, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("cancel event: %v", err)
	}
	if _, err := svc.Update(cancelled.ID, updateStatusInput(model.EventStatusPostponed), creator, false, "127.0.0.1", "ua"); err == nil {
		t.Fatal("cancelled event was changed to postponed")
	} else {
		var ve *service.ValidationError
		if !errors.As(err, &ve) || ve.Message != "中止済みのイベントは延期に変更できません" {
			t.Fatalf("cancelled postponement error = %v", err)
		}
	}
}

func TestPostponedNotificationRecipientsAndReset(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	integrationKey := "0123456789abcdef0123456789abcdef"
	tc, err := auth.NewTokenCrypto(integrationKey)
	if err != nil {
		t.Fatalf("crypto: %v", err)
	}
	creatorReceiver := newNotificationReceiver(t)
	attendingReceiver := newNotificationReceiver(t)
	pendingReceiver := newNotificationReceiver(t)
	declinedReceiver := newNotificationReceiver(t)
	inactiveReceiver := newNotificationReceiver(t)

	creatorID := seedNotificationRecipient(t, db, "postpone-actor", creatorReceiver.host, "token-creator", tc)
	attendingID := seedNotificationRecipient(t, db, "postpone-attending", attendingReceiver.host, "token-attending", tc)
	pendingID := seedNotificationRecipient(t, db, "postpone-pending", pendingReceiver.host, "token-pending", tc)
	declinedID := seedNotificationRecipient(t, db, "postpone-declined", declinedReceiver.host, "token-declined", tc)
	inactiveID := seedNotificationRecipient(t, db, "postpone-inactive", inactiveReceiver.host, "token-inactive", tc)
	if _, err := db.Exec(`UPDATE users SET is_active = FALSE WHERE id=$1`, inactiveID); err != nil {
		t.Fatalf("deactivate user: %v", err)
	}

	svc := newService(t, db)
	eventDate := time.Now().Add(48 * time.Hour)
	event, err := svc.Create(makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "延期通知テスト",
		"event_date":          eventDate,
		"notification_timing": []any{},
	}), creatorID, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("create event: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO event_participants (event_id, user_id, status) VALUES
		($1, $2, 'attending'),
		($1, $3, 'pending'),
		($1, $4, 'declined'),
		($1, $5, 'attending')
		ON CONFLICT (event_id, user_id) DO NOTHING`,
		event.ID, attendingID, pendingID, declinedID, inactiveID,
	); err != nil {
		t.Fatalf("seed participants: %v", err)
	}
	if _, err := svc.Update(event.ID, updateStatusInput(model.EventStatusPostponed), creatorID, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("postpone event: %v", err)
	}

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

	assertNotification := func(receiver *notificationReceiver, wantToken, wantHost string) {
		t.Helper()
		calls := receiver.snapshot()
		if len(calls) != 1 {
			t.Fatalf("receiver %s calls = %d, want 1: %+v", wantToken, len(calls), calls)
		}
		if calls[0].token != wantToken {
			t.Errorf("receiver token = %q, want %q", calls[0].token, wantToken)
		}
		if !strings.HasPrefix(calls[0].body, "[延期] 延期通知テスト\n") {
			t.Errorf("postponed body = %q", calls[0].body)
		}
		assertNotificationLink(t, calls[0].body, event.ID, wantHost)
	}
	if calls := creatorReceiver.snapshot(); len(calls) != 0 {
		t.Errorf("actor received self notification: %+v", calls)
	}
	assertNotification(attendingReceiver, "token-attending", attendingReceiver.host)
	assertNotification(pendingReceiver, "token-pending", pendingReceiver.host)
	if calls := declinedReceiver.snapshot(); len(calls) != 0 {
		t.Errorf("declined participant received notification: %+v", calls)
	}
	if calls := inactiveReceiver.snapshot(); len(calls) != 0 {
		t.Errorf("inactive participant received notification: %+v", calls)
	}

	var notifiedAt *time.Time
	if err := db.QueryRow(`SELECT postponed_notified_at FROM events WHERE id=$1`, event.ID).Scan(&notifiedAt); err != nil {
		t.Fatalf("query postponed_notified_at: %v", err)
	}
	if notifiedAt == nil {
		t.Fatal("postponed_notified_at was not set")
	}

	scheduler.ProcessDueOnce()
	if len(attendingReceiver.snapshot()) != 1 || len(pendingReceiver.snapshot()) != 1 {
		t.Fatal("postponed notification was sent more than once")
	}

	if _, err := svc.Update(event.ID, updateStatusInput(model.EventStatusActive), creatorID, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("reactivate event: %v", err)
	}
	var deliveries int
	var reactedNotifiedAt *time.Time
	if err := db.QueryRow(
		`SELECT postponed_notified_at, (SELECT COUNT(*) FROM event_notification_deliveries WHERE event_id=$1 AND notification_type='postponed') FROM events WHERE id=$1`,
		event.ID,
	).Scan(&reactedNotifiedAt, &deliveries); err != nil {
		t.Fatalf("query reset state: %v", err)
	}
	if deliveries != 0 {
		t.Fatalf("postponed deliveries after reactivation = %d, want 0", deliveries)
	}
	if reactedNotifiedAt != nil {
		t.Fatalf("postponed_notified_at after reactivation = %v, want nil", reactedNotifiedAt)
	}

	if _, err := svc.Update(event.ID, updateStatusInput(model.EventStatusPostponed), creatorID, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("postpone event again: %v", err)
	}
	scheduler.ProcessDueOnce()
	if len(attendingReceiver.snapshot()) != 2 || len(pendingReceiver.snapshot()) != 2 {
		t.Fatalf("re-postponed notification counts = attending:%d pending:%d, want 2 each",
			len(attendingReceiver.snapshot()), len(pendingReceiver.snapshot()))
	}
	if len(creatorReceiver.snapshot()) != 0 {
		t.Fatal("actor received self notification on re-postpone")
	}
}

func TestPostponedNotificationRetriesOnlyFailedRecipients(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	integrationKey := "0123456789abcdef0123456789abcdef"
	tc, err := auth.NewTokenCrypto(integrationKey)
	if err != nil {
		t.Fatalf("crypto: %v", err)
	}
	creatorReceiver := newNotificationReceiver(t)
	okReceiver := newNotificationReceiver(t)
	failReceiver := newNotificationReceiver(t)
	creatorID := seedNotificationRecipient(t, db, "retry-creator", creatorReceiver.host, "token-creator", tc)
	okID := seedNotificationRecipient(t, db, "retry-ok", okReceiver.host, "token-ok", tc)
	failID := seedNotificationRecipient(t, db, "retry-fail", failReceiver.host, "token-fail", tc)

	svc := newService(t, db)
	event, err := svc.Create(makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "延期リトライ",
		"event_date":          time.Now().Add(48 * time.Hour),
		"notification_timing": []any{},
	}), creatorID, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("create event: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO event_participants (event_id, user_id, status) VALUES
		($1, $2, 'attending'), ($1, $3, 'pending')`,
		event.ID, okID, failID,
	); err != nil {
		t.Fatalf("seed participants: %v", err)
	}
	if _, err := svc.Update(event.ID, updateStatusInput(model.EventStatusPostponed), creatorID, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("postpone event: %v", err)
	}
	failReceiver.setFailing(true)
	cfg := &config.Config{
		PublicURL:            "https://calendar.example",
		NotificationInterval: 60,
		DevMode:              true,
	}
	newScheduler := func() *notifier.NotificationScheduler {
		return notifier.NewNotificationScheduler(
			cfg,
			repository.NewEventRepo(db),
			repository.NewParticipantRepo(db),
			repository.NewAvailabilityRepo(db),
			repository.NewUserRepo(db, tc),
			repository.NewAuditLogRepo(db),
		)
	}
	newScheduler().ProcessDueOnce()

	if len(okReceiver.snapshot()) != 1 {
		t.Fatalf("successful recipient calls = %d, want 1", len(okReceiver.snapshot()))
	}
	if len(failReceiver.snapshot()) != 0 {
		t.Fatalf("failing recipient recorded calls = %d, want 0", len(failReceiver.snapshot()))
	}
	var notifiedAt *time.Time
	if err := db.QueryRow(`SELECT postponed_notified_at FROM events WHERE id=$1`, event.ID).Scan(&notifiedAt); err != nil {
		t.Fatalf("query marker: %v", err)
	}
	if notifiedAt != nil {
		t.Fatal("postponed_notified_at was set despite partial failure")
	}
	var okDeliveries, failDeliveries int
	if err := db.QueryRow(
		`SELECT
		 COUNT(*) FILTER (WHERE user_id=$2),
		 COUNT(*) FILTER (WHERE user_id=$3)
		 FROM event_notification_deliveries
		 WHERE event_id=$1 AND notification_type='postponed'`,
		event.ID, okID, failID,
	).Scan(&okDeliveries, &failDeliveries); err != nil {
		t.Fatalf("query deliveries: %v", err)
	}
	if okDeliveries != 1 || failDeliveries != 0 {
		t.Fatalf("deliveries after partial failure = ok:%d fail:%d", okDeliveries, failDeliveries)
	}
	if len(creatorReceiver.snapshot()) != 0 {
		t.Fatal("actor received self notification during retry")
	}

	failReceiver.setFailing(false)
	newScheduler().ProcessDueOnce()
	if len(okReceiver.snapshot()) != 1 || len(failReceiver.snapshot()) != 1 {
		t.Fatalf("retry calls = ok:%d fail:%d, want 1 each",
			len(okReceiver.snapshot()), len(failReceiver.snapshot()))
	}
	if err := db.QueryRow(`SELECT postponed_notified_at FROM events WHERE id=$1`, event.ID).Scan(&notifiedAt); err != nil {
		t.Fatalf("query marker after retry: %v", err)
	}
	if notifiedAt == nil {
		t.Fatal("postponed_notified_at was not set after retry completed")
	}
}
