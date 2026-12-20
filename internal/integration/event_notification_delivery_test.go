package integration

import (
	"database/sql"
	"strconv"
	"testing"
	"time"

	"miSchedule/internal/model"
	"miSchedule/internal/repository"

	"github.com/google/uuid"
)

func TestEventNotificationClaimsArePerRecipientAndResetOnDeadlineChange(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "claim-creator")
	member := seedUser(t, db, "claim-member")
	repo := repository.NewEventRepo(db)
	now := time.Now()
	eventDate := now.Add(48 * time.Hour)
	deadline := now.Add(24 * time.Hour)
	eventID := insertPhaseEvent(t, db, creator, "claims", model.EventStatusActive, model.EventScheduleModeNormal, &eventDate, &deadline, nil, false)

	claimed, err := repo.ClaimEventNotification(eventID, creator, "reminder", 60)
	if err != nil || !claimed {
		t.Fatalf("first reminder claim = %v err=%v, want true", claimed, err)
	}
	claimed, err = repo.ClaimEventNotification(eventID, creator, "reminder", 60)
	if err != nil || claimed {
		t.Fatalf("duplicate reminder claim = %v err=%v, want false", claimed, err)
	}
	claimed, err = repo.ClaimEventNotification(eventID, creator, "reminder", 1440)
	if err != nil || !claimed {
		t.Fatalf("different timing claim = %v err=%v, want true", claimed, err)
	}
	claimed, err = repo.ClaimEventNotification(eventID, member, "reminder", 60)
	if err != nil || !claimed {
		t.Fatalf("other user claim = %v err=%v, want true", claimed, err)
	}
	claimed, err = repo.ClaimEventNotification(eventID, creator, "finalize", 0)
	if err != nil || !claimed {
		t.Fatalf("finalize claim = %v err=%v, want true", claimed, err)
	}
	claimed, err = repo.ClaimEventNotification(eventID, creator, "decision", 0)
	if err != nil || !claimed {
		t.Fatalf("decision claim = %v err=%v, want true", claimed, err)
	}

	if _, err := db.Exec(
		`UPDATE events SET notified_at = ARRAY[NOW()]::timestamptz[], decision_notified_at = NOW() WHERE id = $1`,
		eventID,
	); err != nil {
		t.Fatalf("seed markers: %v", err)
	}
	if err := repo.ResetDeadlineNotificationState(eventID); err != nil {
		t.Fatalf("reset deadline notification state: %v", err)
	}
	var notifiedCount int
	var decisionNotified sql.NullTime
	if err := db.QueryRow(
		`SELECT cardinality(notified_at), decision_notified_at FROM events WHERE id = $1`, eventID,
	).Scan(&notifiedCount, &decisionNotified); err != nil {
		t.Fatalf("query markers: %v", err)
	}
	if notifiedCount != 0 || decisionNotified.Valid {
		t.Errorf("markers after reset = notified %d decision %v", notifiedCount, decisionNotified)
	}
	var reminderCount, decisionCount, finalizeCount int
	if err := db.QueryRow(
		`SELECT
		 COUNT(*) FILTER (WHERE notification_type = 'reminder'),
		 COUNT(*) FILTER (WHERE notification_type = 'decision'),
		 COUNT(*) FILTER (WHERE notification_type = 'finalize')
		 FROM event_notification_deliveries WHERE event_id = $1`, eventID,
	).Scan(&reminderCount, &decisionCount, &finalizeCount); err != nil {
		t.Fatalf("count delivery rows: %v", err)
	}
	if reminderCount != 0 || decisionCount != 0 || finalizeCount != 1 {
		t.Errorf("delivery rows after reset = reminder %d decision %d finalize %d", reminderCount, decisionCount, finalizeCount)
	}
}

