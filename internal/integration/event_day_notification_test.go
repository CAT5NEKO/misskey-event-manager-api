package integration

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"miSchedule/internal/auth"
	"miSchedule/internal/config"
	"miSchedule/internal/handler"
	"miSchedule/internal/middleware"
	"miSchedule/internal/model"
	"miSchedule/internal/notifier"
	"miSchedule/internal/repository"
	"miSchedule/internal/service"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

const integrationEncryptionKey = "0123456789abcdef0123456789abcdef"

type sentDayNotification struct {
	host  string
	token string
	body  string
}

type dayTestSender struct {
	calls  []sentDayNotification
	result func(host, token, body string) bool
}

func (s *dayTestSender) Send(host, token, body string) bool {
	s.calls = append(s.calls, sentDayNotification{host: host, token: token, body: body})
	if s.result != nil {
		return s.result(host, token, body)
	}
	return true
}

func seedDayUserState(t *testing.T, db *sql.DB, username string, active, notifyOnEventDay bool) (uuid.UUID, string) {
	t.Helper()
	tc, err := auth.NewTokenCrypto(integrationEncryptionKey)
	if err != nil {
		t.Fatalf("crypto: %v", err)
	}
	plainToken := "plain-" + username
	encrypted, err := tc.Encrypt(plainToken)
	if err != nil {
		t.Fatalf("encrypt token: %v", err)
	}
	var id uuid.UUID
	err = db.QueryRow(
		`INSERT INTO users (misskey_user_id, misskey_username, misskey_host, misskey_token, name, is_active, notify_on_event_day)
		VALUES ($1, $2, 'misskey.example', $3, $2, $4, $5) RETURNING id`,
		"mid-"+username, username, encrypted, active, notifyOnEventDay,
	).Scan(&id)
	if err != nil {
		t.Fatalf("seed user %s: %v", username, err)
	}
	return id, plainToken
}

type dayEventSeed struct {
	creator        uuid.UUID
	title          string
	eventDate      *time.Time
	status         string
	scheduleMode   string
	candidateDates []string
	finalizedAt    *time.Time
}

func seedDayEvent(t *testing.T, db *sql.DB, seed dayEventSeed) uuid.UUID {
	t.Helper()
	status := seed.status
	if status == "" {
		status = model.EventStatusActive
	}
	mode := seed.scheduleMode
	if mode == "" {
		mode = model.EventScheduleModeNormal
	}
	candidates := seed.candidateDates
	if candidates == nil {
		candidates = []string{}
	}
	var id uuid.UUID
	err := db.QueryRow(
		`INSERT INTO events (creator_id, title, event_date, status, schedule_mode, candidate_dates, finalized_at, notification_timing, notified_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, '{}', '{}') RETURNING id`,
		seed.creator, seed.title, seed.eventDate, status, mode, pq.Array(candidates), seed.finalizedAt,
	).Scan(&id)
	if err != nil {
		t.Fatalf("seed event %s: %v", seed.title, err)
	}
	return id
}

func seedDayParticipant(t *testing.T, db *sql.DB, eventID, userID uuid.UUID, status string, updatedAt time.Time) {
	t.Helper()
	if _, err := db.Exec(
		`INSERT INTO event_participants (event_id, user_id, status, updated_at)
		VALUES ($1, $2, $3, $4)`,
		eventID, userID, status, updatedAt,
	); err != nil {
		t.Fatalf("seed participant event=%s user=%s: %v", eventID, userID, err)
	}
}

func seedDayAvailability(t *testing.T, db *sql.DB, eventID, userID uuid.UUID, marks []string) {
	t.Helper()
	if _, err := db.Exec(
		`INSERT INTO event_availability (event_id, user_id, marks) VALUES ($1, $2, $3)`,
		eventID, userID, pq.Array(marks),
	); err != nil {
		t.Fatalf("seed availability event=%s user=%s: %v", eventID, userID, err)
	}
}

func testMustLoadLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("load location %s: %v", name, err)
	}
	return loc
}

