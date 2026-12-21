package model

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestUpdateEventInputPresence(t *testing.T) {
	var in UpdateEventInput
	if err := json.Unmarshal([]byte(`{"title":"t","description":null}`), &in); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !in.Has("description") {
		t.Errorf("explicit null must be present")
	}
	if in.Description != nil {
		t.Errorf("explicit null should decode to nil pointer")
	}
	if in.Has("deadline") {
		t.Errorf("omitted deadline must not be present")
	}

	var in2 UpdateEventInput
	if err := json.Unmarshal([]byte(`{"notification_timing":[]}`), &in2); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !in2.Has("notification_timing") || in2.NotificationTiming == nil {
		t.Errorf("empty array must be present and non-nil, got has=%v val=%v", in2.Has("notification_timing"), in2.NotificationTiming)
	}
	if len(*in2.NotificationTiming) != 0 {
		t.Errorf("expected empty slice, got %v", *in2.NotificationTiming)
	}
}

func TestCreateEventInputPresence(t *testing.T) {
	allFields := []string{
		"title", "description", "location", "notes",
		"contact_url", "event_date", "deadline", "notification_timing", "link_only", "login_required",
		"schedule_mode", "candidate_dates", "marks",
	}

	t.Run("omitted keys are absent", func(t *testing.T) {
		var in CreateEventInput
		if err := json.Unmarshal([]byte(`{"title":"t"}`), &in); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !in.Has("title") {
			t.Errorf("title should be present")
		}
		for _, f := range allFields[1:] {
			if in.Has(f) {
				t.Errorf("omitted field %q must not be present", f)
			}
		}
		if in.Has("not_a_field") {
			t.Errorf("unknown field must not be present")
		}
	})

	t.Run("explicit null is present with nil value", func(t *testing.T) {
		payload := `{"description":null,"location":null,"notes":null,"contact_url":null,"event_date":null,"deadline":null,"notification_timing":null,"link_only":null,"login_required":null,"schedule_mode":null,"candidate_dates":null,"marks":null}`
		var in CreateEventInput
		if err := json.Unmarshal([]byte(payload), &in); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		for _, f := range []string{
			"description", "location", "notes", "contact_url", "event_date",
			"deadline", "notification_timing", "link_only", "login_required",
			"schedule_mode", "candidate_dates", "marks",
		} {
			if !in.Has(f) {
				t.Errorf("explicit null %q must be present", f)
			}
		}
		if in.Description != nil {
			t.Errorf("description = %v, want nil", in.Description)
		}
		if in.Location != nil {
			t.Errorf("location = %v, want nil", in.Location)
		}
		if in.Notes != nil {
			t.Errorf("notes = %v, want nil", in.Notes)
		}
		if in.ContactURL != nil {
			t.Errorf("contact_url = %v, want nil", in.ContactURL)
		}
		if in.EventDate != nil {
			t.Errorf("event_date = %v, want nil", in.EventDate)
		}
		if in.Deadline != nil {
			t.Errorf("deadline = %v, want nil", in.Deadline)
		}
		if in.NotificationTiming != nil {
			t.Errorf("notification_timing = %v, want nil", in.NotificationTiming)
		}
		if in.LinkOnly != nil {
			t.Errorf("link_only = %v, want nil", in.LinkOnly)
		}
		if in.LoginRequired != nil {
			t.Errorf("login_required = %v, want nil", in.LoginRequired)
		}
	})

	t.Run("empty notification_timing is non-nil empty slice", func(t *testing.T) {
		var in CreateEventInput
		if err := json.Unmarshal([]byte(`{"notification_timing":[]}`), &in); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !in.Has("notification_timing") {
			t.Errorf("empty array must be present")
		}
		if in.NotificationTiming == nil {
			t.Fatalf("empty array must decode to a non-nil slice")
		}
		if len(in.NotificationTiming) != 0 {
			t.Errorf("notification_timing = %v, want empty slice", in.NotificationTiming)
		}
	})
}

