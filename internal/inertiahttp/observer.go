package inertiahttp

import (
	"context"
	"html/template"
)

type observerKey struct{}

// WithPageObserver adds an observer for successfully rendered pages and the
// optional discovery markup for the HTML response.
func WithPageObserver(
	ctx context.Context,
	discovery template.HTML,
	observe func(*Page),
) context.Context {
	return context.WithValue(ctx, observerKey{}, pageObserver{observe, discovery})
}

type pageObserver struct {
	observe   func(*Page)
	discovery template.HTML
}
