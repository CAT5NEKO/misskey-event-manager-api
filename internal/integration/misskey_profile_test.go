package integration

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"miSchedule/internal/auth"
	"miSchedule/internal/config"
	"miSchedule/internal/service"

	"github.com/google/uuid"
)

type misskeyProfileMock struct {
	server *httptest.Server
	mu     sync.Mutex
	counts map[string]int
	last   string
}

func newMisskeyProfileMock(t *testing.T) *misskeyProfileMock {
	t.Helper()
	m := &misskeyProfileMock{counts: make(map[string]int)}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/i" {
			http.NotFound(w, r)
			return
		}
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		m.mu.Lock()
		m.counts[token]++
		m.last = r.Header.Get("Authorization")
		m.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch token {
		case "token-alpha":
			json.NewEncoder(w).Encode(map[string]string{"description": "Alpha の自己紹介\n😀 <b>plain</b>"})
		case "token-beta":
			json.NewEncoder(w).Encode(map[string]string{"description": "Beta bio"})
		case "token-null":
			json.NewEncoder(w).Encode(map[string]any{"description": nil})
		case "token-missing":
			json.NewEncoder(w).Encode(map[string]any{})
		case "token-nonstring":
			json.NewEncoder(w).Encode(map[string]any{"description": 123})
		case "token-whitespace":
			json.NewEncoder(w).Encode(map[string]string{"description": "  \n "})
		case "token-concurrent":
			time.Sleep(80 * time.Millisecond)
			json.NewEncoder(w).Encode(map[string]string{"description": "Concurrent bio"})
		case "token-401":
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
		case "token-403":
			w.WriteHeader(http.StatusForbidden)
			json.NewEncoder(w).Encode(map[string]string{"error": "forbidden"})
		case "token-500":
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]string{"error": "server error"})
		case "token-invalid":
			w.Write([]byte("not-json"))
		default:
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]string{"error": "not found"})
		}
	}))
	t.Cleanup(m.server.Close)
	return m
}

func (m *misskeyProfileMock) count(token string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.counts[token]
}

func TestMisskeyProfileEndpointFetchCacheAndIsolation(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	mock := newMisskeyProfileMock(t)
	cfg := &config.Config{
		DevMode:          true,
		AllowedInstances: []string{"misskey.example"},
		HostResolveMap:   map[string]string{"misskey.example": mock.server.URL},
	}
	env := newProfileTestEnvWithConfig(t, db, cfg)
	tc, err := auth.NewTokenCrypto(integrationEncryptionKey)
	if err != nil {
		t.Fatalf("crypto: %v", err)
	}
	seed := func(username, token string) (uuid.UUID, string) {
		id := seedProfileUser(t, db, username, "misskey.example", true)
		encrypted, err := tc.Encrypt(token)
		if err != nil {
			t.Fatalf("encrypt %s: %v", username, err)
		}
		if err := env.userRepo.UpdateToken(id, encrypted); err != nil {
			t.Fatalf("update token %s: %v", username, err)
		}
		return id, env.tokenFor(t, id)
	}
	alphaID, alphaJWT := seed("misskey-alpha", "token-alpha")
	betaID, betaJWT := seed("misskey-beta", "token-beta")
	if _, err := db.Exec(`UPDATE users SET bio='existing bio', hide_past_events=true WHERE id=$1`, alphaID); err != nil {
		t.Fatalf("seed alpha profile: %v", err)
	}

	if rec := env.request(t, http.MethodGet, "/api/auth/me/profile/misskey", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", rec.Code)
	}

	rec := env.request(t, http.MethodGet, "/api/auth/me/profile/misskey", "", alphaJWT)
	if rec.Code != http.StatusOK {
		t.Fatalf("alpha status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Pragma") != "no-cache" {
		t.Errorf("cache headers = %q %q", rec.Header().Get("Cache-Control"), rec.Header().Get("Pragma"))
	}
	var raw map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode alpha: %v", err)
	}
	if len(raw) != 1 || raw["bio"] != "Alpha の自己紹介\n😀 <b>plain</b>" {
		t.Errorf("alpha response = %+v", raw)
	}
	if strings.Contains(rec.Body.String(), "token-alpha") {
		t.Error("response leaked misskey token")
	}
	if got := mock.count("token-alpha"); got != 1 {
		t.Fatalf("alpha upstream count = %d, want 1", got)
	}
	mock.mu.Lock()
	lastAuth := mock.last
	mock.mu.Unlock()
	if lastAuth != "Bearer token-alpha" {
		t.Errorf("upstream auth = %q", lastAuth)
	}

	var bio string
	var hide bool
	if err := db.QueryRow(`SELECT bio, hide_past_events FROM users WHERE id=$1`, alphaID).Scan(&bio, &hide); err != nil {
		t.Fatalf("query alpha: %v", err)
	}
	if bio != "existing bio" || !hide {
		t.Errorf("fetch changed profile: bio=%q hide=%v", bio, hide)
	}

	if rec := env.request(t, http.MethodGet, "/api/auth/me/profile/misskey", "", alphaJWT); rec.Code != http.StatusOK {
		t.Fatalf("cached alpha status = %d", rec.Code)
	}
	if got := mock.count("token-alpha"); got != 1 {
		t.Fatalf("cached alpha upstream count = %d, want 1", got)
	}

	betaRec := env.request(t, http.MethodGet, "/api/auth/me/profile/misskey", "", betaJWT)
	if betaRec.Code != http.StatusOK {
		t.Fatalf("beta status = %d body=%s", betaRec.Code, betaRec.Body.String())
	}
	var betaRaw map[string]string
	if err := json.Unmarshal(betaRec.Body.Bytes(), &betaRaw); err != nil || betaRaw["bio"] != "Beta bio" {
		t.Fatalf("beta response = %+v err=%v", betaRaw, err)
	}
	if got := mock.count("token-beta"); got != 1 {
		t.Fatalf("beta upstream count = %d, want 1", got)
	}
	if got := mock.count("token-alpha"); got != 1 {
		t.Fatalf("alpha upstream count after beta = %d, want 1", got)
	}
	if user, err := env.userRepo.FindByID(betaID); err != nil || user == nil || user.Bio != "" || user.HidePastEvents {
		t.Errorf("beta profile changed: %+v err=%v", user, err)
	}
}

