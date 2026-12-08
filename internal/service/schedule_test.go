package service

import (
	"errors"
	"reflect"
	"testing"
	"time"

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
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	makeDates := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = base.AddDate(0, 0, i).Format("2006-01-02")
		}
		return out
	}
	maxDates := makeDates(maxCandidateDates)
	overMaxDates := makeDates(maxCandidateDates + 1)

	cases := []struct {
		name    string
		in      []string
		want    []string
		wantErr bool
	}{
		{"single", []string{"2026-12-03"}, []string{"2026-12-03"}, false},
		{"preserves input order", []string{"2026-12-05", "2026-12-03"}, []string{"2026-12-05", "2026-12-03"}, false},
		{"exactly seven accepted", []string{"2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-05", "2026-12-06", "2026-12-07"}, []string{"2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-05", "2026-12-06", "2026-12-07"}, false},
		{"non-contiguous dates accepted", []string{"2026-12-20", "2026-12-27", "2027-01-10"}, []string{"2026-12-20", "2026-12-27", "2027-01-10"}, false},
		{"exactly max accepted", maxDates, maxDates, false},
		{"rejects duplicates", []string{"2026-12-03", "2026-12-03"}, nil, true},
		{"empty rejected", []string{}, nil, true},
		{"over max rejected", overMaxDates, nil, true},
		{"invalid format", []string{"12/03/2026"}, nil, true},
		{"calendar-invalid date", []string{"2026-02-30"}, nil, true},
		{"wrong zero-padding", []string{"2026-1-1"}, nil, true},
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

	if got, err := normalizeMarks([]string{}, 0); err != nil || len(got) != 0 {
		t.Errorf("n=0: got %v err %v, want empty slice", got, err)
	}
	if _, err := normalizeMarks([]string{}, 2); err == nil {
		t.Errorf("non-nil empty with n>0 must be a length-mismatch error")
	}
	if _, err := normalizeMarks([]string{"o"}, 3); err == nil {
		t.Errorf("expected length mismatch error")
	}
	got, err = normalizeMarks([]string{"", "o", ""}, 3)
	if err != nil {
		t.Fatalf("unexpected error for valid list with empty marks: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"", "o", ""}) {
		t.Errorf("got %v, want explicit empty marks preserved", got)
	}
	if _, err := normalizeMarks([]string{"o", "bad", "x"}, 3); err == nil {
		t.Errorf("expected invalid marker at non-final index to error")
	}
}

func TestAllCandidateDatesFuture(t *testing.T) {
	orig := nowFunc
	defer func() { nowFunc = orig }()
	nowFunc = func() time.Time { return time.Date(2026, 12, 1, 23, 59, 59, 0, time.Local) }

	cases := []struct {
		name string
		in   []string
		want bool
	}{
		{"all future", []string{"2026-12-02", "2026-12-03"}, true},
		{"today is not future", []string{"2026-12-01"}, false},
		{"yesterday rejected", []string{"2026-11-30"}, false},
		{"mixed rejected", []string{"2026-12-02", "2026-11-30"}, false},
		{"empty is vacuously true", []string{}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := allCandidateDatesFuture(c.in); got != c.want {
				t.Errorf("allCandidateDatesFuture(%v) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

func TestAllCandidateDatesFutureMidnightBoundary(t *testing.T) {
	orig := nowFunc
	defer func() { nowFunc = orig }()
	nowFunc = func() time.Time { return time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local) }

	if allCandidateDatesFuture([]string{"2026-12-02"}) {
		t.Error("candidate equal to today at exact midnight must be rejected")
	}
	if !allCandidateDatesFuture([]string{"2026-12-03"}) {
		t.Error("candidate one day later must be accepted")
	}
}

func TestValidCandidateDate(t *testing.T) {
	for _, ok := range []string{"2026-12-01", "2026-02-28"} {
		if !validCandidateDate(ok) {
			t.Errorf("validCandidateDate(%q) = false, want true", ok)
		}
	}
	for _, bad := range []string{"2026-02-30", "2026-1-1", "2026/12/01", "", "2026-13-01"} {
		if validCandidateDate(bad) {
			t.Errorf("validCandidateDate(%q) = true, want false", bad)
		}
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
		{
			name:       "empty candidates returns nil",
			candidates: []string{},
			marks:      [][]string{{"o"}},
			want:       nil,
		},
		{
			name:       "short marks row counts only provided indices",
			candidates: []string{"2026-12-01", "2026-12-02"},
			marks:      [][]string{{"o"}},
			want:       []string{"2026-12-01"},
		},
		{
			name:       "maybe 0.5 loses to yes 1.0",
			candidates: []string{"2026-12-01", "2026-12-02"},
			marks:      [][]string{{"t", "o"}},
			want:       []string{"2026-12-02"},
		},
		{
			name:       "mixed no and unset with a positive winner",
			candidates: []string{"2026-12-01", "2026-12-02"},
			marks:      [][]string{{"x", ""}, {"", "o"}},
			want:       []string{"2026-12-02"},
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
	cases := []struct {
		target string
		want   int
	}{
		{"2026-12-01", 0},
		{"2026-12-02", 1},
		{"2026-12-03", 2},
		{"2026-12-09", -1},
	}
	for _, c := range cases {
		if got := candidateDateIndex(dates, c.target); got != c.want {
			t.Errorf("candidateDateIndex(%q) = %d, want %d", c.target, got, c.want)
		}
	}
	if got := candidateDateIndex(nil, "2026-12-01"); got != -1 {
		t.Errorf("empty dates index = %d, want -1", got)
	}
}

func TestEarliestCandidateDate(t *testing.T) {
	cases := []struct {
		in   []string
		want string
		ok   bool
	}{
		{[]string{"2026-12-20", "2027-01-10", "2026-12-27"}, "2026-12-20", true},
		{[]string{"2027-01-10"}, "2027-01-10", true},
		{nil, "", false},
		{[]string{}, "", false},
	}
	for _, c := range cases {
		got, ok := earliestCandidateDate(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("earliestCandidateDate(%v) = (%q, %v), want (%q, %v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestRemapMarks(t *testing.T) {
	oldDates := []string{"2026-12-20", "2026-12-27", "2027-01-10"}
	oldMarks := []string{"o", "x", "t"}
	cases := []struct {
		name     string
		newDates []string
		want     []string
	}{
		{"keep and remove", []string{"2026-12-20", "2027-01-10"}, []string{"o", "t"}},
		{"add and reorder", []string{"2027-01-10", "2026-12-20", "2027-01-17"}, []string{"t", "o", ""}},
		{"all removed", []string{"2027-02-01"}, []string{""}},
		{"same", oldDates, []string{"o", "x", "t"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := model.RemapMarks(oldDates, oldMarks, c.newDates)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("RemapMarks = %v, want %v", got, c.want)
			}
		})
	}

	if got := model.RemapMarks(nil, nil, []string{"2026-12-20"}); !reflect.DeepEqual(got, []string{""}) {
		t.Errorf("empty old marks = %v, want [\"\"]", got)
	}
	if got := model.RemapMarks(oldDates, []string{"o"}, oldDates); !reflect.DeepEqual(got, []string{"o", "", ""}) {
		t.Errorf("short old marks = %v, want [o \"\" \"\"]", got)
	}
}
