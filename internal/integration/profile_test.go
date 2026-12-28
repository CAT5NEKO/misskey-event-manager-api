package integration

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"miSchedule/internal/auth"
	"miSchedule/internal/config"
	"miSchedule/internal/handler"
	"miSchedule/internal/middleware"
	"miSchedule/internal/model"
	"miSchedule/internal/repository"
	"miSchedule/internal/service"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type profileTestEnv struct {
	router      *chi.Mux
	userRepo    *repository.UserRepo
	eventRepo   *repository.EventRepo
	profileSvc  *service.ProfileService
	authService *service.AuthService
	jwtManager  *auth.JWTManager
	authHandler *handler.AuthHandler
	profileHnd  *handler.ProfileHandler
}

func seedProfileUser(t *testing.T, db *sql.DB, username, host string, active bool) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := db.QueryRow(
		`INSERT INTO users (misskey_user_id, misskey_username, misskey_host, misskey_token, name, is_active)
		VALUES ($1, $2, $3, '', $2, $4) RETURNING id`,
		"mid-"+username, username, host, active,
	).Scan(&id)
	if err != nil {
		t.Fatalf("seed profile user %s: %v", username, err)
	}
	return id
}

type profileEventSeed struct {
	creator     uuid.UUID
	title       string
	status      string
	mode        string
	eventDate   *time.Time
	deadline    *time.Time
	finalizedAt *time.Time
	linkOnly    bool
}