func TestBackfillEventNotificationDeliveriesFromLegacyMarkers(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "legacy-creator")
	member := seedUser(t, db, "legacy-member")
	declined := seedUser(t, db, "legacy-declined")
	now := time.Now()
	eventDate := now.Add(48 * time.Hour)
	deadline := now.Add(24 * time.Hour)

	reminderEvent := insertPhaseEvent(t, db, creator, "legacy-reminder", model.EventStatusActive, model.EventScheduleModeNormal, &eventDate, &deadline, nil, false)
	if _, err := db.Exec(
		`UPDATE events SET notification_timing = ARRAY[60, 1440], notified_at = ARRAY[$2::timestamptz, NULL] WHERE id = $1`,
		reminderEvent, now,
	); err != nil {
		t.Fatalf("seed reminder event: %v", err)
	}
	insertPhaseParticipant(t, db, reminderEvent, creator)
	insertPhaseParticipant(t, db, reminderEvent, member)
	declinedID := insertPhaseParticipantWithStatus(t, db, reminderEvent, declined, model.ParticipantStatusDeclined)

	decisionEvent := insertPhaseEvent(t, db, creator, "legacy-decision", model.EventStatusActive, model.EventScheduleModeAmbiguous, nil, &deadline, nil, false)
	if _, err := db.Exec(`UPDATE events SET decision_notified_at = NOW() WHERE id = $1`, decisionEvent); err != nil {
		t.Fatalf("seed decision marker: %v", err)
	}

	finalizeEvent := insertPhaseEvent(t, db, creator, "legacy-finalize", model.EventStatusActive, model.EventScheduleModeAmbiguous, &eventDate, &deadline, &now, false)
	if _, err := db.Exec(`UPDATE events SET finalize_notified_at = NOW() WHERE id = $1`, finalizeEvent); err != nil {
		t.Fatalf("seed finalize marker: %v", err)
	}
	seedDayAvailability(t, db, finalizeEvent, creator, []string{"o"})
	seedDayAvailability(t, db, finalizeEvent, member, []string{"o"})

	if _, err := db.Exec(`DELETE FROM data_migration_markers WHERE name = '018_backfill_event_notification_deliveries'`); err != nil {
		t.Fatalf("delete marker: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM event_notification_deliveries`); err != nil {
		t.Fatalf("clear deliveries: %v", err)
	}
	if err := runMigrations(db); err != nil {
		t.Fatalf("run migrations: %v", err)
	}

	rows, err := db.Query(
		`SELECT event_id, user_id, notification_type, timing_minutes
		FROM event_notification_deliveries ORDER BY notification_type, timing_minutes, user_id`,
	)
	if err != nil {
		t.Fatalf("query deliveries: %v", err)
	}
	defer rows.Close()
	type delivery struct {
		eventID uuid.UUID
		userID  uuid.UUID
		kind    string
		timing  int
	}
	var got []delivery
	for rows.Next() {
		var d delivery
		if err := rows.Scan(&d.eventID, &d.userID, &d.kind, &d.timing); err != nil {
			t.Fatalf("scan delivery: %v", err)
		}
		got = append(got, d)
	}
	if len(got) != 5 {
		t.Fatalf("backfilled deliveries = %d, want 5: %+v", len(got), got)
	}
	counts := map[string]int{}
	for _, d := range got {
		key := d.kind + ":" + d.eventID.String() + ":" + d.userID.String() + ":" + strconv.Itoa(d.timing)
		counts[key]++
		if d.kind == "reminder" && d.userID == declinedID && d.timing == 60 {
			t.Error("declined participant was backfilled")
		}
		if d.kind == "reminder" && d.timing == 1440 {
			t.Error("unsent timing was backfilled")
		}
	}
	expected := []string{
		"decision:" + decisionEvent.String() + ":" + creator.String() + ":0",
		"finalize:" + finalizeEvent.String() + ":" + creator.String() + ":0",
		"finalize:" + finalizeEvent.String() + ":" + member.String() + ":0",
		"reminder:" + reminderEvent.String() + ":" + creator.String() + ":60",
		"reminder:" + reminderEvent.String() + ":" + member.String() + ":60",
	}
	for _, key := range expected {
		if counts[key] != 1 {
			t.Errorf("missing backfilled delivery %s", key)
		}
	}

	if _, err := db.Exec(`DELETE FROM event_notification_deliveries WHERE notification_type = 'decision'`); err != nil {
		t.Fatalf("delete decision delivery: %v", err)
	}
	if err := runMigrations(db); err != nil {
		t.Fatalf("second migration run: %v", err)
	}
	var decisionCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM event_notification_deliveries WHERE notification_type = 'decision'`).Scan(&decisionCount); err != nil {
		t.Fatalf("count decision deliveries: %v", err)
	}
	if decisionCount != 0 {
		t.Errorf("marker did not prevent backfill re-run: decision deliveries = %d", decisionCount)
	}
}

func insertPhaseParticipantWithStatus(t *testing.T, db *sql.DB, eventID, userID uuid.UUID, status string) uuid.UUID {
	t.Helper()
	if _, err := db.Exec(
		`INSERT INTO event_participants (event_id, user_id, status) VALUES ($1, $2, $3)`,
		eventID, userID, status,
	); err != nil {
		t.Fatalf("insert participant: %v", err)
	}
	return userID
}

func TestUpdateDeadlineResetsDecisionNotificationState(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "deadline-creator")
	svc := newService(t, db)
	repo := repository.NewEventRepo(db)

	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "deadline reset",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     []string{day(2), day(3)},
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []int{60},
		"marks":               []string{"o", "t"},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := db.Exec(
		`UPDATE events SET deadline = NOW() - interval '1 hour', notified_at = ARRAY[NOW()]::timestamptz[], decision_notified_at = NOW() WHERE id = $1`,
		ev.ID,
	); err != nil {
		t.Fatalf("seed expired state: %v", err)
	}
	for _, kind := range []string{"reminder", "decision", "finalize"} {
		if _, err := repo.ClaimEventNotification(ev.ID, creator, kind, 0); err != nil {
			t.Fatalf("seed claim %s: %v", kind, err)
		}
	}

	update := makeInput[model.UpdateEventInput](t, map[string]any{
		"deadline": inDuration(2 * time.Hour),
	})
	updated, err := svc.Update(ev.ID, update, creator, false, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Update deadline: %v", err)
	}
	if len(updated.NotifiedAt) != 0 || updated.DecisionNotifiedAt != nil {
		t.Errorf("updated event markers = notified %v decision %v", updated.NotifiedAt, updated.DecisionNotifiedAt)
	}
	var notifiedCount int
	var decisionNotified sql.NullTime
	if err := db.QueryRow(
		`SELECT cardinality(notified_at), decision_notified_at FROM events WHERE id = $1`, ev.ID,
	).Scan(&notifiedCount, &decisionNotified); err != nil {
		t.Fatalf("query markers: %v", err)
	}
	if notifiedCount != 0 || decisionNotified.Valid {
		t.Errorf("DB markers after update = notified %d decision %v", notifiedCount, decisionNotified)
	}
	var reminderCount, decisionCount, finalizeCount int
	if err := db.QueryRow(
		`SELECT
		 COUNT(*) FILTER (WHERE notification_type = 'reminder'),
		 COUNT(*) FILTER (WHERE notification_type = 'decision'),
		 COUNT(*) FILTER (WHERE notification_type = 'finalize')
		 FROM event_notification_deliveries WHERE event_id = $1`, ev.ID,
	).Scan(&reminderCount, &decisionCount, &finalizeCount); err != nil {
		t.Fatalf("count claims: %v", err)
	}
	if reminderCount != 0 || decisionCount != 0 || finalizeCount != 1 {
		t.Errorf("claims after update = reminder %d decision %d finalize %d", reminderCount, decisionCount, finalizeCount)
	}
}
