package service

import (
	"testing"
	"time"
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