func TestUpdateEventInputPresenceExtended(t *testing.T) {
	allFields := []string{
		"title", "description", "location", "notes",
		"contact_url", "event_date", "deadline", "notification_timing", "status", "link_only", "login_required",
		"candidate_dates", "marks",
	}

	t.Run("omitted keys are absent", func(t *testing.T) {
		var in UpdateEventInput
		if err := json.Unmarshal([]byte(`{"title":"t"}`), &in); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !in.Has("title") {
			t.Errorf("title should be present")
		}
		for _, f := range allFields[1:] {
			if in.Has(f) {
				t.Errorf("omitted field %q must not be present", f)
			}
		}
		if in.Has("not_a_field") {
			t.Errorf("unknown field must not be present")
		}
	})

	t.Run("explicit null is present with nil value", func(t *testing.T) {
		payload := `{"title":null,"description":null,"location":null,"notes":null,"contact_url":null,"event_date":null,"deadline":null,"notification_timing":null,"status":null,"link_only":null,"login_required":null,"candidate_dates":null,"marks":null}`
		var in UpdateEventInput
		if err := json.Unmarshal([]byte(payload), &in); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		for _, f := range allFields {
			if !in.Has(f) {
				t.Errorf("explicit null %q must be present", f)
			}
		}
		if in.Title != nil {
			t.Errorf("title = %v, want nil", in.Title)
		}
		if in.Description != nil {
			t.Errorf("description = %v, want nil", in.Description)
		}
		if in.Location != nil {
			t.Errorf("location = %v, want nil", in.Location)
		}
		if in.Notes != nil {
			t.Errorf("notes = %v, want nil", in.Notes)
		}
		if in.ContactURL != nil {
			t.Errorf("contact_url = %v, want nil", in.ContactURL)
		}
		if in.EventDate != nil {
			t.Errorf("event_date = %v, want nil", in.EventDate)
		}
		if in.Deadline != nil {
			t.Errorf("deadline = %v, want nil", in.Deadline)
		}
		if in.NotificationTiming != nil {
			t.Errorf("notification_timing = %v, want nil pointer", in.NotificationTiming)
		}
		if in.Status != nil {
			t.Errorf("status = %v, want nil", in.Status)
		}
		if in.LinkOnly != nil {
			t.Errorf("link_only = %v, want nil", in.LinkOnly)
		}
		if in.LoginRequired != nil {
			t.Errorf("login_required = %v, want nil", in.LoginRequired)
		}
		if in.CandidateDates != nil {
			t.Errorf("candidate_dates = %v, want nil", in.CandidateDates)
		}
		if in.Marks != nil {
			t.Errorf("marks = %v, want nil", in.Marks)
		}
	})

	t.Run("empty notification_timing is non-nil empty slice", func(t *testing.T) {
		var in UpdateEventInput
		if err := json.Unmarshal([]byte(`{"notification_timing":[]}`), &in); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !in.Has("notification_timing") {
			t.Errorf("empty array must be present")
		}
		if in.NotificationTiming == nil {
			t.Fatalf("empty array must decode to a non-nil pointer")
		}
		if len(*in.NotificationTiming) != 0 {
			t.Errorf("notification_timing = %v, want empty slice", *in.NotificationTiming)
		}
	})
}

