package inertiaprotocol

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/alitto/pond/v2"
	"go.inout.gg/foundations/debug"
	"go.opentelemetry.io/otel/metric"

	"go.segfaultmedaddy.com/inertia/inertiaotel"
	"go.segfaultmedaddy.com/inertia/internal/inertiaprop"
)

var d = debug.Debuglog("inertiaprotocol") //nolint:gochecknoglobals

// Request holds the request for the rendered page.
type Request struct {
	URL               string
	PartialComponent  string
	ScrollMergeIntent string
	PartialData       []string
	PartialExcept     []string
	ResetProps        []string
	ExceptOnceProps   []string
}

// Context holds the context for the rendered page.
//
// The difference between a Context and a Request is that a Context
// is populated by the server and a Request is populated by the client.
type Context struct {
	Component        string
	Version          string
	Props            []inertiaprop.Prop
	SharedProps      []inertiaprop.Prop
	PreserveFragment bool
	ClearHistory     bool
	EncryptHistory   bool
}

// Renderer renders an Inertia page from a request and a server-side context.
//
// Renderer is protocol agnostic (meaning it does not contain any HTTP specific logic)
// and all the protocol-specific logic must be handled by the caller.
type Renderer struct {
	execPool                pond.ResultPool[Result]
	rescuedPropsCounter     metric.Int64Counter
	concurrentPropsDuration metric.Float64Histogram
}

// New creates a Renderer configured with the given OpenTelemetry config.
//
// The instruments are created eagerly; if creation fails, no-op instruments
// are used and the error is logged.
func New(execPool pond.ResultPool[Result], telemetry *inertiaotel.Config) *Renderer {
	debug.Assert(telemetry != nil, "telemetry config must be provided")
	debug.Assert(execPool != nil, "ResultPool must be set")

	rescuedPropsCounter, err := telemetry.Meter().Int64Counter(
		"inertia.props.rescued",
		metric.WithDescription("Number of rescued deferred props"),
	)
	if err != nil {
		d("failed to create inertia.props.rescued counter: %v", err)
	}

	concurrentPropsDuration, err := telemetry.Meter().Float64Histogram(
		"inertia.props.concurrent.resolution.duration",
		metric.WithUnit("ms"),
		metric.WithDescription("Duration of concurrent prop resolution"),
	)
	if err != nil {
		d("failed to create inertia.props.concurrent.resolution.duration histogram: %v", err)
	}

	return &Renderer{
		execPool:                execPool,
		rescuedPropsCounter:     rescuedPropsCounter,
		concurrentPropsDuration: concurrentPropsDuration,
	}
}

// Render returns a rendered page for the given request and context.
func (r *Renderer) Render(ctx context.Context, req Request, renderCtx Context) (*Page, error) {
	debug.Assert(renderCtx.Component != "", "component must be non-empty")

	d("component=%q partial=%q props=%d shared=%d",
		renderCtx.Component, req.PartialComponent,
		len(renderCtx.Props), len(renderCtx.SharedProps))

	props, err := declareProps(renderCtx.Props)
	if err != nil {
		return nil, err
	}

	// A mismatched component is a full visit, even with partial headers.
	partial := req.PartialComponent == renderCtx.Component
	capacity := len(renderCtx.Props)

	if partial && len(req.PartialData) > 0 {
		capacity = min(capacity, len(req.PartialData)+1) // Include the always-present errors prop.
	}

	page := &Page{ //nolint:exhaustruct // Resolution fills in the optional metadata.
		Component:        renderCtx.Component,
		Props:            make(map[string]any, capacity),
		URL:              req.URL,
		Version:          renderCtx.Version,
		PreserveFragment: renderCtx.PreserveFragment,
		ClearHistory:     renderCtx.ClearHistory,
		EncryptHistory:   renderCtx.EncryptHistory,
	}

	seen := make(map[string]bool, len(renderCtx.SharedProps))
	for _, prop := range renderCtx.SharedProps {
		key, _, _ := strings.Cut(prop.Key(), ".")
		if !seen[key] {
			page.SharedProps = append(page.SharedProps, key)
			seen[key] = true
		}
	}

	if err := r.resolveProps(ctx, page, props, &req, partial); err != nil {
		return nil, err
	}

	if len(page.RescuedProps) > 0 {
		r.rescuedPropsCounter.Add(ctx, int64(len(page.RescuedProps)))
	}

	if err := page.populate(req, props, partial); err != nil {
		return nil, err
	}

	return page, nil
}

// Result keeps individual errors from aborting the entire worker group.
type Result struct {
	Value any
	Err   error
}

func resolve(ctx context.Context, prop inertiaprop.Prop) Result {
	value, err := prop.Value(ctx)
	return Result{Value: value, Err: err}
}

