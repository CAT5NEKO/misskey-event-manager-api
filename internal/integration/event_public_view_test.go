package integration

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"miSchedule/internal/auth"
	"miSchedule/internal/handler"
	"miSchedule/internal/middleware"
	"miSchedule/internal/model"
	"miSchedule/internal/repository"
	"miSchedule/internal/service"

	"github.com/go-chi/chi/v5"
)

type publicViewPolicy struct{}

func (publicViewPolicy) IsHostAllowed(string) bool { return true }

func newPublicViewRouter(t *testing.T, db *sql.DB) (*chi.Mux, *service.EventService, *repository.UserRepo, *auth.JWTManager) {
	t.Helper()
	tc, err := auth.NewTokenCrypto("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("crypto: %v", err)
	}
	userRepo := repository.NewUserRepo(db, tc)
	svc := service.NewEventService(
		repository.NewEventRepo(db),
		repository.NewParticipantRepo(db),
		repository.NewAvailabilityRepo(db),
		userRepo,
		repository.NewAuditLogRepo(db),
		repository.NewSettingRepo(db),
	)
	jwtManager := auth.NewJWTManager("public-view-access-secret", "public-view-refresh-secret")
	eventHandler := handler.NewEventHandler(svc)
	r := chi.NewRouter()
	r.With(middleware.OptionalAuthMiddleware(jwtManager, userRepo, publicViewPolicy{})).
		Get("/api/events/{id}", eventHandler.Get)
	r.Get("/api/ogp/events/{id}/image", eventHandler.GetOGPImage)
	r.Group(func(r chi.Router) {
		r.Use(middleware.AuthMiddleware(jwtManager, userRepo, publicViewPolicy{}))
		r.Get("/api/events/{id}/image", eventHandler.GetEventImage)
		r.Post("/api/events/{id}/join", eventHandler.Join)
	})
	return r, svc, userRepo, jwtManager
}

func TestPublicEventAnonymousViewHidesPrivateFieldsAndComments(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "public-creator")
	member := seedUser(t, db, "public-member")
	r, svc, userRepo, jwtManager := newPublicViewRouter(t, db)

	pub, err := svc.Create(makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "公開イベント",
		"description":         "誰でも読める説明",
		"location":            "東京",
		"notification_timing": []any{},
	}), creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create public: %v", err)
	}
	if pub.LoginRequired {
		t.Fatal("new event must default to login_required=false")
	}
	comment := "参加者だけの一言コメント"
	if _, err := svc.Join(pub.ID, member, model.JoinEventInput{Status: model.ParticipantStatusAttending, Comment: &comment}, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("Join public: %v", err)
	}

	memberUser, err := userRepo.FindByID(member)
	if err != nil || memberUser == nil {
		t.Fatalf("load member: %v", err)
	}
	memberJWT, err := jwtManager.GenerateAccessToken(*memberUser)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	get := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/events/"+pub.ID.String(), nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	anonRec := get("")
	if anonRec.Code != http.StatusOK {
		t.Fatalf("anonymous public status = %d body=%s", anonRec.Code, anonRec.Body.String())
	}
	anonBody := anonRec.Body.String()
	var anonPayload map[string]any
	if err := json.Unmarshal(anonRec.Body.Bytes(), &anonPayload); err != nil {
		t.Fatalf("decode anonymous response: %v", err)
	}
	if anonPayload["title"] != "公開イベント" {
		t.Errorf("title = %v", anonPayload["title"])
	}
	if _, ok := anonPayload["current_user_status"]; ok {
		t.Errorf("anonymous response must not contain current_user_status: %s", anonBody)
	}
	if strings.Contains(anonBody, comment) || strings.Contains(anonBody, `"comment"`) {
		t.Errorf("anonymous response leaked comment: %s", anonBody)
	}
	if _, ok := anonPayload["notification_timing"]; ok {
		t.Errorf("anonymous response must not contain notification_timing: %s", anonBody)
	}
	for _, sensitive := range []string{"misskey_username", "misskey_host", "is_admin", "is_active", "notify_on_event_day", "last_login_at"} {
		if strings.Contains(anonBody, sensitive) {
			t.Errorf("anonymous response leaked user field %q: %s", sensitive, anonBody)
		}
	}
	participants, ok := anonPayload["participants"].([]any)
	if !ok || len(participants) != 2 {
		t.Fatalf("anonymous participants = %v, want 2 entries", anonPayload["participants"])
	}
	first, _ := participants[0].(map[string]any)
	userObj, _ := first["user"].(map[string]any)
	if userObj["name"] == nil || userObj["id"] == nil {
		t.Errorf("anonymous participant user missing public fields: %v", first)
	}
	creatorObj, _ := anonPayload["creator"].(map[string]any)
	if creatorObj["name"] == nil {
		t.Errorf("anonymous creator missing public fields: %v", anonPayload["creator"])
	}

	authRec := get(memberJWT)
	if authRec.Code != http.StatusOK {
		t.Fatalf("authenticated public status = %d body=%s", authRec.Code, authRec.Body.String())
	}
	var authEvent model.Event
	if err := json.Unmarshal(authRec.Body.Bytes(), &authEvent); err != nil {
		t.Fatalf("decode authenticated response: %v", err)
	}
	if authEvent.CurrentUserStatus == nil || *authEvent.CurrentUserStatus != model.ParticipantStatusAttending {
		t.Errorf("authenticated current_user_status = %v, want attending", authEvent.CurrentUserStatus)
	}
	foundComment := false
	for _, p := range authEvent.Participants {
		if p.Comment != nil && *p.Comment == comment {
			foundComment = true
		}
	}
	if !foundComment {
		t.Errorf("authenticated response lost participant comment")
	}

	invalidRec := get("invalid-token")
	if invalidRec.Code != http.StatusOK {
		t.Fatalf("invalid token on public event status = %d, want 200", invalidRec.Code)
	}
	if strings.Contains(invalidRec.Body.String(), "current_user_status") {
		t.Errorf("invalid token must be treated as anonymous: %s", invalidRec.Body.String())
	}
}