func testDayWindow(now time.Time, loc *time.Location) (time.Time, time.Time, string) {
	local := now.In(loc)
	year, month, day := local.Date()
	start := time.Date(year, month, day, 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	return start.UTC(), end.UTC(), start.Format("2006-01-02")
}

func newDayNotifier(db *sql.DB, sender notifier.NotificationSender, now time.Time, loc *time.Location, publicURL string) *notifier.EventDayNotifier {
	tc, _ := auth.NewTokenCrypto(integrationEncryptionKey)
	return notifier.NewEventDayNotifier(
		repository.NewEventRepo(db),
		repository.NewUserRepo(db, tc),
		sender,
		notifier.EventDayNotifierOptions{
			PublicURL: publicURL,
			Now:       func() time.Time { return now },
			Location:  loc,
		},
	)
}

func openDBWithTimezone(t *testing.T, timezone string) *sql.DB {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	parsed, err := url.Parse(base)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	query := parsed.Query()
	query.Set("timezone", timezone)
	parsed.RawQuery = query.Encode()
	db, err := sql.Open("postgres", parsed.String())
	if err != nil {
		t.Fatalf("open db with timezone %s: %v", timezone, err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		t.Fatalf("ping db with timezone %s: %v", timezone, err)
	}
	var actual string
	if err := db.QueryRow(`SHOW TimeZone`).Scan(&actual); err != nil {
		db.Close()
		t.Fatalf("show timezone: %v", err)
	}
	if !strings.EqualFold(actual, timezone) {
		db.Close()
		t.Fatalf("db timezone = %q, want %q", actual, timezone)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestEventDayNotificationRecipientAndSettingsMatrix(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	loc := testMustLoadLocation(t, "Asia/Tokyo")
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, loc)
	eventDate := time.Date(2026, 12, 17, 10, 0, 0, 0, loc)

	creator, creatorToken := seedDayUserState(t, db, "creator-on", true, true)
	attending, attendingToken := seedDayUserState(t, db, "attending-on", true, true)
	pending, _ := seedDayUserState(t, db, "pending-on", true, true)
	declined, _ := seedDayUserState(t, db, "declined-on", true, true)
	off, _ := seedDayUserState(t, db, "attending-off", true, false)
	inactive, _ := seedDayUserState(t, db, "inactive-on", false, true)

	eventID := seedDayEvent(t, db, dayEventSeed{
		creator: creator, title: "忘年会", eventDate: &eventDate, status: model.EventStatusCompleted,
	})
	updated := now.Add(-time.Hour)
	seedDayParticipant(t, db, eventID, creator, model.ParticipantStatusAttending, updated)
	seedDayParticipant(t, db, eventID, attending, model.ParticipantStatusAttending, updated)
	seedDayParticipant(t, db, eventID, pending, model.ParticipantStatusPending, updated)
	seedDayParticipant(t, db, eventID, declined, model.ParticipantStatusDeclined, updated)
	seedDayParticipant(t, db, eventID, off, model.ParticipantStatusAttending, updated)
	seedDayParticipant(t, db, eventID, inactive, model.ParticipantStatusAttending, updated)

	sender := &dayTestSender{}
	n := newDayNotifier(db, sender, now, loc, "https://schedule.example")
	n.NotifyDue()

	if len(sender.calls) != 2 {
		t.Fatalf("send calls = %d, want 2: %+v", len(sender.calls), sender.calls)
	}
	counts := map[string]int{}
	for _, call := range sender.calls {
		counts[call.token]++
		if call.host != "misskey.example" {
			t.Errorf("host = %q, want misskey.example", call.host)
		}
		wantBody := "[本日開催] 忘年会\n本日はイベントの開催日です。\nhttps://schedule.example/events/" + eventID.String() + "?from=misskey.example"
		if call.body != wantBody {
			t.Errorf("body = %q, want %q", call.body, wantBody)
		}
	}
	if counts[creatorToken] != 1 || counts[attendingToken] != 1 || len(counts) != 2 {
		t.Errorf("recipient token counts = %v", counts)
	}

	rows, err := db.Query(`SELECT user_id, event_date::text FROM event_day_notification_deliveries`)
	if err != nil {
		t.Fatalf("query deliveries: %v", err)
	}
	defer rows.Close()
	delivered := map[uuid.UUID]string{}
	for rows.Next() {
		var userID uuid.UUID
		var dateText string
		if err := rows.Scan(&userID, &dateText); err != nil {
			t.Fatalf("scan delivery: %v", err)
		}
		delivered[userID] = dateText
	}
	if len(delivered) != 2 || delivered[creator] != "2026-12-17" || delivered[attending] != "2026-12-17" {
		t.Errorf("delivered = %v", delivered)
	}
}

func TestEventDayNotificationDuplicatesAcrossCyclesAndConcurrentClaims(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	loc := testMustLoadLocation(t, "Asia/Tokyo")
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, loc)
	eventDate := time.Date(2026, 12, 17, 18, 0, 0, 0, loc)
	userID, userToken := seedDayUserState(t, db, "dup-user", true, true)
	eventID := seedDayEvent(t, db, dayEventSeed{creator: userID, title: "重複防止", eventDate: &eventDate})
	seedDayParticipant(t, db, eventID, userID, model.ParticipantStatusAttending, now.Add(-time.Hour))

	sender := &dayTestSender{}
	first := newDayNotifier(db, sender, now, loc, "")
	first.NotifyDue()
	first.NotifyDue()
	second := newDayNotifier(db, sender, now, loc, "")
	second.NotifyDue()
	second.NotifyDue()

	if len(sender.calls) != 1 || sender.calls[0].token != userToken {
		t.Fatalf("send calls = %d, want exactly one for user token", len(sender.calls))
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM event_day_notification_deliveries WHERE event_id=$1 AND user_id=$2`, eventID, userID).Scan(&count); err != nil {
		t.Fatalf("count deliveries: %v", err)
	}
	if count != 1 {
		t.Fatalf("delivery rows = %d, want 1", count)
	}

	otherEvent := seedDayEvent(t, db, dayEventSeed{creator: userID, title: "同時", eventDate: &eventDate})
	seedDayParticipant(t, db, otherEvent, userID, model.ParticipantStatusAttending, now.Add(-time.Hour))
	repo := repository.NewEventRepo(db)
	start, end, dateKey := testDayWindow(now, loc)
	var wg sync.WaitGroup
	results := make(chan bool, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			claimed, err := repo.ClaimEventDayNotification(otherEvent, userID, dateKey, start, end)
			if err != nil {
				t.Errorf("concurrent claim: %v", err)
				results <- false
				return
			}
			results <- claimed
		}()
	}
	wg.Wait()
	close(results)
	claimedCount := 0
	for claimed := range results {
		if claimed {
			claimedCount++
		}
	}
	if claimedCount != 1 {
		t.Fatalf("concurrent claim successes = %d, want 1", claimedCount)
	}
}

func TestEventDayNotificationFailureIsNotRetried(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	loc := testMustLoadLocation(t, "Asia/Tokyo")
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, loc)
	eventDate := time.Date(2026, 12, 17, 12, 0, 0, 0, loc)
	userID, _ := seedDayUserState(t, db, "fail-user", true, true)
	eventID := seedDayEvent(t, db, dayEventSeed{creator: userID, title: "失敗", eventDate: &eventDate})
	seedDayParticipant(t, db, eventID, userID, model.ParticipantStatusAttending, now.Add(-time.Hour))

	sender := &dayTestSender{result: func(host, token, body string) bool { return false }}
	newDayNotifier(db, sender, now, loc, "").NotifyDue()
	newDayNotifier(db, sender, now, loc, "").NotifyDue()

	if len(sender.calls) != 1 {
		t.Fatalf("send calls = %d, want 1", len(sender.calls))
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM event_day_notification_deliveries WHERE event_id=$1 AND user_id=$2`, eventID, userID).Scan(&count); err != nil {
		t.Fatalf("count deliveries: %v", err)
	}
	if count != 1 {
		t.Fatalf("delivery rows = %d, want 1", count)
	}
}

func TestEventDayNotificationTimezoneMismatchAndLocalMidnightBoundaries(t *testing.T) {
	shared := testDB(t)
	resetDB(t, shared)
	db := openDBWithTimezone(t, "UTC")
	loc := testMustLoadLocation(t, "Asia/Tokyo")
	now := time.Date(2026, 12, 17, 0, 0, 0, 0, loc)
	start, end, dateKey := testDayWindow(now, loc)

	prev := time.Date(2026, 12, 16, 23, 59, 59, 0, loc)
	first := time.Date(2026, 12, 17, 0, 30, 0, 0, loc)
	last := time.Date(2026, 12, 17, 23, 30, 0, 0, loc)
	next := time.Date(2026, 12, 18, 0, 0, 0, 0, loc)

	ids := map[string]uuid.UUID{}
	for _, item := range []struct {
		name string
		at   time.Time
	}{
		{"prev", prev},
		{"first", first},
		{"last", last},
		{"next", next},
	} {
		userID, _ := seedDayUserState(t, db, "tz-"+item.name, true, true)
		at := item.at
		eventID := seedDayEvent(t, db, dayEventSeed{creator: userID, title: item.name, eventDate: &at, status: model.EventStatusCompleted})
		seedDayParticipant(t, db, eventID, userID, model.ParticipantStatusAttending, now.Add(-time.Hour))
		ids[item.name] = eventID
	}

	repo := repository.NewEventRepo(db)
	targets, err := repo.ListEventDayNotificationTargets(start, end, dateKey)
	if err != nil {
		t.Fatalf("list targets: %v", err)
	}
	got := map[uuid.UUID]bool{}
	for _, target := range targets {
		got[target.EventID] = true
	}
	if len(got) != 2 || !got[ids["first"]] || !got[ids["last"]] {
		t.Fatalf("targets = %v, want only first and last events", got)
	}
	if got[ids["prev"]] || got[ids["next"]] {
		t.Fatalf("boundary events leaked into window: %v", got)
	}

	sender := &dayTestSender{}
	newDayNotifier(db, sender, now, loc, "").NotifyDue()
	if len(sender.calls) != 2 {
		t.Fatalf("send calls = %d, want 2", len(sender.calls))
	}
	var storedDate string
	if err := db.QueryRow(
		`SELECT event_date::text FROM event_day_notification_deliveries WHERE event_id=$1`,
		ids["first"],
	).Scan(&storedDate); err != nil {
		t.Fatalf("query stored date: %v", err)
	}
	if storedDate != "2026-12-17" {
		t.Fatalf("stored delivery date = %s, want 2026-12-17", storedDate)
	}
}

func TestEventDayNotificationDSTWindowsAgainstPostgres(t *testing.T) {
	shared := testDB(t)
	db := openDBWithTimezone(t, "UTC")
	loc := testMustLoadLocation(t, "America/New_York")

	cases := []struct {
		name       string
		midday     time.Time
		included   []time.Time
		excluded   []time.Time
		wantWindow time.Duration
	}{
		{
			name:   "spring-forward-23h",
			midday: time.Date(2026, 3, 8, 12, 0, 0, 0, loc),
			included: []time.Time{
				time.Date(2026, 3, 8, 0, 0, 0, 0, loc),
				time.Date(2026, 3, 9, 0, 0, 0, 0, loc).Add(-time.Microsecond),
			},
			excluded: []time.Time{
				time.Date(2026, 3, 8, 0, 0, 0, 0, loc).Add(-time.Microsecond),
				time.Date(2026, 3, 9, 0, 0, 0, 0, loc),
			},
			wantWindow: 23 * time.Hour,
		},
		{
			name:   "fall-back-25h",
			midday: time.Date(2026, 11, 1, 12, 0, 0, 0, loc),
			included: []time.Time{
				time.Date(2026, 11, 1, 0, 0, 0, 0, loc),
				time.Date(2026, 11, 2, 0, 0, 0, 0, loc).Add(-time.Microsecond),
			},
			excluded: []time.Time{
				time.Date(2026, 11, 1, 0, 0, 0, 0, loc).Add(-time.Microsecond),
				time.Date(2026, 11, 2, 0, 0, 0, 0, loc),
			},
			wantWindow: 25 * time.Hour,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resetDB(t, shared)
			start, end, dateKey := testDayWindow(c.midday, loc)
			if got := end.Sub(start); got != c.wantWindow {
				t.Fatalf("window duration = %v, want %v", got, c.wantWindow)
			}
			creator, _ := seedDayUserState(t, db, "dst-"+c.name, true, true)
			allIDs := map[bool]map[uuid.UUID]bool{true: {}, false: {}}
			for _, at := range c.included {
				eventDate := at
				id := seedDayEvent(t, db, dayEventSeed{creator: creator, title: "in", eventDate: &eventDate})
				seedDayParticipant(t, db, id, creator, model.ParticipantStatusAttending, start.Add(-time.Hour))
				allIDs[true][id] = true
			}
			for _, at := range c.excluded {
				eventDate := at
				id := seedDayEvent(t, db, dayEventSeed{creator: creator, title: "out", eventDate: &eventDate})
				seedDayParticipant(t, db, id, creator, model.ParticipantStatusAttending, start.Add(-time.Hour))
				allIDs[false][id] = true
			}
			targets, err := repository.NewEventRepo(db).ListEventDayNotificationTargets(start, end, dateKey)
			if err != nil {
				t.Fatalf("list targets: %v", err)
			}
			got := map[uuid.UUID]bool{}
			for _, target := range targets {
				got[target.EventID] = true
			}
			for id := range allIDs[true] {
				if !got[id] {
					t.Errorf("included event %s missing", id)
				}
			}
			for id := range allIDs[false] {
				if got[id] {
					t.Errorf("excluded event %s present", id)
				}
			}
			if len(got) != len(allIDs[true]) {
				t.Errorf("target count = %d, want %d", len(got), len(allIDs[true]))
			}
		})
	}
}

func TestEventDayNotificationClaimRechecksState(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	loc := testMustLoadLocation(t, "Asia/Tokyo")
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, loc)
	eventDate := time.Date(2026, 12, 17, 12, 0, 0, 0, loc)
	start, end, dateKey := testDayWindow(now, loc)

	userID, _ := seedDayUserState(t, db, "race-user", true, true)
	eventID := seedDayEvent(t, db, dayEventSeed{creator: userID, title: "race", eventDate: &eventDate})
	seedDayParticipant(t, db, eventID, userID, model.ParticipantStatusAttending, now.Add(-time.Hour))
	repo := repository.NewEventRepo(db)

	targets, err := repo.ListEventDayNotificationTargets(start, end, dateKey)
	if err != nil {
		t.Fatalf("list targets: %v", err)
	}
	if len(targets) != 1 {
		t.Fatalf("targets = %d, want 1", len(targets))
	}
	if _, err := db.Exec(
		`UPDATE event_participants SET status='declined', updated_at=NOW() WHERE event_id=$1 AND user_id=$2`,
		eventID, userID,
	); err != nil {
		t.Fatalf("decline participant: %v", err)
	}
	claimed, err := repo.ClaimEventDayNotification(eventID, userID, dateKey, start, end)
	if err != nil {
		t.Fatalf("claim after decline: %v", err)
	}
	if claimed {
		t.Fatal("claim succeeded after participant declined")
	}

	otherUser, _ := seedDayUserState(t, db, "race-off", true, true)
	otherEvent := seedDayEvent(t, db, dayEventSeed{creator: otherUser, title: "off", eventDate: &eventDate})
	seedDayParticipant(t, db, otherEvent, otherUser, model.ParticipantStatusAttending, now.Add(-time.Hour))
	if _, err := db.Exec(`UPDATE users SET notify_on_event_day=FALSE WHERE id=$1`, otherUser); err != nil {
		t.Fatalf("disable setting: %v", err)
	}
	claimed, err = repo.ClaimEventDayNotification(otherEvent, otherUser, dateKey, start, end)
	if err != nil {
		t.Fatalf("claim after disabling setting: %v", err)
	}
	if claimed {
		t.Fatal("claim succeeded after setting disabled")
	}
	var total int
	if err := db.QueryRow(`SELECT COUNT(*) FROM event_day_notification_deliveries`).Scan(&total); err != nil {
		t.Fatalf("count deliveries: %v", err)
	}
	if total != 0 {
		t.Fatalf("delivery rows = %d, want 0", total)
	}
}

