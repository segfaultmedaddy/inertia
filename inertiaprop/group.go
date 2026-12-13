package inertiaprop

import (
	"context"
	"fmt"
	"slices"

	"go.inout.gg/foundations/debug"

	"go.segfaultmedaddy.com/inertia/internal/inertiaprop"
)

// Group declares a nested object whose children are independently selectable.
// For example, Group("auth", New("user", user)) declares "auth.user".
// Groups can be nested and used in inertia.Props or directly with WithProps.
func Group(key string, children ...inertiaprop.Prop) *GroupProp {
	debug.Assert(key != "", "key must be non-empty")

	return &GroupProp{key: key, children: slices.Clone(children)}
}

// GroupProp is a namespace for props. Options such as once, merge, and
// deferral belong to the individual children.
type GroupProp struct {
	key      string
	children []inertiaprop.Prop
}

func (g *GroupProp) Key() string                  { return g.key }
func (g *GroupProp) Children() []inertiaprop.Prop { return g.children }

// Len counts the group as one declaration to preserve its namespace in WithProps.
func (g *GroupProp) Len() int                  { return 1 }
func (g *GroupProp) Props() []inertiaprop.Prop { return []inertiaprop.Prop{g} }

// Value cannot resolve a group in isolation: the request determines which
// children may be evaluated.
func (g *GroupProp) Value(context.Context) (any, error) {
	return nil, fmt.Errorf("inertia: group %q must be resolved through its children", g.key)
}

func (*GroupProp) IsFirstLoadIgnorable() bool                  { return false }
func (*GroupProp) BypassPartialFilters() bool                  { return false }
func (*GroupProp) Deferrable() (*inertiaprop.Deferrable, bool) { return nil, false }
func (*GroupProp) Mergeable() (*inertiaprop.Mergeable, bool)   { return nil, false }
func (*GroupProp) Scrollable() (*inertiaprop.Scrollable, bool) { return nil, false }
func (*GroupProp) Onceable() (*inertiaprop.Onceable, bool)     { return nil, false }
func (*GroupProp) Concurrent() bool                            { return false }
