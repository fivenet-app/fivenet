package housekeeper

import (
	"context"
	"errors"
	"testing"
	"time"

	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	"github.com/fivenet-app/fivenet/v2026/internal/tests/nats"
	"github.com/fivenet-app/fivenet/v2026/services/centrum/dispatches"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestIdleRetryUsesExistingWatcherAndRespectsActivity(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()
	kv, err := js.CreateOrUpdateKeyValue(
		ctx,
		jetstream.KeyValueConfig{
			Bucket:         "idle_retry_test",
			Storage:        jetstream.MemoryStorage,
			LimitMarkerTTL: time.Second,
		},
	)
	require.NoError(t, err)
	calls := 0
	h := &Housekeeper{dispatchLifecycle: fakeDispatchLifecycle{
		get: func(context.Context, int64) (*centrumdispatches.Dispatch, error) {
			return &centrumdispatches.Dispatch{Id: 42}, nil
		},
		cancelOld: func(context.Context, int64, []string) (bool, error) {
			calls++
			return false, dispatches.ErrPendingDispatchAssignments
		},
	}}
	require.NoError(t, h.handleIdleExpiration(ctx, kv, "idle.42"))
	require.Equal(t, 1, calls)
	_, err = kv.Get(ctx, "idle.retry-42")
	require.NoError(t, err)
	_, err = kv.Create(ctx, "idle.42", nil, jetstream.KeyTTL(dispatches.InactiveTTL))
	require.NoError(t, err)
	require.NoError(t, h.handleIdleExpiration(ctx, kv, "idle.retry-42"))
	require.Equal(t, 1, calls)
	require.NoError(t, h.handleIdleExpiration(ctx, kv, "idle.42"))
	require.Equal(t, 1, calls)
}

func TestExistingIdleWatcherReceivesRetryMarker(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()
	kv, err := js.CreateOrUpdateKeyValue(
		ctx,
		jetstream.KeyValueConfig{
			Bucket:         "idle_retry_watch_test",
			Storage:        jetstream.MemoryStorage,
			LimitMarkerTTL: time.Second,
		},
	)
	require.NoError(t, err)
	called := make(chan int64, 1)
	h := &Housekeeper{logger: zap.NewNop(), dispatchLifecycle: fakeDispatchLifecycle{
		get: func(_ context.Context, id int64) (*centrumdispatches.Dispatch, error) {
			return &centrumdispatches.Dispatch{Id: id}, nil
		},
		cancelOld: func(_ context.Context, id int64, _ []string) (bool, error) {
			called <- id
			return true, nil
		},
	}}
	done := make(chan error, 1)
	go func() { done <- h.watchIdle(ctx, kv) }()
	_, err = kv.Create(ctx, "idle.retry-42", nil, jetstream.KeyTTL(time.Second))
	require.NoError(t, err)
	select {
	case id := <-called:
		require.Equal(t, int64(42), id)
	case <-time.After(5 * time.Second):
		t.Fatal("existing idle watcher did not receive retry marker")
	}
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
}

func TestIdleCancellationErrorDoesNotScheduleRetry(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()
	kv, err := js.CreateOrUpdateKeyValue(
		ctx,
		jetstream.KeyValueConfig{
			Bucket:         "idle_error_test",
			Storage:        jetstream.MemoryStorage,
			LimitMarkerTTL: time.Second,
		},
	)
	require.NoError(t, err)
	failure := errors.New("database unavailable")
	h := &Housekeeper{dispatchLifecycle: fakeDispatchLifecycle{
		get: func(context.Context, int64) (*centrumdispatches.Dispatch, error) {
			return &centrumdispatches.Dispatch{Id: 42}, nil
		},
		cancelOld: func(context.Context, int64, []string) (bool, error) { return false, failure },
	}}
	require.ErrorIs(t, h.handleIdleExpiration(ctx, kv, "idle.42"), failure)
	_, err = kv.Get(ctx, "idle.retry-42")
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
}