func TestEventDayNotificationFinalizedAmbiguousMarksAndExcludedEvents(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	loc := testMustLoadLocation(t, "Asia/Tokyo")
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, loc)
	eventDate := time.Date(2026, 12, 17, 23, 59, 59, 0, loc)
	finalizedAt := now.Add(-time.Hour)
	dateKey := "2026-12-17"

	creatorX, _ := seedDayUserState(t, db, "creator-x", true, true)
	memberO, tokenO := seedDayUserState(t, db, "member-o", true, true)
	memberX, _ := seedDayUserState(t, db, "member-x", true, true)
	memberT, _ := seedDayUserState(t, db, "member-t", true, true)
	memberChanged, tokenChanged := seedDayUserState(t, db, "member-changed", true, true)
	memberDeclined, _ := seedDayUserState(t, db, "member-declined", true, true)
	memberPending, _ := seedDayUserState(t, db, "member-pending", true, true)
	memberOff, _ := seedDayUserState(t, db, "member-off", true, false)
	cancelledUser, _ := seedDayUserState(t, db, "cancelled-user", true, true)
	unfinalizedUser, _ := seedDayUserState(t, db, "unfinalized-user", true, true)

	eventID := seedDayEvent(t, db, dayEventSeed{
		creator: creatorX, title: "調整イベント", eventDate: &eventDate,
		scheduleMode: model.EventScheduleModeAmbiguous, candidateDates: []string{dateKey}, finalizedAt: &finalizedAt,
	})
	seedDayParticipant(t, db, eventID, creatorX, model.ParticipantStatusAttending, now.Add(-2*time.Hour))
	seedDayAvailability(t, db, eventID, creatorX, []string{"x"})
	seedDayParticipant(t, db, eventID, memberO, model.ParticipantStatusAttending, finalizedAt)
	seedDayAvailability(t, db, eventID, memberO, []string{"o"})
	seedDayParticipant(t, db, eventID, memberX, model.ParticipantStatusAttending, finalizedAt)
	seedDayAvailability(t, db, eventID, memberX, []string{"x"})
	seedDayParticipant(t, db, eventID, memberT, model.ParticipantStatusAttending, finalizedAt)
	seedDayAvailability(t, db, eventID, memberT, []string{"t"})
	seedDayParticipant(t, db, eventID, memberChanged, model.ParticipantStatusAttending, finalizedAt.Add(time.Minute))
	seedDayAvailability(t, db, eventID, memberChanged, []string{"x"})
	seedDayParticipant(t, db, eventID, memberDeclined, model.ParticipantStatusDeclined, finalizedAt)
	seedDayAvailability(t, db, eventID, memberDeclined, []string{"o"})
	seedDayParticipant(t, db, eventID, memberPending, model.ParticipantStatusPending, finalizedAt)
	seedDayAvailability(t, db, eventID, memberPending, []string{"o"})
	seedDayParticipant(t, db, eventID, memberOff, model.ParticipantStatusAttending, finalizedAt)
	seedDayAvailability(t, db, eventID, memberOff, []string{"o"})

	cancelledEvent := seedDayEvent(t, db, dayEventSeed{
		creator: cancelledUser, title: "キャンセル", eventDate: &eventDate, status: model.EventStatusCancelled,
	})
	seedDayParticipant(t, db, cancelledEvent, cancelledUser, model.ParticipantStatusAttending, now.Add(-time.Hour))

	unfinalizedEvent := seedDayEvent(t, db, dayEventSeed{
		creator: unfinalizedUser, title: "未確定", eventDate: &eventDate,
		scheduleMode: model.EventScheduleModeAmbiguous, candidateDates: []string{dateKey},
	})
	seedDayParticipant(t, db, unfinalizedEvent, unfinalizedUser, model.ParticipantStatusAttending, now.Add(-time.Hour))
	seedDayAvailability(t, db, unfinalizedEvent, unfinalizedUser, []string{"o"})

	sender := &dayTestSender{}
	newDayNotifier(db, sender, now, loc, "").NotifyDue()

	if len(sender.calls) != 2 {
		t.Fatalf("send calls = %d, want 2: %+v", len(sender.calls), sender.calls)
	}
	counts := map[string]int{}
	for _, call := range sender.calls {
		counts[call.token]++
	}
	if counts[tokenO] != 1 || counts[tokenChanged] != 1 || len(counts) != 2 {
		t.Errorf("recipient counts = %v", counts)
	}
}

