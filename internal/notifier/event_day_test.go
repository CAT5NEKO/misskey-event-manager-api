package notifier

import (
	"errors"
	"testing"
	"time"

	"miSchedule/internal/model"

	"github.com/google/uuid"
)

func mustLoadLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("load location %s: %v", name, err)
	}
	return loc
}

func TestEventDayWindowForLocalBoundaries(t *testing.T) {
	tokyo := mustLoadLocation(t, "Asia/Tokyo")
	window := eventDayWindowFor(time.Date(2026, 12, 17, 12, 34, 56, 0, tokyo), tokyo)
	if window.Date != "2026-12-17" {
		t.Fatalf("date = %s, want 2026-12-17", window.Date)
	}
	wantStart := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	wantEnd := time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC)
	if !window.Start.Equal(wantStart) {
		t.Errorf("start = %s, want %s", window.Start, wantStart)
	}
	if !window.End.Equal(wantEnd) {
		t.Errorf("end = %s, want %s", window.End, wantEnd)
	}
	if window.Start.Location() != time.UTC || window.End.Location() != time.UTC {
		t.Errorf("window bounds must be normalized to UTC")
	}

	before := eventDayWindowFor(window.Start.In(tokyo).Add(-time.Nanosecond), tokyo)
	if before.Date != "2026-12-16" || !before.End.Equal(window.Start) {
		t.Errorf("nanosecond before start: date=%s end=%s", before.Date, before.End)
	}
	exact := eventDayWindowFor(window.Start.In(tokyo), tokyo)
	if exact.Date != "2026-12-17" || !exact.Start.Equal(window.Start) {
		t.Errorf("exact start: date=%s start=%s", exact.Date, exact.Start)
	}
	last := eventDayWindowFor(window.End.In(tokyo).Add(-time.Nanosecond), tokyo)
	if last.Date != "2026-12-17" || !last.End.Equal(window.End) {
		t.Errorf("last nanosecond: date=%s end=%s", last.Date, last.End)
	}
	next := eventDayWindowFor(window.End.In(tokyo), tokyo)
	if next.Date != "2026-12-18" || !next.Start.Equal(window.End) {
		t.Errorf("next start: date=%s start=%s", next.Date, next.Start)
	}
}

func TestEventDayWindowForDST(t *testing.T) {
	newYork := mustLoadLocation(t, "America/New_York")

	springNow := time.Date(2026, 3, 8, 12, 0, 0, 0, newYork)
	spring := eventDayWindowFor(springNow, newYork)
	if spring.Date != "2026-03-08" {
		t.Fatalf("spring date = %s", spring.Date)
	}
	if got := spring.End.Sub(spring.Start); got != 23*time.Hour {
		t.Errorf("spring day duration = %v, want 23h", got)
	}
	if want := time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC); !spring.Start.Equal(want) {
		t.Errorf("spring start = %s, want %s", spring.Start, want)
	}
	if want := time.Date(2026, 3, 9, 4, 0, 0, 0, time.UTC); !spring.End.Equal(want) {
		t.Errorf("spring end = %s, want %s", spring.End, want)
	}
	springLast := eventDayWindowFor(spring.End.Add(-time.Nanosecond).In(newYork), newYork)
	if springLast.Date != "2026-03-08" || !springLast.End.Equal(spring.End) {
		t.Errorf("spring last nanosecond = %+v", springLast)
	}
	springNext := eventDayWindowFor(spring.End.In(newYork), newYork)
	if springNext.Date != "2026-03-09" {
		t.Errorf("spring next date = %s", springNext.Date)
	}

	fallNow := time.Date(2026, 11, 1, 12, 0, 0, 0, newYork)
	fall := eventDayWindowFor(fallNow, newYork)
	if fall.Date != "2026-11-01" {
		t.Fatalf("fall date = %s", fall.Date)
	}
	if got := fall.End.Sub(fall.Start); got != 25*time.Hour {
		t.Errorf("fall day duration = %v, want 25h", got)
	}
	if want := time.Date(2026, 11, 1, 4, 0, 0, 0, time.UTC); !fall.Start.Equal(want) {
		t.Errorf("fall start = %s, want %s", fall.Start, want)
	}
	if want := time.Date(2026, 11, 2, 5, 0, 0, 0, time.UTC); !fall.End.Equal(want) {
		t.Errorf("fall end = %s, want %s", fall.End, want)
	}
}

