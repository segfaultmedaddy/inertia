package inertia

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.segfaultmedaddy.com/inertia/internal/inertiaheader"
	"go.segfaultmedaddy.com/inertia/internal/inertiatest"
)

func TestRender_ValidationErrors(t *testing.T) {
	t.Parallel()

	t.Run("it should return every message as an array when a page has named validation errors", func(t *testing.T) {
		t.Parallel()

		// arrange
		renderCtx := NewRenderContext(WithValidationErrors(ValidationErrors{
			NewValidationError("email", "Enter an email address."),
			NewValidationError("password", "Use at least eight characters."),
			NewValidationError("password", "Include a number."),
		}, "signup"))
		handler := newMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.NoError(t, Render(w, r, "Signup", renderCtx))
		}), nil)
		r, w := inertiatest.NewRequest(t, http.MethodGet, "/inertia", &inertiatest.RequestConfig{
			Inertia: true,
		})

		// act
		handler.ServeHTTP(w, r)

		// assert
		require.Equal(t, http.StatusOK, w.Code)

		var page struct {
			Props struct {
				Errors map[string]map[string][]string `json:"errors"`
			} `json:"props"`
		}

		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
		assert.Equal(t, map[string]map[string][]string{
			"signup": {
				"email":    {"Enter an email address."},
				"password": {"Use at least eight characters.", "Include a number."},
			},
		}, page.Props.Errors)
	})

	t.Run("it should keep messages separate when two error bags contain the same field", func(t *testing.T) {
		t.Parallel()

		renderCtx := NewRenderContext(
			WithValidationErrors(ValidationErrors{
				NewValidationError("email", "Already registered."),
			}, "signup"),
			WithValidationErrors(ValidationErrors{
				NewValidationError("email", "Enter a reply address."),
			}, "contact"),
		)
		handler := newMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.NoError(t, Render(w, r, "Forms", renderCtx))
		}), nil)
		r, w := inertiatest.NewRequest(t, http.MethodGet, "/inertia", &inertiatest.RequestConfig{
			Inertia: true,
		})

		handler.ServeHTTP(w, r)

		require.Equal(t, http.StatusOK, w.Code)

		var page struct {
			Props struct {
				Errors json.RawMessage `json:"errors"`
			} `json:"props"`
		}

		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
		assert.JSONEq(t, `{
			"signup": {"email": ["Already registered."]},
			"contact": {"email": ["Enter a reply address."]}
		}`, string(page.Props.Errors))
	})
}

func TestRedirect_StandardRequest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		method         string
		target         string
		expectedStatus int
	}{
		{
			name:           "it should redirect with 302 when request method is GET",
			method:         http.MethodGet,
			target:         "/target",
			expectedStatus: http.StatusFound,
		},
		{
			name:           "it should redirect with 303 when request method is POST",
			method:         http.MethodPost,
			target:         "/target",
			expectedStatus: http.StatusSeeOther,
		},
		{
			name:           "it should redirect with 303 when request method is PUT",
			method:         http.MethodPut,
			target:         "/target",
			expectedStatus: http.StatusSeeOther,
		},
		{
			name:           "it should redirect with 303 when request method is PATCH",
			method:         http.MethodPatch,
			target:         "/target",
			expectedStatus: http.StatusSeeOther,
		},
		{
			name:           "it should redirect with 303 when request method is DELETE",
			method:         http.MethodDelete,
			target:         "/target",
			expectedStatus: http.StatusSeeOther,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req, w := inertiatest.NewRequest(t, tt.method, "/current", &inertiatest.RequestConfig{})

			Redirect(w, req, tt.target, false)

			assert.Equal(t, tt.expectedStatus, w.Code, "unexpected status code")
			assert.Equal(t, tt.target, w.Header().Get("Location"), "unexpected Location header")
		})
	}
}

