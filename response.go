package inertia

import (
	"bytes"
	"net/http"
	"strings"
	"sync"

	"go.inout.gg/foundations/debug"
	"go.inout.gg/foundations/must"

	"go.segfaultmedaddy.com/inertia/internal/inertiaheader"
	"go.segfaultmedaddy.com/inertia/internal/inertiahttp"
	"go.segfaultmedaddy.com/inertia/internal/inertiaredirect"
)

var (
	_ http.ResponseWriter                       = (*responseWriter)(nil)
	_ interface{ Unwrap() http.ResponseWriter } = (*responseWriter)(nil)
)

//nolint:gochecknoglobals
var bufPool = sync.Pool{New: func() any { return bytes.NewBuffer(nil) }}

// responseWriter is a wrapper around http.ResponseWriter that defer
// response writing until the flush method is called.
type responseWriter struct {
	http.ResponseWriter

	buf        *bytes.Buffer
	body       []byte
	statusCode int
	flushed    bool
}

func newResponseWriter(w http.ResponseWriter) *responseWriter {
	debug.Assert(w != nil, "underlying ResponseWriter must not be nil")

	return &responseWriter{
		ResponseWriter: w,
		buf:            nil,
		body:           nil,
		statusCode:     http.StatusOK,
		flushed:        false,
	}
}

func (w *responseWriter) WriteHeader(code int) {
	w.statusCode = code
}

func (w *responseWriter) Write(b []byte) (int, error) {
	if w.buf == nil {
		w.buf = bufPool.Get().(*bytes.Buffer) //nolint:forcetypeassert
		if w.body != nil {
			_, _ = w.buf.Write(w.body)
			w.body = nil
		}
	}

	return w.buf.Write(b) //nolint:wrapcheck
}

// WriteInertiaBody takes ownership of a freshly rendered body.
func (w *responseWriter) WriteInertiaBody(body []byte) (int, error) {
	if w.body != nil || w.buf != nil {
		return w.Write(body)
	}

	w.body = body

	return len(body), nil
}

func (w *responseWriter) Empty() bool {
	return w.statusCode == http.StatusOK && w.size() == 0
}

func (w *responseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *responseWriter) size() int {
	if w.buf == nil {
		return len(w.body)
	}

	return w.buf.Len()
}

func (w *responseWriter) resetBody() {
	w.body = nil
	if w.buf != nil {
		w.buf.Reset()
	}
}

// flush writes the buffered response to the underlying http.ResponseWriter.
func (w *responseWriter) flush() {
	if w.flushed {
		return
	}

	w.flushed = true

	d("flush status=%d bytes=%d", w.statusCode, w.size())

	w.ResponseWriter.WriteHeader(w.statusCode)

	body := w.body
	if w.buf != nil {
		body = w.buf.Bytes()
	}

	_, _ = w.ResponseWriter.Write(body)
}

func (w *responseWriter) release() {
	w.resetBody()

	if w.buf != nil && w.buf.Cap() <= inertiahttp.MaxPooledBufferSize {
		bufPool.Put(w.buf)
	}

	w.buf = nil
}

// Render sends an Inertia.js page response with the specified component and context.
// It automatically detects whether to send JSON (for Inertia requests) or HTML (for full page loads).
//
// This function requires the Inertia middleware to be installed in the request chain.
// Returns an error if the middleware is not found or if rendering fails.
func Render(w http.ResponseWriter, r *http.Request, componentName string, rCtx RenderContext) error {
	debug.Assert(w != nil, "ResponseWriter must not be nil")
	debug.Assert(r != nil, "Request must not be nil")
	debug.Assert(componentName != "", "component name must be non-empty")

	scope := inertiahttp.RenderScopeFromRequest(r)

	resp, err := inertiahttp.RenderPage(r.Context(), scope, componentName, rCtx)
	if err != nil {
		return err //nolint:wrapcheck
	}

	return inertiahttp.Write(w, rCtx.Status, resp) //nolint:wrapcheck
}

// MustRender is like Render, but panics if an error occurs.
func MustRender(w http.ResponseWriter, req *http.Request, name string, r RenderContext) {
	debug.Assert(w != nil, "ResponseWriter must not be nil")
	debug.Assert(req != nil, "Request must not be nil")
	debug.Assert(name != "", "component name must be non-empty")
	must.Must1(Render(w, req, name, r))
}

// Location redirects to an external URL outside of the Inertia app.
//
// For Inertia requests, it uses a 409 Conflict response with X-Inertia-Location header.
// For regular requests, it performs a standard HTTP redirect.
func Location(w http.ResponseWriter, r *http.Request, url string) {
	debug.Assert(w != nil, "ResponseWriter must not be nil")
	debug.Assert(r != nil, "Request must not be nil")
	debug.Assert(url != "", "url must be non-empty")

	if r.Header.Get(inertiaheader.HeaderXInertia) == inertiaheader.HeaderValueTrue {
		w.Header().Del(inertiaheader.HeaderVary)
		writeInertiaRedirect(w, inertiaheader.HeaderXInertiaLocation, url)

		return
	}

	inertiaredirect.Redirect(w, r, url)
}

// Redirect redirects to a URL within the Inertia app, preserving the current
// URL fragment on the client.
//
// For Inertia requests, it uses a 409 Conflict response with X-Inertia-Redirect header.
// For regular requests, it performs a standard HTTP redirect.
func Redirect(w http.ResponseWriter, r *http.Request, url string, preserveFragment bool) {
	debug.Assert(w != nil, "ResponseWriter must not be nil")
	debug.Assert(r != nil, "Request must not be nil")
	debug.Assert(url != "", "url must be non-empty")

	if r.Header.Get(inertiaheader.HeaderXInertia) == inertiaheader.HeaderValueTrue {
		if preserveFragment && r.URL.Fragment != "" && !strings.Contains(url, "#") {
			url = url + "#" + r.URL.Fragment
		}

		if r.Header.Get(inertiaheader.HeaderPurpose) == "prefetch" {
			inertiaredirect.Redirect(w, r, url)
			return
		}

		w.Header().Del(inertiaheader.HeaderVary)
		writeInertiaRedirect(w, inertiaheader.HeaderXInertiaRedirect, url)

		return
	}

	inertiaredirect.Redirect(w, r, url)
}

func writeInertiaRedirect(w http.ResponseWriter, header, url string) {
	h := w.Header()
	h.Del(inertiaheader.HeaderXInertia)
	h.Set(header, url)
	w.WriteHeader(http.StatusConflict)
}
