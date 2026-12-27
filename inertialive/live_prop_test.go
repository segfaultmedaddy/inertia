package inertialive_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.segfaultmedaddy.com/inertia"
	"go.segfaultmedaddy.com/inertia/inertiaalways"
	"go.segfaultmedaddy.com/inertia/inertiadeferred"
	"go.segfaultmedaddy.com/inertia/inertialive"
	"go.segfaultmedaddy.com/inertia/inertiaoptional"
	"go.segfaultmedaddy.com/inertia/inertiaprop"
	"go.segfaultmedaddy.com/inertia/internal/inertiaprotocol"
	"go.segfaultmedaddy.com/inertia/internal/inertiatest"
)

func TestProp_LiveMetadata(t *testing.T) {
	t.Parallel()

	listeners := []inertialive.Listener{{
		Channel: inertialive.Channel{Name: "teams.1", Type: inertialive.Private},
		Events:  []string{"MembersChanged"},
	}}

	t.Run(
		"it should advertise the full path when an optional child is omitted on the initial visit",
		func(t *testing.T) {
			t.Parallel()

			load := inertiatest.NewTestLazyFunc(func(context.Context) (any, error) {
				return []string{"Ada"}, nil
			})
			throttle := 250 * time.Millisecond
			members := inertialive.New(inertiaoptional.New("members", load), listeners, &throttle)

			page, err := inertiatest.TestRender(t, inertiaprotocol.Request{},
				inertiatest.WithProps(inertiaprop.Group("team", members)))

			require.NoError(t, err)
			load.ExpectNotCalled(t)
			assert.Empty(t, page.Props)
			assert.Equal(t, map[string]inertiaprotocol.LiveProp{
				"team.members": {Listeners: listeners, Throttle: new(int64(250))},
			}, page.LiveProps)
		},
	)

	t.Run("it should preserve the slice when a partial reload selects a live child", func(t *testing.T) {
		t.Parallel()

		members := []string{"Ada", "Grace"}
		sibling := inertiatest.NewTestLazyFunc(func(context.Context) (any, error) {
			return 5, nil
		})
		page, err := inertiatest.TestRender(t, inertiaprotocol.Request{
			PartialComponent: inertiatest.DefaultComponent,
			PartialData:      []string{"team.members"},
		}, inertiatest.WithProps(inertiaprop.Group("team",
			inertialive.New(inertiaprop.New("members", members), listeners, nil),
			inertialive.New(inertiaprop.NewLazy("score", sibling), listeners, nil),
			inertialive.New(inertiaalways.New("id", 1), listeners, nil),
		)))

		require.NoError(t, err)
		sibling.ExpectNotCalled(t)
		assert.Equal(t, map[string]any{"members": members, "id": 1}, page.Props["team"])
		assert.Equal(t, map[string]inertiaprotocol.LiveProp{
			"team.members": {Listeners: listeners},
			"team.id":      {Listeners: listeners},
		}, page.LiveProps)
	})

	t.Run(
		"it should return the whole slice without metadata when only a descendant is requested",
		func(t *testing.T) {
			t.Parallel()

			members := []string{"Ada", "Grace"}
			page, err := inertiatest.TestRender(t, inertiaprotocol.Request{
				PartialComponent: inertiatest.DefaultComponent,
				PartialData:      []string{"team.members.0"},
			}, inertiatest.WithProps(inertialive.New(inertiaprop.New("team.members", members), listeners, nil)))

			require.NoError(t, err)
			assert.Equal(t, map[string]any{"members": members}, page.Props["team"])
			assert.Nil(t, page.LiveProps)
		},
	)
}

func TestBroadcastProps_Groups(t *testing.T) {
	t.Parallel()

	t.Run("it should preserve dotted paths and typed slices when broadcasting a nested group", func(t *testing.T) {
		t.Parallel()

		type member struct{ Name string }

		members := []member{{Name: "Ada"}, {Name: "Grace"}}
		payload, err := inertialive.BroadcastProps(t.Context(),
			inertiaprop.Group("team", inertiaprop.Group("roster", inertiaprop.New("members", members))))

		require.NoError(t, err)
		assert.Equal(t, map[string]any{
			"__inertia": map[string]any{"props": map[string]any{"team.roster.members": members}},
		}, payload)
	})

	t.Run("it should skip overridden callbacks when a dotted key replaces a grouped prop", func(t *testing.T) {
		t.Parallel()

		load := inertiatest.NewTestLazyFunc(func(context.Context) (any, error) {
			return 1, nil
		})
		payload, err := inertialive.BroadcastProps(t.Context(), inertia.Props{
			inertiaprop.Group("team", inertiaprop.NewLazy("score", load)),
			inertiaprop.New("team.score", 2),
		})

		require.NoError(t, err)
		load.ExpectNotCalled(t)
		assert.Equal(t, map[string]any{
			"__inertia": map[string]any{"props": map[string]any{"team.score": 2}},
		}, payload)
	})

	t.Run("it should omit only the failed child when a deferred error is rescued", func(t *testing.T) {
		t.Parallel()

		load := inertiatest.NewTestLazyFunc(func(context.Context) (any, error) {
			return nil, errors.New("unavailable")
		})
		payload, err := inertialive.BroadcastProps(t.Context(), inertiaprop.Group("team",
			inertiadeferred.New("members", load, inertiadeferred.WithRescue(true)),
			inertiaprop.New("score", nil),
		))

		require.NoError(t, err)
		load.ExpectCalledOnce(t)
		assert.Equal(t, map[string]any{
			"__inertia": map[string]any{"props": map[string]any{"team.score": nil}},
		}, payload)
	})

	t.Run("it should identify the full path when a child fails to resolve", func(t *testing.T) {
		t.Parallel()

		failure := errors.New("unavailable")
		load := inertiatest.NewTestLazyFunc(func(context.Context) (any, error) {
			return nil, failure
		})
		payload, err := inertialive.BroadcastProps(t.Context(),
			inertiaprop.Group("team", inertiaprop.NewLazy("members", load)))

		require.ErrorIs(t, err, failure)
		require.ErrorContains(t, err, "team.members")
		assert.Nil(t, payload)
	})
}