func TestBuildEventDayNotificationBody(t *testing.T) {
	id := uuid.MustParse("10000000-0000-4000-8000-000000000000")
	withoutURL := buildEventDayNotificationBody("忘年会", id, "", "")
	wantWithoutURL := "[本日開催] 忘年会\n本日はイベントの開催日です。"
	if withoutURL != wantWithoutURL {
		t.Errorf("body without URL = %q, want %q", withoutURL, wantWithoutURL)
	}
	if len(withoutURL) > 0 && withoutURL[len(withoutURL)-1] == '\n' {
		t.Errorf("body without URL has trailing newline: %q", withoutURL)
	}
	withURL := buildEventDayNotificationBody("忘年会", id, "https://example.com", "example.com")
	wantWithURL := "[本日開催] 忘年会\n本日はイベントの開催日です。\nhttps://example.com/events/" + id.String() + "?from=example.com"
	if withURL != wantWithURL {
		t.Errorf("body with URL = %q, want %q", withURL, wantWithURL)
	}
}

type recordedSend struct {
	host  string
	token string
	body  string
}

type fakeSender struct {
	calls  []recordedSend
	result func(host, token, body string) bool
}

func (f *fakeSender) Send(host, token, body string) bool {
	f.calls = append(f.calls, recordedSend{host: host, token: token, body: body})
	if f.result != nil {
		return f.result(host, token, body)
	}
	return true
}

type fakeTargetStore struct {
	targets     []model.EventDayNotificationTarget
	listErr     error
	claimErr    error
	claims      map[string]bool
	listCalled  int
	lastStart   time.Time
	lastEnd     time.Time
	lastDateKey string
	claimCalls  []string
}

func (f *fakeTargetStore) ListEventDayNotificationTargets(dayStart, dayEnd time.Time, dateKey string) ([]model.EventDayNotificationTarget, error) {
	f.listCalled++
	f.lastStart = dayStart
	f.lastEnd = dayEnd
	f.lastDateKey = dateKey
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.targets, nil
}

func (f *fakeTargetStore) ClaimEventDayNotification(eventID, userID uuid.UUID, dateKey string, dayStart, dayEnd time.Time) (bool, error) {
	key := eventID.String() + ":" + userID.String() + ":" + dateKey
	f.claimCalls = append(f.claimCalls, key)
	if f.claimErr != nil {
		return false, f.claimErr
	}
	if f.claims == nil {
		f.claims = make(map[string]bool)
	}
	if f.claims[key] {
		return false, nil
	}
	f.claims[key] = true
	return true, nil
}

type fakeUserStore struct {
	users       map[uuid.UUID]*model.User
	findErr     map[uuid.UUID]error
	decryptErr  map[uuid.UUID]error
	decryptCall int
}

func (f *fakeUserStore) FindByID(id uuid.UUID) (*model.User, error) {
	if err := f.findErr[id]; err != nil {
		return nil, err
	}
	return f.users[id], nil
}

func (f *fakeUserStore) DecryptToken(user *model.User) (string, error) {
	f.decryptCall++
	if err := f.decryptErr[user.ID]; err != nil {
		return "", err
	}
	return "token-" + user.ID.String(), nil
}

func activeDayUser(id uuid.UUID, host string) *model.User {
	return &model.User{
		ID: id, MisskeyHost: host, MisskeyToken: "enc-" + id.String(),
		IsActive: true, NotifyOnEventDay: true,
	}
}

