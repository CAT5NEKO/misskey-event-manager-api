package notifier

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"miSchedule/internal/config"
	"miSchedule/internal/model"

	"github.com/google/uuid"
)

func TestClaimAndSend(t *testing.T) {
	sent := 0
	attempted, succeeded, err := claimAndSend(
		func() (bool, error) { return true, nil },
		func() bool { sent++; return true },
	)
	if err != nil || attempted != 1 || succeeded != 1 || sent != 1 {
		t.Fatalf("claim true send true = %d,%d,%v sent=%d", attempted, succeeded, err, sent)
	}

	attempted, succeeded, err = claimAndSend(
		func() (bool, error) { return false, nil },
		func() bool { sent++; return true },
	)
	if err != nil || attempted != 0 || succeeded != 0 || sent != 1 {
		t.Fatalf("claim false = %d,%d,%v sent=%d", attempted, succeeded, err, sent)
	}

	attempted, succeeded, err = claimAndSend(
		func() (bool, error) { return true, nil },
		func() bool { sent++; return false },
	)
	if err != nil || attempted != 1 || succeeded != 0 || sent != 2 {
		t.Fatalf("claim true send false = %d,%d,%v sent=%d", attempted, succeeded, err, sent)
	}

	claimErr := &testError{}
	attempted, succeeded, err = claimAndSend(
		func() (bool, error) { return false, claimErr },
		func() bool { sent++; return true },
	)
	if err != claimErr || attempted != 1 || succeeded != 0 || sent != 2 {
		t.Fatalf("claim error = %d,%d,%v sent=%d", attempted, succeeded, err, sent)
	}
}

func TestSendNotificationRejectsLocalTargetsInProduction(t *testing.T) {
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")

	prod := &NotificationScheduler{cfg: &config.Config{DevMode: false}}
	if prod.sendNotification(host, "token", "body") {
		t.Error("production notification to loopback host succeeded")
	}
	if hits := atomic.LoadInt32(&hits); hits != 0 {
		t.Errorf("production loopback notification hits = %d, want 0", hits)
	}

	dev := &NotificationScheduler{cfg: &config.Config{DevMode: true}}
	if !dev.sendNotification(host, "token", "body") {
		t.Error("development notification to loopback host failed")
	}
	if hits := atomic.LoadInt32(&hits); hits != 1 {
		t.Errorf("development loopback notification hits = %d, want 1", hits)
	}
}

func TestSendNotificationIconPayload(t *testing.T) {
	var lastPayload map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		lastPayload = nil
		_ = json.Unmarshal(body, &lastPayload)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")
	scheduler := &NotificationScheduler{cfg: &config.Config{DevMode: true}}

	if !scheduler.sendNotification(host, "token", "body") {
		t.Fatal("notification without provider failed")
	}
	if _, ok := lastPayload["icon"]; ok {
		t.Errorf("icon must be omitted without provider: %v", lastPayload)
	}

	scheduler.SetNotificationIconProvider(func() string { return "   " })
	if !scheduler.sendNotification(host, "token", "body") {
		t.Fatal("notification with empty provider failed")
	}
	if _, ok := lastPayload["icon"]; ok {
		t.Errorf("empty icon must be omitted: %v", lastPayload)
	}

	scheduler.SetNotificationIconProvider(func() string { return "https://example.com/branding/icon?v=1" })
	if !scheduler.sendNotification(host, "token", "body") {
		t.Fatal("notification with icon failed")
	}
	if got := lastPayload["icon"]; got != "https://example.com/branding/icon?v=1" {
		t.Errorf("icon = %v, want absolute branding url", got)
	}
	if got := lastPayload["body"]; got != "body" {
		t.Errorf("body = %v", got)
	}
}

