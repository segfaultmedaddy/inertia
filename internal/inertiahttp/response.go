package inertiahttp

import (
	"cmp"
	"fmt"
	"net/http"

	"go.segfaultmedaddy.com/inertia/internal/inertiaheader"
)

// Response is the HTTP-level Inertia response produced by Renderer.Render.
//
// Headers are written to http.ResponseWriter by the caller; Body is the
// raw JSON (Inertia requests) or HTML (full page loads) payload.
type Response struct {
	Headers map[string]string
	Body    []byte
}

// RenderedPage holds a page body owned by the renderer until it is written.
type RenderedPage struct {
	body      []byte
	isInertia bool
}

// Write sends the page, transferring the body to the writer when supported.
func Write(w http.ResponseWriter, status int, page RenderedPage) error {
	header := w.Header()
	header.Set(inertiaheader.HeaderContentType, page.contentType())

	if page.isInertia {
		header.Set(inertiaheader.HeaderXInertia, inertiaheader.HeaderValueTrue)
	}

	w.WriteHeader(cmp.Or(status, http.StatusOK))

	write := w.Write
	if writer, ok := w.(interface{ WriteInertiaBody([]byte) (int, error) }); ok {
		write = writer.WriteInertiaBody
	}

	if _, err := write(page.body); err != nil {
		return fmt.Errorf("inertia: failed to write response: %w", err)
	}

	return nil
}

func (p RenderedPage) contentType() string {
	if p.isInertia {
		return inertiaheader.ContentTypeJSON
	}

	return inertiaheader.ContentTypeHTML
}

func (p RenderedPage) response() Response {
	headers := map[string]string{inertiaheader.HeaderContentType: p.contentType()}
	if p.isInertia {
		headers[inertiaheader.HeaderXInertia] = inertiaheader.HeaderValueTrue
	}

	return Response{Headers: headers, Body: p.body}
}
