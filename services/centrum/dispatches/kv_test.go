package dispatches

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	centrum "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum"
	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	centrumunits "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/units"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/common"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/timestamp"
	"github.com/fivenet-app/fivenet/v2026/internal/tests/nats"
	"github.com/fivenet-app/fivenet/v2026/pkg/coords"
	"github.com/fivenet-app/fivenet/v2026/pkg/nats/store"
	centrumutils "github.com/fivenet-app/fivenet/v2026/services/centrum/utils"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type failingJobIndexKV struct {
	jetstream.KeyValue

	err error
}

type failingPurgeKV struct {
	jetstream.KeyValue

	err error
}

func TestTouchActivityRefreshesLegacyTimerWithCurrentTimeout(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()
	kv, err := js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{
		Bucket: "test_idle_refresh", Storage: jetstream.MemoryStorage, LimitMarkerTTL: time.Second,
	})
	require.NoError(t, err)
	_, err = kv.Create(ctx, "idle.42", nil, jetstream.KeyTTL(time.Hour))
	require.NoError(t, err)
	db := &DispatchDB{js: js, idleKV: kv}
	require.NoError(t, db.TouchActivity(ctx, 42))
	entry, err := kv.Get(ctx, "idle.42")
	require.NoError(t, err)
	stream, err := js.Stream(ctx, "KV_test_idle_refresh")
	require.NoError(t, err)
	message, err := stream.GetMsg(ctx, entry.Revision())
	require.NoError(t, err)
	require.Equal(t, InactiveTTL.String(), message.Header.Get(jetstream.MsgTTLHeader))
}

func (s failingPurgeKV) Purge(context.Context, string, ...jetstream.KVDeleteOpt) error {
	return s.err
}

func TestDeleteRollsBackSQLWhenProjectionRemovalFails(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()
	kv, err := js.CreateOrUpdateKeyValue(
		ctx,
		jetstream.KeyValueConfig{
			Bucket:  "test_delete_projection_failure",
			Storage: jetstream.MemoryStorage,
			History: 1,
		},
	)
	require.NoError(t, err)
	failure := errors.New("projection unavailable")
	spec, err := store.New[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](
		ctx,
		zap.NewNop(),
		js,
		"test_delete_projection_failure",
		store.WithJetstreamKV[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](
			failingPurgeKV{KeyValue: kv, err: failure},
		),
		store.WithKVPrefix[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec]("spec"),
		store.WithLocks[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](nil),
	)
	require.NoError(t, err)
	assignments, err := store.New[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments](
		ctx,
		zap.NewNop(),
		js,
		"test_delete_projection_failure",
		store.WithJetstreamKV[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments](
			kv,
		),
		store.WithKVPrefix[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments](
			"assignments",
		),
		store.WithLocks[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments](
			nil,
		),
	)
	require.NoError(t, err)
	statuses, err := store.New[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](
		ctx,
		zap.NewNop(),
		js,
		"test_delete_projection_failure",
		store.WithJetstreamKV[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](
			kv,
		),
		store.WithKVPrefix[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](
			"status",
		),
		store.WithLocks[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](nil),
	)
	require.NoError(t, err)
	jobs, err := store.New[common.IDMapping, *common.IDMapping](
		ctx,
		zap.NewNop(),
		js,
		"test_delete_projection_failure",
		store.WithJetstreamKV[common.IDMapping, *common.IDMapping](kv),
		store.WithKVPrefix[common.IDMapping, *common.IDMapping]("job"),
		store.WithLocks[common.IDMapping, *common.IDMapping](nil),
	)
	require.NoError(t, err)
	require.NoError(t, spec.Start(ctx, true))
	require.NoError(t, assignments.Start(ctx, true))
	require.NoError(t, statuses.Start(ctx, true))
	require.NoError(t, jobs.Start(ctx, true))
	require.NoError(t, spec.Put(ctx, "42", &centrumdispatches.DispatchSpec{Id: 42}))
	require.NoError(
		t,
		assignments.Put(ctx, "42", &centrumdispatches.DispatchAssignments{DispatchId: 42}),
	)
	require.NoError(t, jobs.Put(ctx, "police.42", &common.IDMapping{Id: 42}))
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
	mock.ExpectRollback()
	dispatches := &DispatchDB{
		db:                      db,
		specStore:               spec,
		assignmentsStore:        assignments,
		statusStore:             statuses,
		jobMapping:              jobs,
		dispatchLocationsMutex:  &sync.Mutex{},
		dispatchLocations:       make(map[string]*coords.Coords[*centrumdispatches.Dispatch]),
		dispatchLocationEntries: make(map[int64]map[string]*centrumdispatches.Dispatch),
	}
	dsp := &centrumdispatches.Dispatch{
		Id:   42,
		Jobs: &centrum.JobList{Jobs: []*centrum.JobListEntry{{Name: "police"}}},
	}
	require.NoError(t, dispatches.UpdateDispatchLocation(dsp))
	require.ErrorIs(t, dispatches.Delete(ctx, 42, true), failure)
	_, err = spec.Get("42")
	require.NoError(t, err)
	_, err = assignments.Get("42")
	require.NoError(t, err)
	_, err = jobs.Get("police.42")
	require.NoError(t, err)
	require.True(
		t,
		dispatches.GetLocations("police").Has(dsp, centrumdispatches.DispatchPointMatchFn(42)),
	)
	require.NoError(t, mock.ExpectationsWereMet())
}

