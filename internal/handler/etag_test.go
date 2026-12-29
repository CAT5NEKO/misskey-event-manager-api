package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStrongETagChangesWithContent(t *testing.T) {
	a := strongETag([]byte("first"))
	b := strongETag([]byte("second"))
	if a == b {
		t.Errorf("different content produced same etag: %s", a)
	}
	if a != strongETag([]byte("first")) {
		t.Errorf("same content must produce same etag")
	}
}

func TestEtagMatches(t *testing.T) {
	etag := `"abc"`
	cases := []struct {
		header string
		want   bool
	}{
		{"", false},
		{"*", true},
		{etag, true},
		{`"other"`, false},
		{`"other", "abc"`, true},
		{`W/"abc"`, true},
	}
	for _, c := range cases {
		if got := etagMatches(c.header, etag); got != c.want {
			t.Errorf("etagMatches(%q) = %v, want %v", c.header, got, c.want)
		}
	}
}

func TestBrandingAssetCacheEvictsOldest(t *testing.T) {
	cache := newBrandingAssetCache(2)
	cache.set("a", []byte("1"))
	cache.set("b", []byte("2"))
	if _, ok := cache.get("a"); !ok {
		t.Fatal("a should be cached")
	}
	cache.set("c", []byte("3"))
	if _, ok := cache.get("a"); ok {
		t.Error("oldest entry should be evicted")
	}
	if data, ok := cache.get("c"); !ok || string(data) != "3" {
		t.Errorf("c = %q %v", data, ok)
	}
}

func TestWriteAssetReturnsNotModified(t *testing.T) {
	data := []byte("asset")
	etag := strongETag(data)
	req := httptest.NewRequest(http.MethodGet, "/branding/icon", nil)
	req.Header.Set("If-None-Match", etag)
	rec := httptest.NewRecorder()
	writeAsset(rec, req, "image/png", "no-cache", data)
	if rec.Code != http.StatusNotModified {
		t.Fatalf("status = %d, want 304", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("304 response must not have a body")
	}
	if rec.Header().Get("ETag") != etag {
		t.Errorf("etag header = %q", rec.Header().Get("ETag"))
	}

	req2 := httptest.NewRequest(http.MethodGet, "/branding/icon", nil)
	rec2 := httptest.NewRecorder()
	writeAsset(rec2, req2, "image/png", "no-cache", data)
	if rec2.Code != http.StatusOK || rec2.Body.String() != "asset" {
		t.Errorf("response = %d %q", rec2.Code, rec2.Body.String())
	}
	if rec2.Header().Get("Content-Type") != "image/png" {
		t.Errorf("content type = %q", rec2.Header().Get("Content-Type"))
	}
}
