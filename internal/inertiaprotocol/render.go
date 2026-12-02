package inertiaprotocol

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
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
	Component           string
	Version             string
	Props               []inertiaprop.Prop
	Flash               map[string]any
	SharedProps         []inertiaprop.Prop
	PreserveBigIntegers bool
	PreserveFragment    bool
	ClearHistory        bool
	EncryptHistory      bool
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
func (r *Renderer) Render(
	ctx context.Context,
	req Request,
	renderCtx Context,
) (*Page, error) {
	debug.Assert(renderCtx.Component != "", "component must be non-empty")

	d("component=%q partial=%q props=%d shared=%d",
		renderCtx.Component, req.PartialComponent,
		len(renderCtx.Props), len(renderCtx.SharedProps))

	declared := uniqueProps(renderCtx.Props)
	partial := req.PartialComponent == renderCtx.Component
	filter := partialFilter{only: req.PartialData, except: req.PartialExcept}

	props, rescuedProps, err := r.resolveProps(ctx, req, partial, filter, declared)
	if err != nil {
		return nil, err
	}

	metadata := declared
	scrollProps := declared

	if partial {
		metadata = nil
		scrollProps = nil

		for _, prop := range declared {
			key := prop.Key()
			if _, ok := props[key]; ok {
				scrollProps = append(scrollProps, prop)
				if filter.includes(key) {
					metadata = append(metadata, prop)
				}
			}
		}
	}

	mergeProps, err := makeMergeProps(metadata, req.ResetProps, req.ScrollMergeIntent)
	if err != nil {
		return nil, err
	}

	return &Page{
		Component:           renderCtx.Component,
		Props:               nestProps(props),
		Flash:               renderCtx.Flash,
		DeferredProps:       makeDeferredProps(req, renderCtx.Component, declared),
		ScrollProps:         makeScrollProps(scrollProps, req.ResetProps, props),
		OnceProps:           makeOnceProps(metadata),
		LiveProps:           makeLiveProps(declared, props, partial, filter),
		MergeProps:          mergeProps.append,
		PrependProps:        mergeProps.prepend,
		DeepMergeProps:      mergeProps.deepMerge,
		MatchPropsOn:        mergeProps.matchOn,
		SharedProps:         sharedPropKeys(renderCtx.SharedProps),
		RescuedProps:        rescuedProps,
		URL:                 req.URL,
		Version:             renderCtx.Version,
		PreserveFragment:    renderCtx.PreserveFragment,
		PreserveBigIntegers: renderCtx.PreserveBigIntegers,
		ClearHistory:        renderCtx.ClearHistory,
		EncryptHistory:      renderCtx.EncryptHistory,
	}, nil
}

func makeLiveProps(
	props []inertiaprop.Prop,
	values map[string]any,
	partial bool,
	filter partialFilter,
) map[string]LiveProp {
	var result map[string]LiveProp

	for _, prop := range props {
		live, ok := prop.(interface{ LiveMetadata() LiveProp })
		if !ok {
			continue
		}

		key := prop.Key()
		if partial {
			_, resolved := values[key]
			if !resolved || (!prop.BypassPartialFilters() && !filter.includes(key)) {
				continue
			}
		}

		if result == nil {
			result = make(map[string]LiveProp)
		}

		result[key] = live.LiveMetadata()
	}

	return result
}

// resolveProps resolves the props for the given request and component.
//
// It handles both full and partial component requests.
func (r *Renderer) resolveProps(
	ctx context.Context,
	req Request,
	partial bool,
	filter partialFilter,
	props []inertiaprop.Prop,
) (map[string]any, []string, error) {
	if partial {
		return r.resolvePartialComponentRequest(ctx, props, filter)
	}

	m := make(map[string]any, len(props))

	for _, prop := range props {
		key := prop.Key()

		// Skip once-per-session props that the client has already loaded.
		if shouldSkipOnceProp(prop, req.ExceptOnceProps) {
			continue
		}

		// Skip deferred and optional props on the first render.
		if prop.IsFirstLoadIgnorable() {
			continue
		}

		val, err := prop.Value(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("inertia: failed to resolve prop %s: %w", key, err)
		}

		m[key] = val
	}

	return m, nil, nil
}

