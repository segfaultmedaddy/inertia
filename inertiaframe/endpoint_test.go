package inertiaframe_test

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.segfaultmedaddy.com/inertia"
	"go.segfaultmedaddy.com/inertia/inertiaframe"
	"go.segfaultmedaddy.com/inertia/internal/inertiaheader"
	"go.segfaultmedaddy.com/inertia/internal/inertiatest"
)

type precognitionEndpoint struct{}

func (precognitionEndpoint) Meta() inertiaframe.Meta {
	return inertiaframe.Meta{Method: http.MethodPost, Path: "/users", Precognition: true}
}

func (precognitionEndpoint) Execute(
	context.Context,
	*inertiaframe.Request[struct{}],
) (inertiaframe.Response, error) {
	return nil, errors.New("validation-only request executed the endpoint")
}

func TestHandler_PrecognitionFields(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		wantJSON string
		patterns []string
		fields   []string
	}{
		{
			name:     "it should return all validation errors when no fields are selected",
			fields:   []string{"name", "email"},
			wantJSON: `{"errors":{"name":["required"],"email":["required"]}}`,
		},
		{
			name:     "it should match only the literal field when a pattern has no wildcard",
			patterns: []string{"user.+[name]"},
			fields:   []string{"user.+[name]", "user.+[name].first", "user.name"},
			wantJSON: `{"errors":{"user.+[name]":["required"]}}`,
		},
		{
			name:     "it should match one nonempty segment when a wildcard stands alone",
			patterns: []string{"users.*.email"},
			fields:   []string{"users.0.email", "users..email", "users.0.extra.email", "users.0.name"},
			wantJSON: `{"errors":{"users.0.email":["required"]}}`,
		},
		{
			name:     "it should preserve the surrounding literals when a wildcard is inside a segment",
			patterns: []string{"items.*.field_*_label"},
			fields: []string{
				"items.0.field_fr_label", "items.0.field__label",
				"items.0.other_fr_label", "items.0.field_fr",
			},
			wantJSON: `{"errors":{"items.0.field_fr_label":["required"]}}`,
		},
		{
			name:     "it should require one character per wildcard when a segment contains adjacent wildcards",
			patterns: []string{"tags.pre**mid*end"},
			fields:   []string{"tags.preéñmidzend", "tags.preémidzend", "tags.preéñmidend"},
			wantJSON: `{"errors":{"tags.preéñmidzend":["required"]}}`,
		},
		{
			name:     "it should include the error once when more than one pattern matches the same field",
			patterns: []string{"users.*.email", "users.0.email", "name"},
			fields:   []string{"users.0.email", "name", "other"},
			wantJSON: `{"errors":{"users.0.email":["required"],"name":["required"]}}`,
		},
		{
			name:     "it should return no content when no selected field has an error",
			patterns: []string{"users.*.email"},
			fields:   []string{"users..email", "users.0.extra.email", "users.0.name"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// arrange
			validationErrors := make(inertia.ValidationErrors, 0, len(tt.fields))
			for _, field := range tt.fields {
				validationErrors = append(validationErrors,
					inertia.NewValidationError(field, "required"))
			}

			mux := http.NewServeMux()
			app := inertiaframe.New(mux, nil)
			inertiaframe.Mount(app, precognitionEndpoint{}, &inertiaframe.MountConfig[struct{}]{
				Validator: inertiaframe.ValidatorFunc[struct{}](func(struct{}) error {
					return validationErrors
				}),
			})

			tmpl := template.Must(template.New("test").Parse(`{{ .InertiaBody }}`))
			handler := inertia.NewMiddleware(inertia.New(tmpl, nil))(mux)
			r, w := inertiatest.NewRequest(t, http.MethodPost, "/users", &inertiatest.RequestConfig{
				Precognition:             true,
				PrecognitionValidateOnly: tt.patterns,
			})
			r.Header.Set(inertiaheader.HeaderContentType, "application/x-www-form-urlencoded")

			// act
			handler.ServeHTTP(w, r)

			// assert
			assert.Equal(t, "true", w.Header().Get(inertiaheader.HeaderPrecognition))

			if tt.wantJSON == "" {
				assert.Equal(t, http.StatusNoContent, w.Code)
				assert.Equal(t, "true", w.Header().Get(
					inertiaheader.HeaderPrecognitionSuccess))
				assert.Empty(t, w.Body.String())
			} else {
				assert.Equal(t, http.StatusUnprocessableEntity, w.Code)
				assert.Empty(t, w.Header().Get(inertiaheader.HeaderPrecognitionSuccess))
				assert.JSONEq(t, tt.wantJSON, w.Body.String())
			}
		})
	}
}
