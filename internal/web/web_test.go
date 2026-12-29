package web

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
)

const stubIndex = `<!doctype html>
<html lang="ja">
  <head>
    <meta charset="UTF-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1.0" />
    <title>miSchedule</title>
    <meta property="og:title" content="miSchedule" />
    <meta property="og:description" content="miScheduleで予定を共有しよう" />
    <meta property="og:type" content="website" />
    <meta property="og:site_name" content="miSchedule" />
    <meta name="twitter:card" content="summary" />
    <script type="module" crossorigin src="/assets/index-test.js"></script>
  </head>
  <body>
    <div id="root"></div>
  </body>
</html>`

func newTestSPA(t *testing.T, get EventOGPGetter) *SPA {
	t.Helper()
	return newTestSPAWithAppName(t, get, func() string { return "" })
}

func newTestSPAWithAppName(t *testing.T, get EventOGPGetter, getAppName AppNameGetter) *SPA {
	t.Helper()
	fsys := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte(stubIndex)}}
	spa, err := NewSPA(fsys, get, getAppName)
	if err != nil {
		t.Fatalf("NewSPA: %v", err)
	}
	return spa
}

func newTestSPAWithBranding(t *testing.T, get EventOGPGetter, getBrand BrandingGetter) *SPA {
	t.Helper()
	spa := newTestSPAWithAppName(t, get, func() string { return "" })
	spa.SetBrandingGetter(getBrand)
	return spa
}

func TestSPAInjectsAppName(t *testing.T) {
	spa := newTestSPAWithAppName(t, func(id uuid.UUID) (EventOGPMeta, error) {
		return EventOGPMeta{}, nil
	}, func() string {
		return `My$1<App>&"'`
	})

	rec := httptest.NewRecorder()
	spa.ServeHTTP(rec, httptest.NewRequest("GET", "/admin/settings", nil))

	body := rec.Body.String()
	escaped := `My$1&lt;App&gt;&amp;&#34;&#39;`
	if !strings.Contains(body, "<title>"+escaped+"</title>") {
		t.Errorf("title not injected literally: %s", body)
	}
	if !strings.Contains(body, `property="og:title" content="`+escaped+`"`) {
		t.Errorf("og:title not injected literally: %s", body)
	}
	if !strings.Contains(body, `property="og:site_name" content="`+escaped+`"`) {
		t.Errorf("og:site_name not injected literally: %s", body)
	}
	if !strings.Contains(body, `property="og:description" content="`+escaped+`で予定を共有しよう"`) {
		t.Errorf("og:description not injected literally: %s", body)
	}
	if strings.Contains(body, "miSchedule") {
		t.Errorf("default app name must be replaced: %s", body)
	}
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
}

func TestSPAAppNameFallback(t *testing.T) {
	cases := []struct {
		name string
		get  AppNameGetter
	}{
		{"empty", func() string { return "" }},
		{"whitespace", func() string { return "   " }},
		{"control", func() string { return "Bad\nName" }},
		{"nil getter", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spa := newTestSPAWithAppName(t, nil, c.get)
			rec := httptest.NewRecorder()
			spa.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
			body := rec.Body.String()
			if !strings.Contains(body, "<title>miSchedule</title>") {
				t.Errorf("fallback title missing: %s", body)
			}
			if !strings.Contains(body, `property="og:site_name" content="miSchedule"`) {
				t.Errorf("fallback site_name missing: %s", body)
			}
		})
	}
}

func TestSPAEventPageKeepsEventTitleWithCustomAppName(t *testing.T) {
	id := uuid.New()
	spa := newTestSPAWithAppName(t, func(id uuid.UUID) (EventOGPMeta, error) {
		return EventOGPMeta{Title: "EVENT"}, nil
	}, func() string {
		return "CustomApp"
	})

	rec := httptest.NewRecorder()
	spa.ServeHTTP(rec, httptest.NewRequest("GET", "/events/"+id.String(), nil))

	body := rec.Body.String()
	if !strings.Contains(body, "<title>EVENT</title>") {
		t.Errorf("event title not preserved: %s", body)
	}
	if !strings.Contains(body, `property="og:site_name" content="CustomApp"`) {
		t.Errorf("custom app name missing from og:site_name: %s", body)
	}
	if !strings.Contains(body, `property="og:description" content="`+OGPDescription+`"`) {
		t.Errorf("event og:description not injected: %s", body)
	}
}

