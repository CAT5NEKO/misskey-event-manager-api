package integration

import (
	"encoding/json"
	"errors"
	"testing"

	"miSchedule/internal/model"
	"miSchedule/internal/service"

	"github.com/google/uuid"
)

func TestAdminContactURLAllowlistSettingsValidation(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	resetInstanceState(t, db)
	adminID := seedUser(t, db, "contact-admin")
	env := newInstanceTestEnv(t, db, nil, true)

	update := func(values map[string]any) error {
		t.Helper()
		payload := make(map[string]json.RawMessage, len(values))
		for key, value := range values {
			encoded, err := json.Marshal(value)
			if err != nil {
				t.Fatalf("marshal %s: %v", key, err)
			}
			payload[key] = encoded
		}
		return env.adminService.UpdateSettings(payload, adminID, "127.0.0.1", "ua")
	}

	if err := update(map[string]any{
		"contact_url.restrict_to_allowlist": true,
		"contact_url.allowed_hosts":         []string{},
	}); err == nil {
		t.Fatal("ON with empty allowlist was accepted")
	}
	if setting, err := env.settingRepo.Get("contact_url.restrict_to_allowlist"); err != nil || setting != nil {
		t.Errorf("failed validation persisted restrict setting: %+v err=%v", setting, err)
	}

	if err := update(map[string]any{
		"contact_url.restrict_to_allowlist": false,
		"contact_url.allowed_hosts":         []string{},
	}); err != nil {
		t.Fatalf("OFF with empty allowlist: %v", err)
	}

	for _, bad := range []string{"https://discord.gg", "discord.gg/path", "localhost", "127.0.0.1", "*.com", "bad_host.example"} {
		if err := update(map[string]any{
			"contact_url.restrict_to_allowlist": false,
			"contact_url.allowed_hosts":         []string{"discord.gg", bad},
		}); err == nil {
			t.Errorf("invalid allowed host %q was accepted", bad)
		}
	}
	setting, err := env.settingRepo.Get("contact_url.allowed_hosts")
	if err != nil {
		t.Fatalf("get allowlist after invalid saves: %v", err)
	}
	var stored []string
	if err := json.Unmarshal(setting.Value, &stored); err != nil || len(stored) != 0 {
		t.Errorf("invalid save changed allowlist to %v err=%v", stored, err)
	}

	if err := update(map[string]any{
		"contact_url.restrict_to_allowlist": false,
		"contact_url.allowed_hosts": []string{
			"Discord.GG.", "*.Example.com", "discord.gg", " slack.com ",
		},
	}); err != nil {
		t.Fatalf("save normalized hosts: %v", err)
	}
	setting, _ = env.settingRepo.Get("contact_url.allowed_hosts")
	if err := json.Unmarshal(setting.Value, &stored); err != nil {
		t.Fatalf("decode stored hosts: %v", err)
	}
	wantHosts := []string{"discord.gg", "*.example.com", "slack.com"}
	if len(stored) != len(wantHosts) {
		t.Fatalf("stored hosts = %v, want %v", stored, wantHosts)
	}
	for i := range wantHosts {
		if stored[i] != wantHosts[i] {
			t.Errorf("stored host[%d] = %q, want %q", i, stored[i], wantHosts[i])
		}
	}

	if err := update(map[string]any{
		"contact_url.restrict_to_allowlist": true,
	}); err != nil {
		t.Fatalf("ON using existing allowlist: %v", err)
	}
	if setting, _ := env.settingRepo.Get("contact_url.restrict_to_allowlist"); setting == nil || string(setting.Value) != "true" {
		t.Errorf("restrict setting = %+v, want true", setting)
	}

	if err := update(map[string]any{
		"contact_url.restrict_to_allowlist": false,
		"contact_url.allowed_hosts":         []string{},
	}); err != nil {
		t.Fatalf("reset allowlist: %v", err)
	}
	if err := update(map[string]any{
		"contact_url.restrict_to_allowlist": true,
	}); err == nil {
		t.Fatal("enabling restriction with existing empty allowlist was accepted")
	}

	large := make([]string, 100)
	for i := range large {
		large[i] = "host" + string(rune('a'+i%26)) + string(rune('a'+i/26)) + ".example.com"
	}
	if err := update(map[string]any{
		"contact_url.restrict_to_allowlist": false,
		"contact_url.allowed_hosts":         large,
	}); err != nil {
		t.Fatalf("save 100 hosts: %v", err)
	}
	setting, _ = env.settingRepo.Get("contact_url.allowed_hosts")
	var reloaded []string
	if err := json.Unmarshal(setting.Value, &reloaded); err != nil || len(reloaded) != 100 {
		t.Errorf("reloaded hosts len=%d err=%v, want 100", len(reloaded), err)
	}
}

