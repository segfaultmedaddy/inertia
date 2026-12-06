package inertiassr

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-json-experiment/json"
	"go.inout.gg/foundations/debug"
	"go.opentelemetry.io/otel/metric"

	"go.segfaultmedaddy.com/inertia/inertiaotel"
	"go.segfaultmedaddy.com/inertia/internal/inertiaheader"
	"go.segfaultmedaddy.com/inertia/internal/inertiaprotocol"
)

var _ SSRClient = (*ssr)(nil)

var d = debug.Debuglog("inertiassr") //nolint:gochecknoglobals

type SSRTemplateData struct {
	Head string `json:"head"`
	Body string `json:"body"`
}

//go:generate mockgen -destination ssr_mock.go -package inertiassr . SSRClient
type SSRClient interface {
	// Render makes a request to the server-side rendering service with the given page data.
	Render(context.Context, *inertiaprotocol.Page) (*SSRTemplateData, error)
}

// ssr is an HTTP client that makes requests to a server-side rendering service.
type ssr struct {
	ssrFallbackCounter metric.Int64Counter
	client             *http.Client
	telemetry          *inertiaotel.Config
	url                string
}

type Option func(*ssr)

func WithHTTPClient(client *http.Client) Option {
	return func(s *ssr) { s.client = client }
}

func WithTelemetry(t *inertiaotel.Config) Option {
	return func(s *ssr) { s.telemetry = t }
}

func NewHTTPSsrClient(url string, opts ...Option) SSRClient {
	//nolint:exhaustruct
	client := &ssr{
		client:    http.DefaultClient,
		telemetry: inertiaotel.DefaultConfig,
		url:       url,
	}
	for _, opt := range opts {
		opt(client)
	}

	debug.Assert(url != "", "url must be provided")
	debug.Assert(client != nil, "client must be provided")
	debug.Assert(client.telemetry != nil, "telemetry config must be provided")

	var err error

	client.ssrFallbackCounter, err = client.telemetry.Meter().Int64Counter(
		"inertia.ssr.client_render_fallback",
		metric.WithDescription("Number of SSR fallbacks to client-side rendering"),
	)
	if err != nil {
		d("failed to create inertia.ssr.client_render_fallback counter: %v", err)
	}

	return client
}

func (s *ssr) Render(ctx context.Context, page *inertiaprotocol.Page) (*SSRTemplateData, error) {
	data, err := s.render(ctx, page)
	if err != nil {
		s.ssrFallbackCounter.Add(ctx, 1)
	}

	return data, err
}

func (s *ssr) render(ctx context.Context, page *inertiaprotocol.Page) (*SSRTemplateData, error) {
	debug.Assert(page != nil, "page must be set")

	d("requesting render of %q from %s", page.Component, s.url)

	b, err := json.Marshal(page)
	if err != nil {
		return nil, fmt.Errorf("inertia: failed to marshal page: %w", err)
	}

	r, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("inertia: failed to create HTTP request: %w", err)
	}

	r.Header.Set(inertiaheader.HeaderContentType, inertiaheader.ContentTypeJSON)

	// #nosec G704 - URL is set by application during initialization, not user-provided
	resp, err := s.client.Do(r)
	if err != nil {
		return nil, fmt.Errorf("inertia: failed to make HTTP request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		d("upstream returned status %d for %q", resp.StatusCode, page.Component)

		return nil, fmt.Errorf("inertia: unexpected HTTP status code: %d", resp.StatusCode)
	}

	var data struct {
		Head any    `json:"head"`
		Body string `json:"body"`
	}

	if err := json.UnmarshalRead(resp.Body, &data); err != nil {
		return nil, fmt.Errorf("inertia: failed to decode JSON response: %w", err)
	}

	head, err := ssrHead(data.Head)
	if err != nil {
		return nil, err
	}

	d("rendered %q head=%d body=%d", page.Component, len(head), len(data.Body))

	return &SSRTemplateData{Head: head, Body: data.Body}, nil
}

func ssrHead(value any) (string, error) {
	switch value := value.(type) {
	case nil:
		return "", nil
	case string:
		return value, nil
	case []any:
		head := make([]string, 0, len(value))
		for _, element := range value {
			line, ok := element.(string)
			if !ok {
				return "", fmt.Errorf("inertia: invalid SSR head element of type %T", element)
			}

			head = append(head, line)
		}

		return strings.Join(head, "\n"), nil
	default:
		return "", fmt.Errorf("inertia: invalid SSR head of type %T", value)
	}
}

// Control requests a lifecycle endpoint on the production SSR server.
func Control(ctx context.Context, client *http.Client, baseURL, endpoint string) error {
	target, err := url.JoinPath(baseURL, endpoint)
	if err != nil {
		return fmt.Errorf("inertia: invalid SSR server URL: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fmt.Errorf("inertia: failed to create SSR control request: %w", err)
	}

	if client == nil {
		client = http.DefaultClient
	}

	// #nosec G704 -- the SSR server URL is configured by the application.
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("inertia: SSR %s request failed: %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("inertia: SSR %s returned HTTP %d", endpoint, resp.StatusCode)
	}

	return nil
}
