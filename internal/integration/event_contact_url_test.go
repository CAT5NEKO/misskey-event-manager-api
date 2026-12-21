package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"miSchedule/internal/model"
	"miSchedule/internal/repository"
)

func TestEventRepoCharacterizationContactURL(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "contact-url-creator")
	member := seedUser(t, db, "contact-url-member")
	r, svc, userRepo, jwtManager := newPublicViewRouter(t, db)
	repo := repository.NewEventRepo(db)

	ev, err := svc.Create(makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "contact-url-event",
		"notification_timing": []any{},
		"contact_url":         "https://discord.gg/contact-test",
	}), creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if ev.ContactURL == nil || *ev.ContactURL != "https://discord.gg/contact-test" {
		t.Fatalf("created contact_url = %v", ev.ContactURL)
	}
	got, err := repo.FindByID(ev.ID)
	if err != nil || got == nil || got.ContactURL == nil || *got.ContactURL != "https://discord.gg/contact-test" {
		t.Fatalf("FindByID contact_url = %+v, err=%v", got, err)
	}

	memberUser, err := userRepo.FindByID(member)
	if err != nil || memberUser == nil {
		t.Fatalf("load member: %v", err)
	}
	memberJWT, err := jwtManager.GenerateAccessToken(*memberUser)
	if err != nil {
		t.Fatalf("generate member token: %v", err)
	}
	get := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/events/"+ev.ID.String(), nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	anonBody := get("").Body.String()
	if strings.Contains(anonBody, "contact_url") || strings.Contains(anonBody, "discord.gg/contact-test") {
		t.Errorf("anonymous response leaked contact_url: %s", anonBody)
	}
	authRec := get(memberJWT)
	if authRec.Code != http.StatusOK {
		t.Fatalf("authenticated get status=%d body=%s", authRec.Code, authRec.Body.String())
	}
	var authEvent model.Event
	if err := json.Unmarshal(authRec.Body.Bytes(), &authEvent); err != nil {
		t.Fatalf("decode authenticated event: %v", err)
	}
	if authEvent.ContactURL == nil || *authEvent.ContactURL != "https://discord.gg/contact-test" {
		t.Errorf("authenticated contact_url = %v", authEvent.ContactURL)
	}

	updated, err := svc.Update(ev.ID, makeInput[model.UpdateEventInput](t, map[string]any{
		"contact_url": "https://example.com/contact-updated",
	}), creator, false, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Update contact_url: %v", err)
	}
	if updated.ContactURL == nil || *updated.ContactURL != "https://example.com/contact-updated" {
		t.Errorf("updated contact_url = %v", updated.ContactURL)
	}
	got, _ = repo.FindByID(ev.ID)
	if got == nil || got.ContactURL == nil || *got.ContactURL != "https://example.com/contact-updated" {
		t.Errorf("stored updated contact_url = %+v", got)
	}

	preserved, err := svc.Update(ev.ID, makeInput[model.UpdateEventInput](t, map[string]any{
		"title": "contact-url-title-updated",
	}), creator, false, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Update without contact_url: %v", err)
	}
	if preserved.ContactURL == nil || *preserved.ContactURL != "https://example.com/contact-updated" {
		t.Errorf("contact_url was not preserved: %v", preserved.ContactURL)
	}

	if _, err := svc.Update(ev.ID, makeInput[model.UpdateEventInput](t, map[string]any{
		"contact_url": "javascript:alert(1)",
	}), creator, false, "127.0.0.1", "ua"); err == nil {
		t.Fatal("Update invalid contact_url succeeded")
	}
	got, _ = repo.FindByID(ev.ID)
	if got == nil || got.ContactURL == nil || *got.ContactURL != "https://example.com/contact-updated" {
		t.Errorf("invalid update modified stored contact_url: %+v", got)
	}

	cleared, err := svc.Update(ev.ID, makeInput[model.UpdateEventInput](t, map[string]any{
		"contact_url": nil,
	}), creator, false, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Update clear contact_url: %v", err)
	}
	if cleared.ContactURL != nil {
		t.Errorf("cleared contact_url = %v, want nil", cleared.ContactURL)
	}
	got, _ = repo.FindByID(ev.ID)
	if got == nil || got.ContactURL != nil {
		t.Errorf("stored contact_url after clear = %+v", got)
	}
}