func TestBuildNotificationBodyTiming(t *testing.T) {
	id := uuid.MustParse("10000000-0000-4000-8000-000000000000")
	cases := []struct {
		timingMin int
		want      string
	}{
		{1440, "あと1日"},
		{2880, "あと2日"},
		{1439, "あと23時間"},
		{180, "あと3時間"},
		{60, "あと1時間"},
		{45, "あと45分"},
		{1, "あと1分"},
	}
	for _, c := range cases {
		got := buildNotificationBody("テスト", id, c.timingMin, "", "")
		want := "[期限] テスト（" + c.want + "）"
		if got != want {
			t.Errorf("timingMin=%d: got %q, want %q", c.timingMin, got, want)
		}
	}
}

func TestBuildNotificationBodyWithURL(t *testing.T) {
	id := uuid.MustParse("20000000-0000-4000-8000-000000000000")
	got := buildNotificationBody("テストスケジュール", id, 1440, "https://example.com", "example.com")
	want := "[期限] テストスケジュール（あと1日）\nhttps://example.com/events/20000000-0000-4000-8000-000000000000?from=example.com"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestBuildNotificationBodyWithoutURL(t *testing.T) {
	id := uuid.MustParse("30000000-0000-4000-8000-000000000000")
	got := buildNotificationBody("テスト", id, 180, "", "example.com")
	if got != "[期限] テスト（あと3時間）" {
		t.Errorf("expected single line without trailing newline, got %q", got)
	}
	if len(got) > 0 && got[len(got)-1] == '\n' {
		t.Errorf("body must not end with newline, got %q", got)
	}
}

func TestNextNotifyDelay(t *testing.T) {
	now := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	interval := 60 * time.Second

	mkEvent := func(deadline time.Time, timings []int, notified []time.Time) model.Event {
		return model.Event{
			ID:                 uuid.New(),
			Deadline:           &deadline,
			NotificationTiming: timings,
			NotifiedAt:         model.TimeArray(notified),
		}
	}

	t.Run("wakes precisely when due is inside interval", func(t *testing.T) {
		events := []model.Event{mkEvent(now.Add(90*time.Second), []int{1}, nil)}
		want := 30 * time.Second
		if got := nextNotifyDelay(events, interval, now); got != want {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("ignores past and far-future timings, caps at interval", func(t *testing.T) {
		events := []model.Event{
			mkEvent(now.Add(24*time.Hour), []int{1440, 180}, nil),
		}
		if got := nextNotifyDelay(events, interval, now); got != interval {
			t.Errorf("got %v, want fallback interval %v", got, interval)
		}
	})

	t.Run("takes the nearest due among multiple events", func(t *testing.T) {
		events := []model.Event{
			mkEvent(now.Add(24*time.Hour), []int{180}, nil),
			mkEvent(now.Add(3*time.Minute), []int{2}, nil),
			mkEvent(now.Add(4*time.Minute), []int{3}, nil),
		}
		if got := nextNotifyDelay(events, interval, now); got != interval {
			t.Errorf("got %v, want cap interval %v (due equals interval)", got, interval)
		}
	})

	t.Run("skips already notified timings", func(t *testing.T) {
		deadline := now.Add(10 * time.Minute)
		events := []model.Event{
			mkEvent(deadline, []int{1440, 1}, []time.Time{now, now}),
		}
		if got := nextNotifyDelay(events, interval, now); got != interval {
			t.Errorf("got %v, want fallback interval %v", got, interval)
		}
	})

	t.Run("no events falls back to interval", func(t *testing.T) {
		if got := nextNotifyDelay(nil, interval, now); got != interval {
			t.Errorf("got %v, want %v", got, interval)
		}
	})

	t.Run("precise wake never below one second", func(t *testing.T) {
		deadline := now.Add(90 * time.Second)
		events := []model.Event{mkEvent(deadline, []int{1}, nil)}
		if got := nextNotifyDelay(events, interval, now); got < time.Second || got > 30*time.Second {
			t.Errorf("got %v, want in [1s, 30s]", got)
		}
	})

	t.Run("already-due timing falls back to interval", func(t *testing.T) {
		deadline := now.Add(30 * time.Second)
		events := []model.Event{mkEvent(deadline, []int{1}, nil)}
		if got := nextNotifyDelay(events, interval, now); got != interval {
			t.Errorf("got %v, want fallback interval %v", got, interval)
		}
	})
}

func TestNextNotifyDelayZeroTiming(t *testing.T) {
	now := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	interval := 60 * time.Second

	mkEvent := func(deadline time.Time) model.Event {
		return model.Event{
			ID:                 uuid.MustParse("40000000-0000-4000-8000-000000000000"),
			Deadline:           &deadline,
			NotificationTiming: []int{0},
		}
	}

	t.Run("future deadline beyond interval is capped", func(t *testing.T) {
		events := []model.Event{mkEvent(now.Add(10 * time.Minute))}
		if got := nextNotifyDelay(events, interval, now); got != interval {
			t.Errorf("got %v, want capped interval %v", got, interval)
		}
	})

	t.Run("future deadline inside interval wakes precisely", func(t *testing.T) {
		events := []model.Event{mkEvent(now.Add(45 * time.Second))}
		if got := nextNotifyDelay(events, interval, now); got != 45*time.Second {
			t.Errorf("got %v, want %v", got, 45*time.Second)
		}
	})

	t.Run("past deadline falls back to interval", func(t *testing.T) {
		events := []model.Event{mkEvent(now.Add(-10 * time.Minute))}
		if got := nextNotifyDelay(events, interval, now); got != interval {
			t.Errorf("got %v, want fallback interval %v", got, interval)
		}
	})
}

func TestNextNotifyDelayNegativeTiming(t *testing.T) {
	now := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)

	mkEvent := func(deadline time.Time, timing int) model.Event {
		return model.Event{
			ID:                 uuid.MustParse("50000000-0000-4000-8000-000000000000"),
			Deadline:           &deadline,
			NotificationTiming: []int{timing},
		}
	}

	t.Run("negative timing shifts wake later inside interval", func(t *testing.T) {
		longInterval := 5 * time.Minute
		neg := []model.Event{mkEvent(now.Add(2*time.Minute), -1)}
		if got := nextNotifyDelay(neg, longInterval, now); got != 3*time.Minute {
			t.Errorf("negative timing: got %v, want %v", got, 3*time.Minute)
		}

		zero := []model.Event{mkEvent(now.Add(2*time.Minute), 0)}
		if got := nextNotifyDelay(zero, longInterval, now); got != 2*time.Minute {
			t.Errorf("zero timing: got %v, want %v", got, 2*time.Minute)
		}
	})

	t.Run("inside interval uses notifyAt after deadline", func(t *testing.T) {
		longInterval := 20 * time.Minute
		events := []model.Event{mkEvent(now.Add(10*time.Minute), -9)}
		want := 19 * time.Minute
		if got := nextNotifyDelay(events, longInterval, now); got != want {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("zero timing would have been later than negative timing", func(t *testing.T) {
		longInterval := 20 * time.Minute
		zero := []model.Event{mkEvent(now.Add(10*time.Minute), 0)}
		neg := []model.Event{mkEvent(now.Add(10*time.Minute), -5)}
		if z, n := nextNotifyDelay(zero, longInterval, now), nextNotifyDelay(neg, longInterval, now); n <= z {
			t.Errorf("negative timing delay %v should exceed zero timing delay %v", n, z)
		}
	})
}

func TestNextNotifyDelayNearestFuture(t *testing.T) {
	now := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	interval := 60 * time.Second

	mkEvent := func(deadline time.Time) model.Event {
		return model.Event{
			ID:                 uuid.MustParse("60000000-0000-4000-8000-000000000000"),
			Deadline:           &deadline,
			NotificationTiming: []int{0},
		}
	}

	events := []model.Event{
		mkEvent(now.Add(50 * time.Second)),
		mkEvent(now.Add(10 * time.Second)),
		mkEvent(now.Add(30 * time.Second)),
	}
	if got := nextNotifyDelay(events, interval, now); got != 10*time.Second {
		t.Errorf("got %v, want nearest future %v", got, 10*time.Second)
	}
}

func TestNextNotifyDelaySkipsNotifiedAndNilDeadline(t *testing.T) {
	now := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	interval := 60 * time.Second

	notifiedDeadline := now.Add(10 * time.Second)
	futureDeadline := now.Add(50 * time.Second)

	events := []model.Event{
		{
			ID:                 uuid.MustParse("70000000-0000-4000-8000-000000000000"),
			Deadline:           &notifiedDeadline,
			NotificationTiming: []int{0},
			NotifiedAt:         model.TimeArray{now},
		},
		{
			ID:                 uuid.MustParse("71000000-0000-4000-8000-000000000000"),
			Deadline:           nil,
			NotificationTiming: []int{0},
		},
		{
			ID:                 uuid.MustParse("72000000-0000-4000-8000-000000000000"),
			Deadline:           &futureDeadline,
			NotificationTiming: []int{0},
		},
	}

	if got := nextNotifyDelay(events, interval, now); got != 50*time.Second {
		t.Errorf("got %v, want %v (notified and nil-deadline skipped)", got, 50*time.Second)
	}
}

func TestNextNotifyDelayMinimumWakeFloor(t *testing.T) {
	now := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	interval := 60 * time.Second
	deadline := now.Add(500 * time.Millisecond)

	events := []model.Event{{
		ID:                 uuid.MustParse("80000000-0000-4000-8000-000000000000"),
		Deadline:           &deadline,
		NotificationTiming: []int{0},
	}}

	got := nextNotifyDelay(events, interval, now)
	if got != time.Second {
		t.Errorf("got %v, want floor of %v", got, time.Second)
	}
	if got < time.Second {
		t.Errorf("delay must never be below one second, got %v", got)
	}
}

func TestNextNotifyDelayNoFutureFallsBack(t *testing.T) {
	now := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	interval := 45 * time.Second

	pastDeadline := now.Add(-time.Hour)
	events := []model.Event{{
		ID:                 uuid.MustParse("90000000-0000-4000-8000-000000000000"),
		Deadline:           &pastDeadline,
		NotificationTiming: []int{0, 30},
	}}

	if got := nextNotifyDelay(events, interval, now); got != interval {
		t.Errorf("got %v, want fallback interval %v", got, interval)
	}
}

func TestBuildNotificationBodyBoundaries(t *testing.T) {
	id := uuid.MustParse("a0000000-0000-4000-8000-000000000000")
	cases := []struct {
		timingMin int
		want      string
	}{
		{1440, "あと1日"},
		{2880, "あと2日"},
		{1439, "あと23時間"},
		{60, "あと1時間"},
		{59, "あと59分"},
		{0, "あと0分"},
		{-1, "あと-1分"},
		{-45, "あと-45分"},
	}
	for _, c := range cases {
		want := "[期限] タイトル（" + c.want + "）"
		if got := buildNotificationBody("タイトル", id, c.timingMin, "", ""); got != want {
			t.Errorf("timingMin=%d: got %q, want %q", c.timingMin, got, want)
		}
	}
}

func TestBuildNotificationBodyURLPresence(t *testing.T) {
	id := uuid.MustParse("b0000000-0000-4000-8000-000000000000")
	const base = "https://example.com"

	cases := []struct {
		timingMin int
		desc      string
	}{
		{1440, "あと1日"},
		{1439, "あと23時間"},
		{60, "あと1時間"},
		{59, "あと59分"},
		{0, "あと0分"},
		{-5, "あと-5分"},
	}

	for _, c := range cases {
		withURL := buildNotificationBody("件名", id, c.timingMin, base, "example.com")
		wantWithURL := "[期限] 件名（" + c.desc + "）\n" + base + "/events/" + id.String() + "?from=example.com"
		if withURL != wantWithURL {
			t.Errorf("timingMin=%d with URL: got %q, want %q", c.timingMin, withURL, wantWithURL)
		}

		withoutURL := buildNotificationBody("件名", id, c.timingMin, "", "example.com")
		wantWithoutURL := "[期限] 件名（" + c.desc + "）"
		if withoutURL != wantWithoutURL {
			t.Errorf("timingMin=%d without URL: got %q, want %q", c.timingMin, withoutURL, wantWithoutURL)
		}

		if len(withURL) > 0 && withURL[len(withURL)-1] == '\n' {
			t.Errorf("timingMin=%d: body must not have trailing newline, got %q", c.timingMin, withURL)
		}
		if len(withoutURL) > 0 && withoutURL[len(withoutURL)-1] == '\n' {
			t.Errorf("timingMin=%d: body must not have trailing newline, got %q", c.timingMin, withoutURL)
		}
	}
}

func newTestScheduler(interval time.Duration) *NotificationScheduler {
	return &NotificationScheduler{
		interval:   interval,
		retry:      make(map[string]*retryState),
		suppressed: make(map[string]bool),
	}
}

func TestAttemptBackoffAndGiveUp(t *testing.T) {
	ns := newTestScheduler(time.Minute)
	key := "r:evt:0"
	now := time.Now()

	if !ns.canAttempt(key, now) {
		t.Fatalf("fresh key should be attemptable")
	}

	for i := 1; i < maxNotificationAttempts; i++ {
		if ns.markFailure(key, now) {
			t.Fatalf("attempt %d should not give up yet", i)
		}
		if ns.canAttempt(key, now) {
			t.Fatalf("attempt %d should be in backoff immediately after failure", i)
		}
		if !ns.canAttempt(key, now.Add(time.Duration(i)*time.Minute+time.Second)) {
			t.Fatalf("attempt %d should be attemptable after backoff", i)
		}
	}

	if !ns.markFailure(key, now) {
		t.Fatalf("final attempt should give up")
	}
	if ns.canAttempt(key, now.Add(24*time.Hour)) {
		t.Fatalf("given-up key must never be attemptable")
	}
}

func TestSuppressBlocksAttempts(t *testing.T) {
	ns := newTestScheduler(time.Minute)
	ns.suppress("f:evt")
	if ns.canAttempt("f:evt", time.Now().Add(24*time.Hour)) {
		t.Fatalf("suppressed key must be blocked")
	}
}

func TestFinishClearsOrSuppresses(t *testing.T) {
	ns := newTestScheduler(time.Minute)
	key := "d:evt"
	now := time.Now()
	ns.markFailure(key, now)
	if ns.canAttempt(key, now) {
		t.Fatalf("expected backoff after failure")
	}

	ns.finish(key, func() error { return nil })
	if !ns.canAttempt(key, now) {
		t.Fatalf("successful finish should clear retry state")
	}

	ns.markFailure(key, now)
	ns.finish(key, func() error { return errBoom })
	if ns.canAttempt(key, time.Now().Add(24*time.Hour)) {
		t.Fatalf("persist failure should suppress further attempts")
	}
}

var errBoom = &testError{}

type testError struct{}

func (e *testError) Error() string { return "boom" }

func TestFinishInvokesPersist(t *testing.T) {
	ns := newTestScheduler(time.Minute)
	key := "d:evt"

	called := 0
	ns.finish(key, func() error { called++; return nil })
	if called != 1 {
		t.Fatalf("persist must be called exactly once on success, got %d", called)
	}
	if !ns.canAttempt(key, time.Now()) {
		t.Fatalf("successful finish should leave key attemptable")
	}

	called = 0
	ns.finish(key, func() error { called++; return errBoom })
	if called != 1 {
		t.Fatalf("persist must be called exactly once on failure, got %d", called)
	}
	if ns.canAttempt(key, time.Now().Add(24*time.Hour)) {
		t.Fatalf("persist failure must suppress further attempts")
	}
}

func TestFailPersistsOnlyOnGiveUp(t *testing.T) {
	ns := newTestScheduler(time.Minute)
	key := "r:evt:0"

	persistCalls := 0
	persist := func() error { persistCalls++; return nil }

	for i := 1; i < maxNotificationAttempts; i++ {
		ns.fail(key, persist)
	}
	if persistCalls != 0 {
		t.Fatalf("must not persist before give-up, got %d calls", persistCalls)
	}
	if !ns.canAttempt(key, time.Now().Add(24*time.Hour)) {
		t.Fatalf("before give-up the key should not be permanently blocked")
	}

	ns.fail(key, persist)
	if persistCalls != 1 {
		t.Fatalf("must persist exactly once on give-up, got %d calls", persistCalls)
	}
	if ns.canAttempt(key, time.Now().Add(24*time.Hour)) {
		t.Fatalf("given-up key must be blocked forever")
	}
}

func TestBackoffCappedAtMax(t *testing.T) {
	ns := newTestScheduler(time.Hour)
	key := "r:evt:1"
	now := time.Now()

	ns.markFailure(key, now)
	if ns.canAttempt(key, now.Add(29*time.Minute)) {
		t.Fatalf("should still be in backoff before the cap")
	}
	if !ns.canAttempt(key, now.Add(31*time.Minute)) {
		t.Fatalf("should be attemptable after the capped backoff")
	}
}

func TestReminderActionFor(t *testing.T) {
	deadline := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	grace := 5 * time.Minute
	notifyAt := deadline.Add(-60 * time.Minute) // 13:00
	cases := []struct {
		name     string
		now      time.Time
		timing   int
		notified bool
		want     reminderAction
	}{
		{"already notified", notifyAt, 60, true, reminderSkip},
		{"before due", deadline.Add(-90 * time.Minute), 60, false, reminderSkip},
		{"exactly due", notifyAt, 60, false, reminderSend},
		{"within grace", notifyAt.Add(grace), 60, false, reminderSend},
		{"just beyond grace", notifyAt.Add(grace + time.Nanosecond), 60, false, reminderMarkOnly},
		{"at deadline", deadline, 60, false, reminderSkip},
		{"after deadline", deadline.Add(time.Minute), 60, false, reminderSkip},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := reminderActionFor(c.now, deadline, c.timing, c.notified, grace); got != c.want {
				t.Errorf("reminderActionFor = %v, want %v", got, c.want)
			}
		})
	}
}

func TestFinalizedDateIndex(t *testing.T) {
	dates := []string{"2026-12-01", "2026-12-02", "2026-12-03"}
	local := time.Date(2026, 12, 2, 23, 59, 59, 0, time.Local)
	if got := finalizedDateIndex(dates, local); got != 1 {
		t.Errorf("local finalized index = %d, want 1", got)
	}
	if got := finalizedDateIndex(dates, local.UTC()); got != 1 {
		t.Errorf("utc-equivalent finalized index = %d, want 1", got)
	}
	if got := finalizedDateIndex(dates, time.Date(2026, 12, 9, 0, 0, 0, 0, time.Local)); got != -1 {
		t.Errorf("missing date index = %d, want -1", got)
	}
}

func TestBuildPostponedNotificationBody(t *testing.T) {
	id := uuid.MustParse("40000000-0000-4000-8000-000000000000")
	withURL := buildPostponedNotificationBody("新年会", id, "https://example.com", "fedi.example")
	want := "[延期] 新年会\nイベントが延期になりました。詳細をご確認ください。\nhttps://example.com/events/" + id.String() + "?from=fedi.example"
	if withURL != want {
		t.Errorf("postponed body = %q, want %q", withURL, want)
	}
	withoutURL := buildPostponedNotificationBody("新年会", id, "", "fedi.example")
	if withoutURL != "[延期] 新年会\nイベントが延期になりました。詳細をご確認ください。" {
		t.Errorf("postponed body without URL = %q", withoutURL)
	}
	invalidHost := buildPostponedNotificationBody("新年会", id, "https://example.com", "bad host/path")
	if invalidHost != "[延期] 新年会\nイベントが延期になりました。詳細をご確認ください。\nhttps://example.com/events/"+id.String() {
		t.Errorf("postponed body with invalid host = %q", invalidHost)
	}
}

func TestBuildFinalizeNotificationBodiesIncludeDate(t *testing.T) {
	id := uuid.MustParse("10000000-0000-4000-8000-000000000000")
	finalized := time.Date(2026, 12, 31, 23, 59, 59, 0, time.Local)

	attending := buildFinalizeAttendingBody("新年会", id, finalized, "https://example.com", "example.com")
	if !strings.Contains(attending, "2026年12月31日") {
		t.Errorf("attending body missing localized date: %q", attending)
	}
	if !strings.Contains(attending, "あなたは「参加」で登録されました") {
		t.Errorf("attending body missing participation message: %q", attending)
	}
	if !strings.Contains(attending, "https://example.com/events/"+id.String()+"?from=example.com") {
		t.Errorf("attending body missing event link: %q", attending)
	}

	maybe := buildFinalizeMaybeBody("新年会", id, finalized, "https://example.com", "example.com")
	if !strings.Contains(maybe, "2026年12月31日") {
		t.Errorf("maybe body missing localized date: %q", maybe)
	}
	if !strings.Contains(maybe, "「参加」を押してください") {
		t.Errorf("maybe body missing call to action: %q", maybe)
	}
	if !strings.Contains(maybe, "https://example.com/events/"+id.String()+"?from=example.com") {
		t.Errorf("maybe body missing event link: %q", maybe)
	}
}

func TestEventLinkIncludesNormalizedRecipientHost(t *testing.T) {
	id := uuid.MustParse("10000000-0000-4000-8000-000000000000")
	cases := []struct {
		base string
		host string
		want string
	}{
		{"https://example.com", "Example.COM", "\nhttps://example.com/events/" + id.String() + "?from=example.com"},
		{"https://example.com/", "localhost:3000", "\nhttps://example.com/events/" + id.String() + "?from=localhost%3A3000"},
		{"https://example.com", "https://fedi.example/", "\nhttps://example.com/events/" + id.String() + "?from=fedi.example"},
	}
	for _, c := range cases {
		if got := eventLink(c.base, id, c.host); got != c.want {
			t.Errorf("eventLink(%q, %q) = %q, want %q", c.base, c.host, got, c.want)
		}
	}
}

func TestEventLinkOmitsInvalidRecipientHost(t *testing.T) {
	id := uuid.MustParse("20000000-0000-4000-8000-000000000000")
	want := "\nhttps://example.com/events/" + id.String()
	for _, host := range []string{"", " ", "user@example.com", "example.com/path", "example .com", "javascript:alert(1)"} {
		if got := eventLink("https://example.com", id, host); got != want {
			t.Errorf("eventLink invalid host %q = %q, want %q", host, got, want)
		}
	}
	if got := eventLink("", id, "example.com"); got != "" {
		t.Errorf("empty base link = %q, want empty", got)
	}
}

func TestNotificationBodiesIncludeRecipientHost(t *testing.T) {
	id := uuid.MustParse("30000000-0000-4000-8000-000000000000")
	finalized := time.Date(2026, 12, 31, 22, 0, 0, 0, time.Local)
	link := "https://schedule.example/events/" + id.String() + "?from=my-instance.example"
	bodies := map[string]string{
		"decision":  buildDecisionNotificationBody("イベント", id, "https://schedule.example", "my-instance.example"),
		"attending": buildFinalizeAttendingBody("イベント", id, finalized, "https://schedule.example", "my-instance.example"),
		"maybe":     buildFinalizeMaybeBody("イベント", id, finalized, "https://schedule.example", "my-instance.example"),
		"eventday":  buildEventDayNotificationBody("イベント", id, "https://schedule.example", "my-instance.example"),
	}
	for name, body := range bodies {
		if !strings.Contains(body, link) {
			t.Errorf("%s body missing recipient link: %q", name, body)
		}
	}
}
