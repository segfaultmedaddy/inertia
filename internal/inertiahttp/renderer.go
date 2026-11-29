package inertiahttp

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/alitto/pond/v2"
	"github.com/go-json-experiment/json"
	"go.inout.gg/foundations/debug"
	"go.inout.gg/foundations/must"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"go.segfaultmedaddy.com/inertia/inertiaalways"
	"go.segfaultmedaddy.com/inertia/inertiaotel"
	"go.segfaultmedaddy.com/inertia/internal/inertiaheader"
	"go.segfaultmedaddy.com/inertia/internal/inertiaprop"
	"go.segfaultmedaddy.com/inertia/internal/inertiaprotocol"
	"go.segfaultmedaddy.com/inertia/internal/inertiassr"
)

const (
	// DefaultRootViewID is the default root HTML element ID to which
	// the Inertia.js app is mounted.
	DefaultRootViewID = "app"
)

// DefaultConcurrency is the default maximum concurrency for the ResultPool
// used to resolve concurrent props. A value of 0 means no limit (pond's "0 = unlimited"
// convention).
var DefaultConcurrency = runtime.GOMAXPROCS(0) //nolint:gochecknoglobals

// SSRClient communicates with a server-side rendering service to pre-render Inertia pages.
type SSRClient = inertiassr.SSRClient

// Page represents an Inertia.js page that is sent to the client.
type Page = inertiaprotocol.Page

//nolint:gochecknoglobals
var bufPool = sync.Pool{New: func() any { return bytes.NewBuffer(nil) }}

// Config configures the Renderer behavior and capabilities.
type Config struct {
	SSRClient     SSRClient
	RootViewAttrs map[string]string
	Telemetry     *inertiaotel.Config
	Version       string
	RootViewID    string
	JSONOptions   []json.Options
	Concurrency   int
	// AllValidationErrors sends all messages for each field as an array.
	// By default, only the first message is sent as a string.
	AllValidationErrors bool

	// PreserveBigIntegers preserves unsafe JavaScript integers as native BigInts.
	PreserveBigIntegers bool
}

func (c *Config) defaults() {
	if c.Telemetry == nil {
		c.Telemetry = inertiaotel.DefaultConfig
	}

	c.RootViewID = cmp.Or(c.RootViewID, DefaultRootViewID)
	c.Concurrency = cmp.Or(c.Concurrency, DefaultConcurrency)
}

// Renderer handles Inertia.js page responses, supporting both client-side and server-side rendering.
// It manages HTML template rendering, JSON serialization, and prop resolution.
//
// Create a Renderer using New or FromFS constructor functions.
//

type Renderer struct {
	ssrClient           SSRClient
	renderDuration      metric.Float64Histogram
	t                   *template.Template  // required, must be non-nil
	telemetry           *inertiaotel.Config // required, defaults to inertiaotel.DefaultConfig
	protocol            *inertiaprotocol.Renderer
	rootViewID          string // required, defaults to DefaultRootViewID
	version             string
	jsonMarshalOpts     []json.Options
	rootViewAttrs       []pair[[]byte, []byte]
	allValidationErrors bool
	preserveBigIntegers bool
}

// New creates a Renderer with the provided HTML template and configuration.
//
// If config is nil, default values are used:
//   - RootViewID: "app"
//   - Concurrency: GOMAXPROCS(0)
func New(t *template.Template, config *Config) *Renderer {
	if config == nil {
		//nolint:exhaustruct
		config = &Config{}
	}

	config.defaults()

	attrs := make([]pair[[]byte, []byte], 0, len(config.RootViewAttrs))
	for key, value := range config.RootViewAttrs {
		attrs = append(attrs, pair[[]byte, []byte]{[]byte(key), []byte(value)})
	}

	r := &Renderer{ //nolint:exhaustruct
		t:                   t,
		ssrClient:           config.SSRClient,
		jsonMarshalOpts:     config.JSONOptions,
		version:             config.Version,
		rootViewID:          config.RootViewID,
		rootViewAttrs:       attrs,
		allValidationErrors: config.AllValidationErrors,
		preserveBigIntegers: config.PreserveBigIntegers,
		telemetry:           config.Telemetry,
		protocol: inertiaprotocol.New(
			pond.NewResultPool[inertiaprotocol.Result](config.Concurrency),
			config.Telemetry,
		),
	}

	var err error

	r.renderDuration, err = config.Telemetry.Meter().Float64Histogram(
		"inertia.render.duration",
		metric.WithUnit("ms"),
		metric.WithDescription("Duration of Inertia page rendering"),
	)
	if err != nil {
		d("failed to create inertia.render.duration histogram: %v", err)
	}

	debug.Assert(r.t != nil, "expected t to be defined")
	debug.Assert(r.rootViewID != "", "expected RootViewID to be defined")
	debug.Assert(r.telemetry != nil, "expected telemetry to be defined")

	return r
}

