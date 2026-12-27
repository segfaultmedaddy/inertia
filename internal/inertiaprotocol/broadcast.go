package inertiaprotocol

import (
	"context"
	"errors"
	"fmt"

	"go.segfaultmedaddy.com/inertia/internal/inertiaprop"
)

// ResolveBroadcastProps applies the same path and override rules as a page
// render, then resolves every declared leaf for the event.
func ResolveBroadcastProps(ctx context.Context, props []inertiaprop.Prop) (map[string]any, error) {
	fields, err := declareProps(props)
	if err != nil {
		return nil, err
	}

	values := make(map[string]any, len(fields))
	for _, field := range fields {
		value, err := field.prop.Value(ctx)
		if err != nil {
			if _, rescued := errors.AsType[*inertiaprop.RescueError](err); rescued {
				continue
			}

			return nil, fmt.Errorf("inertia: failed to resolve broadcast prop %q: %w", field.path, err)
		}

		values[field.path] = value
	}

	return values, nil
}
