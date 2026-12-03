package inertia

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
}
