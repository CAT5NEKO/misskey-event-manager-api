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

var eventIDRe = regexp.MustCompile(`^/events/([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})$`)

var (
	metaTitleRe   = regexp.MustCompile(`<title>.*?</title>`)
	ogTitleRe     = regexp.MustCompile(`(<meta property="og:title" content=")[^"]*(")`)
	ogDescRe      = regexp.MustCompile(`(<meta property="og:description" content=")[^"]*(")`)
	ogSiteNameRe  = regexp.MustCompile(`(<meta property="og:site_name" content=")[^"]*(")`)
	twitterCardRe = regexp.MustCompile(`(<meta name="twitter:card" content=")[^"]*(")`)
)

// AbsoluteURL builds an absolute URL useful for og:url. Returns "" when the
// request Host is unavailable. It honors X-Forwarded-Proto / X-Forwarded-Host
// so that a reverse proxy or a CDN edge (e.g. Netlify) can force the public
// origin.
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

type SPA struct {
	assets     fs.FS
	base       []byte
	getOGP     EventOGPGetter
	getAppName AppNameGetter
}

func NewSPA(assets fs.FS, getOGP EventOGPGetter, getAppName AppNameGetter) (*SPA, error) {
	base, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		return nil, err
	}
	return &SPA{assets: assets, base: base, getOGP: getOGP, getAppName: getAppName}, nil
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
	s.writeInjected(w, clone, id, meta)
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
				s.writeInjected(w, r, id, meta)
				return
			}
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write([]byte(s.renderBase()))
}

func escapeReplacement(s string) string {
	return strings.ReplaceAll(s, "$", "$$")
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

func (s *SPA) renderBase() string {
	appName := s.resolveAppName()
	escapedName := escapeReplacement(html.EscapeString(appName))
	escapedDescription := escapeReplacement(html.EscapeString(appName + "で予定を共有しよう"))
	out := string(s.base)
	out = metaTitleRe.ReplaceAllString(out, "<title>"+escapedName+"</title>")
	out = ogTitleRe.ReplaceAllString(out, "${1}"+escapedName+"${2}")
	out = ogSiteNameRe.ReplaceAllString(out, "${1}"+escapedName+"${2}")
	out = ogDescRe.ReplaceAllString(out, "${1}"+escapedDescription+"${2}")
	return out
}

func (s *SPA) writeInjected(w http.ResponseWriter, r *http.Request, id uuid.UUID, meta EventOGPMeta) {
	escaped := escapeReplacement(html.EscapeString(meta.Title))
	out := s.renderBase()
	out = metaTitleRe.ReplaceAllString(out, "<title>"+escaped+"</title>")
	out = ogTitleRe.ReplaceAllString(out, "${1}"+escaped+"${2}")
	out = ogDescRe.ReplaceAllString(out, "${1}"+escapeReplacement(OGPDescription)+"${2}")

	extra := ""
	if u := AbsoluteURL(r); u != "" {
		extra += "\n  " + `<meta property="og:url" content="` + html.EscapeString(u) + `">`
	}
	if meta.HasImage {
		if img := OGPImageURL(r, id, meta.UpdatedAt); img != "" {
			out = twitterCardRe.ReplaceAllString(out, "${1}summary_large_image${2}")
			extra += "\n  " + `<meta property="og:image" content="` + html.EscapeString(img) + `">`
			extra += "\n  " + `<meta property="og:image:type" content="image/jpeg">`
			extra += "\n  " + `<meta property="og:image:width" content="` + strconv.Itoa(meta.Width) + `">`
			extra += "\n  " + `<meta property="og:image:height" content="` + strconv.Itoa(meta.Height) + `">`
		}
	}
	if extra != "" {
		out = strings.Replace(out, "</head>", extra+"\n</head>", 1)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write([]byte(out))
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
