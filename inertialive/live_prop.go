// Package inertialive configures props that refresh on broadcast events.
package inertialive

import (
	"context"
	"errors"
	"fmt"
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
// The wrapped prop must not be mergeable.
func New(prop inertiaprop.Prop, listeners []Listener, throttle *time.Duration) *Prop {
	debug.Assert(prop != nil, "prop must be provided")
	debug.Assert(len(listeners) > 0, "live listeners must be provided")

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

// IsLazy reports whether filtering can inspect the wrapped value.
func (p *Prop) IsLazy() bool {
	prop, ok := p.Prop.(interface{ IsLazy() bool })
	return !ok || prop.IsLazy()
}

// BroadcastProps resolves values to include in an event's broadcast payload.
// Keys are prop paths; dot notation is preserved for the client.
func BroadcastProps(ctx context.Context, props inertiaprop.Proper) (map[string]any, error) {
	values := make(map[string]any)

	if props != nil {
		for _, prop := range props.Props() {
			value, err := prop.Value(ctx)
			if err != nil {
				if _, rescued := errors.AsType[*inertiaprop.RescueError](err); rescued {
					continue
				}

				return nil, fmt.Errorf(
					"inertia: failed to resolve broadcast prop %q: %w",
					prop.Key(),
					err,
				)
			}

			values[prop.Key()] = value
		}
	}

	return map[string]any{"__inertia": map[string]any{"props": values}}, nil
}
