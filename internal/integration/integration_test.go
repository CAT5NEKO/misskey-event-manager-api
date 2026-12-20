package integration

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"miSchedule/internal/auth"
	"miSchedule/internal/model"
	"miSchedule/internal/repository"
	"miSchedule/internal/service"

	"github.com/google/uuid"
	_ "github.com/lib/pq"
)

var (
	initOnce sync.Once
	sharedDB *sql.DB
	initErr  error
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping integration test")
	}
	initOnce.Do(func() {
		db, err := sql.Open("postgres", url)
		if err != nil {
			initErr = err
			return
		}
		if err := db.Ping(); err != nil {
			initErr = err
			return
		}
		if err := runMigrations(db); err != nil {
			initErr = err
			return
		}
		sharedDB = db
	})
	if initErr != nil {
		t.Fatalf("db init: %v", initErr)
	}
	return sharedDB
}

func runMigrations(db *sql.DB) error {
	files, err := filepath.Glob("../../cmd/server/migrations/*.sql")
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New("no migration files found")
	}
	sort.Strings(files)
	for _, f := range files {
		content, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if _, err := db.Exec(string(content)); err != nil {
			return fmt.Errorf("apply %s: %w", filepath.Base(f), err)
		}
	}
	return nil
}

func resetDB(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec(`TRUNCATE event_availability, event_participants, events, users RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
}

func seedUser(t *testing.T, db *sql.DB, username string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := db.QueryRow(
		`INSERT INTO users (misskey_user_id, misskey_username, misskey_host, misskey_token, name, is_active)
		VALUES ($1, $2, 'localhost:3000', '', $2, true) RETURNING id`,
		"mid-"+username, username,
	).Scan(&id)
	if err != nil {
		t.Fatalf("seed user %s: %v", username, err)
	}
	return id
}

func newService(t *testing.T, db *sql.DB) *service.EventService {
	t.Helper()
	tc, err := auth.NewTokenCrypto("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("crypto: %v", err)
	}
	return service.NewEventService(
		repository.NewEventRepo(db),
		repository.NewParticipantRepo(db),
		repository.NewAvailabilityRepo(db),
		repository.NewUserRepo(db, tc),
		repository.NewAuditLogRepo(db),
		repository.NewSettingRepo(db),
	)
}

func makeInput[T any](t *testing.T, v any) T {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal input: %v", err)
	}
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal input: %v", err)
	}
	return out
}

func day(n int) string {
	return time.Now().AddDate(0, 0, n).Format("2006-01-02")
}

func inDuration(d time.Duration) string {
	return time.Now().Add(d).Format(time.RFC3339)
}

func TestCreateNormalEventStoresEmptyCandidateDates(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)

	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "normal",
		"deadline":            inDuration(48 * time.Hour),
		"notification_timing": []any{},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if ev.ScheduleMode != model.EventScheduleModeNormal {
		t.Errorf("schedule_mode = %q", ev.ScheduleMode)
	}
	if len(ev.CandidateDates) != 0 {
		t.Errorf("candidate_dates = %v, want empty", ev.CandidateDates)
	}

	var isNull bool
	var cardinality int
	if err := db.QueryRow(
		`SELECT candidate_dates IS NULL, cardinality(candidate_dates) FROM events WHERE id=$1`, ev.ID,
	).Scan(&isNull, &cardinality); err != nil {
		t.Fatalf("query candidate_dates: %v", err)
	}
	if isNull {
		t.Fatal("candidate_dates stored as NULL (NOT NULL violation risk)")
	}
	if cardinality != 0 {
		t.Errorf("cardinality = %d, want 0", cardinality)
	}

	var status string
	if err := db.QueryRow(
		`SELECT status FROM event_participants WHERE event_id=$1 AND user_id=$2`, ev.ID, creator,
	).Scan(&status); err != nil {
		t.Fatalf("creator participant: %v", err)
	}
	if status != model.ParticipantStatusAttending {
		t.Errorf("creator status = %q, want attending", status)
	}
}

func TestAmbiguousCreatePreservesOrderAndRejectsDuplicates(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)

	d2, d4 := day(2), day(4)
	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "amb",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     []string{d4, d2},
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []any{},
		"marks":               []string{"o", "t"},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := svc.GetByID(ev.ID, creator)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if len(got.CandidateDates) != 2 || got.CandidateDates[0] != d4 || got.CandidateDates[1] != d2 {
		t.Errorf("candidate_dates order = %v, want [%s %s]", got.CandidateDates, d4, d2)
	}
	if len(got.BestDates) != 1 || got.BestDates[0] != d4 {
		t.Errorf("best_dates = %v, want [%s] (marks aligned to input order)", got.BestDates, d4)
	}

	dup := makeInput[model.CreateEventInput](t, map[string]any{
		"title":           "dup",
		"schedule_mode":   "ambiguous",
		"candidate_dates": []string{d2, d2},
		"deadline":        inDuration(24 * time.Hour),
		"marks":           []string{"o", ""},
	})
	if _, err := svc.Create(dup, creator, "127.0.0.1", "ua"); err == nil {
		t.Fatal("duplicate candidate dates accepted, want validation error")
	} else {
		var ve *service.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("error = %v, want *ValidationError", err)
		}
	}
}

func TestSurveyJoinAvailabilityThenFinalize(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	member := seedUser(t, db, "member")
	svc := newService(t, db)

	d2, d3 := day(2), day(3)
	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "flow",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     []string{d2, d3},
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []any{},
		"marks":               []string{"o", "t"},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := svc.Join(ev.ID, member, model.JoinEventInput{}, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("Join: %v", err)
	}
	var memberStatus string
	if err := db.QueryRow(`SELECT status FROM event_participants WHERE event_id=$1 AND user_id=$2`, ev.ID, member).Scan(&memberStatus); err != nil {
		t.Fatalf("member participant: %v", err)
	}
	if memberStatus != model.ParticipantStatusPending {
		t.Errorf("survey joiner status = %q, want pending", memberStatus)
	}
	var availCount int
	if err := db.QueryRow(`SELECT cardinality(marks) FROM event_availability WHERE event_id=$1 AND user_id=$2`, ev.ID, member).Scan(&availCount); err != nil {
		t.Fatalf("availability row: %v", err)
	}
	if availCount != 2 {
		t.Errorf("availability marks len = %d, want 2", availCount)
	}

	if _, err := svc.SaveAvailability(ev.ID, member, []string{"o", "x"}, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("SaveAvailability: %v", err)
	}
	if _, err := svc.SaveAvailability(ev.ID, member, nil, "127.0.0.1", "ua"); err == nil {
		t.Fatal("SaveAvailability(nil) accepted, want error")
	}

	finalized, err := svc.Finalize(ev.ID, d2, creator, false, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Finalize: %v", err)
	}
	if finalized.EventDate == nil || finalized.EventDate.In(time.Local).Format("2006-01-02") != d2 {
		t.Errorf("event_date = %v, want date %s", finalized.EventDate, d2)
	}
	if h, m, s := finalized.EventDate.In(time.Local).Clock(); h != 23 || m != 59 || s != 59 {
		t.Errorf("event_date clock = %02d:%02d:%02d, want 23:59:59", h, m, s)
	}

	statuses := map[uuid.UUID]string{}
	rows, err := db.Query(`SELECT user_id, status FROM event_participants WHERE event_id=$1`, ev.ID)
	if err != nil {
		t.Fatalf("query statuses: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var uid uuid.UUID
		var st string
		if err := rows.Scan(&uid, &st); err != nil {
			t.Fatalf("scan status: %v", err)
		}
		statuses[uid] = st
	}
	if statuses[creator] != model.ParticipantStatusAttending {
		t.Errorf("creator status = %q, want attending", statuses[creator])
	}
	if statuses[member] != model.ParticipantStatusAttending {
		t.Errorf("member (o at finalized index) status = %q, want attending", statuses[member])
	}

	if _, err := svc.Finalize(ev.ID, d3, creator, false, "127.0.0.1", "ua"); err == nil {
		t.Fatal("second Finalize succeeded, want error (idempotency)")
	}
}

func TestActiveCountExcludesUnfinalizedAmbiguous(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)
	repo := repository.NewEventRepo(db)

	normal := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "normal",
		"deadline":            inDuration(48 * time.Hour),
		"notification_timing": []any{},
	})
	if _, err := svc.Create(normal, creator, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("Create normal: %v", err)
	}
	if n, _ := repo.CountActiveByUser(creator); n != 1 {
		t.Fatalf("count with normal = %d, want 1", n)
	}

	d2 := day(2)
	amb := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "amb",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     []string{d2},
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []any{},
		"marks":               []string{"o"},
	})
	ev, err := svc.Create(amb, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create ambiguous: %v", err)
	}
	if n, _ := repo.CountActiveByUser(creator); n != 1 {
		t.Fatalf("count with unfinalized ambiguous = %d, want 1 (excluded)", n)
	}

	if _, err := svc.Finalize(ev.ID, d2, creator, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("Finalize: %v", err)
	}
	if n, _ := repo.CountActiveByUser(creator); n != 2 {
		t.Fatalf("count after finalize = %d, want 2 (finalized counts)", n)
	}
}

func TestMarkExpiredUsesEventDateForNormalEvents(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "expiry-creator")
	repo := repository.NewEventRepo(db)

	var futureEvent, pastEvent, deadlineOnlyEvent uuid.UUID
	if err := db.QueryRow(
		`INSERT INTO events (creator_id, title, status, event_date, deadline)
		VALUES ($1, 'future event', 'active', NOW() + interval '2 hours', NOW() - interval '1 hour') RETURNING id`,
		creator,
	).Scan(&futureEvent); err != nil {
		t.Fatalf("insert future event: %v", err)
	}
	if err := db.QueryRow(
		`INSERT INTO events (creator_id, title, status, event_date, deadline)
		VALUES ($1, 'past event', 'active', NOW() - interval '1 hour', NOW() - interval '2 hours') RETURNING id`,
		creator,
	).Scan(&pastEvent); err != nil {
		t.Fatalf("insert past event: %v", err)
	}
	if err := db.QueryRow(
		`INSERT INTO events (creator_id, title, status, deadline)
		VALUES ($1, 'deadline only', 'active', NOW() - interval '1 hour') RETURNING id`,
		creator,
	).Scan(&deadlineOnlyEvent); err != nil {
		t.Fatalf("insert deadline-only event: %v", err)
	}

	if _, err := repo.MarkExpired(); err != nil {
		t.Fatalf("MarkExpired: %v", err)
	}

	statusOf := func(id uuid.UUID) string {
		t.Helper()
		var status string
		if err := db.QueryRow(`SELECT status FROM events WHERE id=$1`, id).Scan(&status); err != nil {
			t.Fatalf("query status: %v", err)
		}
		return status
	}
	if got := statusOf(futureEvent); got != model.EventStatusActive {
		t.Errorf("future event with past deadline status = %q, want active", got)
	}
	if got := statusOf(pastEvent); got != model.EventStatusCompleted {
		t.Errorf("event with past event_date status = %q, want completed", got)
	}
	if got := statusOf(deadlineOnlyEvent); got != model.EventStatusCompleted {
		t.Errorf("deadline-only past event status = %q, want completed", got)
	}

	count, err := repo.CountActiveByUser(creator)
	if err != nil {
		t.Fatalf("CountActiveByUser: %v", err)
	}
	if count != 1 {
		t.Errorf("active event count = %d, want 1", count)
	}
}

func TestMarkExpiredSkipsUnfinalizedAmbiguous(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)
	repo := repository.NewEventRepo(db)

	d2 := day(2)
	amb := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "amb",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     []string{d2},
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []any{},
		"marks":               []string{"o"},
	})
	ev, err := svc.Create(amb, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := db.Exec(`UPDATE events SET deadline = now() - interval '1 hour' WHERE id=$1`, ev.ID); err != nil {
		t.Fatalf("force past deadline: %v", err)
	}

	if _, err := repo.MarkExpired(); err != nil {
		t.Fatalf("MarkExpired: %v", err)
	}
	var status string
	if err := db.QueryRow(`SELECT status FROM events WHERE id=$1`, ev.ID).Scan(&status); err != nil {
		t.Fatalf("query status: %v", err)
	}
	if status != model.EventStatusActive {
		t.Errorf("unfinalized ambiguous status = %q, want active (must not auto-complete)", status)
	}
}

func TestReminderQueryExcludesFinalizedAmbiguous(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)
	repo := repository.NewEventRepo(db)

	d2 := day(2)
	amb := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "reminder-gate",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     []string{d2},
		"deadline":            inDuration(2 * time.Hour),
		"notification_timing": []int{60},
		"marks":               []string{"o"},
	})
	ev, err := svc.Create(amb, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	contains := func(list []model.Event, id uuid.UUID) bool {
		for _, e := range list {
			if e.ID == id {
				return true
			}
		}
		return false
	}

	before, err := repo.FindEventsNeedingNotification()
	if err != nil {
		t.Fatalf("FindEventsNeedingNotification: %v", err)
	}
	if !contains(before, ev.ID) {
		t.Fatal("unfinalized ambiguous should be eligible for reminders (test not vacuous)")
	}

	if _, err := svc.Finalize(ev.ID, d2, creator, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("Finalize: %v", err)
	}
	after, err := repo.FindEventsNeedingNotification()
	if err != nil {
		t.Fatalf("FindEventsNeedingNotification: %v", err)
	}
	if contains(after, ev.ID) {
		t.Fatal("finalized ambiguous must be excluded from reminders")
	}
}

func TestFinalizeRejectsNonCandidateDate(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)

	d2 := day(2)
	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "noncand",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     []string{d2},
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []any{},
		"marks":               []string{"o"},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := svc.Finalize(ev.ID, day(10), creator, false, "127.0.0.1", "ua"); err == nil {
		t.Fatal("finalize to non-candidate date succeeded, want error")
	} else {
		var ve *service.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("error = %v, want *ValidationError", err)
		}
	}
}

func TestFinalizeRejectsPastCandidateDate(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)

	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	var eventID uuid.UUID
	if err := db.QueryRow(
		`INSERT INTO events (creator_id, title, status, link_only, schedule_mode, candidate_dates, deadline, notification_timing, notified_at)
		VALUES ($1, 'past', 'active', false, 'ambiguous', ARRAY[$2]::date[], now() - interval '2 hours', '{}', '{}')
		RETURNING id`,
		creator, yesterday,
	).Scan(&eventID); err != nil {
		t.Fatalf("insert past event: %v", err)
	}

	if _, err := svc.Finalize(eventID, yesterday, creator, false, "127.0.0.1", "ua"); err == nil {
		t.Fatal("finalize to past date succeeded, want error")
	} else {
		var ve *service.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("error = %v, want *ValidationError", err)
		}
	}
}

func TestAmbiguousCreateAllowsLongNonContiguousCandidateDates(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)

	dates := []string{day(2), day(4), day(10), day(20), day(35), day(50), day(65), day(80)}
	marks := []string{"o", "", "t", "x", "", "o", "", "t"}
	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "long non-contiguous",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     dates,
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []any{},
		"marks":               marks,
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := svc.GetByID(ev.ID, creator)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if len(got.CandidateDates) != len(dates) {
		t.Fatalf("candidate_dates len = %d, want %d", len(got.CandidateDates), len(dates))
	}
	for i := range dates {
		if got.CandidateDates[i] != dates[i] {
			t.Fatalf("candidate_dates[%d] = %s, want %s", i, got.CandidateDates[i], dates[i])
		}
	}
	if len(got.Availability) != 1 || len(got.Availability[0].Marks) != len(marks) {
		t.Fatalf("availability = %+v", got.Availability)
	}
	for i := range marks {
		if got.Availability[0].Marks[i] != marks[i] {
			t.Errorf("marks[%d] = %q, want %q", i, got.Availability[0].Marks[i], marks[i])
		}
	}
}

func TestUpdateCandidateDatesRemapsAvailabilityAndOwnerMarks(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	member := seedUser(t, db, "member")
	svc := newService(t, db)

	d2, d3, d4, d5 := day(2), day(3), day(4), day(5)
	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "remap",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     []string{d2, d3, d4},
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []any{},
		"marks":               []string{"o", "t", "x"},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Join(ev.ID, member, model.JoinEventInput{}, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("Join: %v", err)
	}
	if _, err := svc.SaveAvailability(ev.ID, member, []string{"x", "o", "t"}, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("SaveAvailability: %v", err)
	}

	upd := makeInput[model.UpdateEventInput](t, map[string]any{
		"candidate_dates": []string{d4, d2, d5},
		"marks":           []string{"", "o", "t"},
	})
	if _, err := svc.Update(ev.ID, upd, creator, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("Update: %v", err)
	}

	got, err := svc.GetByID(ev.ID, creator)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if len(got.CandidateDates) != 3 || got.CandidateDates[0] != d4 || got.CandidateDates[1] != d2 || got.CandidateDates[2] != d5 {
		t.Fatalf("candidate_dates = %v, want [%s %s %s]", got.CandidateDates, d4, d2, d5)
	}

	byUser := map[uuid.UUID][]string{}
	for _, a := range got.Availability {
		byUser[a.UserID] = a.Marks
	}
	if marks := byUser[member]; len(marks) != 3 || marks[0] != "t" || marks[1] != "x" || marks[2] != "" {
		t.Errorf("member marks = %v, want [t x \"\"]", marks)
	}
	if marks := byUser[creator]; len(marks) != 3 || marks[0] != "" || marks[1] != "o" || marks[2] != "t" {
		t.Errorf("creator marks = %v, want [\"\" o t]", marks)
	}
}

func TestUpdateCandidateDatesRejectedAfterFinalize(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)

	d2, d3 := day(2), day(3)
	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "finalized edit",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     []string{d2, d3},
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []any{},
		"marks":               []string{"o", ""},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Finalize(ev.ID, d2, creator, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("Finalize: %v", err)
	}

	upd := makeInput[model.UpdateEventInput](t, map[string]any{
		"candidate_dates": []string{d3},
	})
	if _, err := svc.Update(ev.ID, upd, creator, false, "127.0.0.1", "ua"); err == nil {
		t.Fatal("Update after finalize succeeded, want error")
	} else {
		var ve *service.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("error = %v, want *ValidationError", err)
		}
	}
}

func TestUpdateCandidateDatesRejectedAfterDeadline(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)

	d2 := day(2)
	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "past deadline edit",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     []string{d2},
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []any{},
		"marks":               []string{"o"},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := db.Exec(`UPDATE events SET deadline = now() - interval '1 hour' WHERE id=$1`, ev.ID); err != nil {
		t.Fatalf("force past deadline: %v", err)
	}

	upd := makeInput[model.UpdateEventInput](t, map[string]any{
		"candidate_dates": []string{day(10)},
	})
	if _, err := svc.Update(ev.ID, upd, creator, false, "127.0.0.1", "ua"); err == nil {
		t.Fatal("Update after deadline succeeded, want error")
	} else {
		var ve *service.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("error = %v, want *ValidationError", err)
		}
	}
}

func TestUpdateOwnerMarksWithoutCandidateChange(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)

	d2, d3 := day(2), day(3)
	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "marks only",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     []string{d2, d3},
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []any{},
		"marks":               []string{"o", "t"},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	upd := makeInput[model.UpdateEventInput](t, map[string]any{
		"candidate_dates": []string{d2, d3},
		"marks":           []string{"x", ""},
	})
	if _, err := svc.Update(ev.ID, upd, creator, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("Update: %v", err)
	}

	got, err := svc.GetByID(ev.ID, creator)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if len(got.Availability) != 1 {
		t.Fatalf("availability = %+v", got.Availability)
	}
	if marks := got.Availability[0].Marks; len(marks) != 2 || marks[0] != "x" || marks[1] != "" {
		t.Errorf("marks = %v, want [x \"\"]", marks)
	}
}

func TestUpdateCandidateDatesRejectedForNormalEvent(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)

	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "normal",
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []any{},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	upd := makeInput[model.UpdateEventInput](t, map[string]any{
		"candidate_dates": []string{day(2)},
	})
	if _, err := svc.Update(ev.ID, upd, creator, false, "127.0.0.1", "ua"); err == nil {
		t.Fatal("Update candidate dates on normal event succeeded, want error")
	} else {
		var ve *service.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("error = %v, want *ValidationError", err)
		}
	}
}

func TestCandidateDateUpdateKeepsNotifiedAtAndDeadlineUpdateResets(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)

	d2, d3, d4 := day(2), day(3), day(4)
	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "notification markers",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     []string{d2, d3},
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []int{60},
		"marks":               []string{"o", "t"},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := db.Exec(
		`UPDATE events SET notified_at = ARRAY[NOW()]::timestamptz[] WHERE id = $1`, ev.ID,
	); err != nil {
		t.Fatalf("seed notified_at: %v", err)
	}

	upd := makeInput[model.UpdateEventInput](t, map[string]any{
		"candidate_dates": []string{d2, d4},
	})
	if _, err := svc.Update(ev.ID, upd, creator, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("Update candidates: %v", err)
	}

	var count int
	var first sql.NullTime
	if err := db.QueryRow(
		`SELECT cardinality(notified_at), notified_at[1] FROM events WHERE id = $1`, ev.ID,
	).Scan(&count, &first); err != nil {
		t.Fatalf("query notified_at: %v", err)
	}
	if count != 1 || !first.Valid {
		t.Fatalf("notified_at after candidate update = count %d, first %v; want preserved", count, first)
	}

	deadlineUpd := makeInput[model.UpdateEventInput](t, map[string]any{
		"deadline": time.Now().Add(12 * time.Hour).Format(time.RFC3339),
	})
	if _, err := svc.Update(ev.ID, deadlineUpd, creator, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("Update deadline: %v", err)
	}
	if err := db.QueryRow(
		`SELECT cardinality(notified_at) FROM events WHERE id = $1`, ev.ID,
	).Scan(&count); err != nil {
		t.Fatalf("query notified_at after deadline: %v", err)
	}
	if count != 0 {
		t.Errorf("notified_at after deadline update = %d entries, want 0", count)
	}
}

func TestFinalizeAfterCandidateDateUpdateUsesRemappedIndex(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	member := seedUser(t, db, "member")
	svc := newService(t, db)

	d2, d3, d4, d5 := day(2), day(3), day(4), day(5)
	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "finalize after remap",
		"schedule_mode":       "ambiguous",
		"candidate_dates":     []string{d2, d3, d4},
		"deadline":            inDuration(24 * time.Hour),
		"notification_timing": []any{},
		"marks":               []string{"o", "t", "x"},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Join(ev.ID, member, model.JoinEventInput{}, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("Join: %v", err)
	}
	if _, err := svc.SaveAvailability(ev.ID, member, []string{"x", "o", "t"}, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("SaveAvailability: %v", err)
	}

	upd := makeInput[model.UpdateEventInput](t, map[string]any{
		"candidate_dates": []string{d4, d3, d5},
	})
	if _, err := svc.Update(ev.ID, upd, creator, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("Update candidates: %v", err)
	}

	if _, err := svc.Finalize(ev.ID, d3, creator, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("Finalize: %v", err)
	}

	var status string
	if err := db.QueryRow(
		`SELECT status FROM event_participants WHERE event_id = $1 AND user_id = $2`, ev.ID, member,
	).Scan(&status); err != nil {
		t.Fatalf("query member status: %v", err)
	}
	if status != model.ParticipantStatusAttending {
		t.Errorf("member status = %q, want attending after remapped finalize", status)
	}
}
