package inertiahttp

import "go.segfaultmedaddy.com/inertia/internal/inertiaprop"

// RenderContext contains all configuration and data for rendering an Inertia.js page response.
// It includes props, validation errors, history management options, and performance settings.
type RenderContext struct {
	// T is custom data passed to the HTML template via html/template.
	T any

	// Flash contains one-time data included in this page.
	Flash map[string]any

	// Props are the properties sent to the page component.
	Props []inertiaprop.Prop

	// SharedProps are globally shared properties sent to the page component.
	SharedProps []inertiaprop.Prop

	validationErrors []scopedValidationError

	// Status is the HTTP status of the page. The default is 200 OK.
	Status int

	// EncryptHistory instructs the client to encrypt the history state for this page.
	EncryptHistory bool

	// ClearHistory instructs the client to clear the history stack.
	ClearHistory bool

	// PreserveFragment instructs the client to preserve the current URL fragment.
	PreserveFragment bool
}

type scopedValidationError struct {
	error inertiaprop.ValidationErrorer
	bag   string
}

// AddValidationErrors appends a collection to its bag. An empty bag uses the
// request's X-Inertia-Error-Bag header, or leaves the errors unscoped.
func (ctx *RenderContext) AddValidationErrors(errors inertiaprop.ValidationErrorer, bag string) {
	if errors != nil {
		ctx.validationErrors = append(ctx.validationErrors, scopedValidationError{
			error: errors,
			bag:   bag,
		})
	}
}
