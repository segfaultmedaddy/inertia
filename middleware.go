package inertia

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"go.inout.gg/foundations/debug"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"go.segfaultmedaddy.com/inertia/inertiaotel"
	"go.segfaultmedaddy.com/inertia/internal/inertiaheader"
	"go.segfaultmedaddy.com/inertia/internal/inertiahttp"
)

// https://inertiajs.com/redirects#303-response-code
//
//nolint:gochecknoglobals
var seeOtherMethods = []string{http.MethodPatch, http.MethodPut, http.MethodDelete, "QUERY"}

// DefaultEmptyResponseHandler is invoked by NewMiddleware when an inner
// handler returned an empty 200 OK. It redirects back to the previous page.
//
//nolint:gochecknoglobals
var DefaultEmptyResponseHandler = func(w http.ResponseWriter, r *http.Request) {
	target := "/"
	if ref, err := url.Parse(r.Referer()); err == nil &&
		(ref.Host == "" || ref.Host == r.Host) &&
		strings.HasPrefix(ref.Path, "/") && !strings.HasPrefix(ref.EscapedPath(), "//") {
		target = ref.RequestURI()
	}

	http.Redirect(w, r, target, http.StatusFound)
}

// DefaultVersionMismatchHandler is invoked by NewMiddleware when a GET
// request's X-Inertia-Version header does not match the renderer's version;
// it performs an external redirect back to the request URL so the client
// reloads the page with fresh assets.
//
//nolint:gochecknoglobals
var DefaultVersionMismatchHandler = func(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(inertiaheader.HeaderXInertia) == inertiaheader.HeaderValueTrue {
		writeInertiaRedirect(w, inertiaheader.HeaderXInertiaLocation, r.RequestURI)
		return
	}

	Location(w, r, r.RequestURI)
}

// DefaultInvalidRequestHandler is invoked by NewMiddleware when an Inertia
// request fails header validation; it writes HTTP 400 Bad Request with the
// validation error as the body.
//
//nolint:gochecknoglobals
var DefaultInvalidRequestHandler = func(w http.ResponseWriter, _ *http.Request, err error) {
	http.Error(w, err.Error(), http.StatusBadRequest)
}

// MiddlewareConfig configures the behavior of the Inertia.js middleware.
type MiddlewareConfig struct {
	// FlashStore persists one-time data across requests. It is optional.
	FlashStore FlashStore

	// EmptyResponseHandler is called when a handler produces no response body.
	//
	// If nil, it redirects to the same-origin Referer or "/" when unavailable.
	EmptyResponseHandler http.HandlerFunc

	// VersionMismatchHandler is called when the client's asset version doesn't match the server's.
	//
	// If nil, defaults to redirecting the client to the current URL to reload the page with fresh assets.
	VersionMismatchHandler http.HandlerFunc

	// InvalidRequestHandler is called before the handler when Inertia request headers are invalid.
	InvalidRequestHandler func(http.ResponseWriter, *http.Request, error)

	// TelemetryConfig configures OpenTelemetry tracing and metrics.
	//
	// If zero, telemetry is a no-op.
	TelemetryConfig *inertiaotel.Config
}

func (m *MiddlewareConfig) defaults() {
	if m.EmptyResponseHandler == nil {
		m.EmptyResponseHandler = DefaultEmptyResponseHandler
	}

	if m.VersionMismatchHandler == nil {
		m.VersionMismatchHandler = DefaultVersionMismatchHandler
	}

	if m.InvalidRequestHandler == nil {
		m.InvalidRequestHandler = DefaultInvalidRequestHandler
	}

	if m.TelemetryConfig == nil {
		m.TelemetryConfig = inertiaotel.DefaultConfig
	}

	debug.Assert(m.EmptyResponseHandler != nil, "EmptyResponseHandler must be set")
	debug.Assert(m.VersionMismatchHandler != nil, "VersionMismatchHandler must be set")
	debug.Assert(m.InvalidRequestHandler != nil, "InvalidRequestHandler must be set")
}