func (r *Renderer) resolvePartialComponentRequest(
	ctx context.Context,
	props []inertiaprop.Prop,
	filter partialFilter,
) (map[string]any, []string, error) {
	capacity := len(props)
	if len(filter.only) > 0 {
		capacity = min(capacity, len(filter.only)+1)
	}

	m := make(map[string]any, capacity)

	var concurrentProps []inertiaprop.Prop

	// rescuedProps are deferred props that were failed to resolve,
	// and marked for being rescued (i.e., not terminating the request),
	// but instead partially resolve the response with a report of the failed
	// props and their errors.
	var rescuedProps []string

	for _, prop := range props {
		key := prop.Key()
		if !prop.BypassPartialFilters() && !filter.selects(key) {
			continue
		}

		if prop.Concurrent() {
			concurrentProps = append(concurrentProps, prop)
		} else {
			val, err := prop.Value(ctx)
			if err != nil {
				// If the error is of type *inertiaprop.RescueError, the prop is rescued
				// and the error is ignored.
				//
				// The rescued properties will be returned to the client via
				// a special field "rescuedProps" in the response.
				if re, ok := errors.AsType[*inertiaprop.RescueError](err); ok {
					d("rescued prop %q: %v", re.Key, re.Err)
					rescuedProps = append(rescuedProps, re.Key)

					continue // prevent adding the rescued prop to the list of resolved props.
				}

				return nil, nil, fmt.Errorf(
					"inertia: failed to resolve prop %s: %w",
					key, err,
				)
			}

			m[key] = filter.value(prop, val)
		}
	}

	switch len(concurrentProps) {
	case 0:
		// Nothing to do.
	case 1:
		// Single concurrent prop: resolve inline. The pool machinery
		// (linked buffer, task group, composite future) is far more expensive
		// than the Value call itself for a single item.
		prop := concurrentProps[0]
		key := prop.Key()

		val, err := prop.Value(ctx)
		if err != nil {
			if re, ok := errors.AsType[*inertiaprop.RescueError](err); ok {
				d("rescued prop %q: %v", re.Key, re.Err)
				rescuedProps = append(rescuedProps, re.Key)

				break // prevent adding the rescued prop to the list of resolved props.
			}

			return nil, nil, fmt.Errorf(
				"inertia: failed to resolve prop %s: %w",
				key, err,
			)
		}

		m[key] = filter.value(prop, val)
	default:
		d("resolving %d props concurrently", len(concurrentProps))

		group := r.execPool.NewGroupContext(ctx)

		// Resolve the rest of concurrent props in pool. Each prop resolution
		// may return an error.
		for _, prop := range concurrentProps {
			group.SubmitErr(func() (Result, error) {
				val, err := prop.Value(ctx)
				return Result{Value: val, Err: err}, nil
			})
		}

		concurrentStart := time.Now()

		results, err := group.Wait()

		r.concurrentPropsDuration.Record(
			ctx,
			float64(time.Since(concurrentStart).Milliseconds()),
		)

		if err != nil {
			return nil, nil, fmt.Errorf("inertia: failed to resolve concurrent props: %w", err)
		}

		for i, result := range results {
			prop := concurrentProps[i]
			key := prop.Key()

			if result.Err != nil {
				if re, ok := errors.AsType[*inertiaprop.RescueError](result.Err); ok {
					d("rescued prop %q: %v", re.Key, re.Err)
					rescuedProps = append(rescuedProps, re.Key)

					continue
				}

				return nil, nil, fmt.Errorf(
					"inertia: failed to resolve prop %s: %w",
					key, result.Err,
				)
			}

			m[key] = filter.value(prop, result.Value)
		}
	}

	if rescuedPropsCount := len(rescuedProps); rescuedPropsCount > 0 {
		r.rescuedPropsCounter.Add(ctx, int64(rescuedPropsCount))
	}

	return m, rescuedProps, nil
}

// shouldSkipOnceProp returns whether the given prop should be skipped
// from being returned to a client.
func shouldSkipOnceProp(prop inertiaprop.Prop, exceptOnceProps []string) bool {
	once, ok := prop.Onceable()
	if !ok || once.Fresh || !slices.Contains(exceptOnceProps, cmp.Or(once.Key, prop.Key())) {
		return false
	}

	return true
}

// makeDeferredProps creates a map of deferred props that should be resolved
// on the client side.
func makeDeferredProps(req Request, componentName string, props []inertiaprop.Prop) map[string][]string {
	// If the request is partial, then the client already got information
	// about the deferred props in the initial request so we don't need to
	// send them again.
	if req.PartialComponent == componentName {
		return nil
	}

	m := make(map[string][]string)

	for _, prop := range props {
		deferred, ok := prop.Deferrable()
		if !ok {
			continue
		}

		// Skip deferred props that are also once-per-session props the client
		// has already loaded. The client will never request these again so
		// advertising them as deferred would be misleading.
		if shouldSkipOnceProp(prop, req.ExceptOnceProps) {
			continue
		}

		key := prop.Key()
		debug.Assert(deferred != nil, "the property %s must be deferrable", key)

		// If there is no group yet, create a pre-sized slice so the first
		// append doesn't allocate.
		group, ok := m[deferred.Group]
		if !ok {
			group = make([]string, 0, 4)
		}

		group = append(group, key)
		m[deferred.Group] = group
	}

	if len(m) == 0 {
		return nil
	}

	d("deferred props: %d groups", len(m))

	return m
}

