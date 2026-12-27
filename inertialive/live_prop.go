// Package inertialive configures props that refresh on broadcast events.
package inertialive

import (
	"context"
	"time"

	"go.inout.gg/foundations/debug"

	"go.segfaultmedaddy.com/inertia/internal/inertiaprop"
	"go.segfaultmedaddy.com/inertia/internal/inertiaprotocol"
)

// Listener specifies the events to subscribe to on a channel.
type Listener = inertiaprotocol.LiveListener

// Channel specifies an unprefixed channel name and its type.
type Channel = inertiaprotocol.LiveChannel

const (
	Public           = "public"
	Private          = "private"
	Presence         = "presence"
	EncryptedPrivate = "encrypted-private"
)

// Prop adds live listeners to an existing regular, always, optional, deferred,
// or once prop. It retains the wrapped prop's resolution behavior.
type Prop struct {
	inertiaprop.Prop

	metadata inertiaprotocol.LiveProp
}

// New wraps a prop in live listeners. A nil throttle uses the client's default.
// Wrap individual children of a group. Mergeable props cannot be live.
func New(prop inertiaprop.Prop, listeners []Listener, throttle *time.Duration) *Prop {
	debug.Assert(prop != nil, "prop must be provided")
	debug.Assert(len(listeners) > 0, "live listeners must be provided")

	_, group := prop.(inertiaprop.Group)
	debug.Assert(!group, "attach live listeners to individual group children")

	_, mergeable := prop.Mergeable()
	debug.Assert(!mergeable, "mergeable props cannot be live")

	var milliseconds *int64

	if throttle != nil {
		value := throttle.Milliseconds()
		milliseconds = &value
	}

	return &Prop{
		Prop: prop,
		metadata: inertiaprotocol.LiveProp{
			Throttle:  milliseconds,
			Listeners: listeners,
		},
	}
}

// LiveMetadata returns the client's subscriptions.
func (p *Prop) LiveMetadata() inertiaprotocol.LiveProp { return p.metadata }

// BroadcastProps resolves values to include in an event's broadcast payload.
// Groups produce dotted keys such as "team.members". Each value, including
// a slice, is sent intact. The caller publishes the returned payload.
func BroadcastProps(ctx context.Context, props inertiaprop.Proper) (map[string]any, error) {
	if props == nil {
		props = inertiaprop.Props{}
	}

	values, err := inertiaprotocol.ResolveBroadcastProps(ctx, props.Props())
	if err != nil {
		return nil, err //nolint:wrapcheck // The protocol reports the fully qualified path.
	}

	return map[string]any{"__inertia": map[string]any{"props": values}}, nil
}