// NewMiddleware creates an HTTP middleware that enables Inertia.js protocol handling.
// It intercepts requests to determine if they are Inertia requests, handles version validation,
// and manages response formatting (JSON for subsequent Inertia requests, HTML otherwise).
//
// The middleware automatically handles HTTP 302 redirects by converting them to 303 for PUT/PATCH/DELETE/QUERY
// requests as per the Inertia.js specification.
//
// Once the middleware is set up, Render can be used to create Inertia responses.
func NewMiddleware(renderer *Renderer, opts ...func(*MiddlewareConfig)) func(http.Handler) http.Handler {
	debug.Assert(renderer != nil, "Renderer must not be nil")

	var config MiddlewareConfig
	for _, opt := range opts {
		opt(&config)
	}

	config.defaults()

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			span := trace.SpanFromContext(r.Context())

			scope, err := renderer.NewScope(r)
			if err != nil {
				span.SetStatus(codes.Error, err.Error())
				config.InvalidRequestHandler(w, r, err)

				return
			}

			req := scope.Request()
			r = inertiahttp.WithRenderScope(r, scope)
			h := w.Header()

			ensureInertiaVary(h)

			if !req.IsInertia && config.FlashStore == nil {
				next.ServeHTTP(w, r)
				return
			}

			serverVersion := renderer.Version()
			if req.IsInertia && r.Method == http.MethodGet && req.Version != serverVersion {
				span.SetAttributes(
					attribute.Bool("inertia.version.mismatch", req.Version != renderer.Version()),
				)

				d("version mismatch: client=%q server=%q for %s",
					req.Version, serverVersion, r.URL.Path)
				h.Set(inertiaheader.HeaderXInertiaVersion, serverVersion)

				writer := newResponseWriter(w)
				defer writer.release()

				config.VersionMismatchHandler(writer, r)
				ensureInertiaVary(h)
				writer.flush()

				return
			}

			prefetch := r.Header.Get(inertiaheader.HeaderPurpose) == "prefetch"

			store := config.FlashStore
			if store != nil && !prefetch {
				data, err := store.LoadFlash(r)
				if err != nil {
					d("failed to load flash data: %v", err)
					http.Error(
						w,
						http.StatusText(http.StatusInternalServerError),
						http.StatusInternalServerError,
					)

					return
				}

				scope.SetFlash(data)
			}

			rww := newResponseWriter(w)
			defer rww.release()

			next.ServeHTTP(rww, r)

			if req.IsInertia {
				handleInertiaRedirect(rww, r, prefetch, config.EmptyResponseHandler)
			}

			ensureInertiaVary(h)

			if store != nil {
				status := rww.statusCode
				pageSent := rww.size > 0 && h.Get("Location") == "" &&
					h.Get(inertiaheader.HeaderXInertiaLocation) == "" &&
					h.Get(inertiaheader.HeaderXInertiaRedirect) == "" &&
					(status < 300 || status >= 400)

				if data, changed := scope.PendingFlash(pageSent); changed {
					if err := store.SaveFlash(w, r, data); err != nil {
						d("failed to save flash data: %v", err)
						h.Del(inertiaheader.HeaderXInertia)
						http.Error(
							w,
							http.StatusText(http.StatusInternalServerError),
							http.StatusInternalServerError,
						)

						return
					}
				}
			}

			rww.flush()
		})
	}
}

func ensureInertiaVary(header http.Header) {
	for _, value := range header.Values(inertiaheader.HeaderVary) {
		for field := range strings.SplitSeq(value, ",") {
			field = strings.TrimSpace(field)
			if field == "*" || strings.EqualFold(field, inertiaheader.HeaderXInertia) {
				return
			}
		}
	}

	header.Add(inertiaheader.HeaderVary, inertiaheader.HeaderXInertia)
}

func handleInertiaRedirect(
	w *responseWriter,
	r *http.Request,
	prefetch bool,
	onEmpty http.HandlerFunc,
) {
	if w.Empty() {
		d("empty response from handler for %s %s", r.Method, r.URL.Path)
		onEmpty(w, r)
	}

	if w.statusCode == http.StatusFound && slices.Contains(seeOtherMethods, r.Method) {
		d("upgrading 302 -> 303 for %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusSeeOther)
	}

	if prefetch || w.statusCode < 300 || w.statusCode >= 400 {
		return
	}

	header := w.Header()

	location := header.Get("Location")
	if !strings.Contains(location, "#") {
		return
	}

	header.Del("Location")
	header.Del("Content-Length")
	header.Del(inertiaheader.HeaderContentType)
	w.buf.Reset()
	w.size = 0
	writeInertiaRedirect(w, inertiaheader.HeaderXInertiaRedirect, location)
}
