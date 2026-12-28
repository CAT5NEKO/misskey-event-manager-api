package service

import (
	"errors"
	"testing"
	"time"

	"miSchedule/internal/model"
)

func TestSameMinuteTime(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	withSeconds := base.Add(30 * time.Second)
	nextMinute := base.Add(time.Minute)

	cases := []struct {
		name string
		a    *time.Time
		b    *time.Time
		want bool
	}{
		{"both nil", nil, nil, true},
		{"one nil", &base, nil, false},
		{"same minute, different seconds", &base, &withSeconds, true},
		{"different minute", &base, &nextMinute, false},
		{"same instant", &base, &base, true},
	}
	for _, c := range cases {
		if got := sameMinuteTime(c.a, c.b); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestEqualInts(t *testing.T) {
	if !equalInts([]int{60, 1440}, []int{60, 1440}) {
		t.Errorf("expected equal")
	}
	if equalInts([]int{60, 1440}, []int{1440, 60}) {
		t.Errorf("order matters")
	}
	if equalInts([]int{60}, []int{60, 1440}) {
		t.Errorf("length matters")
	}
	if !equalInts(nil, []int{}) {
		t.Errorf("nil and empty are equal")
	}
}

func TestEqualIntsEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		a    []int
		b    []int
		want bool
	}{
		{"both nil", nil, nil, true},
		{"both empty", []int{}, []int{}, true},
		{"one nil one empty", nil, []int{}, true},
		{"single differing value", []int{5}, []int{6}, false},
		{"different length non-empty", []int{1, 2, 3}, []int{1, 2}, false},
		{"different last value", []int{1, 2, 3}, []int{1, 2, 4}, false},
		{"negative values equal", []int{-1, -2}, []int{-1, -2}, true},
	}
	for _, c := range cases {
		if got := equalInts(c.a, c.b); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSameMinuteTimeEdgeCases(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	withSeconds := base.Add(59 * time.Second)
	otherZone := base.In(time.FixedZone("JST", 9*60*60))

	cases := []struct {
		name string
		a    *time.Time
		b    *time.Time
		want bool
	}{
		{"nil first", nil, &base, false},
		{"nil and empty instant", nil, &time.Time{}, false},
		{"different seconds same minute", &base, &withSeconds, true},
		{"same instant different zone", &base, &otherZone, true},
	}
	for _, c := range cases {
		if got := sameMinuteTime(c.a, c.b); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestNormalizeTimings(t *testing.T) {
	cases := []struct {
		name    string
		in      []int
		want    []int
		wantErr bool
	}{
		{name: "nil input", in: nil, want: []int{}},
		{name: "empty input", in: []int{}, want: []int{}},
		{name: "preserves single value", in: []int{60}, want: []int{60}},
		{name: "dedupe preserves first occurrence order", in: []int{60, 1440, 60, 30, 1440, 30}, want: []int{60, 1440, 30}},
		{name: "accepts exactly max", in: []int{maxTimingMinutes}, want: []int{maxTimingMinutes}},
		{name: "rejects zero", in: []int{60, 0}, wantErr: true},
		{name: "rejects negative", in: []int{-1}, wantErr: true},
		{name: "rejects above max", in: []int{maxTimingMinutes + 1}, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := normalizeTimings(c.in)
			if c.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (out=%v)", got)
				}
				if !errors.Is(err, ErrInvalidInput) {
					t.Errorf("errors.Is(err, ErrInvalidInput) = false, err = %v", err)
				}
				var ve *ValidationError
				if !errors.As(err, &ve) {
					t.Errorf("error is not *ValidationError, got %T", err)
				}
				if got != nil {
					t.Errorf("expected nil output on error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got == nil {
				t.Fatalf("expected non-nil output, got nil")
			}
			if !equalInts(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func timeArraysEqual(a, b model.TimeArray) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Equal(b[i]) {
			return false
		}
	}
	return true
}

func TestRemapNotified(t *testing.T) {
	t1 := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)
	zero := time.Time{}

	cases := []struct {
		name            string
		oldTiming       []int
		oldNotified     model.TimeArray
		newTiming       []int
		want            model.TimeArray
		wantNonNilEmpty bool
	}{
		{
			name:        "reorder preserves markers per value",
			oldTiming:   []int{60, 1440},
			oldNotified: model.TimeArray{t1, t2},
			newTiming:   []int{1440, 60},
			want:        model.TimeArray{t2, t1},
		},
		{
			name:        "adding new timing leaves its slot zero",
			oldTiming:   []int{60},
			oldNotified: model.TimeArray{t1},
			newTiming:   []int{60, 1440},
			want:        model.TimeArray{t1, zero},
		},
		{
			name:        "removing timing drops its marker",
			oldTiming:   []int{60, 1440},
			oldNotified: model.TimeArray{t1, t2},
			newTiming:   []int{1440},
			want:        model.TimeArray{t2},
		},
		{
			name:        "nil prior notified yields all zero output",
			oldTiming:   []int{60, 1440},
			oldNotified: nil,
			newTiming:   []int{60, 1440},
			want:        model.TimeArray{zero, zero},
		},
		{
			name:        "old notified shorter than old timing yields zero",
			oldTiming:   []int{60, 1440},
			oldNotified: model.TimeArray{t1},
			newTiming:   []int{60, 1440},
			want:        model.TimeArray{t1, zero},
		},
		{
			name:            "empty new timing yields empty output",
			oldTiming:       []int{60},
			oldNotified:     model.TimeArray{t1},
			newTiming:       []int{},
			want:            model.TimeArray{},
			wantNonNilEmpty: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := remapNotified(c.oldTiming, c.oldNotified, c.newTiming)
			if c.wantNonNilEmpty && got == nil {
				t.Fatalf("got nil, want non-nil empty slice")
			}
			if len(got) != len(c.newTiming) {
				t.Fatalf("length = %d, want %d", len(got), len(c.newTiming))
			}
			if !timeArraysEqual(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestValidEventStatus(t *testing.T) {
	cases := []struct {
		status string
		want   bool
	}{
		{model.EventStatusActive, true},
		{model.EventStatusCancelled, true},
		{model.EventStatusCompleted, true},
		{model.EventStatusPostponed, true},
		{"", false},
		{"other", false},
		{"ACTIVE", false},
	}
	for _, c := range cases {
		if got := validEventStatus(c.status); got != c.want {
			t.Errorf("validEventStatus(%q) = %v, want %v", c.status, got, c.want)
		}
	}
}

func TestValidParticipantStatus(t *testing.T) {
	cases := []struct {
		status string
		want   bool
	}{
		{model.ParticipantStatusAttending, true},
		{model.ParticipantStatusDeclined, true},
		{model.ParticipantStatusPending, true},
		{"", false},
		{"other", false},
		{"ATTENDING", false},
	}
	for _, c := range cases {
		if got := validParticipantStatus(c.status); got != c.want {
			t.Errorf("validParticipantStatus(%q) = %v, want %v", c.status, got, c.want)
		}
	}
}

func TestValidationError(t *testing.T) {
	const msg = "invalid value"
	err := &ValidationError{Message: msg}

	if got := err.Error(); got != msg {
		t.Errorf("Error() = %q, want %q", got, msg)
	}
	if !errors.Is(err, ErrInvalidInput) {
		t.Errorf("errors.Is(err, ErrInvalidInput) = false")
	}

	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("errors.As to *ValidationError = false")
	}
	if ve.Message != msg {
		t.Errorf("errors.As message = %q, want %q", ve.Message, msg)
	}

	if errors.Is(err, ErrEventNotFound) {
		t.Errorf("validation error should not match ErrEventNotFound")
	}
}

func TestValidScheduleMode(t *testing.T) {
	cases := []struct {
		mode string
		want bool
	}{
		{model.EventScheduleModeNormal, true},
		{model.EventScheduleModeAmbiguous, true},
		{"", false},
		{"Normal", false},
		{"ambig", false},
	}
	for _, c := range cases {
		if got := validScheduleMode(c.mode); got != c.want {
			t.Errorf("validScheduleMode(%q) = %v, want %v", c.mode, got, c.want)
		}
	}
}