func TestEventDayNotifierSendsOnceWithFixedWindow(t *testing.T) {
	loc := mustLoadLocation(t, "Asia/Tokyo")
	now := time.Date(2026, 12, 17, 0, 0, 0, 0, loc)
	eventID := uuid.MustParse("20000000-0000-4000-8000-000000000000")
	user1 := uuid.MustParse("30000000-0000-4000-8000-000000000001")
	user2 := uuid.MustParse("30000000-0000-4000-8000-000000000002")
	store := &fakeTargetStore{targets: []model.EventDayNotificationTarget{
		{EventID: eventID, Title: "忘年会", EventDate: now, UserID: user1},
		{EventID: eventID, Title: "忘年会", EventDate: now, UserID: user2},
	}}
	users := &fakeUserStore{users: map[uuid.UUID]*model.User{
		user1: activeDayUser(user1, "misskey.example"),
		user2: activeDayUser(user2, "other.example"),
	}}
	sender := &fakeSender{}
	n := NewEventDayNotifier(store, users, sender, EventDayNotifierOptions{
		PublicURL: "https://schedule.example",
		Now:       func() time.Time { return now },
		Location:  loc,
	})

	n.NotifyDue()
	n.NotifyDue()

	if store.listCalled != 2 {
		t.Fatalf("list called %d times, want 2", store.listCalled)
	}
	if store.lastDateKey != "2026-12-17" {
		t.Errorf("date key = %s", store.lastDateKey)
	}
	wantStart := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	wantEnd := time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC)
	if !store.lastStart.Equal(wantStart) || !store.lastEnd.Equal(wantEnd) {
		t.Errorf("window = [%s,%s), want [%s,%s)", store.lastStart, store.lastEnd, wantStart, wantEnd)
	}
	if len(sender.calls) != 2 {
		t.Fatalf("send calls = %d, want 2", len(sender.calls))
	}
	wantBody1 := "[本日開催] 忘年会\n本日はイベントの開催日です。\nhttps://schedule.example/events/" + eventID.String() + "?from=misskey.example"
	wantBody2 := "[本日開催] 忘年会\n本日はイベントの開催日です。\nhttps://schedule.example/events/" + eventID.String() + "?from=other.example"
	if sender.calls[0].host != "misskey.example" || sender.calls[0].token != "token-"+user1.String() || sender.calls[0].body != wantBody1 {
		t.Errorf("first send = %+v", sender.calls[0])
	}
	if sender.calls[1].host != "other.example" || sender.calls[1].token != "token-"+user2.String() || sender.calls[1].body != wantBody2 {
		t.Errorf("second send = %+v", sender.calls[1])
	}
	if len(store.claimCalls) != 4 {
		t.Errorf("claim calls = %d, want 4", len(store.claimCalls))
	}
}

func TestEventDayNotifierSkipsRejectedClaim(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 17, 8, 0, 0, 0, loc)
	eventID := uuid.New()
	userID := uuid.New()
	store := &fakeTargetStore{
		targets: []model.EventDayNotificationTarget{{EventID: eventID, Title: "t", EventDate: now, UserID: userID}},
		claims:  map[string]bool{eventID.String() + ":" + userID.String() + ":2026-12-17": true},
	}
	users := &fakeUserStore{users: map[uuid.UUID]*model.User{userID: activeDayUser(userID, "host")}}
	sender := &fakeSender{}
	n := NewEventDayNotifier(store, users, sender, EventDayNotifierOptions{
		Now:      func() time.Time { return now },
		Location: loc,
	})
	n.NotifyDue()
	if len(store.claimCalls) != 1 {
		t.Fatalf("claim calls = %d, want 1", len(store.claimCalls))
	}
	if len(sender.calls) != 0 {
		t.Fatalf("sender called %d times after rejected claim", len(sender.calls))
	}
}

func TestEventDayNotifierSkipsInactiveMissingAndUndecryptableUsers(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 17, 8, 0, 0, 0, loc)
	eventID := uuid.New()
	inactiveID := uuid.New()
	missingID := uuid.New()
	brokenID := uuid.New()
	store := &fakeTargetStore{targets: []model.EventDayNotificationTarget{
		{EventID: eventID, Title: "t", EventDate: now, UserID: inactiveID},
		{EventID: eventID, Title: "t", EventDate: now, UserID: missingID},
		{EventID: eventID, Title: "t", EventDate: now, UserID: brokenID},
	}}
	inactive := activeDayUser(inactiveID, "host")
	inactive.IsActive = false
	broken := activeDayUser(brokenID, "host")
	users := &fakeUserStore{
		users:      map[uuid.UUID]*model.User{inactiveID: inactive, brokenID: broken},
		decryptErr: map[uuid.UUID]error{brokenID: errors.New("decrypt failed")},
	}
	sender := &fakeSender{}
	n := NewEventDayNotifier(store, users, sender, EventDayNotifierOptions{
		Now:      func() time.Time { return now },
		Location: loc,
	})
	n.NotifyDue()
	if len(store.claimCalls) != 0 {
		t.Errorf("claim calls = %d, want 0", len(store.claimCalls))
	}
	if len(sender.calls) != 0 {
		t.Errorf("send calls = %d, want 0", len(sender.calls))
	}
}