func TestSPAInjectsEventOGP(t *testing.T) {
	var forwarded uuid.UUID
	get := func(id uuid.UUID) (EventOGPMeta, error) {
		forwarded = id
		return EventOGPMeta{Title: "パーティー$1B<&>"}, nil
	}
	spa := newTestSPA(t, get)

	id := uuid.New()
	req := httptest.NewRequest("GET", "/events/"+id.String(), nil)
	req.Host = "example.com"
	rec := httptest.NewRecorder()
	spa.ServeHTTP(rec, req)

	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if forwarded != id {
		t.Errorf("getOGP received %v, want %v", forwarded, id)
	}
	// "$1" must be literal, not a regexp group expansion.
	escapedTitle := "パーティー$1B&lt;&amp;&gt;"
	if !strings.Contains(body, "<title>"+escapedTitle+"</title>") {
		t.Errorf("title not injected literally (regexp $-injection?): %s", body)
	}
	if strings.Contains(body, "<title>miSchedule</title>") {
		t.Errorf("base title must be replaced: %s", body)
	}
	if !strings.Contains(body, `property="og:title" content="`+escapedTitle+`"`) {
		t.Errorf("og:title not injected literally: %s", body)
	}
	if !strings.Contains(body, `property="og:description" content="`+OGPDescription+`"`) {
		t.Errorf("og:description not injected: %s", body)
	}
	if !strings.Contains(body, `property="og:url" content="http://example.com/events/`+id.String()+`"`) {
		t.Errorf("og:url not exactly injected: %s", body)
	}
	if !strings.Contains(body, `src="/assets/index-test.js"`) {
		t.Errorf("base html mangled: %s", body)
	}
}

func TestSPAInjectsOGPImageWhenPresent(t *testing.T) {
	id := uuid.New()
	updated := time.Unix(1700000000, 0)
	spa := newTestSPA(t, func(id uuid.UUID) (EventOGPMeta, error) {
		return EventOGPMeta{Title: "t", HasImage: true, UpdatedAt: updated, Width: 800, Height: 400}, nil
	})

	req := httptest.NewRequest("GET", "/events/"+id.String(), nil)
	req.Host = "example.com"
	rec := httptest.NewRecorder()
	spa.ServeHTTP(rec, req)

	body := rec.Body.String()
	wantImage := `property="og:image" content="http://example.com/api/ogp/events/` + id.String() + `/image?v=1700000000000000000"`
	if !strings.Contains(body, wantImage) {
		t.Errorf("og:image not injected with versioned url: %s", body)
	}
	if !strings.Contains(body, `property="og:image:type" content="image/jpeg"`) {
		t.Errorf("og:image:type missing")
	}
	if !strings.Contains(body, `property="og:image:width" content="800"`) {
		t.Errorf("og:image:width must reflect actual size: %s", body)
	}
	if !strings.Contains(body, `property="og:image:height" content="400"`) {
		t.Errorf("og:image:height must reflect actual size: %s", body)
	}
	if !strings.Contains(body, `name="twitter:card" content="summary_large_image"`) {
		t.Errorf("twitter:card must switch to summary_large_image: %s", body)
	}
	if strings.Contains(body, `name="twitter:card" content="summary"`) {
		t.Errorf("base summary card must be replaced: %s", body)
	}
}

