package dispatches

import (
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	"github.com/fivenet-app/fivenet/v2026/internal/tests/nats"
	"github.com/fivenet-app/fivenet/v2026/pkg/nats/store"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestLoadFromDBPreservesCompleteLiveProjection(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()
	spec, err := store.New[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](
		ctx,
		zap.NewNop(),
		js,
		"startup_preserves_live",
		store.WithKVPrefix[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec]("spec"),
		store.WithLocks[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](nil),
	)
	require.NoError(t, err)
	assignments, err := store.New[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments](
		ctx,
		zap.NewNop(),
		js,
		"startup_preserves_live",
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
		"startup_preserves_live",
		store.WithKVPrefix[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](
			"status",
		),
		store.WithLocks[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](nil),
	)
	require.NoError(t, err)
	require.NoError(t, spec.Start(ctx, true))
	require.NoError(t, assignments.Start(ctx, true))
	require.NoError(t, statuses.Start(ctx, true))
	require.NoError(
		t,
		spec.Put(ctx, "42", &centrumdispatches.DispatchSpec{Id: 42, Message: "live"}),
	)
	require.NoError(
		t,
		assignments.Put(ctx, "42", &centrumdispatches.DispatchAssignments{DispatchId: 42}),
	)
	require.NoError(
		t,
		statuses.Put(
			ctx,
			"42",
			&centrumdispatches.DispatchStatus{
				DispatchId: 42,
				Status:     centrumdispatches.StatusDispatch_STATUS_DISPATCH_EN_ROUTE,
			},
		),
	)
	idleKV, err := js.CreateOrUpdateKeyValue(
		ctx,
		jetstream.KeyValueConfig{
			Bucket:         "startup_projection_timers",
			Storage:        jetstream.MemoryStorage,
			LimitMarkerTTL: time.Second,
		},
	)
	require.NoError(t, err)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	createdAt := time.Now().Add(-time.Hour)
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches AS dispatch.*`).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch.id", "dispatch.message", "dispatch.created_at"}).AddRow(42, "old SQL", createdAt))
	dispatches := &DispatchDB{
		db:               db,
		specStore:        spec,
		assignmentsStore: assignments,
		statusStore:      statuses,
		idleKV:           idleKV,
	}
	count, err := dispatches.LoadFromDB(
		ctx,
		table.FivenetCentrumDispatches.AS("dispatch").ID.EQ(mysql.Int64(42)),
	)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	got, err := spec.GetOrLoad(ctx, "42")
	require.NoError(t, err)
	require.Equal(t, "live", got.GetMessage())
	entry, err := idleKV.Get(ctx, projectionCleanupKey(42))
	require.NoError(t, err)
	stream, err := js.Stream(ctx, "KV_startup_projection_timers")
	require.NoError(t, err)
	message, err := stream.GetMsg(ctx, entry.Revision())
	require.NoError(t, err)
	ttl, err := time.ParseDuration(message.Header.Get(jetstream.MsgTTLHeader))
	require.NoError(t, err)
	require.InDelta(t, (ProjectionTTL - time.Hour).Seconds(), ttl.Seconds(), 2)
	require.NoError(t, mock.ExpectationsWereMet())

	// Startup must not revive a missing projection past its retention limit.
	require.NoError(t, spec.Delete(ctx, "42"))
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches AS dispatch.*`).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch.id", "dispatch.created_at"}).AddRow(42, time.Now().Add(-ProjectionTTL-time.Minute)))
	_, err = dispatches.LoadFromDB(
		ctx,
		table.FivenetCentrumDispatches.AS("dispatch").ID.EQ(mysql.Int64(42)),
	)
	require.NoError(t, err)
	_, err = spec.GetOrLoad(ctx, "42")
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRestoreOperationalStatus(t *testing.T) {
	t.Parallel()

	const (
		accepted   = centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_ACCEPTED
		declined   = centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_DECLINED
		enRoute    = centrumdispatches.StatusDispatch_STATUS_DISPATCH_EN_ROUTE
		onScene    = centrumdispatches.StatusDispatch_STATUS_DISPATCH_ON_SCENE
		unassigned = centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNASSIGNED
	)
	for _, tc := range []struct {
		name   string
		latest centrumdispatches.StatusDispatch
		units  int
		prior  centrumdispatches.StatusDispatch
		want   centrumdispatches.StatusDispatch
		query  bool
	}{
		{"accepted preserves en route", accepted, 1, enRoute, enRoute, true},
		{"declined preserves on scene with units", declined, 1, onScene, onScene, true},
		{"last decline replaces operational status", declined, 0, onScene, declined, false},
		{"later dispatch transition wins", accepted, 1, unassigned, accepted, true},
		{"earlier decline is an ambiguous boundary", accepted, 1, declined, accepted, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			if tc.query {
				mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches_status AS dispatch_status.*`).
					WillReturnRows(sqlmock.NewRows([]string{"dispatch_status.id", "dispatch_status.dispatch_id", "dispatch_status.status"}).AddRow(9, 42, tc.prior))
			}
			dispatch := &centrumdispatches.Dispatch{
				Id:     42,
				Status: &centrumdispatches.DispatchStatus{Id: 10, Status: tc.latest},
			}
			for range tc.units {
				dispatch.Units = append(dispatch.Units, &centrumdispatches.DispatchAssignment{})
			}
			require.NoError(t, restoreOperationalStatus(t.Context(), db, dispatch))
			require.Equal(t, tc.want, dispatch.GetStatus().GetStatus())
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestGetForLiveOperationDistinguishesMissingRecoveryDependency(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches AS dispatch.*FOR UPDATE`).
		WithArgs(int32(4), int32(5), int32(6), int32(7), int32(13), int32(12), int32(11), int32(14), int64(42), int64(1)).
		WillReturnError(jetstream.ErrKeyNotFound)
	mock.ExpectRollback()
	dispatches := &DispatchDB{db: db}
	_, err = dispatches.GetForLiveOperation(t.Context(), 42)
	require.ErrorIs(t, err, ErrProjectionRecoveryFailed)
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
	require.NotErrorIs(t, err, ErrLiveDispatchUnavailable)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGetForLiveOperationClassifiesUnavailableDispatch(t *testing.T) {
	t.Parallel()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches AS dispatch.*FOR UPDATE`).
		WithArgs(int32(4), int32(5), int32(6), int32(7), int32(13), int32(12), int32(11), int32(14), int64(42), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch.id"}))
	mock.ExpectRollback()
	_, err = (&DispatchDB{db: db}).GetForLiveOperation(t.Context(), 42)
	require.ErrorIs(t, err, ErrLiveDispatchUnavailable)
	require.NotErrorIs(t, err, ErrProjectionRecoveryFailed)
	require.NotErrorIs(t, err, jetstream.ErrKeyNotFound)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRestoreMissingProjectionDoesNotReviveExpiredDispatch(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches AS dispatch.*FOR UPDATE`).
		WithArgs(int32(4), int32(5), int32(6), int32(7), int32(13), int32(12), int32(11), int32(14), int64(42), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch.id", "dispatch.created_at"}).
			AddRow(42, time.Now().Add(-ProjectionTTL-time.Minute)))
	mock.ExpectRollback()
	dispatches := &DispatchDB{db: db}
	restored, err := dispatches.restoreMissingLiveProjection(t.Context(), 42)
	require.NoError(t, err)
	require.False(t, restored)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRestoreMissingProjectionPropagatesDatabaseFailure(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	failure := errors.New("database unavailable")
	mock.ExpectBegin().WillReturnError(failure)
	dispatches := &DispatchDB{db: db}
	restored, err := dispatches.restoreMissingLiveProjection(t.Context(), 42)
	require.ErrorIs(t, err, failure)
	require.False(t, restored)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGetForLiveOperationPropagatesRecoveryFailure(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	failure := errors.New("database unavailable")
	mock.ExpectBegin().WillReturnError(failure)
	dispatches := &DispatchDB{db: db}
	dispatch, err := dispatches.GetForLiveOperation(t.Context(), 42)
	require.ErrorIs(t, err, failure)
	require.Nil(t, dispatch)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRestoreMissingProjectionDoesNotReviveCompletedDispatch(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches AS dispatch.*FOR UPDATE`).
		WithArgs(int32(4), int32(5), int32(6), int32(7), int32(13), int32(12), int32(11), int32(14), int64(42), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch.id", "dispatch.created_at"}))
	mock.ExpectRollback()
	dispatches := &DispatchDB{db: db}
	restored, err := dispatches.restoreMissingLiveProjection(t.Context(), 42)
	require.NoError(t, err)
	require.False(t, restored)
	require.NoError(t, mock.ExpectationsWereMet())
}