func (r *Renderer) resolveProps(
	ctx context.Context,
	page *Page,
	props []resolvedProp,
	req *Request,
	partial bool,
) error {
	var concurrent []*resolvedProp

	for i := range props {
		field := &props[i]
		prop := field.prop

		if !partial {
			field.match = withMetadata

			if len(req.ExceptOnceProps) > 0 {
				once, ok := prop.Onceable()
				field.isClientCached = ok && !once.Fresh &&
					slices.Contains(req.ExceptOnceProps, cmp.Or(once.Key, field.path))
			}

			if field.isClientCached || prop.IsFirstLoadIgnorable() {
				continue
			}
		} else {
			field.match = req.match(field.path)
			if field.match == excluded {
				if !prop.BypassPartialFilters() {
					continue
				}

				// Always props bypass their own filter, not their parent's.
				dot := strings.LastIndexByte(field.path, '.')
				if dot >= 0 && req.match(field.path[:dot]) == excluded {
					continue
				}
			}
		}

		if prop.Concurrent() {
			concurrent = append(concurrent, field)
			continue
		}

		if err := page.addResult(field, resolve(ctx, prop), partial); err != nil {
			return err
		}
	}

	switch len(concurrent) {
	case 0:
		return nil
	case 1:
		// Avoid starting a task group for a single prop.
		field := concurrent[0]
		return page.addResult(field, resolve(ctx, field.prop), partial)
	}

	d("resolving %d props concurrently", len(concurrent))

	group := r.execPool.NewGroupContext(ctx)
	for _, field := range concurrent {
		group.Submit(func() Result { return resolve(ctx, field.prop) })
	}

	start := time.Now()
	results, err := group.Wait()

	r.concurrentPropsDuration.Record(ctx, float64(time.Since(start).Milliseconds()))

	if err != nil {
		return fmt.Errorf("inertia: failed to resolve concurrent props: %w", err)
	}

	// Wait returns results in submission order. Only this goroutine mutates the page.
	for i, result := range results {
		if err := page.addResult(concurrent[i], result, partial); err != nil {
			return err
		}
	}

	return nil
}

func (p *Page) addResult(field *resolvedProp, result Result, partial bool) error {
	if partial && result.Err != nil {
		if rescue, ok := errors.AsType[*inertiaprop.RescueError](result.Err); ok {
			d("rescued prop %q: %v", field.path, rescue.Err)
			p.RescuedProps = append(p.RescuedProps, field.path)

			return nil
		}
	}

	if result.Err != nil {
		return fmt.Errorf("inertia: failed to resolve prop %s: %w", field.path, result.Err)
	}

	field.value = result.Value
	field.resolved = true

	return nil
}

// Allocate a metadata map only when the page actually uses that capability.
func put[T any](dst *map[string]T, key string, value T) {
	if *dst == nil {
		*dst = make(map[string]T)
	}

	(*dst)[key] = value
}

// populate emits values and metadata in declaration order, even when some
// callbacks ran concurrently. Omitted initial props can still carry metadata.
func (p *Page) populate(req Request, props []resolvedProp, partial bool) error {
	for i := range props {
		field := &props[i]
		prop, key := field.prop, field.path

		if field.resolved {
			p.setProp(key, field.value)
		} else if partial {
			continue
		}

		if live, ok := prop.(interface{ LiveMetadata() LiveProp }); ok &&
			(field.match == withMetadata || prop.BypassPartialFilters()) {
			put(&p.LiveProps, key, live.LiveMetadata())
		}

		reset := slices.Contains(req.ResetProps, key)

		scroll, scrollable := prop.Scrollable()
		if scrollable && field.resolved {
			put(&p.ScrollProps, key, ScrollProp{
				PageName:     scroll.PageName,
				PreviousPage: scroll.PreviousPage,
				NextPage:     scroll.NextPage,
				CurrentPage:  scroll.CurrentPage,
				Reset:        reset,
			})
		}

		if field.match != withMetadata {
			continue
		}

		if once, ok := prop.Onceable(); ok {
			put(&p.OnceProps, cmp.Or(once.Key, key), OnceProp{
				Prop: key, ExpiresAt: once.ExpiresAt,
			})
		}

		if !partial {
			if deferred, ok := prop.Deferrable(); ok && !field.isClientCached {
				group := deferred.Group
				put(&p.DeferredProps, group, append(p.DeferredProps[group], key))
			}

			// Deferred props still advertise how to merge their follow-up response.
			if field.isClientCached && !prop.IsFirstLoadIgnorable() {
				continue
			}
		}

		if reset {
			continue
		}

		// Scroll uses the pagination wrapper path instead of the prop's merge options.
		if scrollable {
			path := inertiaprop.QualifyPath(key, scroll.Wrapper)

			switch req.ScrollMergeIntent {
			case inertiaprop.ScrollMergeIntentPrepend:
				p.PrependProps = append(p.PrependProps, path)
			case inertiaprop.ScrollMergeIntentAppend, "":
				p.MergeProps = append(p.MergeProps, path)
			default:
				return fmt.Errorf("invalid scroll merge intent: %s", req.ScrollMergeIntent)
			}

			continue
		}

		merge, ok := prop.Mergeable()
		if !ok {
			continue
		}

		hasAppend := appendPaths(&p.MergeProps, key, merge.AppendKeys)
		hasPrepend := appendPaths(&p.PrependProps, key, merge.PrependKeys)
		appendPaths(&p.MatchPropsOn, key, merge.MatchOn)

		switch {
		case merge.DeepMerge:
			p.DeepMergeProps = append(p.DeepMergeProps, key)
		case hasAppend || hasPrepend:
			// Explicit paths replace the root instruction.
			continue
		case merge.Append:
			p.MergeProps = append(p.MergeProps, key)
		default:
			p.PrependProps = append(p.PrependProps, key)
		}
	}

	d("merge props: append=%d prepend=%d deepMerge=%d matchOn=%d",
		len(p.MergeProps), len(p.PrependProps), len(p.DeepMergeProps), len(p.MatchPropsOn))

	if !partial {
		d("deferred props: %d groups", len(p.DeferredProps))
	}

	d("scroll props: %d", len(p.ScrollProps))
	d("once props: %d", len(p.OnceProps))

	return nil
}

func appendPaths(dst *[]string, root string, paths []string) bool {
	before := len(*dst)

	for _, path := range paths {
		if path != "" {
			*dst = append(*dst, inertiaprop.QualifyPath(root, path))
		}
	}

	return len(*dst) > before
}
