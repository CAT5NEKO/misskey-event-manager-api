package model

import (
	"encoding/json"
	"testing"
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
		"event_date", "deadline", "notification_timing", "link_only",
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
		payload := `{"description":null,"location":null,"notes":null,"event_date":null,"deadline":null,"notification_timing":null,"link_only":null}`
		var in CreateEventInput
		if err := json.Unmarshal([]byte(payload), &in); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		for _, f := range []string{
			"description", "location", "notes", "event_date",
			"deadline", "notification_timing", "link_only",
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
		"event_date", "deadline", "notification_timing", "status", "link_only",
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
		payload := `{"title":null,"description":null,"location":null,"notes":null,"event_date":null,"deadline":null,"notification_timing":null,"status":null,"link_only":null}`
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
