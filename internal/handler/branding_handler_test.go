package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBrandingIconRejectsUnknownSize(t *testing.T) {
	h := NewBrandingHandler(nil, nil)
	req := httptest.NewRequest(http.MethodGet, "/branding/icon?size=999", nil)
	rec := httptest.NewRecorder()
	h.Icon(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestBrandingIconSupportsETag(t *testing.T) {
	h := NewBrandingHandler(nil, nil)
	req := httptest.NewRequest(http.MethodGet, "/branding/icon?size=192", nil)
	rec := httptest.NewRecorder()
	h.Icon(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("content type = %q", rec.Header().Get("Content-Type"))
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("ETag missing")
	}

	nextReq := httptest.NewRequest(http.MethodGet, "/branding/icon?size=192", nil)
	nextReq.Header.Set("If-None-Match", etag)
	nextRec := httptest.NewRecorder()
	h.Icon(nextRec, nextReq)
	if nextRec.Code != http.StatusNotModified {
		t.Fatalf("conditional status = %d, want 304", nextRec.Code)
	}
	if nextRec.Body.Len() != 0 {
		t.Errorf("304 must not contain a body")
	}
}

func TestBrandingDefaultPreviewAndAssets(t *testing.T) {
	h := NewBrandingHandler(nil, nil)

	ogReq := httptest.NewRequest(http.MethodGet, "/branding/og-image?default=1", nil)
	ogRec := httptest.NewRecorder()
	h.OGImage(ogRec, ogReq)
	if ogRec.Code != http.StatusOK || ogRec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("default og response = %d %q", ogRec.Code, ogRec.Header().Get("Content-Type"))
	}

	themeReq := httptest.NewRequest(http.MethodGet, "/branding/theme.css?v=86b300", nil)
	themeRec := httptest.NewRecorder()
	h.ThemeCSS(themeRec, themeReq)
	if themeRec.Code != http.StatusOK || !strings.Contains(themeRec.Body.String(), "--ds-color-accent: #86b300") {
		t.Errorf("theme css = %d %q", themeRec.Code, themeRec.Body.String())
	}
	if themeRec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Errorf("theme cache = %q", themeRec.Header().Get("Cache-Control"))
	}

	headReq := httptest.NewRequest(http.MethodGet, "/api/app/head", nil)
	headReq.Host = "example.com"
	headRec := httptest.NewRecorder()
	h.AppHead(headRec, headReq)
	if headRec.Code != http.StatusOK {
		t.Fatalf("head status = %d", headRec.Code)
	}
	body := headRec.Body.String()
	if !strings.Contains(body, `property="og:image" content="http://example.com/branding/og-image?v=default-86b300"`) {
		t.Errorf("head missing default og image: %s", body)
	}
	if headRec.Header().Get("ETag") == "" {
		t.Errorf("head ETag missing")
	}

	configReq := httptest.NewRequest(http.MethodGet, "/api/app/config", nil)
	configRec := httptest.NewRecorder()
	h.AppConfig(configRec, configReq)
	if configRec.Code != http.StatusOK || !strings.Contains(configRec.Body.String(), `"app_name":"miSchedule"`) {
		t.Errorf("config response = %d %s", configRec.Code, configRec.Body.String())
	}
}