func TestRedirect_InertiaRequest(t *testing.T) {
	t.Parallel()

	t.Run("it should preserve original url fragment when preserve fragment option is set", func(t *testing.T) {
		t.Parallel()

		req, w := inertiatest.NewRequest(t, http.MethodGet, "/current", &inertiatest.RequestConfig{
			Inertia: true,
		})
		req.URL.Fragment = "section"

		Redirect(w, req, "/target", true)

		assert.Equal(t, http.StatusConflict, w.Code, "unexpected status code")
		assert.Equal(t, "/target#section", w.Header().Get(inertiaheader.HeaderXInertiaRedirect),
			"unexpected X-Inertia-Redirect header")
	})

	t.Run("it should delete vary and inertia headers when request is inertia", func(t *testing.T) {
		t.Parallel()

		req, w := inertiatest.NewRequest(t, http.MethodGet, "/current", &inertiatest.RequestConfig{
			Inertia: true,
		})
		w.Header().Set(inertiaheader.HeaderVary, "X-Inertia")
		w.Header().Set(inertiaheader.HeaderXInertia, inertiaheader.HeaderValueTrue)

		Redirect(w, req, "/target", false)

		assert.Equal(t, http.StatusConflict, w.Code, "unexpected status code")
		assert.Empty(t, w.Header().Get(inertiaheader.HeaderVary), "expected Vary header to be deleted")
		assert.Empty(t, w.Header().Get(inertiaheader.HeaderXInertia),
			"expected X-Inertia header to be deleted")
		assert.Equal(t, "/target", w.Header().Get(inertiaheader.HeaderXInertiaRedirect),
			"unexpected X-Inertia-Redirect header")
	})
}

func TestLocation_StandardRequest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		method         string
		target         string
		expectedStatus int
	}{
		{
			name:           "it should redirect with 302 when request method is GET",
			method:         http.MethodGet,
			target:         "/target",
			expectedStatus: http.StatusFound,
		},
		{
			name:           "it should redirect with 303 when request method is POST",
			method:         http.MethodPost,
			target:         "/target",
			expectedStatus: http.StatusSeeOther,
		},
		{
			name:           "it should redirect with 303 when request method is PUT",
			method:         http.MethodPut,
			target:         "/target",
			expectedStatus: http.StatusSeeOther,
		},
		{
			name:           "it should redirect with 303 when request method is PATCH",
			method:         http.MethodPatch,
			target:         "/target",
			expectedStatus: http.StatusSeeOther,
		},
		{
			name:           "it should redirect with 303 when request method is DELETE",
			method:         http.MethodDelete,
			target:         "/target",
			expectedStatus: http.StatusSeeOther,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req, w := inertiatest.NewRequest(t, tt.method, "/current", &inertiatest.RequestConfig{})

			Location(w, req, tt.target)

			assert.Equal(t, tt.expectedStatus, w.Code, "unexpected status code")
			assert.Equal(t, tt.target, w.Header().Get("Location"), "unexpected Location header")
		})
	}
}

func TestLocation_InertiaRequest(t *testing.T) {
	t.Parallel()

	t.Run("it should delete vary and inertia headers when request is inertia", func(t *testing.T) {
		t.Parallel()

		req, w := inertiatest.NewRequest(t, http.MethodGet, "/current", &inertiatest.RequestConfig{
			Inertia: true,
		})
		w.Header().Set(inertiaheader.HeaderVary, "X-Inertia")
		w.Header().Set(inertiaheader.HeaderXInertia, inertiaheader.HeaderValueTrue)

		Location(w, req, "/target")

		assert.Equal(t, http.StatusConflict, w.Code, "unexpected status code")
		assert.Empty(t, w.Header().Get(inertiaheader.HeaderVary), "expected Vary header to be deleted")
		assert.Empty(t, w.Header().Get(inertiaheader.HeaderXInertia),
			"expected X-Inertia header to be deleted")
		assert.Equal(t, "/target", w.Header().Get(inertiaheader.HeaderXInertiaLocation),
			"unexpected X-Inertia-Location header")
	})
}
