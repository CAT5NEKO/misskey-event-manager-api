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
