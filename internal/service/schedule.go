package service

import (
	"fmt"
	"time"

	"miSchedule/internal/model"
)

var nowFunc = time.Now

const maxCandidateDates = 31

func validMark(m string) bool {
	switch m {
	case model.MarkYes, model.MarkMaybe, model.MarkNo, "":
		return true
	}
	return false
}

func markScore(m string) float64 {
	switch m {
	case model.MarkYes:
		return 1
	case model.MarkMaybe:
		return 0.5
	default:
		return 0
	}
}

func validCandidateDate(s string) bool {
	if len(s) != 10 {
		return false
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

func normalizeCandidateDates(dates []string) ([]string, error) {
	if len(dates) < 1 || len(dates) > maxCandidateDates {
		return nil, &ValidationError{Message: fmt.Sprintf("候補日は1〜%d日で指定してください", maxCandidateDates)}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(dates))
	for _, d := range dates {
		if !validCandidateDate(d) {
			return nil, &ValidationError{Message: "候補日の形式が不正です"}
		}
		if seen[d] {
			return nil, &ValidationError{Message: "候補日が重複しています"}
		}
		seen[d] = true
		out = append(out, d)
	}
	return out, nil
}

func earliestCandidateDate(dates []string) (string, bool) {
	if len(dates) == 0 {
		return "", false
	}
	earliest := dates[0]
	for _, d := range dates[1:] {
		if d < earliest {
			earliest = d
		}
	}
	return earliest, true
}

func normalizeMarks(marks []string, n int) ([]string, error) {
	out := make([]string, n)
	if marks == nil {
		return out, nil
	}
	if len(marks) != n {
		return nil, &ValidationError{Message: "回答の長さが候補日と一致しません"}
	}
	for i, m := range marks {
		if !validMark(m) {
			return nil, &ValidationError{Message: "回答の値が不正です"}
		}
		out[i] = m
	}
	return out, nil
}

func allCandidateDatesFuture(dates []string) bool {
	today := nowFunc().Format("2006-01-02")
	for _, d := range dates {
		if d <= today {
			return false
		}
	}
	return true
}

func candidateDateIndex(dates []string, target string) int {
	for i, d := range dates {
		if d == target {
			return i
		}
	}
	return -1
}

func bestDates(candidateDates []string, marksList [][]string) []string {
	if len(candidateDates) == 0 {
		return nil
	}
	n := len(candidateDates)
	scores := make([]float64, n)
	for _, marks := range marksList {
		for i := 0; i < n && i < len(marks); i++ {
			scores[i] += markScore(marks[i])
		}
	}
	max := 0.0
	for _, s := range scores {
		if s > max {
			max = s
		}
	}
	if max <= 0 {
		return nil
	}
	out := make([]string, 0)
	for i, s := range scores {
		if s == max {
			out = append(out, candidateDates[i])
		}
	}
	return out
}
