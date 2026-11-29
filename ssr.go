package inertia

import (
	"context"
	"errors"
	"io"
	"net/http"

	"go.segfaultmedaddy.com/inertia/inertiaotel"
	"go.segfaultmedaddy.com/inertia/internal/inertiassr"
)

type (
	// SSRClient communicates with a server-side rendering service to pre-render Inertia pages.
	SSRClient = inertiassr.SSRClient

	// SsrTemplateData contains the HTML head and body sections returned by SSR rendering.
	SsrTemplateData = inertiassr.SSRTemplateData
)

// SSROption configures an HTTP-based SSR client.
type SSROption = inertiassr.Option

// WithSSRClient sets the HTTP client used to send SSR requests.
func WithSSRClient(client *http.Client) SSROption {
	return inertiassr.WithHTTPClient(client)
}

// WithSSRTelemetry sets the OpenTelemetry config used to record SSR metrics.
func WithSSRTelemetry(tc *inertiaotel.Config) SSROption {
	return inertiassr.WithTelemetry(tc)
}

// NewHTTPSsrClient creates an HTTP-based SSR client that sends render requests to the specified URL.
// Pass the full render endpoint, including /render or /__inertia_ssr.
func NewHTTPSsrClient(url string, opts ...SSROption) SSRClient {
	return inertiassr.NewHTTPSsrClient(url, opts...)
}

// CheckSSR checks the production SSR server's health endpoint. A nil client
// uses http.DefaultClient.
func CheckSSR(ctx context.Context, baseURL string, client *http.Client) error {
	return inertiassr.Control(ctx, client, baseURL, "health") //nolint:wrapcheck
}

// StopSSR requests shutdown of the production SSR server. The server may
// close the connection before returning a response.
func StopSSR(ctx context.Context, baseURL string, client *http.Client) error {
	err := inertiassr.Control(ctx, client, baseURL, "shutdown")
	if errors.Is(err, io.EOF) {
		return nil
	}

	return err //nolint:wrapcheck
}