func (s *failingJobIndexKV) Create(
	ctx context.Context,
	key string,
	value []byte,
	opts ...jetstream.KVCreateOpt,
) (uint64, error) {
	if s.err != nil {
		return 0, s.err
	}
	return s.KeyValue.Create(ctx, key, value, opts...)
}

func TestRecoveryPublishesSpecOnlyAfterJobIndex(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()
	kv, err := js.CreateOrUpdateKeyValue(
		ctx,
		jetstream.KeyValueConfig{
			Bucket:  "test_recovery_spec_order",
			Storage: jetstream.MemoryStorage,
			History: 1,
		},
	)
	require.NoError(t, err)
	failure := errors.New("job index unavailable")
	jobKV := &failingJobIndexKV{KeyValue: kv, err: failure}
	spec, err := store.New[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](
		ctx,
		zap.NewNop(),
		js,
		"test_recovery_spec_order",
		store.WithJetstreamKV[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](kv),
		store.WithKVPrefix[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec]("spec"),
		store.WithLocks[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](nil),
	)
	require.NoError(t, err)
	jobs, err := store.New[common.IDMapping, *common.IDMapping](
		ctx,
		zap.NewNop(),
		js,
		"test_recovery_spec_order",
		store.WithJetstreamKV[common.IDMapping, *common.IDMapping](jobKV),
		store.WithKVPrefix[common.IDMapping, *common.IDMapping]("job"),
		store.WithLocks[common.IDMapping, *common.IDMapping](nil),
	)
	require.NoError(t, err)
	assignments, err := store.New[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments](
		ctx,
		zap.NewNop(),
		js,
		"test_recovery_spec_order",
		store.WithJetstreamKV[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments](
			kv,
		),
		store.WithKVPrefix[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments](
			"assignments",
		),
		store.WithLocks[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments](
			nil,
		),
	)
	require.NoError(t, err)
	statuses, err := store.New[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](
		ctx,
		zap.NewNop(),
		js,
		"test_recovery_spec_order",
		store.WithJetstreamKV[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](
			kv,
		),
		store.WithKVPrefix[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](
			"status",
		),
		store.WithLocks[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](nil),
	)
	require.NoError(t, err)
	require.NoError(t, spec.Start(ctx, true))
	require.NoError(t, jobs.Start(ctx, true))
	require.NoError(t, assignments.Start(ctx, true))
	require.NoError(t, statuses.Start(ctx, true))
	db := &DispatchDB{
		specStore:               spec,
		jobMapping:              jobs,
		assignmentsStore:        assignments,
		statusStore:             statuses,
		dispatchLocationsMutex:  &sync.Mutex{},
		dispatchLocations:       make(map[string]*coords.Coords[*centrumdispatches.Dispatch]),
		dispatchLocationEntries: make(map[int64]map[string]*centrumdispatches.Dispatch),
	}
	dsp := &centrumdispatches.Dispatch{
		Id:   42,
		Jobs: &centrum.JobList{Jobs: []*centrum.JobListEntry{{Name: "police"}}},
	}
	require.ErrorIs(t, db.publishRecoveredProjection(ctx, dsp), failure)
	_, err = spec.Get("42")
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
	require.False(t, db.GetLocations("police").Has(dsp, centrumdispatches.DispatchPointMatchFn(42)))
	jobKV.err = nil
	require.NoError(t, db.publishRecoveredProjection(ctx, dsp))
	_, err = spec.Get("42")
	require.NoError(t, err)
	require.True(t, db.GetLocations("police").Has(dsp, centrumdispatches.DispatchPointMatchFn(42)))
}

type failingAssignmentTimerKV struct {
	jetstream.KeyValue

	err error
}

func (s failingAssignmentTimerKV) Create(
	context.Context,
	string,
	[]byte,
	...jetstream.KVCreateOpt,
) (uint64, error) {
	return 0, s.err
}

func (s failingAssignmentTimerKV) Delete(context.Context, string, ...jetstream.KVDeleteOpt) error {
	return s.err
}

func TestScheduleProjectionCleanup(t *testing.T) {
	t.Parallel()

	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()

	idleKV, err := js.CreateOrUpdateKeyValue(t.Context(), jetstream.KeyValueConfig{
		Bucket:         "test_dispatch_projection_cleanup",
		Storage:        jetstream.MemoryStorage,
		History:        1,
		LimitMarkerTTL: InactiveLimitMarkerTTL,
	})
	require.NoError(t, err)

	dispatches := &DispatchDB{idleKV: idleKV}
	createdAt := timestamp.New(time.Now())
	require.NoError(t, dispatches.ScheduleProjectionCleanup(t.Context(), 42, createdAt))

	entry, err := idleKV.Get(t.Context(), projectionCleanupKey(42))
	require.NoError(t, err)
	require.NotNil(t, entry)
	firstRevision := entry.Revision()

	// A later projection update must not extend the original cleanup deadline.
	require.NoError(t, dispatches.ScheduleProjectionCleanup(
		t.Context(),
		42,
		timestamp.New(time.Now().Add(time.Hour)),
	))
	entry, err = idleKV.Get(t.Context(), projectionCleanupKey(42))
	require.NoError(t, err)
	assert.Equal(t, firstRevision, entry.Revision())
}

