// Package inertiadevtools connects the Inertia DevTools browser extension to
// an Inertia application. It records request and prop metadata in memory.
package inertiadevtools

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.segfaultmedaddy.com/inertia/internal/inertiaheader"
	"go.segfaultmedaddy.com/inertia/internal/inertiahttp"
)

const (
	idHeader        = "X-Inertia-Devtools-Id"
	baseHeader      = "X-Inertia-Devtools-Base-Path"
	parentHeader    = "X-Inertia-Devtools-Parent"
	parentOutHeader = "X-Inertia-Devtools-Parent-Out"
	tabHeader       = "X-Inertia-Devtools-Tab"
	visitHeader     = "X-Inertia-Devtools-Visit"
	deferredHeader  = "X-Inertia-Devtools-Deferred"
	pollHeader      = "X-Inertia-Devtools-Poll"
	entriesPath     = "/_inertia/devtools/entries/"
)

// Config configures development recording.
type Config struct {
	// Authorize must allow the request before recording or reading an entry.
	// A nil function disables DevTools.
	Authorize func(*http.Request) bool

	// BasePath is the public URL prefix of the application, if any.
	BasePath string

	// Limit is the maximum number of retained entries. The default is 500.
	Limit int

	// TTL is the lifetime of a recorded entry. The default is 24 hours.
	TTL time.Duration
}

// NewMiddleware adds protocol discovery and serves the extension's read API.
// Wrap the Inertia middleware with it, after any middleware Authorize relies on.
func NewMiddleware(cfg Config) func(http.Handler) http.Handler {
	if cfg.Limit <= 0 {
		cfg.Limit = 500
	}

	if cfg.TTL <= 0 {
		cfg.TTL = 24 * time.Hour
	}

	store := newEntryStore(cfg.Limit, cfg.TTL)
	base := strings.TrimRight(cfg.BasePath, "/")

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			allowed := cfg.Authorize != nil && cfg.Authorize(r)
			if id, ok := strings.CutPrefix(r.URL.Path, base+entriesPath); ok {
				serveEntry(w, r, store, id, allowed)
				return
			}

			if !allowed {
				next.ServeHTTP(w, r)
				return
			}

			recordRequest(w, r, next, store, base)
		})
	}
}

func serveEntry(w http.ResponseWriter, r *http.Request, store *entryStore, id string, allowed bool) {
	w.Header().Set("Cache-Control", "no-store")

	if !allowed || r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}

	item := store.find(r.Context(), id)
	if item == nil {
		http.NotFound(w, r)
		return
	}

	w.Header().Set(inertiaheader.HeaderContentType, inertiaheader.ContentTypeJSON)
	_ = json.NewEncoder(w).Encode(item) //nolint:errchkjson // The response may already be committed.
}

func recordRequest(w http.ResponseWriter, r *http.Request, next http.Handler, store *entryStore, base string) {
	start := time.Now().UTC()
	id := rand.Text()
	item := store.start(id, start)
	parent := r.Header.Get(parentHeader)
	prefetch := r.Header.Get(inertiaheader.HeaderPurpose) == "prefetch"
	out := cmp.Or(parent, id)

	if prefetch {
		out = id
	}

	h := w.Header()
	h.Set(idHeader, id)
	h.Set(parentOutHeader, out)
	h.Set("Cache-Control", "no-store")

	if base != "" {
		h.Set(baseHeader, base)
	}

	var page *inertiahttp.Page

	ctx := inertiahttp.WithPageObserver(r.Context(), discoveryScript(id, base), func(p *inertiahttp.Page) {
		page = p
	})
	writer := &responseWriter{ResponseWriter: w, status: 0}

	r = r.WithContext(ctx)

	defer func() {
		item.entry = newEntry(r, writer, page, id, parent, start, prefetch)
		close(item.ready)
	}()

	next.ServeHTTP(writer, r)
}

func discoveryScript(id, base string) template.HTML {
	attribute := ""
	if base != "" {
		attribute = ` data-inertia-devtools-base-path="` + template.HTMLEscapeString(base) + `"`
	}

	// id comes from crypto/rand.Text and base is escaped for the attribute.
	//nolint:gosec
	return template.HTML(`<script data-inertia-devtools-id type="application/json"` +
		attribute + `>` + strconv.Quote(id) + `</script>`)
}

type responseWriter struct {
	http.ResponseWriter

	status int
}

func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *responseWriter) WriteHeader(status int) {
	if status >= 200 && w.status == 0 {
		w.status = status
	}

	w.ResponseWriter.WriteHeader(status)
}

func (w *responseWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}

	return w.ResponseWriter.Write(body) //nolint:wrapcheck
}

func requestURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}

	// Debug records omit query strings, which can contain credentials.
	u := url.URL{Scheme: scheme, Host: r.Host, Path: r.URL.Path, RawPath: r.URL.RawPath} //nolint:exhaustruct

	return u.String()
}

func redirectTarget(header http.Header) string {
	target := cmp.Or(header.Get(inertiaheader.HeaderXInertiaLocation),
		header.Get(inertiaheader.HeaderXInertiaRedirect), header.Get("Location"))

	parsed, err := url.Parse(target)
	if err != nil {
		return ""
	}

	parsed.User = nil
	parsed.RawQuery = ""
	parsed.Fragment = ""
	parsed.ForceQuery = false

	return parsed.String()
}

func recordedHeaders(header http.Header) map[string]string {
	recorded := make(map[string]string)

	for _, name := range []string{
		inertiaheader.HeaderContentType, inertiaheader.HeaderXInertia,
		inertiaheader.HeaderXInertiaVersion, inertiaheader.HeaderVary,
	} {
		if value := header.Get(name); value != "" {
			recorded[strings.ToLower(name)] = value
		}
	}

	return recorded
}
