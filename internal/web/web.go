package web

import (
	"html"
	"io/fs"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

const SiteName = "miSchedule"

const OGPDescription = "Misskeyユーザーと、スケジュールを共有しよう"

const DefaultAccentColor = "#86b300"

var eventIDRe = regexp.MustCompile(`^/events/([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})$`)

var managedHeadPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?is)<title>.*?</title>`),
	regexp.MustCompile(`(?is)<meta\s+[^>]*property="og:[^"]*"[^>]*>`),
	regexp.MustCompile(`(?is)<meta\s+[^>]*name="twitter:card"[^>]*>`),
	regexp.MustCompile(`(?is)<meta\s+[^>]*name="description"[^>]*>`),
	regexp.MustCompile(`(?is)<meta\s+[^>]*name="theme-color"[^>]*>`),
	regexp.MustCompile(`(?is)<meta\s+[^>]*name="app-logo"[^>]*>`),
	regexp.MustCompile(`(?is)<meta\s+[^>]*name="app-accent"[^>]*>`),
	regexp.MustCompile(`(?is)<link\s+[^>]*rel="icon"[^>]*>`),
	regexp.MustCompile(`(?is)<link\s+[^>]*rel="apple-touch-icon"[^>]*>`),
	regexp.MustCompile(`(?is)<link\s+[^>]*rel="manifest"[^>]*>`),
	regexp.MustCompile(`(?is)<link\s+[^>]*rel="preload"[^>]*>`),
	regexp.MustCompile(`(?is)<link\s+[^>]*href="/branding/theme\.css[^"]*"[^>]*>`),
}

func origin(r *http.Request) string {
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
		if host == "" {
			return ""
		}
	}
	scheme := "https"
	if v := r.Header.Get("X-Forwarded-Proto"); v == "http" {
		scheme = "http"
	} else if r.TLS == nil && v == "" {
		scheme = "http"
	}
	return scheme + "://" + host
}

func Origin(r *http.Request) string {
	return origin(r)
}

func AbsoluteURL(r *http.Request) string {
	o := origin(r)
	if o == "" {
		return ""
	}
	return o + r.URL.Path
}

type EventOGPMeta struct {
	Title     string
	HasImage  bool
	UpdatedAt time.Time
	Width     int
	Height    int
}

type EventOGPGetter func(id uuid.UUID) (EventOGPMeta, error)

type AppNameGetter func() string

type BrandingMeta struct {
	Accent         string
	Revision       string
	HasCustomImage bool
}

type BrandingGetter func() BrandingMeta

type SPA struct {
	assets     fs.FS
	base       []byte
	getOGP     EventOGPGetter
	getAppName AppNameGetter
	getBrand   BrandingGetter
}

func NewSPA(assets fs.FS, getOGP EventOGPGetter, getAppName AppNameGetter) (*SPA, error) {
	base, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		return nil, err
	}
	return &SPA{assets: assets, base: base, getOGP: getOGP, getAppName: getAppName}, nil
}

func (s *SPA) SetBrandingGetter(getter BrandingGetter) {
	s.getBrand = getter
}

func (s *SPA) AssetsHandler() http.Handler {
	fileServer := http.FileServer(http.FS(s.assets))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		fileServer.ServeHTTP(w, r)
	})
}

func (s *SPA) EventPage(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	meta, err := s.getOGP(id)
	if err != nil || meta.Title == "" {
		s.ServeHTTP(w, r)
		return
	}
	clone := r.Clone(r.Context())
	clone.URL.Path = "/events/" + id.String()
	s.writeEventPage(w, clone, id, meta)
}