func TestCancelScheduledCleanupRemovesProjectionEntry(t *testing.T) {
	t.Parallel()

	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()

	idleKV, err := js.CreateOrUpdateKeyValue(t.Context(), jetstream.KeyValueConfig{
		Bucket:         "test_dispatch_projection_cancel",
		Storage:        jetstream.MemoryStorage,
		History:        1,
		LimitMarkerTTL: InactiveLimitMarkerTTL,
	})
	require.NoError(t, err)

	dispatches := &DispatchDB{idleKV: idleKV}
	require.NoError(t, dispatches.ScheduleCleanup(t.Context(), 42))
	require.NoError(t, dispatches.CancelScheduledCleanup(t.Context(), 42))

	_, err = idleKV.Get(t.Context(), cleanupKey(42))
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
}

func TestAssignmentExpirationTimerCanBeScheduledAndCancelled(t *testing.T) {
	t.Parallel()

	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()

	idleKV, err := js.CreateOrUpdateKeyValue(t.Context(), jetstream.KeyValueConfig{
		Bucket:         "test_dispatch_assignment_timer",
		Storage:        jetstream.MemoryStorage,
		LimitMarkerTTL: InactiveLimitMarkerTTL,
	})
	require.NoError(t, err)

	dispatches := &DispatchDB{idleKV: idleKV}
	require.NoError(
		t,
		dispatches.ScheduleAssignmentExpiration(t.Context(), 42, 7, time.Now().Add(time.Minute)),
	)

	_, err = idleKV.Get(t.Context(), assignmentExpirationKey(42, 7))
	require.NoError(t, err)

	require.NoError(t, dispatches.CancelAssignmentExpiration(t.Context(), 42, 7))
	_, err = idleKV.Get(t.Context(), assignmentExpirationKey(42, 7))
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
}

func TestAssignmentExpirationTimerWaitsForAcceptanceGrace(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()
	idleKV, err := js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{
		Bucket:         "test_dispatch_assignment_timer_grace",
		Storage:        jetstream.MemoryStorage,
		LimitMarkerTTL: time.Second,
	})
	require.NoError(t, err)
	watch, err := idleKV.Watch(ctx, assignmentExpirationKey(42, 7))
	require.NoError(t, err)
	defer watch.Stop()
	expiresAt := time.Now().Add(time.Second)
	dispatches := &DispatchDB{idleKV: idleKV}
	require.NoError(t, dispatches.ScheduleAssignmentExpiration(ctx, 42, 7, expiresAt))
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case event, ok := <-watch.Updates():
			require.True(t, ok)
			if event != nil && event.Operation() == jetstream.KeyValuePurge {
				require.False(
					t,
					time.Now().
						Before(expiresAt.Add(centrumutils.AssignmentExpirationGrace-100*time.Millisecond)),
					"timer expired before the grace period",
				)
				return
			}
		case <-deadline.C:
			t.Fatal("assignment timer did not expire")
		}
	}
}

func TestAssignmentExpirationTimerIsRescheduledWithNewTTL(t *testing.T) {
	t.Parallel()

	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()

	idleKV, err := js.CreateOrUpdateKeyValue(t.Context(), jetstream.KeyValueConfig{
		Bucket:         "test_dispatch_assignment_timer_reschedule",
		Storage:        jetstream.MemoryStorage,
		LimitMarkerTTL: InactiveLimitMarkerTTL,
	})
	require.NoError(t, err)

	dispatches := &DispatchDB{idleKV: idleKV}
	require.NoError(t, dispatches.ScheduleAssignmentExpiration(
		t.Context(), 42, 7, time.Now().Add(2*time.Second),
	))
	require.NoError(t, dispatches.ScheduleAssignmentExpiration(
		t.Context(), 42, 7, time.Now().Add(5*time.Second),
	))

	// The original timer would have expired by now. The recreated key must
	// remain until the replacement deadline instead.
	time.Sleep(2500 * time.Millisecond)
	_, err = idleKV.Get(t.Context(), assignmentExpirationKey(42, 7))
	require.NoError(t, err)
}

func TestAssignmentTimerFailureIsBestEffort(t *testing.T) {
	t.Parallel()

	timerErr := errors.New("KV unavailable")
	dispatches := &DispatchDB{
		idleKV: failingAssignmentTimerKV{err: timerErr},
		logger: zap.NewNop(),
	}

	// The DB transaction and projection update run before this best-effort
	// operation. A timer outage must therefore only be logged.
	dispatches.updateAssignmentExpirationTimers(
		t.Context(),
		42,
		nil,
		map[int64]*centrumunits.Unit{7: {Id: 7}},
		time.Now().Add(time.Minute),
	)
}