func TestEventDayNotificationRescheduleUsesEventDateKey(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	loc := testMustLoadLocation(t, "Asia/Tokyo")
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, loc)
	eventDate := time.Date(2026, 12, 17, 12, 0, 0, 0, loc)
	userID, _ := seedDayUserState(t, db, "reschedule-user", true, true)
	eventID := seedDayEvent(t, db, dayEventSeed{creator: userID, title: "変更", eventDate: &eventDate})
	seedDayParticipant(t, db, eventID, userID, model.ParticipantStatusAttending, now.Add(-time.Hour))

	sender := &dayTestSender{}
	tc, _ := auth.NewTokenCrypto(integrationEncryptionKey)
	users := repository.NewUserRepo(db, tc)
	events := repository.NewEventRepo(db)
	current := now
	notifierInstance := notifier.NewEventDayNotifier(events, users, sender, notifier.EventDayNotifierOptions{
		Now:      func() time.Time { return current },
		Location: loc,
	})
	notifierInstance.NotifyDue()
	if len(sender.calls) != 1 {
		t.Fatalf("initial send calls = %d, want 1", len(sender.calls))
	}

	nextDate := time.Date(2026, 12, 18, 12, 0, 0, 0, loc)
	if _, err := db.Exec(`UPDATE events SET event_date=$1 WHERE id=$2`, nextDate, eventID); err != nil {
		t.Fatalf("reschedule to next day: %v", err)
	}
	notifierInstance.NotifyDue()
	if len(sender.calls) != 1 {
		t.Fatalf("sends after moving away = %d, want 1", len(sender.calls))
	}

	if _, err := db.Exec(`UPDATE events SET event_date=$1 WHERE id=$2`, eventDate, eventID); err != nil {
		t.Fatalf("reschedule back: %v", err)
	}
	notifierInstance.NotifyDue()
	if len(sender.calls) != 1 {
		t.Fatalf("sends after moving back to already notified date = %d, want 1", len(sender.calls))
	}

	if _, err := db.Exec(`UPDATE events SET event_date=$1 WHERE id=$2`, nextDate, eventID); err != nil {
		t.Fatalf("reschedule to next day again: %v", err)
	}
	current = time.Date(2026, 12, 18, 9, 0, 0, 0, loc)
	notifierInstance.NotifyDue()
	if len(sender.calls) != 2 {
		t.Fatalf("sends on new event date = %d, want 2", len(sender.calls))
	}
	var dates []string
	rows, err := db.Query(`SELECT event_date::text FROM event_day_notification_deliveries WHERE event_id=$1 ORDER BY event_date`, eventID)
	if err != nil {
		t.Fatalf("query delivery dates: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			t.Fatalf("scan date: %v", err)
		}
		dates = append(dates, d)
	}
	if len(dates) != 2 || dates[0] != "2026-12-17" || dates[1] != "2026-12-18" {
		t.Errorf("delivery dates = %v, want [2026-12-17 2026-12-18]", dates)
	}
}