func TestMisskeyProfileEndpointErrorsAndRelogin(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	mock := newMisskeyProfileMock(t)
	cfg := &config.Config{
		DevMode:          true,
		AllowedInstances: []string{"misskey.example"},
		HostResolveMap:   map[string]string{"misskey.example": mock.server.URL},
	}
	env := newProfileTestEnvWithConfig(t, db, cfg)
	tc, err := auth.NewTokenCrypto(integrationEncryptionKey)
	if err != nil {
		t.Fatalf("crypto: %v", err)
	}
	seed := func(username, token string) (uuid.UUID, string) {
		id := seedProfileUser(t, db, username, "misskey.example", true)
		if token != "" {
			encrypted, err := tc.Encrypt(token)
			if err != nil {
				t.Fatalf("encrypt %s: %v", username, err)
			}
			if err := env.userRepo.UpdateToken(id, encrypted); err != nil {
				t.Fatalf("update token %s: %v", username, err)
			}
		}
		return id, env.tokenFor(t, id)
	}
	assertError := func(t *testing.T, token, wantMessage string) {
		t.Helper()
		rec := env.request(t, http.MethodGet, "/api/auth/me/profile/misskey", "", token)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
		var payload map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || payload["error"] != wantMessage {
			t.Errorf("error payload = %+v err=%v, want %q", payload, err, wantMessage)
		}
	}

	_, unauthJWT := seed("misskey-401", "token-401")
	assertError(t, unauthJWT, "Misskeyの認証が無効です。再度ログインしてください")
	assertError(t, unauthJWT, "Misskeyの認証が無効です。再度ログインしてください")
	if got := mock.count("token-401"); got != 1 {
		t.Fatalf("negative cache count = %d, want 1", got)
	}

	_, forbiddenJWT := seed("misskey-403", "token-403")
	assertError(t, forbiddenJWT, "Misskeyの認証が無効です。再度ログインしてください")
	_, serverErrJWT := seed("misskey-500", "token-500")
	assertError(t, serverErrJWT, "Misskeyのプロフィールを取得できませんでした")
	assertError(t, serverErrJWT, "Misskeyのプロフィールを取得できませんでした")
	if got := mock.count("token-500"); got != 1 {
		t.Fatalf("500 negative cache count = %d, want 1", got)
	}
	_, invalidJWT := seed("misskey-invalid", "token-invalid")
	assertError(t, invalidJWT, "Misskeyのプロフィールを取得できませんでした")

	for _, tc := range []struct {
		username string
		token    string
		want     string
	}{
		{"misskey-null", "token-null", ""},
		{"misskey-missing", "token-missing", ""},
		{"misskey-nonstring", "token-nonstring", ""},
		{"misskey-whitespace", "token-whitespace", "  \n "},
	} {
		_, jwt := seed(tc.username, tc.token)
		rec := env.request(t, http.MethodGet, "/api/auth/me/profile/misskey", "", jwt)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d body=%s", tc.username, rec.Code, rec.Body.String())
		}
		var payload map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || payload["bio"] != tc.want {
			t.Errorf("%s payload = %+v err=%v, want %q", tc.username, payload, err, tc.want)
		}
	}

	_, noTokenJWT := seed("misskey-no-token", "")
	assertError(t, noTokenJWT, "Misskeyの認証が無効です。再度ログインしてください")

	corruptID, corruptJWT := seed("misskey-corrupt", "token-alpha")
	if err := env.userRepo.UpdateToken(corruptID, "not-base64"); err != nil {
		t.Fatalf("corrupt token: %v", err)
	}
	assertError(t, corruptJWT, "Misskeyのプロフィールを取得できませんでした")

	reloginID, reloginJWT := seed("misskey-relogin", "token-401")
	assertError(t, reloginJWT, "Misskeyの認証が無効です。再度ログインしてください")
	if got := mock.count("token-401"); got != 2 {
		t.Fatalf("token-401 count after second user = %d, want 2", got)
	}
	encrypted, err := tc.Encrypt("token-alpha")
	if err != nil {
		t.Fatalf("encrypt relogin: %v", err)
	}
	if err := env.userRepo.UpdateToken(reloginID, encrypted); err != nil {
		t.Fatalf("update relogin token: %v", err)
	}
	reloginRec := env.request(t, http.MethodGet, "/api/auth/me/profile/misskey", "", reloginJWT)
	if reloginRec.Code != http.StatusOK {
		t.Fatalf("relogin status = %d body=%s", reloginRec.Code, reloginRec.Body.String())
	}
	var reloginPayload map[string]string
	if err := json.Unmarshal(reloginRec.Body.Bytes(), &reloginPayload); err != nil || reloginPayload["bio"] != "Alpha の自己紹介\n😀 <b>plain</b>" {
		t.Errorf("relogin payload = %+v err=%v", reloginPayload, err)
	}

	blockedID := seedProfileUser(t, db, "misskey-blocked", "blocked.example", true)
	encryptedBlocked, _ := tc.Encrypt("token-blocked")
	if err := env.userRepo.UpdateToken(blockedID, encryptedBlocked); err != nil {
		t.Fatalf("blocked token: %v", err)
	}
	if _, err := env.authService.GetMisskeyProfileBio(context.Background(), blockedID); !errors.Is(err, service.ErrMisskeyProfileUnavailable) {
		t.Fatalf("blocked host err = %v", err)
	}
	if got := mock.count("token-blocked"); got != 0 {
		t.Fatalf("blocked host upstream count = %d, want 0", got)
	}
}

