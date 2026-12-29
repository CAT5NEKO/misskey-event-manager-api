package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGeneralLimitAppliesToBrandingAssets(t *testing.T) {
	limiter := NewRateLimiter()
	handler := limiter.GeneralLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	limited := false
	for i := 0; i < 80; i++ {
		req := httptest.NewRequest(http.MethodGet, "/branding/icon", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("repeated branding asset requests were never rate limited")
	}
}

func TestGeneralLimitKeepsApiBudgetSeparate(t *testing.T) {
	limiter := NewRateLimiter()
	handler := limiter.GeneralLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for i := 0; i < 60; i++ {
		req := httptest.NewRequest(http.MethodGet, "/branding/icon", nil)
		handler.ServeHTTP(httptest.NewRecorder(), req)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/events", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("api request after exhausting asset burst = %d, want 200", rec.Code)
	}
}