// Version returns the current asset version string used for client version validation.
func (r *Renderer) Version() string { return r.version }

// NewScope returns a scoped render context for the given request.
//
// The given request is parsed via ParseRequest and is saved.
func (r *Renderer) NewScope(req *http.Request) (*RenderScope, error) {
	parsedReq, err := ParseRequest(req)
	if err != nil {
		return nil, err
	}

	return &RenderScope{
		renderer:     r,
		flash:        nil,
		req:          parsedReq,
		flashChanged: false,
		rendered:     false,
	}, nil
}

// render renders the response for a given request.
func (r *Renderer) render(
	ctx context.Context,
	req Request,
	componentName string,
	renderCtx RenderContext,
) (Response, error) {
	debug.Assert(r.t != nil, "Renderer template must be set")
	debug.Assert(componentName != "", "component name must be non-empty")

	start := time.Now()
	requestType := requestType(req)

	ctx, span := r.telemetry.Tracer().Start(
		ctx,
		"inertia.render",
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(
			attribute.String("inertia.component", componentName),
			attribute.String("inertia.request.type", requestType),
			attribute.String("inertia.render.type", renderType(req)),
			attribute.Bool("inertia.ssr.enabled", r.ssrClient != nil),
		),
	)

	defer func() {
		span.End()

		r.renderDuration.Record(ctx, float64(time.Since(start).Milliseconds()),
			metric.WithAttributes(attribute.String("inertia.request.type", requestType)),
		)
	}()

	rawProps := make(
		[]inertiaprop.Prop,
		0,
		len(renderCtx.SharedProps)+len(renderCtx.Props)+ /* validation errors (1 always prop) */ 1,
	)
	rawProps = append(rawProps, renderCtx.SharedProps...)
	rawProps = append(rawProps, renderCtx.Props...)
	rawProps = append(rawProps, makeValidationErrors(
		renderCtx.ValidationErrorer,
		cmp.Or(renderCtx.ErrorBag, req.ErrorBag),
		r.allValidationErrors,
	))

	preserveBigIntegers := r.preserveBigIntegers
	if renderCtx.PreserveBigIntegers != nil {
		preserveBigIntegers = *renderCtx.PreserveBigIntegers
	}

	page, err := r.protocol.Render(ctx, inertiaprotocol.Request{
		URL:               req.URL,
		PartialComponent:  req.PartialComponent,
		ScrollMergeIntent: req.ScrollMergeIntent,
		PartialData:       req.PartialData,
		PartialExcept:     req.PartialExcept,
		ResetProps:        req.ResetProps,
		ExceptOnceProps:   req.ExceptOnceProps,
	}, inertiaprotocol.Context{
		Component:           componentName,
		Version:             r.version,
		Props:               rawProps,
		Flash:               renderCtx.Flash,
		SharedProps:         renderCtx.SharedProps,
		PreserveBigIntegers: preserveBigIntegers,
		PreserveFragment:    renderCtx.PreserveFragment,
		ClearHistory:        renderCtx.ClearHistory,
		EncryptHistory:      renderCtx.EncryptHistory,
	})
	if err != nil {
		return Response{}, fmt.Errorf("inertia: an error occurred while rendering page: %w", err)
	}

	debug.Assert(page != nil, "rendered page must not be nil")

	observer, _ := ctx.Value(observerKey{}).(pageObserver)

	if page.PreserveBigIntegers {
		if err := encodeBigIntegers(page.Props, r.jsonMarshalOpts); err != nil {
			return Response{}, err
		}

		if err := encodeBigIntegers(page.Flash, r.jsonMarshalOpts); err != nil {
			return Response{}, err
		}
	}

	if req.IsInertia {
		d("Received inertia request, sending JSON response: %s", req.URL)

		body, err := json.Marshal(page, r.jsonMarshalOpts...)
		if err != nil {
			return Response{}, fmt.Errorf("inertia: failed to encode JSON response: %w", err)
		}

		if observer.observe != nil {
			observer.observe(page)
		}

		return Response{
			Headers: map[string]string{
				inertiaheader.HeaderXInertia:    inertiaheader.HeaderValueTrue,
				inertiaheader.HeaderContentType: inertiaheader.ContentTypeJSON,
			},
			Body: body,
		}, nil
	}

	data := TemplateData{T: renderCtx.T, InertiaHead: "", InertiaBody: ""}

	if r.ssrClient != nil {
		ssrData, err := r.ssrClient.Render(ctx, page)
		if err != nil {
			body, err := r.makeRootView(page)
			if err != nil {
				return Response{}, fmt.Errorf("inertia: failed to create an HTML container: %w", err)
			}

			data.InertiaBody = body
		} else {
			data.InertiaHead = template.HTML(ssrData.Head) //nolint:gosec
			data.InertiaBody = template.HTML(ssrData.Body) //nolint:gosec

			// Custom and older SSR clients may still return only the root element.
			if !strings.Contains(ssrData.Body, `<script data-page=`) &&
				!strings.Contains(ssrData.Body, `<script type="application/json" data-page=`) {
				pageScript, err := r.makePageScript(page)
				if err != nil {
					return Response{}, fmt.Errorf(
						"inertia: failed to create an HTML page script: %w",
						err,
					)
				}

				data.InertiaBody = pageScript + data.InertiaBody
			}
		}
	} else {
		body, err := r.makeRootView(page)
		if err != nil {
			return Response{}, fmt.Errorf("inertia: failed to create an HTML container: %w", err)
		}

		data.InertiaBody = body
	}

	data.InertiaBody += observer.discovery

	body := bufPool.Get().(*bytes.Buffer) //nolint:forcetypeassert
	body.Reset()

	defer func() {
		body.Reset()
		bufPool.Put(body)
	}()

	if err := r.t.Execute(body, &data); err != nil {
		return Response{}, fmt.Errorf("inertia: failed to execute HTML template: %w", err)
	}

	if observer.observe != nil {
		observer.observe(page)
	}

	return Response{
		Headers: map[string]string{
			inertiaheader.HeaderContentType: inertiaheader.ContentTypeHTML,
		},
		Body: append([]byte(nil), body.Bytes()...),
	}, nil
}