func TestContactURLAllowlistEnforcementAndVisibility(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	resetInstanceState(t, db)
	adminID := seedUser(t, db, "contact-enforce-admin")
	creator := seedUser(t, db, "contact-enforce-creator")
	member := seedUser(t, db, "contact-enforce-member")
	env := newInstanceTestEnv(t, db, nil, true)
	svc := newService(t, db)

	saveSettings := func(restrict bool, hosts []string) {
		t.Helper()
		restrictJSON, _ := json.Marshal(restrict)
		hostsJSON, _ := json.Marshal(hosts)
		if err := env.adminService.UpdateSettings(map[string]json.RawMessage{
			"contact_url.restrict_to_allowlist": restrictJSON,
			"contact_url.allowed_hosts":         hostsJSON,
		}, adminID, "127.0.0.1", "ua"); err != nil {
			t.Fatalf("save settings restrict=%v hosts=%v: %v", restrict, hosts, err)
		}
	}

	createEvent := func(title, contactURL string) (*model.Event, error) {
		return svc.Create(makeInput[model.CreateEventInput](t, map[string]any{
			"title":               title,
			"notification_timing": []any{},
			"contact_url":         contactURL,
		}), creator, "127.0.0.1", "ua")
	}

	existing, err := createEvent("existing-disallowed", "https://old.example.net/chat")
	if err != nil {
		t.Fatalf("create with restriction off: %v", err)
	}
	if existing.ContactURL == nil || *existing.ContactURL != "https://old.example.net/chat" {
		t.Fatalf("existing contact_url = %v", existing.ContactURL)
	}

	saveSettings(true, []string{"discord.gg", "*.example.com"})

	if _, err := createEvent("apex-not-allowed", "https://example.com/chat"); err == nil {
		t.Fatal("apex host was allowed by wildcard *.example.com")
	}
	if _, err := createEvent("suffix-not-allowed", "https://evil-example.com/chat"); err == nil {
		t.Fatal("suffix-confusion host was allowed")
	}
	if _, err := createEvent("disallowed", "https://not-allowed.example.net/chat"); err == nil {
		t.Fatal("disallowed host was accepted with allowlist ON")
	}

	allowed, err := createEvent("allowed-discord", "https://discord.gg/invite")
	if err != nil {
		t.Fatalf("create discord invite: %v", err)
	}
	subAllowed, err := createEvent("allowed-subdomain", "https://chat.example.com/room")
	if err != nil {
		t.Fatalf("create allowed subdomain: %v", err)
	}
	if allowed.ContactURL == nil || subAllowed.ContactURL == nil {
		t.Fatalf("allowed contacts missing: %v %v", allowed.ContactURL, subAllowed.ContactURL)
	}

	if _, err := svc.Update(allowed.ID, makeInput[model.UpdateEventInput](t, map[string]any{
		"contact_url": "https://bad.example.net/room",
	}), creator, false, "127.0.0.1", "ua"); err == nil {
		t.Fatal("update to disallowed host succeeded")
	}
	got, err := svc.GetByID(allowed.ID, creator)
	if err != nil || got.ContactURL == nil || *got.ContactURL != "https://discord.gg/invite" {
		t.Errorf("disallowed update modified stored value: %+v err=%v", got, err)
	}

	creatorView, err := svc.GetByID(existing.ID, creator)
	if err != nil || creatorView.ContactURL == nil || *creatorView.ContactURL != "https://old.example.net/chat" {
		t.Errorf("creator should still see own disallowed contact_url: %+v err=%v", creatorView, err)
	}
	memberView, err := svc.GetByID(existing.ID, member)
	if err != nil || memberView.ContactURL != nil {
		t.Errorf("member should not see disallowed contact_url: %+v err=%v", memberView, err)
	}
	anonymousView, err := svc.GetByID(existing.ID, uuid.Nil)
	if err != nil || anonymousView.ContactURL != nil {
		t.Errorf("anonymous should not see disallowed contact_url: %+v err=%v", anonymousView, err)
	}
	allowedMemberView, err := svc.GetByID(allowed.ID, member)
	if err != nil || allowedMemberView.ContactURL == nil || *allowedMemberView.ContactURL != "https://discord.gg/invite" {
		t.Errorf("member should see allowed contact_url: %+v err=%v", allowedMemberView, err)
	}

	cleared, err := svc.Update(allowed.ID, makeInput[model.UpdateEventInput](t, map[string]any{
		"contact_url": nil,
	}), creator, false, "127.0.0.1", "ua")
	if err != nil || cleared.ContactURL != nil {
		t.Errorf("clear allowed contact_url: %+v err=%v", cleared, err)
	}

	saveSettings(false, []string{})
	reopened, err := svc.GetByID(existing.ID, member)
	if err != nil || reopened.ContactURL == nil || *reopened.ContactURL != "https://old.example.net/chat" {
		t.Errorf("restriction OFF should show existing contact_url again: %+v err=%v", reopened, err)
	}

	var ve *service.ValidationError
	if _, err := createEvent("invalid-url", "not-a-url"); !errors.As(err, &ve) {
		t.Errorf("invalid URL error = %v, want ValidationError", err)
	}
}
