package notifier

import (
	"testing"
	"time"

	"miSchedule/internal/model"

	"github.com/google/uuid"
)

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
		got := buildNotificationBody("テスト", id, c.timingMin, "")
		want := "[期限] テスト（" + c.want + "）"
		if got != want {
			t.Errorf("timingMin=%d: got %q, want %q", c.timingMin, got, want)
		}
	}
}

func TestBuildNotificationBodyWithURL(t *testing.T) {
	id := uuid.MustParse("20000000-0000-4000-8000-000000000000")
	got := buildNotificationBody("テストスケジュール", id, 1440, "https://example.com")
	want := "[期限] テストスケジュール（あと1日）\nhttps://example.com/events/20000000-0000-4000-8000-000000000000"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestBuildNotificationBodyWithoutURL(t *testing.T) {
	id := uuid.MustParse("30000000-0000-4000-8000-000000000000")
	got := buildNotificationBody("テスト", id, 180, "")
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
		// deadline = now+90s, timing 1min -> notifyAt = now+30s
		events := []model.Event{mkEvent(now.Add(90*time.Second), []int{1}, nil)}
		want := 30 * time.Second
		if got := nextNotifyDelay(events, interval, now); got != want {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("ignores past and far-future timings, caps at interval", func(t *testing.T) {
		events := []model.Event{
			mkEvent(now.Add(24*time.Hour), []int{1440, 180}, nil), // notifyAt = now / now+21h
		}
		if got := nextNotifyDelay(events, interval, now); got != interval {
			t.Errorf("got %v, want fallback interval %v", got, interval)
		}
	})

	t.Run("takes the nearest due among multiple events", func(t *testing.T) {
		events := []model.Event{
			mkEvent(now.Add(24*time.Hour), []int{180}, nil), // notifyAt = now+21h
			mkEvent(now.Add(3*time.Minute), []int{2}, nil),  // notifyAt = now+60s
			mkEvent(now.Add(4*time.Minute), []int{3}, nil),  // notifyAt = now+60s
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
		events := []model.Event{mkEvent(deadline, []int{1}, nil)} // notifyAt = now+30s
		if got := nextNotifyDelay(events, interval, now); got < time.Second || got > 30*time.Second {
			t.Errorf("got %v, want in [1s, 30s]", got)
		}
	})

	t.Run("already-due timing falls back to interval", func(t *testing.T) {
		deadline := now.Add(30 * time.Second)
		events := []model.Event{mkEvent(deadline, []int{1}, nil)} // notifyAt = now-30s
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
		// notifyAt == deadline == now+10m, farther than interval -> capped.
		events := []model.Event{mkEvent(now.Add(10 * time.Minute))}
		if got := nextNotifyDelay(events, interval, now); got != interval {
			t.Errorf("got %v, want capped interval %v", got, interval)
		}
	})

	t.Run("future deadline inside interval wakes precisely", func(t *testing.T) {
		// notifyAt == deadline == now+45s, inside interval -> exact delay.
		events := []model.Event{mkEvent(now.Add(45 * time.Second))}
		if got := nextNotifyDelay(events, interval, now); got != 45*time.Second {
			t.Errorf("got %v, want %v", got, 45*time.Second)
		}
	})

	t.Run("past deadline falls back to interval", func(t *testing.T) {
		// notifyAt == deadline == now-10m, already due -> fallback.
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
		// deadline now+2m, timing -1m -> notifyAt now+3m, inside interval -> exact 3m.
		longInterval := 5 * time.Minute
		neg := []model.Event{mkEvent(now.Add(2*time.Minute), -1)}
		if got := nextNotifyDelay(neg, longInterval, now); got != 3*time.Minute {
			t.Errorf("negative timing: got %v, want %v", got, 3*time.Minute)
		}

		// Same deadline with timing 0 -> notifyAt now+2m, proving negative shifts later.
		zero := []model.Event{mkEvent(now.Add(2*time.Minute), 0)}
		if got := nextNotifyDelay(zero, longInterval, now); got != 2*time.Minute {
			t.Errorf("zero timing: got %v, want %v", got, 2*time.Minute)
		}
	})

	t.Run("inside interval uses notifyAt after deadline", func(t *testing.T) {
		// deadline now+10m, timing -9m -> notifyAt now+19m; use interval 20m.
		longInterval := 20 * time.Minute
		events := []model.Event{mkEvent(now.Add(10*time.Minute), -9)}
		want := 19 * time.Minute
		if got := nextNotifyDelay(events, longInterval, now); got != want {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("zero timing would have been later than negative timing", func(t *testing.T) {
		// Sanity: timing 0 -> notifyAt now+10m; timing -5 -> now+15m.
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
		mkEvent(now.Add(10 * time.Second)), // nearest future inside interval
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
		if got := buildNotificationBody("タイトル", id, c.timingMin, ""); got != want {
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
		withURL := buildNotificationBody("件名", id, c.timingMin, base)
		wantWithURL := "[期限] 件名（" + c.desc + "）\n" + base + "/events/" + id.String()
		if withURL != wantWithURL {
			t.Errorf("timingMin=%d with URL: got %q, want %q", c.timingMin, withURL, wantWithURL)
		}

		withoutURL := buildNotificationBody("件名", id, c.timingMin, "")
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