func TestEventDayNotifierDoesNotRetryFailedSend(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 17, 8, 0, 0, 0, loc)
	eventID := uuid.New()
	userID := uuid.New()
	store := &fakeTargetStore{
		targets: []model.EventDayNotificationTarget{{EventID: eventID, Title: "t", EventDate: now, UserID: userID}},
	}
	users := &fakeUserStore{users: map[uuid.UUID]*model.User{userID: activeDayUser(userID, "host")}}
	sender := &fakeSender{result: func(host, token, body string) bool { return false }}
	n := NewEventDayNotifier(store, users, sender, EventDayNotifierOptions{
		Now:      func() time.Time { return now },
		Location: loc,
	})
	n.NotifyDue()
	n.NotifyDue()
	if len(sender.calls) != 1 {
		t.Fatalf("send calls = %d, want 1", len(sender.calls))
	}
	if len(store.claims) != 1 {
		t.Fatalf("claims persisted = %d, want 1", len(store.claims))
	}
}

func TestEventDayNotifierPartialFailureStillPreventsDuplicates(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 17, 8, 0, 0, 0, loc)
	eventID := uuid.New()
	user1 := uuid.New()
	user2 := uuid.New()
	store := &fakeTargetStore{targets: []model.EventDayNotificationTarget{
		{EventID: eventID, Title: "t", EventDate: now, UserID: user1},
		{EventID: eventID, Title: "t", EventDate: now, UserID: user2},
	}}
	users := &fakeUserStore{users: map[uuid.UUID]*model.User{
		user1: activeDayUser(user1, "host1"),
		user2: activeDayUser(user2, "host2"),
	}}
	sender := &fakeSender{result: func(host, token, body string) bool { return host == "host2" }}
	n := NewEventDayNotifier(store, users, sender, EventDayNotifierOptions{
		Now:      func() time.Time { return now },
		Location: loc,
	})
	n.NotifyDue()
	n.NotifyDue()
	if len(sender.calls) != 2 {
		t.Fatalf("send calls = %d, want 2", len(sender.calls))
	}
	if sender.calls[0].host != "host1" || sender.calls[1].host != "host2" {
		t.Errorf("unexpected send order: %+v", sender.calls)
	}
}

func TestEventDayNotifierListErrorDoesNothing(t *testing.T) {
	store := &fakeTargetStore{listErr: errors.New("db down")}
	sender := &fakeSender{}
	n := NewEventDayNotifier(store, &fakeUserStore{}, sender, EventDayNotifierOptions{
		Now:      func() time.Time { return time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC) },
		Location: time.UTC,
	})
	n.NotifyDue()
	if len(store.claimCalls) != 0 || len(sender.calls) != 0 {
		t.Fatalf("unexpected activity after list error")
	}
}

func TestEventDayNotifierClaimErrorDoesNotSend(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 17, 8, 0, 0, 0, loc)
	eventID := uuid.New()
	userID := uuid.New()
	store := &fakeTargetStore{
		targets:  []model.EventDayNotificationTarget{{EventID: eventID, Title: "t", EventDate: now, UserID: userID}},
		claimErr: errors.New("claim failed"),
	}
	users := &fakeUserStore{users: map[uuid.UUID]*model.User{userID: activeDayUser(userID, "host")}}
	sender := &fakeSender{}
	n := NewEventDayNotifier(store, users, sender, EventDayNotifierOptions{
		Now:      func() time.Time { return now },
		Location: loc,
	})
	n.NotifyDue()
	if len(sender.calls) != 0 {
		t.Fatalf("send calls = %d, want 0", len(sender.calls))
	}
}