func TestSPAEventWithoutImageUsesDefaultOGPImage(t *testing.T) {
	id := uuid.New()
	spa := newTestSPAWithBranding(t, func(id uuid.UUID) (EventOGPMeta, error) {
		return EventOGPMeta{Title: "t", HasImage: false}, nil
	}, func() BrandingMeta {
		return BrandingMeta{Accent: "#336699", Revision: "123-336699", HasCustomImage: true}
	})

	req := httptest.NewRequest("GET", "/events/"+id.String(), nil)
	req.Host = "example.com"
	rec := httptest.NewRecorder()
	spa.ServeHTTP(rec, req)

	body := rec.Body.String()
	if !strings.Contains(body, `property="og:image" content="http://example.com/branding/og-image?v=123-336699"`) {
		t.Errorf("default og:image fallback missing: %s", body)
	}
	if !strings.Contains(body, `property="og:image:width" content="1200"`) {
		t.Errorf("default og:image width missing: %s", body)
	}
	if !strings.Contains(body, `property="og:image:height" content="630"`) {
		t.Errorf("default og:image height missing: %s", body)
	}
	if !strings.Contains(body, `name="twitter:card" content="summary_large_image"`) {
		t.Errorf("twitter:card should be summary_large_image: %s", body)
	}
	if !strings.Contains(body, `<link rel="preload" as="image" href="/branding/icon?v=123-336699">`) {
		t.Errorf("custom logo preload missing: %s", body)
	}
	if !strings.Contains(body, `<meta name="app-logo" content="/branding/icon?v=123-336699">`) {
		t.Errorf("app-logo meta missing: %s", body)
	}
	if !strings.Contains(body, `<link rel="stylesheet" href="/branding/theme.css?v=336699">`) {
		t.Errorf("theme css link missing: %s", body)
	}
	if !strings.Contains(body, `<meta name="theme-color" content="#336699">`) {
		t.Errorf("theme-color missing: %s", body)
	}
}

func TestSPACustomBrandingDoesNotLeakPreloadWithoutCustomImage(t *testing.T) {
	spa := newTestSPAWithBranding(t, nil, func() BrandingMeta {
		return BrandingMeta{Accent: "#336699", Revision: "default-336699", HasCustomImage: false}
	})
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "example.com"
	rec := httptest.NewRecorder()
	spa.ServeHTTP(rec, req)
	body := rec.Body.String()
	if strings.Contains(body, `name="app-logo"`) {
		t.Errorf("app-logo must be omitted without custom image: %s", body)
	}
	if strings.Contains(body, `rel="preload" as="image"`) {
		t.Errorf("preload must be omitted without custom image: %s", body)
	}
	if !strings.Contains(body, `property="og:image" content="http://example.com/branding/og-image?v=default-336699"`) {
		t.Errorf("generated default og:image must still be present: %s", body)
	}
}

func TestSPAEscapesForwardedHostInOGURL(t *testing.T) {
	spa := newTestSPA(t, func(id uuid.UUID) (EventOGPMeta, error) { return EventOGPMeta{Title: "t"}, nil })
	req := httptest.NewRequest("GET", "/events/"+uuid.NewString(), nil)
	req.Header.Set("X-Forwarded-Host", `evil"><script>`)
	rec := httptest.NewRecorder()
	spa.ServeHTTP(rec, req)

	body := rec.Body.String()
	if strings.Contains(body, `<script>`) {
		t.Errorf("forwarded host must be HTML-escaped, got: %s", body)
	}
	if !strings.Contains(body, `content="http://evil&#34;&gt;&lt;script&gt;/`) {
		// html.EscapeString escapes " to &#34; and < > to &lt;&gt;
		t.Errorf("og:url not escaped as expected: %s", body)
	}
}

func TestSPAPathBoundaries(t *testing.T) {
	cases := []struct {
		name       string
		path       string
		wantStatus int
		wantTitle  bool
	}{
		{"api exact serves index", "/api", http.StatusOK, false},
		{"api prefix without slash serves index", "/apiX", http.StatusOK, false},
		{"api slash is 404", "/api/", http.StatusNotFound, false},
		{"event with trailing slash is plain index", "/events/" + uuid.NewString() + "/", http.StatusOK, false},
		{"event edit path is plain index", "/events/" + uuid.NewString() + "/edit", http.StatusOK, false},
		{"canonical event path injects", "/events/" + uuid.NewString(), http.StatusOK, true},
		{"uppercase hex event path injects", "/events/" + strings.ToUpper(uuid.NewString()), http.StatusOK, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spa := newTestSPA(t, func(id uuid.UUID) (EventOGPMeta, error) { return EventOGPMeta{Title: "EVENTTITLE"}, nil })
			rec := httptest.NewRecorder()
			spa.ServeHTTP(rec, httptest.NewRequest("GET", c.path, nil))
			if rec.Code != c.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, c.wantStatus)
			}
			hasInjected := strings.Contains(rec.Body.String(), "<title>EVENTTITLE</title>")
			if hasInjected != c.wantTitle {
				t.Errorf("injected=%v, want %v; body=%s", hasInjected, c.wantTitle, rec.Body.String())
			}
		})
	}
}

