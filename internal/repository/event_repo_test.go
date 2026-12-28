package repository

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"miSchedule/internal/model"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type eventListCase struct {
	filterStatus  string
	filter        string
	participating bool
}

func allEventListCases() []eventListCase {
	statuses := []string{"", "active", "cancelled"}
	filters := []string{"", "active", "upcoming", "recruiting", "confirmed", "needs_finalize", "past"}
	cases := make([]eventListCase, 0, 2*len(statuses)*len(filters))
	for _, participating := range []bool{true, false} {
		for _, status := range statuses {
			for _, filter := range filters {
				cases = append(cases, eventListCase{
					filterStatus:  status,
					filter:        filter,
					participating: participating,
				})
			}
		}
	}
	return cases
}

func testUserID() uuid.UUID {
	return uuid.MustParse("11111111-1111-1111-1111-111111111111")
}

func TestBuildEventListQueryUsesNamedParameters(t *testing.T) {
	userID := testUserID()
	const limit, offset = 25, 50
	for _, c := range allEventListCases() {
		c := c
		t.Run(c.filterStatus+"/"+c.filter, func(t *testing.T) {
			q := buildEventListQuery(c.filterStatus, c.filter, userID, c.participating, limit, offset)
			if q.countSQL == "" || q.querySQL == "" {
				t.Fatal("query must not be empty")
			}
			if strings.Contains(q.countSQL, "$") || strings.Contains(q.querySQL, "$") {
				t.Errorf("queries must use named parameters, got count=%s query=%s", q.countSQL, q.querySQL)
			}
			if !strings.Contains(q.countSQL, ":limit") && strings.Contains(q.querySQL, ":limit") {
				if q.args["limit"] != limit {
					t.Errorf("limit arg = %v, want %d", q.args["limit"], limit)
				}
				if q.args["offset"] != offset {
					t.Errorf("offset arg = %v, want %d", q.args["offset"], offset)
				}
			}
			if q.args["user_id"] != userID || q.args["creator_id"] != userID {
				t.Errorf("user args = %v %v, want %v", q.args["user_id"], q.args["creator_id"], userID)
			}
			if c.filter == "" && c.filterStatus != "" {
				if q.args["status"] != c.filterStatus {
					t.Errorf("status arg = %v, want %q", q.args["status"], c.filterStatus)
				}
				if !strings.Contains(q.querySQL, ":status") {
					t.Errorf("query missing :status: %s", q.querySQL)
				}
			} else if _, ok := q.args["status"]; ok {
				t.Errorf("status arg must not be set for filter %q", c.filter)
			}
			if c.filter == "needs_finalize" && !strings.Contains(q.querySQL, ":creator_id") {
				t.Errorf("needs_finalize missing :creator_id: %s", q.querySQL)
			}
			if c.participating {
				if !strings.Contains(q.querySQL, "INNER JOIN event_participants ep") {
					t.Errorf("participating query missing join: %s", q.querySQL)
				}
			} else {
				if strings.Contains(q.querySQL, "INNER JOIN event_participants") {
					t.Errorf("non-participating query must not join participants: %s", q.querySQL)
				}
				if !strings.Contains(q.querySQL, "e.link_only = FALSE OR e.creator_id = :user_id") {
					t.Errorf("non-participating query missing link_only guard: %s", q.querySQL)
				}
			}
		})
	}
}

func TestEventListFilterSQL(t *testing.T) {
	aliasedFragments := []string{
		"CASE WHEN e.schedule_mode = 'ambiguous' AND e.finalized_at IS NULL THEN NULL",
		"WHEN e.schedule_mode = 'ambiguous' AND e.finalized_at IS NOT NULL THEN e.event_date",
		"ELSE COALESCE(e.event_date, e.deadline) END",
	}

	for _, filter := range []string{"active", "upcoming"} {
		t.Run(filter, func(t *testing.T) {
			got := eventListFilterSQL(filter)
			required := append([]string{
				"e.status = 'active'",
				"IS NULL OR",
				"> NOW()",
			}, aliasedFragments...)
			for _, frag := range required {
				if !strings.Contains(got, frag) {
					t.Errorf("%s filter missing %q; got %q", filter, frag, got)
				}
			}
			if strings.Contains(got, "<= NOW()") {
				t.Errorf("%s filter must use '> NOW()', got %q", filter, got)
			}
		})
	}

	t.Run("recruiting", func(t *testing.T) {
		got := eventListFilterSQL("recruiting")
		for _, frag := range []string{
			"e.status = 'active'",
			"e.schedule_mode = 'ambiguous'",
			"e.finalized_at IS NULL",
			"e.deadline IS NULL OR e.deadline > NOW()",
			"e.event_date IS NULL OR e.event_date > NOW()",
		} {
			if !strings.Contains(got, frag) {
				t.Errorf("recruiting filter missing %q; got %q", frag, got)
			}
		}
	})

	t.Run("confirmed", func(t *testing.T) {
		got := eventListFilterSQL("confirmed")
		for _, frag := range []string{
			"e.status = 'active'",
			"e.finalized_at IS NOT NULL",
			"e.event_date IS NOT NULL AND e.event_date > NOW()",
			"e.deadline IS NOT NULL AND e.deadline <= NOW()",
		} {
			if !strings.Contains(got, frag) {
				t.Errorf("confirmed filter missing %q; got %q", frag, got)
			}
		}
	})

	t.Run("needs_finalize", func(t *testing.T) {
		got := eventListFilterSQL("needs_finalize")
		for _, frag := range []string{
			"e.status = 'active'",
			"e.schedule_mode = 'ambiguous'",
			"e.finalized_at IS NULL",
			"e.deadline IS NOT NULL AND e.deadline <= NOW()",
			"e.creator_id = :creator_id",
		} {
			if !strings.Contains(got, frag) {
				t.Errorf("needs_finalize filter missing %q; got %q", frag, got)
			}
		}
	})

	t.Run("past", func(t *testing.T) {
		got := eventListFilterSQL("past")
		required := append([]string{
			"e.status IN ('completed', 'cancelled', 'postponed')",
			"e.status = 'active'",
			"IS NOT NULL",
			"<= NOW()",
		}, aliasedFragments...)
		for _, frag := range required {
			if !strings.Contains(got, frag) {
				t.Errorf("past filter missing %q; got %q", frag, got)
			}
		}
	})

	for _, f := range []string{"unknown", ""} {
		if got := eventListFilterSQL(f); got != "" {
			t.Errorf("eventListFilterSQL(%q) = %q, want empty", f, got)
		}
	}
}