func TestMisskeyProfileEndpointConcurrentSingleflight(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	mock := newMisskeyProfileMock(t)
	cfg := &config.Config{
		DevMode:          true,
		AllowedInstances: []string{"misskey.example"},
		HostResolveMap:   map[string]string{"misskey.example": mock.server.URL},
	}
	env := newProfileTestEnvWithConfig(t, db, cfg)
	tc, err := auth.NewTokenCrypto(integrationEncryptionKey)
	if err != nil {
		t.Fatalf("crypto: %v", err)
	}
	userID := seedProfileUser(t, db, "misskey-concurrent", "misskey.example", true)
	encrypted, err := tc.Encrypt("token-concurrent")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if err := env.userRepo.UpdateToken(userID, encrypted); err != nil {
		t.Fatalf("update token: %v", err)
	}
	user, err := env.userRepo.FindByID(userID)
	if err != nil || user == nil {
		t.Fatalf("load user: %v", err)
	}
	jwt, err := env.jwtManager.GenerateAccessToken(*user)
	if err != nil {
		t.Fatalf("generate jwt: %v", err)
	}
	const workers = 6
	type result struct {
		status int
		body   string
	}
	results := make(chan result, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/api/auth/me/profile/misskey", nil)
			req.RemoteAddr = "127.0.0.1:12345"
			req.Header.Set("Authorization", "Bearer "+jwt)
			rec := httptest.NewRecorder()
			env.router.ServeHTTP(rec, req)
			results <- result{status: rec.Code, body: rec.Body.String()}
		}()
	}
	wg.Wait()
	close(results)
	var success atomic.Int32
	for res := range results {
		if res.status != http.StatusOK {
			t.Errorf("concurrent status = %d body=%s", res.status, res.body)
			continue
		}
		var payload map[string]string
		if err := json.Unmarshal([]byte(res.body), &payload); err != nil || payload["bio"] != "Concurrent bio" {
			t.Errorf("concurrent payload = %q err=%v", res.body, err)
			continue
		}
		success.Add(1)
	}
	if success.Load() != workers {
		t.Fatalf("success count = %d, want %d", success.Load(), workers)
	}
	if got := mock.count("token-concurrent"); got != 1 {
		t.Fatalf("concurrent upstream count = %d, want 1", got)
	}
}