func TestSPANotFoundEventServesPlainIndex(t *testing.T) {
	get := func(id uuid.UUID) (EventOGPMeta, error) { return EventOGPMeta{}, nil }
	spa := newTestSPA(t, get)

	req := httptest.NewRequest("GET", "/events/"+uuid.NewString(), nil)
	rec := httptest.NewRecorder()
	spa.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), `<title>パーティー`) {
		t.Errorf("event title leaked for missing event")
	}
	if !strings.Contains(rec.Body.String(), "<title>miSchedule</title>") {
		t.Errorf("expected plain index, got: %s", rec.Body.String())
	}
}

func TestSPAUnknownAPIReturns404(t *testing.T) {
	spa := newTestSPA(t, func(id uuid.UUID) (EventOGPMeta, error) { return EventOGPMeta{Title: "x"}, nil })
	req := httptest.NewRequest("GET", "/api/nope", nil)
	rec := httptest.NewRecorder()
	spa.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestAbsoluteURL(t *testing.T) {
	cases := []struct {
		name     string
		host     string
		tls      bool
		fwdHost  string
		fwdProto string
		want     string
	}{
		{"plain http", "example.com", false, "", "", "http://example.com/events/abc"},
		{"tls gives https", "example.com", true, "", "", "https://example.com/events/abc"},
		{"forwarded proto https", "example.com", false, "", "https", "https://example.com/events/abc"},
		{"forwarded proto ftp stays https", "example.com", false, "", "ftp", "https://example.com/events/abc"},
		{"forwarded host without proto is http", "example.com", false, "app.netlify.app", "", "http://app.netlify.app/events/abc"},
		{"forwarded host and proto", "example.com", false, "app.netlify.app", "https", "https://app.netlify.app/events/abc"},
		{"empty host returns empty", "", false, "", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/events/abc?x=1", nil)
			r.Host = c.host
			if c.tls {
				r.TLS = &tls.ConnectionState{}
			}
			if c.fwdHost != "" {
				r.Header.Set("X-Forwarded-Host", c.fwdHost)
			}
			if c.fwdProto != "" {
				r.Header.Set("X-Forwarded-Proto", c.fwdProto)
			}
			if got := AbsoluteURL(r); got != c.want {
				t.Errorf("AbsoluteURL = %q, want %q", got, c.want)
			}
		})
	}
}

func TestOGPImageURL(t *testing.T) {
	id := uuid.New()
	updated := time.Unix(1700000000, 0)

	r := httptest.NewRequest("GET", "/events/"+id.String(), nil)
	r.Host = "example.com"
	if got := OGPImageURL(r, id, updated); got != "http://example.com/api/ogp/events/"+id.String()+"/image?v=1700000000000000000" {
		t.Errorf("OGPImageURL = %q", got)
	}

	r2 := httptest.NewRequest("GET", "/", nil)
	r2.Host = "api.example.com"
	r2.Header.Set("X-Forwarded-Proto", "https")
	if got := OGPImageURL(r2, id, time.Time{}); got != "https://api.example.com/api/ogp/events/"+id.String()+"/image" {
		t.Errorf("OGPImageURL without version = %q", got)
	}
}

func TestEventPageCanonicalURL(t *testing.T) {
	get := func(id uuid.UUID) (EventOGPMeta, error) { return EventOGPMeta{Title: "セミナー"}, nil }
	spa := newTestSPA(t, get)
	id := uuid.New()

	req := httptest.NewRequest("GET", "/public/events/"+id.String(), nil)
	req.Header.Set("X-Forwarded-Host", "app.netlify.app")
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	spa.EventPage(rec, req, id)

	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(body, `property="og:title" content="セミナー"`) {
		t.Errorf("og:title not injected: %s", body)
	}
	if !strings.Contains(body, `property="og:url" content="https://app.netlify.app/events/`+id.String()+`"`) {
		t.Errorf("canonical og:url missing: %s", body)
	}
}
