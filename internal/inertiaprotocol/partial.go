package inertiaprotocol

import (
	"fmt"
	"strings"

	"go.segfaultmedaddy.com/inertia/internal/inertiaprop"
)

type partialMatch uint8

const (
	excluded partialMatch = iota
	valueOnly
	withMetadata
)

func pathMatches(path, parent string) bool {
	rest, ok := strings.CutPrefix(path, parent)
	return ok && (rest == "" || strings.HasPrefix(rest, "."))
}

// A descendant request selects the parent value, but only an exact match
// or a requested ancestor includes the prop's merge and once instructions.
func (req *Request) match(path string) partialMatch {
	for _, except := range req.PartialExcept {
		if pathMatches(path, except) {
			return excluded
		}
	}

	if len(req.PartialData) == 0 {
		return withMetadata
	}

	match := excluded

	for _, only := range req.PartialData {
		if pathMatches(path, only) {
			return withMetadata
		}

		if pathMatches(only, path) {
			match = valueOnly
		}
	}

	return match
}

type resolvedProp struct {
	prop           inertiaprop.Prop
	value          any
	path           string
	resolved       bool // A successful nil result is distinct from an omitted prop.
	match          partialMatch
	isClientCached bool
}

// Expand groups before evaluating callbacks. A page may override a shared
// leaf without replacing its siblings or evaluating the overridden prop.
func declareProps(props []inertiaprop.Prop) ([]resolvedProp, error) {
	indices := make(map[string]int, len(props))
	fields := make([]resolvedProp, 0, len(props))

	for path, prop := range inertiaprop.Leaves(props) {
		if index, ok := indices[path]; ok {
			fields[index].prop = prop
			continue
		}

		indices[path] = len(fields)
		fields = append(fields, resolvedProp{path: path, prop: prop}) //nolint:exhaustruct
	}

	// A path cannot be both an application-owned value and an object built
	// by the renderer. Check both declaration orders before resolving either.
	for _, field := range fields {
		path := field.path
		for i := strings.LastIndexByte(path, '.'); i >= 0; i = strings.LastIndexByte(path, '.') {
			path = path[:i]
			if _, exists := indices[path]; exists {
				return nil, fmt.Errorf("inertia: %q is both a prop and a group", path)
			}
		}
	}

	return fields, nil
}

// Only the final page representation uses dynamic objects. Every intermediate
// object belongs to this page, so siblings can share it without cloning.
func (p *Page) setProp(path string, value any) {
	object := p.Props

	for {
		key, rest, nested := strings.Cut(path, ".")
		if !nested {
			object[key] = value
			return
		}

		child, ok := object[key].(map[string]any)
		if !ok {
			child = make(map[string]any)
			object[key] = child
		}

		object, path = child, rest
	}
}