// makeRootView creates a root view element with the given page data.
func (r *Renderer) makeRootView(page *Page) (template.HTML, error) {
	pageScript, err := r.makePageScript(page)
	if err != nil {
		return "", err
	}

	var w bytes.Buffer

	_ = must.Must(w.WriteString(string(pageScript)))

	_ = must.Must(w.WriteString(`<div id="`))
	_ = must.Must(w.WriteString(r.rootViewID))
	_ = must.Must(w.WriteRune('"'))
	_ = must.Must(w.WriteRune(' '))

	if r.rootViewAttrs != nil {
		for _, kv := range r.rootViewAttrs {
			// Skip generated attributes as they're already set.
			if bytes.Equal(kv.key, []byte("data-page")) || bytes.Equal(kv.key, []byte("id")) {
				continue
			}

			_ = must.Must(w.Write(kv.key))
			_ = must.Must(w.WriteRune('='))
			_ = must.Must(w.WriteRune('"'))
			template.HTMLEscape(&w, kv.value)
			_ = must.Must(w.WriteRune('"'))
			_ = must.Must(w.WriteRune(' '))
		}
	}

	_ = must.Must(w.WriteString(`></div>`))

	//nolint:gosec
	return template.HTML(w.String()), nil
}

func (r *Renderer) makePageScript(page *Page) (template.HTML, error) {
	var w strings.Builder

	_ = must.Must(w.WriteString(`<script data-page="`))
	_ = must.Must(w.WriteString(strings.TrimSpace(r.rootViewID)))
	_ = must.Must(w.WriteString(`" type="application/json">`))

	b, err := json.Marshal(page, r.jsonMarshalOpts...)
	if err != nil {
		return "", fmt.Errorf("inertia: an error occurred while rendering page: %w", err)
	}

	b = bytes.ReplaceAll(b, []byte("&"), []byte(`\u0026`))
	b = bytes.ReplaceAll(b, []byte("<"), []byte(`\u003c`))
	b = bytes.ReplaceAll(b, []byte(">"), []byte(`\u003e`))
	b = bytes.ReplaceAll(b, []byte("\u2028"), []byte(`\u2028`))
	b = bytes.ReplaceAll(b, []byte("\u2029"), []byte(`\u2029`))

	_ = must.Must(w.Write(b))
	_ = must.Must(w.WriteString(`</script>`))

	return template.HTML(w.String()), nil //nolint:gosec
}