// makeOnceProps creates a once piece of the response to the client.
func makeOnceProps(props []inertiaprop.Prop) map[string]OnceProp {
	m := make(map[string]OnceProp)

	for _, prop := range props {
		once, ok := prop.Onceable()
		if !ok {
			continue
		}

		m[cmp.Or(once.Key, prop.Key())] = OnceProp{
			Prop:      prop.Key(),
			ExpiresAt: once.ExpiresAt,
		}
	}

	if len(m) == 0 {
		return nil
	}

	d("once props: %d", len(m))

	return m
}

// makeMergeProps creates a list of props that should be merged instead of
// being replaced on the client side.
//
// resetKeys contains the prop keys requested to be reset via the
// X-Inertia-Reset header. For props matching a reset key, the merge
// instruction (and any per-path append/prepend/match entries) is suppressed
// while the prop value itself is still returned to the client. Scroll props
// are an exception: their scrollProps metadata (including the reset flag) is
// always emitted by makeScrollProps.
//
// The root-level append/prepend flag is mutually exclusive with path-based
// keys: when a prop has any append or prepend path, the root-level entry is
// suppressed and only the per-path entries are emitted.
func makeMergeProps(props []inertiaprop.Prop, resetKeys []string, scrollMergeIntent string) (mergeProps, error) {
	var m mergeProps

	for _, prop := range props {
		rootKey := prop.Key()
		resetting := len(resetKeys) > 0 && slices.Contains(resetKeys, rootKey)

		// Scrollable is a special case since it is a combination of merge props
		// with a custom handling.
		// The Scrollable prop check must be performed before the Mergeable prop check
		// so that the scroll.Path is used for merge metadata instead of the
		// prop's own Mergeable configuration.
		if scroll, ok := prop.Scrollable(); ok {
			if resetting {
				continue
			}

			switch scrollMergeIntent {
			case inertiaprop.ScrollMergeIntentPrepend:
				m.prepend = append(m.prepend, scroll.Path)
			case inertiaprop.ScrollMergeIntentAppend, "":
				// Default to append when no intent is present (initial load or
				// non-infinite-scroll visits).
				m.append = append(m.append, scroll.Path)
			default:
				return mergeProps{}, fmt.Errorf("invalid scroll merge intent: %s", scrollMergeIntent)
			}

			continue
		}

		if resetting {
			continue
		}

		if merge, ok := prop.Mergeable(); ok {
			hasAppend := false

			for _, key := range merge.AppendKeys {
				if key == "" {
					continue
				}

				m.append = append(m.append, inertiaprop.QualifyPath(rootKey, key))
				hasAppend = true
			}

			hasPrepend := false

			for _, key := range merge.PrependKeys {
				if key == "" {
					continue
				}

				m.prepend = append(m.prepend, inertiaprop.QualifyPath(rootKey, key))
				hasPrepend = true
			}

			switch {
			case merge.DeepMerge:
				m.deepMerge = append(m.deepMerge, rootKey)
			case !hasAppend && !hasPrepend:
				if !merge.Append {
					m.prepend = append(m.prepend, rootKey)
				} else {
					m.append = append(m.append, rootKey)
				}
			}

			for _, key := range merge.MatchOn {
				if key == "" {
					continue
				}

				m.matchOn = append(m.matchOn, inertiaprop.QualifyPath(rootKey, key))
			}
		}
	}

	d("merge props: append=%d prepend=%d deepMerge=%d matchOn=%d",
		len(m.append), len(m.prepend), len(m.deepMerge), len(m.matchOn))

	return m, nil
}

func makeScrollProps(props []inertiaprop.Prop, resetKeys []string, values map[string]any) map[string]ScrollProp {
	m := make(map[string]ScrollProp)

	for _, prop := range props {
		scroll, ok := prop.Scrollable()
		if !ok {
			continue
		}

		key := prop.Key()
		if _, ok := values[key]; !ok {
			continue
		}

		m[key] = ScrollProp{
			PageName:     scroll.PageName,
			PreviousPage: scroll.PreviousPage,
			NextPage:     scroll.NextPage,
			CurrentPage:  scroll.CurrentPage,
			Reset:        len(resetKeys) > 0 && slices.Contains(resetKeys, key),
		}
	}

	if len(m) == 0 {
		return nil
	}

	d("scroll props: %d", len(m))

	return m
}

// Result is a generic value-or-error container.
//
// It is used with pond's ResultPool so that every worker's outcome is
// collected as data rather than aborting the group on the first error.
type Result struct {
	Value any
	Err   error
}

// mergeProps holds the properties for the mergeable props.
type mergeProps struct {
	append    []string
	prepend   []string
	deepMerge []string
	matchOn   []string
}