func insertProfileEvent(t *testing.T, db *sql.DB, seed profileEventSeed) uuid.UUID {
	t.Helper()
	status := seed.status
	if status == "" {
		status = model.EventStatusActive
	}
	mode := seed.mode
	if mode == "" {
		mode = model.EventScheduleModeNormal
	}
	var id uuid.UUID
	err := db.QueryRow(
		`INSERT INTO events (creator_id, title, status, schedule_mode, event_date, deadline, finalized_at, link_only)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
		seed.creator, seed.title, status, mode, seed.eventDate, seed.deadline, seed.finalizedAt, seed.linkOnly,
	).Scan(&id)
	if err != nil {
		t.Fatalf("insert profile event %s: %v", seed.title, err)
	}
	return id
}

func insertProfileParticipant(t *testing.T, db *sql.DB, eventID, userID uuid.UUID, status string) {
	t.Helper()
	if _, err := db.Exec(
		`INSERT INTO event_participants (event_id, user_id, status) VALUES ($1, $2, $3)`,
		eventID, userID, status,
	); err != nil {
		t.Fatalf("insert profile participant: %v", err)
	}
}

func newProfileTestEnv(t *testing.T, db *sql.DB) *profileTestEnv {
	t.Helper()
	return newProfileTestEnvWithConfig(t, db, &config.Config{AllowedInstances: []string{"misskey.example"}})
}

func newProfileTestEnvWithConfig(t *testing.T, db *sql.DB, cfg *config.Config) *profileTestEnv {
	t.Helper()
	tc, err := auth.NewTokenCrypto(integrationEncryptionKey)
	if err != nil {
		t.Fatalf("crypto: %v", err)
	}
	userRepo := repository.NewUserRepo(db, tc)
	eventRepo := repository.NewEventRepo(db)
	participantRepo := repository.NewParticipantRepo(db)
	availabilityRepo := repository.NewAvailabilityRepo(db)
	auditRepo := repository.NewAuditLogRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	instanceRepo := repository.NewInstanceRepo(db)
	jwtManager := auth.NewJWTManager("profile-access-secret", "profile-refresh-secret")
	authService := service.NewAuthService(
		cfg, userRepo, instanceRepo, repository.NewRefreshTokenRepo(db),
		settingRepo, auditRepo, auth.NewMiAuthClient(cfg), jwtManager,
		auth.NewCSRFStore(), tc,
	)
	profileSvc := service.NewProfileService(userRepo, eventRepo, authService)
	eventService := service.NewEventService(
		eventRepo, participantRepo, availabilityRepo, userRepo, auditRepo, settingRepo,
	)
	authHandler := handler.NewAuthHandler(authService)
	profileHandler := handler.NewProfileHandler(profileSvc)
	eventHandler := handler.NewEventHandler(eventService)
	router := chi.NewRouter()
	router.With(middleware.OptionalAuthMiddleware(jwtManager, userRepo, authService)).
		Get("/api/events/{id}", eventHandler.Get)
	router.Group(func(r chi.Router) {
		r.Use(middleware.AuthMiddleware(jwtManager, userRepo, authService))
		r.Get("/api/auth/me/profile", authHandler.GetProfileSettings)
		r.Get("/api/auth/me/profile/misskey", authHandler.GetMisskeyProfile)
		r.Put("/api/auth/me/profile", authHandler.UpdateProfile)
		r.Get("/api/users/{id}/profile", profileHandler.Get)
		r.Get("/api/users/{id}/profile/events", profileHandler.GetEvents)
	})
	return &profileTestEnv{
		router: router, userRepo: userRepo, eventRepo: eventRepo,
		profileSvc: profileSvc, authService: authService, jwtManager: jwtManager,
		authHandler: authHandler, profileHnd: profileHandler,
	}
}

func (e *profileTestEnv) tokenFor(t *testing.T, userID uuid.UUID) string {
	t.Helper()
	user, err := e.userRepo.FindByID(userID)
	if err != nil || user == nil {
		t.Fatalf("load user %s: %v", userID, err)
	}
	token, err := e.jwtManager.GenerateAccessToken(*user)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	return token
}

func (e *profileTestEnv) request(t *testing.T, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func timePtr(tm time.Time) *time.Time {
	return &tm
}

func profileEventIDSet(events []model.ProfileEvent) map[uuid.UUID]bool {
	set := map[uuid.UUID]bool{}
	for _, e := range events {
		set[e.ID] = true
	}
	return set
}

func assertProfileEventIDSet(t *testing.T, label string, events []model.ProfileEvent, want ...uuid.UUID) {
	t.Helper()
	got := profileEventIDSet(events)
	wantSet := map[uuid.UUID]bool{}
	for _, id := range want {
		wantSet[id] = true
	}
	if len(got) != len(wantSet) {
		t.Errorf("%s count = %d, want %d", label, len(got), len(wantSet))
	}
	for id := range wantSet {
		if !got[id] {
			t.Errorf("%s missing %s", label, id)
		}
	}
	for id := range got {
		if !wantSet[id] {
			t.Errorf("%s unexpected %s", label, id)
		}
	}
}

func TestProfileSettingsEndpoint(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	env := newProfileTestEnv(t, db)
	userID := seedProfileUser(t, db, "profile-owner", "misskey.example", true)
	otherID := seedProfileUser(t, db, "profile-other", "misskey.example", true)
	token := env.tokenFor(t, userID)

	if rec := env.request(t, http.MethodGet, "/api/auth/me/profile", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized get status = %d", rec.Code)
	}
	if rec := env.request(t, http.MethodPut, "/api/auth/me/profile", `{"bio":"x","hide_past_events":false}`, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized put status = %d", rec.Code)
	}
	if rec := env.request(t, http.MethodPut, "/api/auth/me/profile", `{}`, token); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing fields status = %d", rec.Code)
	}
	if rec := env.request(t, http.MethodPut, "/api/auth/me/profile", `{`, token); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid json status = %d", rec.Code)
	}
	if rec := env.request(t, http.MethodPut, "/api/auth/me/profile", `{"bio":"x"}`, token); rec.Code != http.StatusBadRequest {
		t.Fatalf("partial body status = %d", rec.Code)
	}
	if rec := env.request(t, http.MethodPut, "/api/auth/me/profile", `{"bio":"`+strings.Repeat("あ", 1501)+`","hide_past_events":false}`, token); rec.Code != http.StatusBadRequest {
		t.Fatalf("too long status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := env.request(t, http.MethodPut, "/api/auth/me/profile", `{"bio":"secret\u202e","hide_past_events":false}`, token); rec.Code != http.StatusBadRequest {
		t.Fatalf("bidi status = %d", rec.Code)
	}
	if rec := env.request(t, http.MethodGet, "/api/auth/me/profile", "", token); rec.Code != http.StatusOK {
		t.Fatalf("get status = %d", rec.Code)
	} else {
		var settings model.ProfileSettings
		if err := json.Unmarshal(rec.Body.Bytes(), &settings); err != nil {
			t.Fatalf("decode initial: %v", err)
		}
		if settings.Bio != "" || settings.HidePastEvents {
			t.Errorf("initial settings = %+v", settings)
		}
	}

	payload := `{"bio":"  secretbio\r\n<script>alert(1)</script>\nline2  ","hide_past_events":true,"is_admin":true,"id":"` + otherID.String() + `"}`
	rec := env.request(t, http.MethodPut, "/api/auth/me/profile", payload, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d body=%s", rec.Code, rec.Body.String())
	}
	var updated model.ProfileSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode update: %v", err)
	}
	wantBio := "secretbio\n<script>alert(1)</script>\nline2"
	if updated.Bio != wantBio || !updated.HidePastEvents {
		t.Errorf("updated = %+v", updated)
	}
	var dbBio string
	var dbHide bool
	if err := db.QueryRow(`SELECT bio, hide_past_events FROM users WHERE id=$1`, userID).Scan(&dbBio, &dbHide); err != nil {
		t.Fatalf("query saved profile: %v", err)
	}
	if dbBio != wantBio || !dbHide {
		t.Errorf("db bio=%q hide=%v", dbBio, dbHide)
	}
	other, err := env.userRepo.FindByID(otherID)
	if err != nil || other == nil || other.IsAdmin || other.Bio != "" || other.HidePastEvents {
		t.Errorf("other user changed: %+v err=%v", other, err)
	}
	var detailsJSON string
	if err := db.QueryRow(
		`SELECT details::text FROM audit_logs WHERE actor_id=$1 AND action='user.profile.update'`, userID,
	).Scan(&detailsJSON); err != nil {
		t.Fatalf("query audit log: %v", err)
	}
	if strings.Contains(detailsJSON, "secretbio") || strings.Contains(detailsJSON, "<script>") {
		t.Errorf("audit details leaked bio: %s", detailsJSON)
	}
	var details map[string]interface{}
	if err := json.Unmarshal([]byte(detailsJSON), &details); err != nil {
		t.Fatalf("decode audit details: %v", err)
	}
	if details["hide_past_events"] != true || details["bio_changed"] != true {
		t.Errorf("audit details = %+v", details)
	}

	emoji1500 := strings.Repeat("😀", 1500)
	validRec := env.request(t, http.MethodPut, "/api/auth/me/profile", `{"bio":"`+emoji1500+`","hide_past_events":false}`, token)
	if validRec.Code != http.StatusOK {
		t.Fatalf("1500 emoji status = %d body=%s", validRec.Code, validRec.Body.String())
	}
	if _, err := db.Exec(`UPDATE users SET bio=$1 WHERE id=$2`, strings.Repeat("あ", 1500), userID); err != nil {
		t.Fatalf("db should accept 1500 chars: %v", err)
	}
	if _, err := db.Exec(`UPDATE users SET bio=$1 WHERE id=$2`, strings.Repeat("あ", 1501), userID); err == nil {
		t.Fatal("db check constraint should reject 1501 chars")
	}
	if rec := env.request(t, http.MethodPut, "/api/auth/me/profile", `{"bio":"a\u200bb","hide_past_events":false}`, token); rec.Code != http.StatusBadRequest {
		t.Fatalf("zero width space status = %d", rec.Code)
	}
}

func TestProfileEventsVisibilityAndFields(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	env := newProfileTestEnv(t, db)
	target := seedProfileUser(t, db, "profile-target", "misskey.example", true)
	viewer := seedProfileUser(t, db, "profile-viewer", "misskey.example", true)
	if _, err := db.Exec(`UPDATE users SET bio=$1 WHERE id=$2`, "よろしくお願いします", target); err != nil {
		t.Fatalf("set bio: %v", err)
	}
	now := time.Now()
	f1 := now.Add(30 * time.Hour)
	f2 := now.Add(40 * time.Hour)
	f3 := now.Add(50 * time.Hour)
	f4 := now.Add(60 * time.Hour)
	past1 := now.Add(-30 * time.Hour)
	upcomingNormal := insertProfileEvent(t, db, profileEventSeed{creator: target, title: "normal", eventDate: &f1, deadline: timePtr(now.Add(10 * time.Hour))})
	insertProfileParticipant(t, db, upcomingNormal, target, model.ParticipantStatusAttending)
	upcomingAttending := insertProfileEvent(t, db, profileEventSeed{creator: viewer, title: "attending", eventDate: &f2, deadline: timePtr(now.Add(20 * time.Hour))})
	insertProfileParticipant(t, db, upcomingAttending, target, model.ParticipantStatusAttending)
	upcomingConfirmed := insertProfileEvent(t, db, profileEventSeed{creator: target, title: "confirmed", eventDate: &f3, deadline: timePtr(now.Add(-1 * time.Hour))})
	upcomingAmbiguous := insertProfileEvent(t, db, profileEventSeed{creator: target, title: "amb", mode: model.EventScheduleModeAmbiguous, deadline: timePtr(now.Add(15 * time.Hour))})
	needsFinalize := insertProfileEvent(t, db, profileEventSeed{creator: target, title: "needs-finalize", mode: model.EventScheduleModeAmbiguous, deadline: timePtr(now.Add(-2 * time.Hour))})
	pastActive := insertProfileEvent(t, db, profileEventSeed{creator: target, title: "past-active", eventDate: &past1, deadline: timePtr(now.Add(-40 * time.Hour))})
	pastCompleted := insertProfileEvent(t, db, profileEventSeed{creator: target, title: "completed", status: model.EventStatusCompleted, eventDate: &f1})
	pastCancelled := insertProfileEvent(t, db, profileEventSeed{creator: target, title: "cancelled-future", status: model.EventStatusCancelled, eventDate: &f1})
	pastParticipant := insertProfileEvent(t, db, profileEventSeed{creator: viewer, title: "past-participant", status: model.EventStatusCompleted, eventDate: &past1})
	insertProfileParticipant(t, db, pastParticipant, target, model.ParticipantStatusAttending)
	linkOnly := insertProfileEvent(t, db, profileEventSeed{creator: target, title: "link-only", eventDate: &f1, deadline: timePtr(now.Add(10 * time.Hour)), linkOnly: true})
	insertProfileParticipant(t, db, linkOnly, target, model.ParticipantStatusAttending)
	pending := insertProfileEvent(t, db, profileEventSeed{creator: viewer, title: "pending", eventDate: &f1, deadline: timePtr(now.Add(10 * time.Hour))})
	insertProfileParticipant(t, db, pending, target, model.ParticipantStatusPending)
	declined := insertProfileEvent(t, db, profileEventSeed{creator: viewer, title: "declined", eventDate: &f1, deadline: timePtr(now.Add(10 * time.Hour))})
	insertProfileParticipant(t, db, declined, target, model.ParticipantStatusDeclined)
	creatorDeclined := insertProfileEvent(t, db, profileEventSeed{creator: target, title: "creator-declined", eventDate: &f4, deadline: timePtr(now.Add(10 * time.Hour))})
	insertProfileParticipant(t, db, creatorDeclined, target, model.ParticipantStatusDeclined)
	insertProfileEvent(t, db, profileEventSeed{creator: viewer, title: "unrelated", eventDate: &f1, deadline: timePtr(now.Add(10 * time.Hour))})

	viewerToken := env.tokenFor(t, viewer)
	rec := env.request(t, http.MethodGet, "/api/users/"+target.String()+"/profile", "", viewerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("profile status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Pragma") != "no-cache" {
		t.Errorf("cache headers = %q %q", rec.Header().Get("Cache-Control"), rec.Header().Get("Pragma"))
	}
	var profile model.UserProfile
	if err := json.Unmarshal(rec.Body.Bytes(), &profile); err != nil {
		t.Fatalf("decode profile: %v", err)
	}
	if profile.Bio != "よろしくお願いします" || profile.Name != "profile-target" {
		t.Errorf("profile basics = %+v", profile)
	}
	if profile.MisskeyProfileURL != "https://misskey.example/@profile-target" {
		t.Errorf("profile url = %q", profile.MisskeyProfileURL)
	}
	assertProfileEventIDSet(t, "upcoming", profile.UpcomingEvents,
		upcomingNormal, upcomingAttending, upcomingConfirmed, upcomingAmbiguous, needsFinalize, creatorDeclined)
	assertProfileEventIDSet(t, "past", profile.PastEvents,
		pastActive, pastCompleted, pastCancelled, pastParticipant)
	if len(profile.UpcomingEvents) != 6 {
		t.Fatalf("upcoming length = %d", len(profile.UpcomingEvents))
	}
	if profile.UpcomingEvents[0].ID != needsFinalize || profile.UpcomingEvents[1].ID != upcomingAmbiguous || profile.UpcomingEvents[2].ID != upcomingNormal || profile.UpcomingEvents[3].ID != upcomingAttending || profile.UpcomingEvents[4].ID != upcomingConfirmed || profile.UpcomingEvents[5].ID != creatorDeclined {
		t.Errorf("unexpected upcoming order: %+v", profile.UpcomingEvents)
	}
	if profile.UpcomingTotal != 6 || profile.PastTotal != 4 {
		t.Errorf("unexpected totals: %+v", profile)
	}
	if profile.PageSize != 50 {
		t.Errorf("unexpected page size: %+v", profile)
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	for _, forbidden := range []string{"hide_past_events", "misskey_token", "is_admin", "notify_on_event_day", "last_login_at"} {
		if _, ok := raw[forbidden]; ok {
			t.Errorf("forbidden key %s in profile response", forbidden)
		}
	}

	if _, err := db.Exec(`UPDATE users SET hide_past_events=true WHERE id=$1`, target); err != nil {
		t.Fatalf("hide past: %v", err)
	}
	hiddenRec := env.request(t, http.MethodGet, "/api/users/"+target.String()+"/profile", "", viewerToken)
	if hiddenRec.Code != http.StatusOK {
		t.Fatalf("hidden profile status = %d", hiddenRec.Code)
	}
	var hiddenProfile model.UserProfile
	if err := json.Unmarshal(hiddenRec.Body.Bytes(), &hiddenProfile); err != nil {
		t.Fatalf("decode hidden profile: %v", err)
	}
	if len(hiddenProfile.PastEvents) != 0 || hiddenProfile.PastTotal != 0 {
		t.Errorf("past events leaked when hidden: %+v", hiddenProfile)
	}
	assertProfileEventIDSet(t, "hidden upcoming", hiddenProfile.UpcomingEvents,
		upcomingNormal, upcomingAttending, upcomingConfirmed, upcomingAmbiguous, needsFinalize, creatorDeclined)

	targetToken := env.tokenFor(t, target)
	selfRec := env.request(t, http.MethodGet, "/api/users/"+target.String()+"/profile", "", targetToken)
	if selfRec.Code != http.StatusOK {
		t.Fatalf("self profile status = %d", selfRec.Code)
	}
	var selfProfile model.UserProfile
	if err := json.Unmarshal(selfRec.Body.Bytes(), &selfProfile); err != nil {
		t.Fatalf("decode self profile: %v", err)
	}
	if len(selfProfile.PastEvents) != 0 {
		t.Errorf("self profile should obey hide setting: %+v", selfProfile.PastEvents)
	}

	eventRec := env.request(t, http.MethodGet, "/api/events/"+upcomingNormal.String(), "", viewerToken)
	if eventRec.Code != http.StatusOK {
		t.Fatalf("event detail status = %d body=%s", eventRec.Code, eventRec.Body.String())
	}
	var eventRaw map[string]json.RawMessage
	if err := json.Unmarshal(eventRec.Body.Bytes(), &eventRaw); err != nil {
		t.Fatalf("decode event raw: %v", err)
	}
	var creatorRaw map[string]json.RawMessage
	if err := json.Unmarshal(eventRaw["creator"], &creatorRaw); err != nil {
		t.Fatalf("decode creator: %v", err)
	}
	for _, forbidden := range []string{"bio", "hide_past_events"} {
		if _, ok := creatorRaw[forbidden]; ok {
			t.Errorf("forbidden key %s leaked in event creator", forbidden)
		}
	}
}

func TestProfileEndpointAccessControlAndErrors(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	env := newProfileTestEnv(t, db)
	active := seedProfileUser(t, db, "profile-active", "misskey.example", true)
	inactive := seedProfileUser(t, db, "profile-inactive", "misskey.example", false)
	blockedHost := seedProfileUser(t, db, "profile-blocked", "blocked.example", true)
	viewer := seedProfileUser(t, db, "profile-viewer", "misskey.example", true)
	viewerToken := env.tokenFor(t, viewer)
	base := "/api/users/"

	if rec := env.request(t, http.MethodGet, base+active.String()+"/profile", "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated status = %d", rec.Code)
	}
	if rec := env.request(t, http.MethodGet, base+inactive.String()+"/profile", "", viewerToken); rec.Code != http.StatusNotFound {
		t.Errorf("inactive target status = %d", rec.Code)
	}
	if rec := env.request(t, http.MethodGet, base+blockedHost.String()+"/profile", "", viewerToken); rec.Code != http.StatusNotFound {
		t.Errorf("blocked host target status = %d", rec.Code)
	}
	if rec := env.request(t, http.MethodGet, base+uuid.NewString()+"/profile", "", viewerToken); rec.Code != http.StatusNotFound {
		t.Errorf("missing target status = %d", rec.Code)
	}
	if rec := env.request(t, http.MethodGet, base+"not-a-uuid/profile", "", viewerToken); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid id status = %d", rec.Code)
	}
	inactiveToken, err := env.jwtManager.GenerateAccessToken(model.User{ID: inactive})
	if err != nil {
		t.Fatalf("inactive token: %v", err)
	}
	if rec := env.request(t, http.MethodGet, base+active.String()+"/profile", "", inactiveToken); rec.Code != http.StatusUnauthorized {
		t.Errorf("inactive requester status = %d", rec.Code)
	}
}

func TestProfileEventLoadMore(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	env := newProfileTestEnv(t, db)
	target := seedProfileUser(t, db, "profile-many", "misskey.example", true)
	viewer := seedProfileUser(t, db, "profile-many-viewer", "misskey.example", true)
	baseTime := time.Now().Add(24 * time.Hour)
	for i := 0; i < 51; i++ {
		insertProfileEvent(t, db, profileEventSeed{
			creator:   target,
			title:     "upcoming-" + string(rune('A'+i%26)),
			eventDate: timePtr(baseTime.Add(time.Duration(i) * time.Hour)),
			deadline:  timePtr(baseTime.Add(-time.Hour)),
		})
	}
	pastBase := time.Now().Add(-72 * time.Hour)
	for i := 0; i < 55; i++ {
		insertProfileEvent(t, db, profileEventSeed{
			creator:   target,
			title:     "past-" + string(rune('A'+i%26)),
			status:    model.EventStatusCompleted,
			eventDate: timePtr(pastBase.Add(time.Duration(i) * time.Hour)),
		})
	}
	first, err := env.profileSvc.GetProfile(target)
	if err != nil {
		t.Fatalf("get profile: %v", err)
	}
	if len(first.UpcomingEvents) != 50 || first.UpcomingTotal != 51 {
		t.Errorf("initial upcoming len=%d total=%d", len(first.UpcomingEvents), first.UpcomingTotal)
	}
	if len(first.PastEvents) != 50 || first.PastTotal != 55 {
		t.Errorf("initial past len=%d total=%d", len(first.PastEvents), first.PastTotal)
	}
	if first.PageSize != 50 {
		t.Errorf("page size = %d", first.PageSize)
	}
	moreUpcoming, err := env.profileSvc.GetProfileEvents(target, "upcoming", 50)
	if err != nil {
		t.Fatalf("load more upcoming: %v", err)
	}
	if len(moreUpcoming.Events) != 1 || moreUpcoming.Total != 51 || moreUpcoming.HasMore {
		t.Errorf("more upcoming = %+v", moreUpcoming)
	}
	firstSet := profileEventIDSet(first.UpcomingEvents)
	for _, event := range moreUpcoming.Events {
		if firstSet[event.ID] {
			t.Errorf("load more duplicated first batch event %s", event.ID)
		}
	}
	morePast, err := env.profileSvc.GetProfileEvents(target, "past", 50)
	if err != nil {
		t.Fatalf("load more past: %v", err)
	}
	if len(morePast.Events) != 5 || morePast.Total != 55 || morePast.HasMore {
		t.Errorf("more past = %+v", morePast)
	}
	pastFirstSet := profileEventIDSet(first.PastEvents)
	for _, event := range morePast.Events {
		if pastFirstSet[event.ID] {
			t.Errorf("load more past duplicated first batch event %s", event.ID)
		}
	}
	firstPage, err := env.profileSvc.GetProfileEvents(target, "past", 0)
	if err != nil {
		t.Fatalf("load more past first page: %v", err)
	}
	if len(firstPage.Events) != 50 || firstPage.Total != 55 || !firstPage.HasMore {
		t.Errorf("first past page = len %d total %d has_more %v", len(firstPage.Events), firstPage.Total, firstPage.HasMore)
	}
	empty, err := env.profileSvc.GetProfileEvents(target, "upcoming", 500)
	if err != nil {
		t.Fatalf("load more empty: %v", err)
	}
	if len(empty.Events) != 0 || empty.Total != 51 || empty.HasMore {
		t.Errorf("empty page = %+v", empty)
	}
	if _, err := env.profileSvc.GetProfileEvents(target, "invalid", 0); err == nil {
		t.Error("invalid type should fail")
	}

	viewerToken := env.tokenFor(t, viewer)
	rec := env.request(t, http.MethodGet, "/api/users/"+target.String()+"/profile/events?type=upcoming&offset=50", "", viewerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("events endpoint status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("events cache header = %q", rec.Header().Get("Cache-Control"))
	}
	var viaHTTP model.ProfileEventPage
	if err := json.Unmarshal(rec.Body.Bytes(), &viaHTTP); err != nil {
		t.Fatalf("decode events page: %v", err)
	}
	if len(viaHTTP.Events) != 1 || viaHTTP.Total != 51 || viaHTTP.HasMore {
		t.Errorf("http events page = %+v", viaHTTP)
	}
	negativeOffset := env.request(t, http.MethodGet, "/api/users/"+target.String()+"/profile/events?type=upcoming&offset=-5", "", viewerToken)
	if negativeOffset.Code != http.StatusOK {
		t.Fatalf("negative offset status = %d", negativeOffset.Code)
	}
	var negativePage model.ProfileEventPage
	if err := json.Unmarshal(negativeOffset.Body.Bytes(), &negativePage); err != nil {
		t.Fatalf("decode negative offset page: %v", err)
	}
	if len(negativePage.Events) != 50 || negativePage.Total != 51 {
		t.Errorf("negative offset page = len %d total %d", len(negativePage.Events), negativePage.Total)
	}
	if rec := env.request(t, http.MethodGet, "/api/users/"+target.String()+"/profile/events?type=invalid", "", viewerToken); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid type status = %d", rec.Code)
	}
	if rec := env.request(t, http.MethodGet, "/api/users/"+target.String()+"/profile/events?type=upcoming", "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated events status = %d", rec.Code)
	}
	if _, err := db.Exec(`UPDATE users SET hide_past_events=true WHERE id=$1`, target); err != nil {
		t.Fatalf("hide past: %v", err)
	}
	hidden, err := env.profileSvc.GetProfileEvents(target, "past", 0)
	if err != nil {
		t.Fatalf("hidden past events: %v", err)
	}
	if len(hidden.Events) != 0 || hidden.Total != 0 || hidden.HasMore {
		t.Errorf("hidden past page = %+v", hidden)
	}
}
