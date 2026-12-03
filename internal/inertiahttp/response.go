package inertiahttp

import (
	"cmp"
	"fmt"
	"net/http"
)

// Response is the HTTP-level Inertia response produced by Renderer.Render.
//
// Headers are written to http.ResponseWriter by the caller; Body is the
// raw JSON (Inertia requests) or HTML (full page loads) payload.
type Response struct {
	Headers map[string]string
	Body    []byte
}

// Write sends the rendered response.
func (r Response) Write(w http.ResponseWriter, status int) error {
	for key, value := range r.Headers {
		w.Header().Set(key, value)
	}

	w.WriteHeader(cmp.Or(status, http.StatusOK))

	if _, err := w.Write(r.Body); err != nil {
		return fmt.Errorf("inertia: failed to write response: %w", err)
	}

	return nil
}
