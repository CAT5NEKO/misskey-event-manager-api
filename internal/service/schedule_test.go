package service

import (
	"errors"
	"reflect"
	"testing"

	"miSchedule/internal/model"
)

func TestValidMark(t *testing.T) {
	for _, m := range []string{model.MarkYes, model.MarkMaybe, model.MarkNo, ""} {
		if !validMark(m) {
			t.Errorf("validMark(%q) = false, want true", m)
		}
	}
	for _, m := range []string{"O", "x ", "yes", "1", " "} {
		if validMark(m) {
			t.Errorf("validMark(%q) = true, want false", m)
		}
	}
}

func TestMarkScore(t *testing.T) {
	cases := []struct {
		mark string
		want float64
	}{
		{model.MarkYes, 1},
		{model.MarkMaybe, 0.5},
		{model.MarkNo, 0},
		{"", 0},
		{"zzz", 0},
	}
	for _, c := range cases {
		if got := markScore(c.mark); got != c.want {
			t.Errorf("markScore(%q) = %v, want %v", c.mark, got, c.want)
		}
	}
}

func TestNormalizeCandidateDates(t *testing.T) {
	cases := []struct {
		name    string
		in      []string
		want    []string
		wantErr bool
	}{
		{"single", []string{"2026-12-03"}, []string{"2026-12-03"}, false},
		{"preserves input order", []string{"2026-12-05", "2026-12-03"}, []string{"2026-12-05", "2026-12-03"}, false},
		{"rejects duplicates", []string{"2026-12-03", "2026-12-03"}, nil, true},
		{"empty rejected", []string{}, nil, true},
		{"over seven rejected", []string{"2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-05", "2026-12-06", "2026-12-07", "2026-12-08"}, nil, true},
		{"invalid format", []string{"12/03/2026"}, nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := normalizeCandidateDates(c.in)
			if c.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (out=%v)", got)
				}
				if !errors.Is(err, ErrInvalidInput) {
					t.Errorf("error is not ErrInvalidInput: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestNormalizeMarks(t *testing.T) {
	got, err := normalizeMarks(nil, 3)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"", "", ""}) {
		t.Errorf("nil marks = %v, want all empty", got)
	}

	got, err = normalizeMarks([]string{"o", "t", "x"}, 3)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"o", "t", "x"}) {
		t.Errorf("marks = %v", got)
	}

	if _, err := normalizeMarks([]string{"o"}, 3); err == nil {
		t.Errorf("expected length mismatch error")
	}
	if _, err := normalizeMarks([]string{"o", "t", "bad"}, 3); err == nil {
		t.Errorf("expected invalid mark error")
	}
}

func TestBestDates(t *testing.T) {
	cases := []struct {
		name       string
		candidates []string
		marks      [][]string
		want       []string
	}{
		{
			name:       "highest score wins",
			candidates: []string{"2026-12-01", "2026-12-02"},
			marks:      [][]string{{"o", "t"}, {"x", "o"}},
			want:       []string{"2026-12-02"},
		},
		{
			name:       "tie highlights multiple",
			candidates: []string{"2026-12-01", "2026-12-02"},
			marks:      [][]string{{"o", "o"}},
			want:       []string{"2026-12-01", "2026-12-02"},
		},
		{
			name:       "all zero returns nil",
			candidates: []string{"2026-12-01", "2026-12-02"},
			marks:      [][]string{{"x", ""}},
			want:       nil,
		},
		{
			name:       "empty marks",
			candidates: []string{"2026-12-01"},
			marks:      [][]string{},
			want:       nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := bestDates(c.candidates, c.marks)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("bestDates = %v, want %v", got, c.want)
			}
		})
	}
}

func TestCandidateDateIndex(t *testing.T) {
	dates := []string{"2026-12-01", "2026-12-02", "2026-12-03"}
	if got := candidateDateIndex(dates, "2026-12-02"); got != 1 {
		t.Errorf("index = %d, want 1", got)
	}
	if got := candidateDateIndex(dates, "2026-12-09"); got != -1 {
		t.Errorf("index = %d, want -1", got)
	}
}