func TestEventEffectiveExpiryConstant(t *testing.T) {
	if strings.Contains(eventEffectiveExpiry, "e.") {
		t.Errorf("unaliased expiry constant must not reference table alias e.: %q", eventEffectiveExpiry)
	}
	for _, frag := range []string{
		"CASE WHEN schedule_mode = 'ambiguous' AND finalized_at IS NULL THEN NULL",
		"WHEN schedule_mode = 'ambiguous' AND finalized_at IS NOT NULL THEN event_date",
		"ELSE COALESCE(event_date, deadline) END",
	} {
		if !strings.Contains(eventEffectiveExpiry, frag) {
			t.Errorf("unaliased expiry constant missing %q: %q", frag, eventEffectiveExpiry)
		}
	}
}

func TestEventRowToModelMapsAllFields(t *testing.T) {
	id := uuid.New()
	creatorID := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	eventDate := now.Add(48 * time.Hour)
	deadline := now.Add(24 * time.Hour)
	finalizedAt := now.Add(-time.Hour)
	decisionNotifiedAt := now.Add(-2 * time.Hour)
	finalizeNotifiedAt := now.Add(-3 * time.Hour)
	row := eventRow{
		ID:                 id,
		CreatorID:          creatorID,
		Title:              "title",
		Description:        strPtr("description"),
		Location:           strPtr("location"),
		Notes:              strPtr("notes"),
		ContactURL:         strPtr("https://discord.gg/test"),
		EventDate:          &eventDate,
		Deadline:           &deadline,
		NotificationTiming: pq.Int64Array{15, 90},
		NotifiedAt:         model.TimeArray{now.Add(-10 * time.Hour)},
		Status:             model.EventStatusActive,
		LinkOnly:           true,
		LoginRequired:      true,
		ScheduleMode:       model.EventScheduleModeAmbiguous,
		CandidateDates:     pq.StringArray{"2030-01-02", "2030-01-03"},
		FinalizedAt:        &finalizedAt,
		DecisionNotifiedAt: &decisionNotifiedAt,
		FinalizeNotifiedAt: &finalizeNotifiedAt,
		CreatedAt:          now.Add(-4 * time.Hour),
		UpdatedAt:          now.Add(-5 * time.Hour),
		HasOGPImage:        true,
	}
	got := row.toModel()
	if got.ID != id || got.CreatorID != creatorID || got.Title != "title" ||
		got.Description == nil || *got.Description != "description" ||
		got.Location == nil || *got.Location != "location" ||
		got.Notes == nil || *got.Notes != "notes" ||
		got.ContactURL == nil || *got.ContactURL != "https://discord.gg/test" ||
		got.EventDate == nil || !got.EventDate.Equal(eventDate) ||
		got.Deadline == nil || !got.Deadline.Equal(deadline) ||
		got.Status != model.EventStatusActive || !got.LinkOnly || !got.LoginRequired ||
		got.ScheduleMode != model.EventScheduleModeAmbiguous ||
		!reflect.DeepEqual(got.CandidateDates, pq.StringArray{"2030-01-02", "2030-01-03"}) ||
		got.FinalizedAt == nil || !got.FinalizedAt.Equal(finalizedAt) ||
		got.DecisionNotifiedAt == nil || !got.DecisionNotifiedAt.Equal(decisionNotifiedAt) ||
		got.FinalizeNotifiedAt == nil || !got.FinalizeNotifiedAt.Equal(finalizeNotifiedAt) ||
		!got.CreatedAt.Equal(row.CreatedAt) || !got.UpdatedAt.Equal(row.UpdatedAt) ||
		!got.HasOGPImage {
		t.Errorf("eventRow.toModel mismatch: %+v", got)
	}
	if !reflect.DeepEqual(got.NotificationTiming, []int{15, 90}) {
		t.Errorf("notification timing = %v, want [15 90]", got.NotificationTiming)
	}
	if len(got.NotifiedAt) != 1 || !got.NotifiedAt[0].Equal(row.NotifiedAt[0]) {
		t.Errorf("notified_at = %v", got.NotifiedAt)
	}
}

func strPtr(v string) *string {
	return &v
}