func TestUserNotificationSettingDefaultsFalseAndPersists(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	userID := seedUser(t, db, "default-off")
	tc, err := auth.NewTokenCrypto(integrationEncryptionKey)
	if err != nil {
		t.Fatalf("crypto: %v", err)
	}
	repo := repository.NewUserRepo(db, tc)
	user, err := repo.FindByID(userID)
	if err != nil {
		t.Fatalf("find user: %v", err)
	}
	if user == nil || user.NotifyOnEventDay {
		t.Fatalf("default user notify_on_event_day = %v, want false", user)
	}
	if err := repo.UpdateNotifyOnEventDay(userID, true); err != nil {
		t.Fatalf("update notify setting: %v", err)
	}
	user, err = repo.FindByID(userID)
	if err != nil {
		t.Fatalf("find updated user: %v", err)
	}
	if user == nil || !user.NotifyOnEventDay {
		t.Fatalf("updated user notify_on_event_day = %v, want true", user)
	}
	list, total, err := repo.List(1, 10, "default-off")
	if err != nil {
		t.Fatalf("list users: %v", err)
	}
	if total != 1 || len(list) != 1 || !list[0].NotifyOnEventDay {
		t.Fatalf("listed user = %+v total=%d", list, total)
	}
}

func TestAuthNotificationSettingsEndpoint(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	userID, _ := seedDayUserState(t, db, "api-user", true, false)
	otherID, _ := seedDayUserState(t, db, "api-other", true, false)

	tc, err := auth.NewTokenCrypto(integrationEncryptionKey)
	if err != nil {
		t.Fatalf("crypto: %v", err)
	}
	userRepo := repository.NewUserRepo(db, tc)
	cfg := &config.Config{AllowedInstances: []string{"misskey.example"}}
	jwtManager := auth.NewJWTManager("integration-access-secret", "integration-refresh-secret")
	authService := service.NewAuthService(
		cfg,
		userRepo,
		repository.NewInstanceRepo(db),
		repository.NewRefreshTokenRepo(db),
		repository.NewSettingRepo(db),
		repository.NewAuditLogRepo(db),
		auth.NewMiAuthClient(cfg),
		jwtManager,
		auth.NewCSRFStore(),
		tc,
	)
	authHandler := handler.NewAuthHandler(authService)
	user, err := userRepo.FindByID(userID)
	if err != nil || user == nil {
		t.Fatalf("load user: %v", err)
	}
	token, err := jwtManager.GenerateAccessToken(*user)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	protected := middleware.AuthMiddleware(jwtManager, userRepo, authService)

	request := func(method, path, body, authHeader string, next http.HandlerFunc) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Content-Type", "application/json")
		if authHeader != "" {
			req.Header.Set("Authorization", authHeader)
		}
		recorder := httptest.NewRecorder()
		protected(next).ServeHTTP(recorder, req)
		return recorder
	}

	unauthorized := request(http.MethodPut, "/api/auth/me/settings", `{"notify_on_event_day":true}`, "", authHandler.UpdateNotificationSettings)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d, want 401", unauthorized.Code)
	}

	missingField := request(http.MethodPut, "/api/auth/me/settings", `{}`, "Bearer "+token, authHandler.UpdateNotificationSettings)
	if missingField.Code != http.StatusBadRequest {
		t.Fatalf("missing field status = %d, want 400", missingField.Code)
	}

	invalidJSON := request(http.MethodPut, "/api/auth/me/settings", `{`, "Bearer "+token, authHandler.UpdateNotificationSettings)
	if invalidJSON.Code != http.StatusBadRequest {
		t.Fatalf("invalid json status = %d, want 400", invalidJSON.Code)
	}

	updated := request(http.MethodPut, "/api/auth/me/settings", `{"notify_on_event_day":true}`, "Bearer "+token, authHandler.UpdateNotificationSettings)
	if updated.Code != http.StatusOK {
		t.Fatalf("update status = %d, want 200: %s", updated.Code, updated.Body.String())
	}
	var responseUser model.User
	if err := json.Unmarshal(updated.Body.Bytes(), &responseUser); err != nil {
		t.Fatalf("decode update response: %v", err)
	}
	if !responseUser.NotifyOnEventDay || responseUser.ID != userID {
		t.Errorf("update response user = %+v", responseUser)
	}

	me := request(http.MethodGet, "/api/auth/me", "", "Bearer "+token, authHandler.Me)
	if me.Code != http.StatusOK {
		t.Fatalf("me status = %d, want 200", me.Code)
	}
	var meUser model.User
	if err := json.Unmarshal(me.Body.Bytes(), &meUser); err != nil {
		t.Fatalf("decode me response: %v", err)
	}
	if !meUser.NotifyOnEventDay {
		t.Error("me response did not persist notify_on_event_day")
	}

	persisted, err := userRepo.FindByID(userID)
	if err != nil || persisted == nil || !persisted.NotifyOnEventDay {
		t.Errorf("persisted setting = %+v err=%v", persisted, err)
	}
	other, err := userRepo.FindByID(otherID)
	if err != nil || other == nil || other.NotifyOnEventDay {
		t.Errorf("other user setting changed: %+v err=%v", other, err)
	}
	var auditCount int
	if err := db.QueryRow(
		`SELECT COUNT(*) FROM audit_logs WHERE actor_id=$1 AND action='user.notification_settings.update'`,
		userID,
	).Scan(&auditCount); err != nil {
		t.Fatalf("count audit logs: %v", err)
	}
	if auditCount != 1 {
		t.Errorf("audit log count = %d, want 1", auditCount)
	}

	disabled := request(http.MethodPut, "/api/auth/me/settings", `{"notify_on_event_day":false}`, "Bearer "+token, authHandler.UpdateNotificationSettings)
	if disabled.Code != http.StatusOK {
		t.Fatalf("disable status = %d, want 200", disabled.Code)
	}
	var disabledUser model.User
	if err := json.Unmarshal(disabled.Body.Bytes(), &disabledUser); err != nil {
		t.Fatalf("decode disable response: %v", err)
	}
	if disabledUser.NotifyOnEventDay {
		t.Error("disable response still enabled")
	}
}