func TestPrivateEventRequiresLoginAndHidesOGP(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "private-creator")
	r, svc, userRepo, jwtManager := newPublicViewRouter(t, db)

	prv, err := svc.Create(makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "非公開イベント",
		"notification_timing": []any{},
		"login_required":      true,
	}), creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create private: %v", err)
	}
	if !prv.LoginRequired {
		t.Fatal("private event login_required not persisted")
	}
	if err := svc.SetEventImage(prv.ID, creator, false, validJPEG(t, 800, 400), "127.0.0.1", "ua"); err != nil {
		t.Fatalf("SetEventImage private: %v", err)
	}

	creatorUser, err := userRepo.FindByID(creator)
	if err != nil || creatorUser == nil {
		t.Fatalf("load creator: %v", err)
	}
	creatorJWT, err := jwtManager.GenerateAccessToken(*creatorUser)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/events/"+prv.ID.String(), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous private status = %d, want 401 body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "ログイン") {
		t.Errorf("anonymous private error must explain login requirement: %s", rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/events/"+prv.ID.String(), nil)
	req.Header.Set("Authorization", "Bearer "+creatorJWT)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authenticated private status = %d body=%s", rec.Code, rec.Body.String())
	}
	var eventPayload model.Event
	if err := json.Unmarshal(rec.Body.Bytes(), &eventPayload); err != nil {
		t.Fatalf("decode private event: %v", err)
	}
	if !eventPayload.LoginRequired {
		t.Errorf("private response login_required = false")
	}

	title, _, _, _, _, err := svc.OGPMeta(prv.ID)
	if err != nil {
		t.Fatalf("OGPMeta private: %v", err)
	}
	if title != "" {
		t.Errorf("private OGP title = %q, want empty", title)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/ogp/events/"+prv.ID.String()+"/image", nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("public OGP image for private event status = %d, want 404", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/events/"+prv.ID.String()+"/image", nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("authenticated image without token status = %d, want 401", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/events/"+prv.ID.String()+"/image", nil)
	req.Header.Set("Authorization", "Bearer "+creatorJWT)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Fatalf("authenticated private image status = %d len=%d", rec.Code, rec.Body.Len())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/events/"+prv.ID.String()+"/join", strings.NewReader(`{"status":"attending"}`))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated join status = %d, want 401", rec.Code)
	}
}

func TestEventLoginRequiredToggleAndPublicOGP(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "toggle-creator")
	r, svc, _, _ := newPublicViewRouter(t, db)

	ev, err := svc.Create(makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "OGP公開イベント",
		"notification_timing": []any{},
	}), creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.SetEventImage(ev.ID, creator, false, validJPEG(t, 800, 400), "127.0.0.1", "ua"); err != nil {
		t.Fatalf("SetEventImage: %v", err)
	}
	title, hasImage, _, _, _, err := svc.OGPMeta(ev.ID)
	if err != nil {
		t.Fatalf("OGPMeta: %v", err)
	}
	if title != "OGP公開イベント" || !hasImage {
		t.Errorf("public OGPMeta = (%q, %v), want title and image", title, hasImage)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/ogp/events/"+ev.ID.String()+"/image", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Fatalf("public OGP image status = %d len=%d", rec.Code, rec.Body.Len())
	}

	updated, err := svc.Update(ev.ID, makeInput[model.UpdateEventInput](t, map[string]any{
		"login_required": true,
		"link_only":      true,
	}), creator, false, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Update login_required: %v", err)
	}
	if !updated.LoginRequired || !updated.LinkOnly {
		t.Errorf("updated flags = login_required:%v link_only:%v, want both true", updated.LoginRequired, updated.LinkOnly)
	}
	title, _, _, _, _, err = svc.OGPMeta(ev.ID)
	if err != nil {
		t.Fatalf("OGPMeta after update: %v", err)
	}
	if title != "" {
		t.Errorf("OGP title after login_required=true = %q, want empty", title)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/ogp/events/"+ev.ID.String()+"/image", nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("OGP image after login_required=true status = %d, want 404", rec.Code)
	}
}