func (s *SPA) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if len(s.base) == 0 {
		http.Error(w, "frontend not built", http.StatusServiceUnavailable)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if m := eventIDRe.FindStringSubmatch(r.URL.Path); m != nil && s.getOGP != nil {
		id, err := uuid.Parse(m[1])
		if err == nil {
			if meta, err := s.getOGP(id); err == nil && meta.Title != "" {
				s.writeEventPage(w, r, id, meta)
				return
			}
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write([]byte(s.renderBase(r)))
}

func (s *SPA) resolveAppName() string {
	name := ""
	if s.getAppName != nil {
		name = strings.TrimSpace(s.getAppName())
	}
	if name == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return SiteName
	}
	return name
}

func (s *SPA) resolveBranding() BrandingMeta {
	meta := BrandingMeta{Accent: DefaultAccentColor}
	if s.getBrand != nil {
		meta = s.getBrand()
	}
	meta.Accent = sanitizeAccent(meta.Accent)
	if meta.Revision == "" {
		meta.Revision = "default-" + strings.TrimPrefix(meta.Accent, "#")
	}
	return meta
}

func sanitizeAccent(accent string) string {
	accent = strings.TrimSpace(strings.ToLower(accent))
	if len(accent) != 7 || accent[0] != '#' {
		return DefaultAccentColor
	}
	for i := 1; i < len(accent); i++ {
		c := accent[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return DefaultAccentColor
		}
	}
	return accent
}

func (s *SPA) renderBase(r *http.Request) string {
	appName := s.resolveAppName()
	branding := s.resolveBranding()
	return injectHead(string(s.base), BuildAppHead(r, appName, branding))
}

func (s *SPA) writeEventPage(w http.ResponseWriter, r *http.Request, id uuid.UUID, meta EventOGPMeta) {
	appName := s.resolveAppName()
	branding := s.resolveBranding()
	head := BuildEventHead(r, appName, branding, id, meta)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write([]byte(injectHead(string(s.base), head)))
}

func injectHead(baseHTML, headFragment string) string {
	cleaned := baseHTML
	for _, pattern := range managedHeadPatterns {
		cleaned = pattern.ReplaceAllString(cleaned, "")
	}
	if idx := strings.Index(strings.ToLower(cleaned), "</head>"); idx >= 0 {
		return cleaned[:idx] + headFragment + "\n" + cleaned[idx:]
	}
	return headFragment + cleaned
}

type eventHeadData struct {
	Title       string
	Description string
	HasImage    bool
	ImageURL    string
	Width       int
	Height      int
	URL         string
	Type        string
}

func BuildAppHead(r *http.Request, appName string, branding BrandingMeta) string {
	return buildHead(r, appName, branding, nil)
}

func BuildEventHead(r *http.Request, appName string, branding BrandingMeta, id uuid.UUID, meta EventOGPMeta) string {
	event := &eventHeadData{
		Title:       meta.Title,
		Description: OGPDescription,
		Type:        "article",
		URL:         AbsoluteURL(r),
	}
	if meta.HasImage {
		event.HasImage = true
		event.ImageURL = OGPImageURL(r, id, meta.UpdatedAt)
		event.Width = meta.Width
		event.Height = meta.Height
	}
	return buildHead(r, appName, branding, event)
}

func buildHead(r *http.Request, appName string, branding BrandingMeta, event *eventHeadData) string {
	branding = normalizeBrandingMeta(branding)
	escapedName := html.EscapeString(appName)
	description := html.EscapeString(appName + "で予定を共有しよう")
	title := escapedName
	ogTitle := escapedName
	pageType := "website"
	ogImage := absoluteAsset(r, "/branding/og-image?v="+branding.Revision)
	imageWidth := "1200"
	imageHeight := "630"
	extra := ""
	if event != nil {
		description = html.EscapeString(event.Description)
		title = html.EscapeString(event.Title)
		ogTitle = html.EscapeString(event.Title)
		if event.Type != "" {
			pageType = event.Type
		}
		if event.HasImage && event.ImageURL != "" {
			ogImage = event.ImageURL
			if event.Width > 0 {
				imageWidth = strconv.Itoa(event.Width)
			}
			if event.Height > 0 {
				imageHeight = strconv.Itoa(event.Height)
			}
		}
		if event.URL != "" {
			extra += "\n  " + `<meta property="og:url" content="` + html.EscapeString(event.URL) + `">`
		}
	}

	iconPath := "/branding/icon?v=" + branding.Revision
	themeRev := strings.TrimPrefix(branding.Accent, "#")
	var b strings.Builder
	b.WriteString("\n  <title>" + title + "</title>")
	b.WriteString("\n  " + `<meta name="description" content="` + description + `">`)
	b.WriteString("\n  " + `<meta property="og:title" content="` + ogTitle + `">`)
	b.WriteString("\n  " + `<meta property="og:description" content="` + description + `">`)
	b.WriteString("\n  " + `<meta property="og:type" content="` + pageType + `">`)
	b.WriteString("\n  " + `<meta property="og:site_name" content="` + escapedName + `">`)
	b.WriteString(extra)
	b.WriteString("\n  " + `<meta property="og:image" content="` + html.EscapeString(ogImage) + `">`)
	b.WriteString("\n  " + `<meta property="og:image:type" content="image/jpeg">`)
	b.WriteString("\n  " + `<meta property="og:image:width" content="` + imageWidth + `">`)
	b.WriteString("\n  " + `<meta property="og:image:height" content="` + imageHeight + `">`)
	b.WriteString("\n  " + `<meta name="twitter:card" content="summary_large_image">`)
	b.WriteString("\n  " + `<meta name="theme-color" content="` + html.EscapeString(branding.Accent) + `">`)
	b.WriteString("\n  " + `<meta name="app-accent" content="` + html.EscapeString(branding.Accent) + `">`)
	if branding.HasCustomImage {
		b.WriteString("\n  " + `<meta name="app-logo" content="` + html.EscapeString(iconPath) + `">`)
		b.WriteString("\n  " + `<link rel="preload" as="image" href="` + html.EscapeString(iconPath) + `">`)
	}
	b.WriteString("\n  " + `<link rel="icon" type="image/png" sizes="192x192" href="` + html.EscapeString(iconPath+"&size=192") + `">`)
	b.WriteString("\n  " + `<link rel="apple-touch-icon" href="` + html.EscapeString(iconPath+"&size=512") + `">`)
	b.WriteString("\n  " + `<link rel="manifest" href="` + html.EscapeString("/manifest.json?v="+branding.Revision) + `">`)
	b.WriteString("\n  " + `<link rel="stylesheet" href="` + html.EscapeString("/branding/theme.css?v="+themeRev) + `">`)
	return b.String()
}

func normalizeBrandingMeta(meta BrandingMeta) BrandingMeta {
	meta.Accent = sanitizeAccent(meta.Accent)
	if meta.Revision == "" {
		meta.Revision = "default-" + strings.TrimPrefix(meta.Accent, "#")
	}
	return meta
}

func absoluteAsset(r *http.Request, path string) string {
	if r == nil {
		return path
	}
	o := origin(r)
	if o == "" {
		return path
	}
	return o + path
}

func OGPImageURL(r *http.Request, id uuid.UUID, updatedAt time.Time) string {
	o := origin(r)
	if o == "" {
		return ""
	}
	path := "/api/ogp/events/" + id.String() + "/image"
	if !updatedAt.IsZero() {
		path += "?v=" + strconv.FormatInt(updatedAt.UnixNano(), 10)
	}
	return o + path
}
