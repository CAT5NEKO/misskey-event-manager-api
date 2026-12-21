package integration

import (
	"database/sql"
	"testing"
	"time"

	"miSchedule/internal/model"
	"miSchedule/internal/repository"

	"github.com/google/uuid"
)

func insertPhaseEvent(t *testing.T, db *sql.DB, creator uuid.UUID, title, status, mode string, eventDate, deadline, finalizedAt *time.Time, linkOnly bool) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := db.QueryRow(
		`INSERT INTO events (creator_id, title, status, schedule_mode, event_date, deadline, finalized_at, link_only)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
		creator, title, status, mode, eventDate, deadline, finalizedAt, linkOnly,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert event %s: %v", title, err)
	}
	return id
}

func insertPhaseParticipant(t *testing.T, db *sql.DB, eventID, userID uuid.UUID) {
	t.Helper()
	if _, err := db.Exec(
		`INSERT INTO event_participants (event_id, user_id, status) VALUES ($1, $2, 'attending')`,
		eventID, userID,
	); err != nil {
		t.Fatalf("insert participant: %v", err)
	}
}

func eventIDSet(events []model.Event) map[uuid.UUID]bool {
	set := map[uuid.UUID]bool{}
	for _, event := range events {
		set[event.ID] = true
	}
	return set
}

func assertIDSet(t *testing.T, label string, got map[uuid.UUID]bool, want ...uuid.UUID) {
	t.Helper()
	wantSet := map[uuid.UUID]bool{}
	for _, id := range want {
		wantSet[id] = true
	}
	if len(got) != len(wantSet) {
		t.Errorf("%s count = %d, want %d", label, len(got), len(wantSet))
	}
	for id := range wantSet {
		if !got[id] {
			t.Errorf("%s missing event %s", label, id)
		}
	}
	for id := range got {
		if !wantSet[id] {
			t.Errorf("%s unexpected event %s", label, id)
		}
	}
}

func TestEventListPhasesAndPendingFinalizeCount(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "phase-creator")
	member := seedUser(t, db, "phase-member")
	repo := repository.NewEventRepo(db)
	now := time.Now()
	past := now.Add(-time.Hour)
	future := now.Add(2 * time.Hour)
	deadlinePast := now.Add(-time.Hour)
	deadlineFuture := now.Add(time.Hour)

	recruitingNormal := insertPhaseEvent(t, db, creator, "recruiting-normal", model.EventStatusActive, model.EventScheduleModeNormal, &future, &deadlineFuture, nil, false)
	confirmedNormal := insertPhaseEvent(t, db, creator, "confirmed-normal", model.EventStatusActive, model.EventScheduleModeNormal, &future, &deadlinePast, nil, false)
	recruitingNoDeadline := insertPhaseEvent(t, db, creator, "recruiting-no-deadline", model.EventStatusActive, model.EventScheduleModeNormal, &future, nil, nil, false)
	pastNormal := insertPhaseEvent(t, db, creator, "past-normal", model.EventStatusActive, model.EventScheduleModeNormal, &past, &deadlinePast, nil, false)
	pastDeadlineOnly := insertPhaseEvent(t, db, creator, "past-deadline-only", model.EventStatusActive, model.EventScheduleModeNormal, nil, &deadlinePast, nil, false)
	recruitingAmbiguous := insertPhaseEvent(t, db, creator, "recruiting-ambiguous", model.EventStatusActive, model.EventScheduleModeAmbiguous, nil, &deadlineFuture, nil, false)
	needsFinalize := insertPhaseEvent(t, db, creator, "needs-finalize", model.EventStatusActive, model.EventScheduleModeAmbiguous, nil, &deadlinePast, nil, false)
	confirmedAmbiguous := insertPhaseEvent(t, db, creator, "confirmed-ambiguous", model.EventStatusActive, model.EventScheduleModeAmbiguous, &future, &deadlinePast, &deadlinePast, false)
	pastAmbiguous := insertPhaseEvent(t, db, creator, "past-ambiguous", model.EventStatusActive, model.EventScheduleModeAmbiguous, &past, &deadlinePast, &past, false)
	completedNormal := insertPhaseEvent(t, db, creator, "completed-normal", model.EventStatusCompleted, model.EventScheduleModeNormal, &future, &deadlinePast, nil, false)
	cancelledNormal := insertPhaseEvent(t, db, creator, "cancelled-normal", model.EventStatusCancelled, model.EventScheduleModeNormal, &future, &deadlineFuture, nil, false)
	linkOnlyRecruiting := insertPhaseEvent(t, db, creator, "link-only", model.EventStatusActive, model.EventScheduleModeNormal, &future, &deadlineFuture, nil, true)

	for _, eventID := range []uuid.UUID{
		recruitingNormal, confirmedNormal, recruitingNoDeadline, pastNormal, pastDeadlineOnly,
		recruitingAmbiguous, needsFinalize, confirmedAmbiguous, pastAmbiguous, completedNormal,
		cancelledNormal, linkOnlyRecruiting,
	} {
		insertPhaseParticipant(t, db, eventID, creator)
	}
	for _, eventID := range []uuid.UUID{
		recruitingNormal, needsFinalize, confirmedNormal, confirmedAmbiguous, pastNormal,
	} {
		insertPhaseParticipant(t, db, eventID, member)
	}

	list := func(filter string, userID uuid.UUID, participating bool) map[uuid.UUID]bool {
		t.Helper()
		events, total, err := repo.List("", filter, userID, participating, 1, 100)
		if err != nil {
			t.Fatalf("List(%s): %v", filter, err)
		}
		if total != len(events) {
			t.Errorf("List(%s) total=%d len=%d", filter, total, len(events))
		}
		return eventIDSet(events)
	}

	recruiting := list("recruiting", creator, false)
	assertIDSet(t, "recruiting", recruiting, recruitingNormal, recruitingNoDeadline, recruitingAmbiguous, linkOnlyRecruiting)
	confirmed := list("confirmed", creator, false)
	assertIDSet(t, "confirmed", confirmed, confirmedNormal, confirmedAmbiguous)
	needs := list("needs_finalize", creator, false)
	assertIDSet(t, "needs_finalize creator", needs, needsFinalize)
	assertIDSet(t, "needs_finalize member", list("needs_finalize", member, false))
	pastEvents := list("past", creator, false)
	assertIDSet(t, "past", pastEvents, pastNormal, pastDeadlineOnly, pastAmbiguous, completedNormal, cancelledNormal)
	upcoming := list("upcoming", creator, false)
	assertIDSet(t, "upcoming", upcoming, recruitingNormal, confirmedNormal, recruitingNoDeadline, recruitingAmbiguous, needsFinalize, confirmedAmbiguous, linkOnlyRecruiting)

	all := map[uuid.UUID]bool{}
	for _, set := range []map[uuid.UUID]bool{recruiting, confirmed, needs, pastEvents} {
		for id := range set {
			if all[id] {
				t.Errorf("event %s appears in multiple phases", id)
			}
			all[id] = true
		}
	}
	if len(all) != 12 {
		t.Errorf("phase union count = %d, want 12", len(all))
	}

	assertIDSet(t, "member recruiting hides link_only", list("recruiting", member, false), recruitingNormal, recruitingNoDeadline, recruitingAmbiguous)
	participatingUpcoming := list("upcoming", member, true)
	assertIDSet(t, "member participating upcoming", participatingUpcoming, recruitingNormal, needsFinalize, confirmedNormal, confirmedAmbiguous)

	count, err := repo.CountNeedsFinalizeByUser(creator)
	if err != nil || count != 1 {
		t.Errorf("CountNeedsFinalizeByUser creator = %d err=%v, want 1", count, err)
	}
	count, err = repo.CountNeedsFinalizeByUser(member)
	if err != nil || count != 0 {
		t.Errorf("CountNeedsFinalizeByUser member = %d err=%v, want 0", count, err)
	}

	svc := newService(t, db)
	page, err := svc.List("", "recruiting", creator, false, 1, 100)
	if err != nil {
		t.Fatalf("service List: %v", err)
	}
	if page.PendingFinalizeCount != 1 {
		t.Errorf("PendingFinalizeCount = %d, want 1", page.PendingFinalizeCount)
	}
}

func TestEventListParticipatingExcludesDeclined(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "participating-creator")
	member := seedUser(t, db, "participating-member")
	repo := repository.NewEventRepo(db)
	now := time.Now()
	past := now.Add(-time.Hour)
	future := now.Add(2 * time.Hour)
	deadlinePast := now.Add(-time.Hour)
	deadlineFuture := now.Add(time.Hour)

	attendingEvent := insertPhaseEvent(t, db, creator, "participating-attending", model.EventStatusActive, model.EventScheduleModeNormal, &future, &deadlineFuture, nil, false)
	pendingEvent := insertPhaseEvent(t, db, creator, "participating-pending", model.EventStatusActive, model.EventScheduleModeNormal, &future, &deadlineFuture, nil, false)
	declinedEvent := insertPhaseEvent(t, db, creator, "participating-declined", model.EventStatusActive, model.EventScheduleModeNormal, &future, &deadlineFuture, nil, false)
	noResponseEvent := insertPhaseEvent(t, db, creator, "participating-no-response", model.EventStatusActive, model.EventScheduleModeNormal, &future, &deadlineFuture, nil, false)
	declinedLinkOnly := insertPhaseEvent(t, db, creator, "participating-declined-link-only", model.EventStatusActive, model.EventScheduleModeNormal, &future, &deadlineFuture, nil, true)
	declinedPast := insertPhaseEvent(t, db, creator, "participating-declined-past", model.EventStatusActive, model.EventScheduleModeNormal, &past, &deadlinePast, nil, false)
	declinedCancelled := insertPhaseEvent(t, db, creator, "participating-declined-cancelled", model.EventStatusCancelled, model.EventScheduleModeNormal, &future, &deadlineFuture, nil, false)

	insertPhaseParticipantWithStatus(t, db, attendingEvent, member, model.ParticipantStatusAttending)
	insertPhaseParticipantWithStatus(t, db, pendingEvent, member, model.ParticipantStatusPending)
	insertPhaseParticipantWithStatus(t, db, declinedEvent, member, model.ParticipantStatusDeclined)
	insertPhaseParticipantWithStatus(t, db, declinedLinkOnly, member, model.ParticipantStatusDeclined)
	insertPhaseParticipantWithStatus(t, db, declinedPast, member, model.ParticipantStatusDeclined)
	insertPhaseParticipantWithStatus(t, db, declinedCancelled, member, model.ParticipantStatusDeclined)

	events, total, err := repo.List("", "upcoming", member, true, 1, 100)
	if err != nil {
		t.Fatalf("List participating upcoming: %v", err)
	}
	if total != 2 {
		t.Errorf("participating upcoming total = %d, want 2", total)
	}
	assertIDSet(t, "participating upcoming", eventIDSet(events), attendingEvent, pendingEvent)

	pagedEvents, pagedTotal, err := repo.List("", "upcoming", member, true, 1, 1)
	if err != nil {
		t.Fatalf("List participating upcoming paged: %v", err)
	}
	if pagedTotal != 2 {
		t.Errorf("participating upcoming paged total = %d, want 2", pagedTotal)
	}
	if len(pagedEvents) != 1 {
		t.Errorf("participating upcoming paged len = %d, want 1", len(pagedEvents))
	}

	allEvents, allTotal, err := repo.List("", "upcoming", member, false, 1, 100)
	if err != nil {
		t.Fatalf("List non-participating upcoming: %v", err)
	}
	if allTotal != 4 {
		t.Errorf("non-participating upcoming total = %d, want 4", allTotal)
	}
	assertIDSet(t, "non-participating upcoming", eventIDSet(allEvents), attendingEvent, pendingEvent, declinedEvent, noResponseEvent)

	svc := newService(t, db)
	page, err := svc.List("", "upcoming", member, false, 1, 100)
	if err != nil {
		t.Fatalf("service List non-participating upcoming: %v", err)
	}
	foundDeclined := false
	for _, event := range page.Events {
		if event.ID != declinedEvent {
			continue
		}
		foundDeclined = true
		if event.CurrentUserStatus == nil || *event.CurrentUserStatus != model.ParticipantStatusDeclined {
			t.Errorf("declined event current_user_status = %v, want %q", event.CurrentUserStatus, model.ParticipantStatusDeclined)
		}
	}
	if !foundDeclined {
		t.Errorf("non-participating upcoming missing declined event %s", declinedEvent)
	}
}

func TestBackfillPrematureCompletedEventsOnce(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "backfill-creator")
	now := time.Now()
	past := now.Add(-2 * time.Hour)
	future := now.Add(2 * time.Hour)
	deadlinePast := now.Add(-time.Hour)
	deadlineFuture := now.Add(time.Hour)

	affected := insertPhaseEvent(t, db, creator, "affected", model.EventStatusCompleted, model.EventScheduleModeNormal, &future, &deadlinePast, nil, false)
	unaffectedFutureDeadline := insertPhaseEvent(t, db, creator, "future-deadline", model.EventStatusCompleted, model.EventScheduleModeNormal, &future, &deadlineFuture, nil, false)
	unaffectedPastEvent := insertPhaseEvent(t, db, creator, "past-event", model.EventStatusCompleted, model.EventScheduleModeNormal, &past, &past, nil, false)
	unaffectedAmbiguous := insertPhaseEvent(t, db, creator, "ambiguous-completed", model.EventStatusCompleted, model.EventScheduleModeAmbiguous, &future, &deadlinePast, &deadlinePast, false)
	unaffectedAlreadyActive := insertPhaseEvent(t, db, creator, "already-active", model.EventStatusActive, model.EventScheduleModeNormal, &future, &deadlinePast, nil, false)
	unaffectedDeadlineNull := insertPhaseEvent(t, db, creator, "deadline-null", model.EventStatusCompleted, model.EventScheduleModeNormal, &future, nil, nil, false)

	if _, err := db.Exec(`DELETE FROM data_migration_markers WHERE name = '016_backfill_premature_completed_events'`); err != nil {
		t.Fatalf("delete marker: %v", err)
	}
	if err := runMigrations(db); err != nil {
		t.Fatalf("runMigrations first: %v", err)
	}
	statusOf := func(id uuid.UUID) string {
		t.Helper()
		var status string
		if err := db.QueryRow(`SELECT status FROM events WHERE id=$1`, id).Scan(&status); err != nil {
			t.Fatalf("query status: %v", err)
		}
		return status
	}
	if got := statusOf(affected); got != model.EventStatusActive {
		t.Errorf("affected status = %q, want active", got)
	}
	for _, id := range []uuid.UUID{unaffectedFutureDeadline, unaffectedPastEvent, unaffectedAmbiguous, unaffectedDeadlineNull} {
		if got := statusOf(id); got != model.EventStatusCompleted {
			t.Errorf("unaffected event %s status = %q, want completed", id, got)
		}
	}
	if got := statusOf(unaffectedAlreadyActive); got != model.EventStatusActive {
		t.Errorf("already-active status = %q, want active", got)
	}
	var markerCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM data_migration_markers WHERE name='016_backfill_premature_completed_events'`).Scan(&markerCount); err != nil || markerCount != 1 {
		t.Errorf("marker count = %d err=%v, want 1", markerCount, err)
	}

	if _, err := db.Exec(`UPDATE events SET status='completed' WHERE id=$1`, affected); err != nil {
		t.Fatalf("recomplete affected: %v", err)
	}
	if err := runMigrations(db); err != nil {
		t.Fatalf("runMigrations second: %v", err)
	}
	if got := statusOf(affected); got != model.EventStatusCompleted {
		t.Errorf("marker did not prevent re-run: affected status = %q, want completed", got)
	}
}