func TestCreateEventInputDecodesValues(t *testing.T) {
	payload := `{
		"title":"t","description":"d","location":"loc","notes":"n","contact_url":"https://discord.gg/example",
		"event_date":"2026-12-01T10:00:00Z","deadline":"2026-11-30T10:00:00Z",
		"notification_timing":[60,1440],"link_only":true,"login_required":true,
		"schedule_mode":"ambiguous",
		"candidate_dates":["2026-12-01","2026-12-02"],
		"marks":["o",""]
	}`
	var in CreateEventInput
	if err := json.Unmarshal([]byte(payload), &in); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if in.Title != "t" {
		t.Errorf("title = %q", in.Title)
	}
	if in.Description == nil || *in.Description != "d" {
		t.Errorf("description = %v", in.Description)
	}
	if in.Location == nil || *in.Location != "loc" {
		t.Errorf("location = %v", in.Location)
	}
	if in.Notes == nil || *in.Notes != "n" {
		t.Errorf("notes = %v", in.Notes)
	}
	if in.ContactURL == nil || *in.ContactURL != "https://discord.gg/example" {
		t.Errorf("contact_url = %v", in.ContactURL)
	}
	wantEvent := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if in.EventDate == nil || !in.EventDate.Equal(wantEvent) {
		t.Errorf("event_date = %v, want %v", in.EventDate, wantEvent)
	}
	wantDeadline := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	if in.Deadline == nil || !in.Deadline.Equal(wantDeadline) {
		t.Errorf("deadline = %v, want %v", in.Deadline, wantDeadline)
	}
	if !reflect.DeepEqual(in.NotificationTiming, []int{60, 1440}) {
		t.Errorf("notification_timing = %v", in.NotificationTiming)
	}
	if in.LinkOnly == nil || !*in.LinkOnly {
		t.Errorf("link_only = %v, want true", in.LinkOnly)
	}
	if in.LoginRequired == nil || !*in.LoginRequired {
		t.Errorf("login_required = %v, want true", in.LoginRequired)
	}
	if in.ScheduleMode != "ambiguous" {
		t.Errorf("schedule_mode = %q", in.ScheduleMode)
	}
	if !reflect.DeepEqual(in.CandidateDates, []string{"2026-12-01", "2026-12-02"}) {
		t.Errorf("candidate_dates = %v", in.CandidateDates)
	}
	if !reflect.DeepEqual(in.Marks, []string{"o", ""}) {
		t.Errorf("marks = %v", in.Marks)
	}
	for _, f := range []string{"schedule_mode", "candidate_dates", "marks"} {
		if !in.Has(f) {
			t.Errorf("%q should be present", f)
		}
	}
}

func TestUpdateEventInputDecodesValues(t *testing.T) {
	payload := `{
		"title":"t2","description":"d2","location":"loc2","notes":"n2","contact_url":"https://example.com/chat",
		"event_date":"2026-12-02T10:00:00Z","deadline":"2026-12-01T10:00:00Z",
		"notification_timing":[30],"status":"completed","link_only":false,"login_required":true,
		"candidate_dates":["2026-12-20","2027-01-10"],"marks":["o",""]
	}`
	var in UpdateEventInput
	if err := json.Unmarshal([]byte(payload), &in); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if in.Title == nil || *in.Title != "t2" {
		t.Errorf("title = %v", in.Title)
	}
	if in.ContactURL == nil || *in.ContactURL != "https://example.com/chat" {
		t.Errorf("contact_url = %v", in.ContactURL)
	}
	if in.Status == nil || *in.Status != "completed" {
		t.Errorf("status = %v", in.Status)
	}
	if in.LinkOnly == nil || *in.LinkOnly {
		t.Errorf("link_only = %v, want false", in.LinkOnly)
	}
	if in.LoginRequired == nil || !*in.LoginRequired {
		t.Errorf("login_required = %v, want true", in.LoginRequired)
	}
	if in.NotificationTiming == nil || !reflect.DeepEqual(*in.NotificationTiming, []int{30}) {
		t.Errorf("notification_timing = %v", in.NotificationTiming)
	}
	wantDeadline := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if in.Deadline == nil || !in.Deadline.Equal(wantDeadline) {
		t.Errorf("deadline = %v", in.Deadline)
	}
	if !reflect.DeepEqual(in.CandidateDates, []string{"2026-12-20", "2027-01-10"}) {
		t.Errorf("candidate_dates = %v", in.CandidateDates)
	}
	if !reflect.DeepEqual(in.Marks, []string{"o", ""}) {
		t.Errorf("marks = %v", in.Marks)
	}
	for _, f := range []string{"candidate_dates", "marks"} {
		if !in.Has(f) {
			t.Errorf("%q should be present", f)
		}
	}
}