// RenderScope represents a per-request scope for inertia rendering.
//
// It is primarily created via Renderer.NewScope and is bound to a single
// incoming request.
type RenderScope struct {
	renderer     *Renderer
	flash        map[string]any
	req          Request
	flashChanged bool
	rendered     bool
}

// Request returns a copy of the request to which this rendering scope is bound.
func (s *RenderScope) Request() Request { return s.req }

// Render returns an inertia response, automatically choosing the format:
//   - JSON for Inertia requests (XHR navigation)
//   - HTML for initial page loads or non-Inertia requests
//
// The renderCtx configures props, validation errors, and other page-specific settings.
func (s *RenderScope) Render(
	ctx context.Context,
	name string,
	renderCtx RenderContext,
) (Response, error) {
	if len(s.flash) > 0 || len(renderCtx.Flash) > 0 {
		flash := make(map[string]any, len(s.flash)+len(renderCtx.Flash))
		maps.Copy(flash, s.flash)
		maps.Copy(flash, renderCtx.Flash)
		renderCtx.Flash = flash
	}

	resp, err := s.renderer.render(ctx, s.req, name, renderCtx)
	if err == nil {
		s.rendered = true
	}

	return resp, err
}

func makeValidationErrors(
	errorers []inertiaprop.ValidationErrorer,
	errorBag string,
	all bool,
) inertiaprop.Prop {
	m := make(map[string]any)

	for _, errorer := range errorers {
		for _, err := range errorer.ValidationErrors() {
			field := err.Field()
			if all {
				messages, _ := m[field].([]string)
				m[field] = append(messages, err.Error())
			} else if _, exists := m[field]; !exists {
				m[field] = err.Error()
			}
		}
	}

	if errorBag != inertiaprop.DefaultErrorBag && len(m) > 0 {
		return inertiaalways.New("errors", map[string]any{errorBag: m})
	}

	return inertiaalways.New("errors", m)
}

// TemplateData contains the data passed to the HTML template during rendering.
type TemplateData struct {
	// T is custom application data available to the template.
	T any

	// InertiaHead contains SSR-generated head elements (title, meta tags, etc.).
	InertiaHead template.HTML

	// InertiaBody contains the rendered page content.
	InertiaBody template.HTML
}

// pair is a key-value pair.
type pair[K any, V any] struct {
	key   K
	value V
}

func renderType(req Request) string {
	if req.IsInertia {
		return "json"
	}

	return "html"
}

// requestType returns a telemetry label describing the request kind:
// "non_inertia", "partial", or "full".
func requestType(req Request) string {
	if !req.IsInertia {
		return "non_inertia"
	}

	if req.PartialComponent != "" {
		return "partial"
	}

	return "full"
}
