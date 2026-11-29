package inertiadevtools

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"go.segfaultmedaddy.com/inertia/internal/inertiaheader"
	"go.segfaultmedaddy.com/inertia/internal/inertiahttp"
)

type entry struct {
	RenderSource  *string             `json:"renderSource"`
	ComponentPath *string             `json:"componentPath"`
	Props         map[string]propMeta `json:"props"`
	Route         routeMeta           `json:"route"`
	HTTP          httpMeta            `json:"http"`
	Meta          entryMeta           `json:"__meta"` //nolint:tagliatelle
}

type entryMeta struct {
	Started        time.Time `json:"timestamp"`
	Tab            *string   `json:"tabUuid"`
	Batch          *string   `json:"batchId"`
	Component      *string   `json:"component"`
	Visit          *string   `json:"visitId"`
	Redirect       *string   `json:"redirectLocation"`
	ID             string    `json:"id"`
	Method         string    `json:"method"`
	URL            string    `json:"url"`
	Type           string    `json:"requestType"`
	UnixTime       float64   `json:"utime"`
	Status         int       `json:"status"`
	ServerTimingMS float64   `json:"serverTimingMs"`
}

type routeMeta struct {
	Name   *string `json:"name"`
	Action *string `json:"action"`
	URI    string  `json:"uri"`
}

type httpMeta struct {
	RequestHeaders  map[string]string `json:"requestHeaders"`
	ResponseHeaders map[string]string `json:"responseHeaders"`
	RequestBody     bodyMeta          `json:"requestBody"`
	ResponseBody    bodyMeta          `json:"responseBody"`
}

type bodyMeta struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

type propMeta struct {
	Type       string `json:"inertiaType,omitempty"`
	DeferGroup string `json:"deferGroup,omitempty"`
	Once       bool   `json:"once,omitempty"`
	Live       bool   `json:"live,omitempty"`
	Shared     bool   `json:"shared,omitempty"`
	Rescued    bool   `json:"rescued,omitempty"`
	Reset      bool   `json:"reset,omitempty"`
}

func newEntry(
	r *http.Request,
	w *responseWriter,
	page *inertiahttp.Page,
	id, parent string,
	start time.Time,
	prefetch bool,
) entry {
	var component *string
	if page != nil {
		component = &page.Component
	}

	return entry{
		RenderSource:  nil,
		ComponentPath: nil,
		Props:         propMetadata(page),
		Meta: entryMeta{
			ID:             id,
			Started:        start,
			UnixTime:       float64(start.UnixNano()) / float64(time.Second),
			Tab:            optionalString(r.Header.Get(tabHeader)),
			Batch:          optionalString(parent),
			Component:      component,
			Visit:          optionalString(r.Header.Get(visitHeader)),
			Redirect:       optionalString(redirectTarget(w.Header())),
			Method:         r.Method,
			URL:            requestURL(r),
			Type:           requestType(r, page != nil, prefetch),
			Status:         cmp.Or(w.status, http.StatusOK),
			ServerTimingMS: float64(time.Since(start)) / float64(time.Millisecond),
		},
		Route: routeMeta{Name: nil, Action: nil, URI: r.Pattern},
		HTTP: httpMeta{
			RequestHeaders:  recordedHeaders(r.Header),
			ResponseHeaders: recordedHeaders(w.Header()),
			RequestBody:     bodyMeta{Status: "omitted", Reason: "not-recorded"},
			ResponseBody:    bodyMeta{Status: "omitted", Reason: "not-recorded"},
		},
	}
}

func optionalString(v string) *string {
	if v == "" {
		return nil
	}

	return &v
}

func requestType(r *http.Request, isPage, prefetch bool) string {
	switch {
	case r.Header.Get(inertiaheader.HeaderPrecognition) != "":
		return "precognition"
	case r.Header.Get(inertiaheader.HeaderXInertia) == "" && isPage:
		return "initial"
	case r.Header.Get(inertiaheader.HeaderXInertia) == "":
		return "http"
	case r.Header.Get(deferredHeader) != "":
		return "deferred"
	case r.Header.Get(pollHeader) != "":
		return "poll"
	case r.Header.Get(inertiaheader.HeaderXInertiaPartialComponent) != "":
		return "partial"
	case prefetch:
		return "prefetch"
	default:
		return "navigate"
	}
}

func propMetadata(page *inertiahttp.Page) map[string]propMeta {
	props := make(map[string]propMeta)
	if page == nil {
		return props
	}

	for path := range maps.Keys(page.Props) {
		props[path] = propMeta{} //nolint:exhaustruct
	}

	for _, path := range page.SharedProps {
		prop := props[path]
		prop.Shared = true
		props[path] = prop
	}

	for group, paths := range page.DeferredProps {
		for _, path := range paths {
			prop := props[path]
			prop.Type, prop.DeferGroup = "defer", group
			props[path] = prop
		}
	}

	for _, path := range page.RescuedProps {
		prop := props[path]
		prop.Type, prop.Rescued = "defer", true
		props[path] = prop
	}

	for path, scroll := range page.ScrollProps {
		prop := props[path]
		prop.Type, prop.Reset = "scroll", scroll.Reset
		props[path] = prop
	}

	for _, once := range page.OnceProps {
		prop := props[once.Prop]
		prop.Once = true
		props[once.Prop] = prop
	}

	for path := range page.LiveProps {
		prop := props[path]
		prop.Live = true
		props[path] = prop
	}

	return props
}

type entryStore struct {
	items []*recording
	mu    sync.Mutex
	limit int
	ttl   time.Duration
}

type recording struct {
	ready   chan struct{}
	started time.Time
	id      string
	entry   entry
}

func newEntryStore(limit int, ttl time.Duration) *entryStore {
	return &entryStore{items: nil, mu: sync.Mutex{}, limit: limit, ttl: ttl}
}

func (s *entryStore) start(id string, now time.Time) *recording {
	item := &recording{ready: make(chan struct{}), started: now, id: id} //nolint:exhaustruct

	s.mu.Lock()
	defer s.mu.Unlock()

	s.prune(now)

	if len(s.items) == s.limit {
		copy(s.items, s.items[1:])
		s.items[len(s.items)-1] = item
	} else {
		s.items = append(s.items, item)
	}

	return item
}

func (s *entryStore) prune(now time.Time) {
	cutoff := now.Add(-s.ttl)
	s.items = slices.DeleteFunc(s.items, func(item *recording) bool {
		return item.started.Before(cutoff)
	})
}

func (s *entryStore) find(ctx context.Context, id string) *entry {
	s.mu.Lock()
	s.prune(time.Now())

	var match *recording

	for _, item := range s.items {
		if item.id == id {
			match = item
			break
		}
	}
	s.mu.Unlock()

	if match == nil {
		return nil
	}

	select {
	case <-match.ready:
		return &match.entry
	case <-ctx.Done():
		return nil
	}
}
