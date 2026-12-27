package housekeeper

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/adhocore/gronx"
	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/cron"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/timestamp"
	"github.com/fivenet-app/fivenet/v2026/internal/tests/nats"
	"github.com/fivenet-app/fivenet/v2026/services/centrum/dispatches"
	centrummetrics "github.com/fivenet-app/fivenet/v2026/services/centrum/metrics"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/zap"
)

func TestDispatchProjectionExpiredUsesLifecycleTimeouts(t *testing.T) {
	t.Parallel()

	now := time.Now()
	for _, tc := range []struct {
		name    string
		created time.Time
		status  *centrumdispatches.DispatchStatus
		want    bool
	}{
		{"active at three hours", now.Add(-3 * time.Hour), nil, false},
		{"active past projection limit", now.Add(-dispatches.ProjectionTTL), nil, true},
		{"completed before cleanup limit", now, &centrumdispatches.DispatchStatus{Status: centrumdispatches.StatusDispatch_STATUS_DISPATCH_COMPLETED, CreatedAt: timestamp.New(now.Add(-dispatches.CompletedTTL + time.Second))}, false},
		{"completed past cleanup limit", now, &centrumdispatches.DispatchStatus{Status: centrumdispatches.StatusDispatch_STATUS_DISPATCH_COMPLETED, CreatedAt: timestamp.New(now.Add(-dispatches.CompletedTTL))}, true},
		{"completed without status time", now, &centrumdispatches.DispatchStatus{Status: centrumdispatches.StatusDispatch_STATUS_DISPATCH_COMPLETED}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dispatch := &centrumdispatches.Dispatch{
				CreatedAt: timestamp.New(tc.created),
				Status:    tc.status,
			}
			require.Equal(t, tc.want, dispatchProjectionExpired(dispatch, now))
		})
	}
}

type failingActivityKV struct{ jetstream.KeyValue }

func (f failingActivityKV) Get(context.Context, string) (jetstream.KeyValueEntry, error) {
	return nil, errors.New("NATS unavailable")
}

type assignmentExpirationWriterStub struct {
	dispatchID  int64
	unitIDs     []int64
	deleteCalls int
	updateErr   error
}

func (s *assignmentExpirationWriterStub) UpdateExpiredAssignments(
	_ context.Context,
	_ *string,
	dispatchID int64,
	unitIDs []int64,
) (int, error) {
	s.dispatchID = dispatchID
	s.unitIDs = append([]int64(nil), unitIDs...)
	if s.updateErr != nil {
		return 0, s.updateErr
	}
	return len(unitIDs), nil
}

func (s *assignmentExpirationWriterStub) DeleteExpiredAssignments(
	_ context.Context,
	_ int64,
	_ []int64,
) (int64, error) {
	s.deleteCalls++
	return 0, nil
}

func TestHandleDispatchAssignmentExpirationFallsBackToSQLWithoutKVTimer(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	rows := sqlmock.NewRows([]string{"dispatch_id", "unit_id", "job"})
	rows.AddRow(42, 7, "ambulance")
	rows.AddRow(42, 8, "ambulance")
	mock.ExpectQuery("SELECT .*dispatch_id AS.*unit_id AS.*job AS.*FROM.*expires_at.*LIMIT").
		WillReturnRows(rows)

	writer := &assignmentExpirationWriterStub{}
	h := &Housekeeper{
		db:                         db,
		logger:                     zap.NewNop(),
		assignmentExpirationWriter: writer,
	}

	expired, deleted, archivedDeleted, dispatches, jobs, units, backlog, err := h.auditExpiredDispatchAssignments(
		t.Context(),
		&assignmentExpirationCursor{},
	)
	require.NoError(t, err)
	require.Equal(t, 2, expired)
	require.Equal(t, 2, deleted)
	require.Zero(t, archivedDeleted)
	require.Equal(t, 1, dispatches)
	require.Equal(t, 1, jobs)
	require.Equal(t, 2, units)
	require.False(t, backlog)
	require.Equal(t, int64(42), writer.dispatchID)
	require.ElementsMatch(t, []int64{7, 8}, writer.unitIDs)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestHandleDispatchAssignmentExpirationCleansArchivedDispatch(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	rows := sqlmock.NewRows([]string{"dispatch_id", "unit_id", "job"})
	rows.AddRow(509171, 7, "ambulance")
	mock.ExpectQuery("SELECT .*dispatch_id AS.*unit_id AS.*job AS.*FROM.*expires_at.*LIMIT").
		WillReturnRows(rows)

	writer := &assignmentExpirationWriterStub{updateErr: dispatches.ErrMissingDispatchProjection}
	h := &Housekeeper{
		db:                         db,
		logger:                     zap.NewNop(),
		assignmentExpirationWriter: writer,
	}

	expired, deleted, archivedDeleted, dispatches, jobs, units, backlog, err := h.auditExpiredDispatchAssignments(
		t.Context(),
		&assignmentExpirationCursor{},
	)
	require.NoError(t, err)
	assert.Equal(t, 1, expired)
	assert.Zero(t, deleted)
	assert.Zero(t, archivedDeleted)
	assert.Equal(t, 1, dispatches)
	assert.Equal(t, 1, jobs)
	assert.Equal(t, 1, units)
	assert.False(t, backlog)
	assert.Equal(t, 1, writer.deleteCalls)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestHandleDispatchAssignmentExpirationDoesNotTreatMissingDependencyAsMissingSpec(
	t *testing.T,
) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectQuery("SELECT .*dispatch_id AS.*unit_id AS.*job AS.*FROM.*expires_at.*LIMIT").
		WillReturnRows(sqlmock.NewRows([]string{"dispatch_id", "unit_id", "job"}).AddRow(42, 7, "ambulance"))
	writer := &assignmentExpirationWriterStub{
		updateErr: errors.Join(dispatches.ErrProjectionRecoveryFailed, jetstream.ErrKeyNotFound),
	}
	h := &Housekeeper{db: db, logger: zap.NewNop(), assignmentExpirationWriter: writer}
	_, _, _, _, _, _, _, err = h.auditExpiredDispatchAssignments(
		t.Context(),
		&assignmentExpirationCursor{},
	)
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
	require.ErrorIs(t, err, dispatches.ErrProjectionRecoveryFailed)
	require.Zero(t, writer.deleteCalls)
	require.NoError(t, mock.ExpectationsWereMet())
}

type rotatingExpirationWriter struct {
	calls [][]int64
}

func (s *rotatingExpirationWriter) UpdateExpiredAssignments(
	_ context.Context,
	_ *string,
	_ int64,
	unitIDs []int64,
) (int, error) {
	s.calls = append(s.calls, append([]int64(nil), unitIDs...))
	if len(s.calls) == 1 {
		return 0, errors.New("temporary recovery failure")
	}
	return len(unitIDs), nil
}

func (s *rotatingExpirationWriter) DeleteExpiredAssignments(
	context.Context,
	int64,
	[]int64,
) (int64, error) {
	return 0, nil
}

func TestExpirationAuditPersistsCursorOnFailureAndWraps(t *testing.T) {
	t.Parallel()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	first := sqlmock.NewRows([]string{"dispatch_id", "unit_id", "job"})
	for unitID := int64(1); unitID <= 101; unitID++ {
		first.AddRow(1, unitID, "ambulance")
	}
	mock.ExpectQuery(`(?s)SELECT .*FROM.*expires_at.*ORDER BY.*dispatch_id.*unit_id.*LIMIT`).
		WillReturnRows(first)
	mock.ExpectQuery(`(?s)SELECT .*FROM.*expires_at.*dispatch_id.*>.*dispatch_id.*=.*unit_id.*>.*ORDER BY.*LIMIT`).
		WithArgs(int64(1), int64(1), int64(100), int64(101)).
		WillReturnError(errors.New("database unavailable"))
	mock.ExpectQuery(`(?s)SELECT .*FROM.*expires_at.*dispatch_id.*>.*dispatch_id.*=.*unit_id.*>.*ORDER BY.*LIMIT`).
		WithArgs(int64(1), int64(1), int64(100), int64(101)).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch_id", "unit_id", "job"}).AddRow(1, 101, "ambulance"))
	mock.ExpectQuery(`(?s)SELECT .*FROM.*expires_at.*ORDER BY.*LIMIT`).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch_id", "unit_id", "job"}).AddRow(1, 1, "ambulance"))
	writer := &rotatingExpirationWriter{}
	h := &Housekeeper{
		db:                         db,
		logger:                     zap.NewNop(),
		metrics:                    centrummetrics.Get(),
		tracer:                     noop.NewTracerProvider().Tracer("test"),
		assignmentExpirationWriter: writer,
	}
	data := &cron.CronjobData{}
	require.ErrorContains(
		t,
		h.runAuditExpiredDispatchAssignments(t.Context(), data),
		"temporary recovery failure",
	)
	saved := &cron.GenericCronData{}
	require.NoError(t, data.Unmarshal(saved))
	require.Equal(
		t,
		assignmentExpirationCursor{dispatchID: 1, unitID: 100},
		readAssignmentExpirationCursor(saved),
	)
	require.ErrorContains(
		t,
		h.runAuditExpiredDispatchAssignments(t.Context(), data),
		"database unavailable",
	)
	require.NoError(t, data.Unmarshal(saved))
	require.Equal(
		t,
		assignmentExpirationCursor{dispatchID: 1, unitID: 100},
		readAssignmentExpirationCursor(saved),
	)
	require.NoError(t, h.runAuditExpiredDispatchAssignments(t.Context(), data))
	require.NoError(t, data.Unmarshal(saved))
	require.Equal(t, assignmentExpirationCursor{}, readAssignmentExpirationCursor(saved))
	require.NoError(t, h.runAuditExpiredDispatchAssignments(t.Context(), data))
	require.Len(t, writer.calls, 3)
	require.Len(t, writer.calls[0], 100)
	require.Equal(t, []int64{101}, writer.calls[1])
	require.Equal(t, []int64{1}, writer.calls[2])
	require.NoError(t, mock.ExpectationsWereMet())
}

type cancellingExpirationWriter struct {
	cancel context.CancelFunc
}

func (s cancellingExpirationWriter) UpdateExpiredAssignments(
	context.Context,
	*string,
	int64,
	[]int64,
) (int, error) {
	s.cancel()
	return 0, nil
}

func (s cancellingExpirationWriter) DeleteExpiredAssignments(
	context.Context,
	int64,
	[]int64,
) (int64, error) {
	return 0, nil
}

func TestExpirationAuditAdvancesOnlyPastAttemptedRowsWhenCancelled(t *testing.T) {
	t.Parallel()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	rows := sqlmock.NewRows([]string{"dispatch_id", "unit_id", "job"}).
		AddRow(6, 1, "ambulance").AddRow(6, 2, "police").AddRow(6, 3, "ambulance")
	mock.ExpectQuery(`(?s)SELECT .*FROM.*expires_at.*ORDER BY.*LIMIT`).
		WithArgs(int64(5), int64(5), int64(10), int64(101)).WillReturnRows(rows)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cursor := assignmentExpirationCursor{dispatchID: 5, unitID: 10}
	h := &Housekeeper{
		db:                         db,
		assignmentExpirationWriter: cancellingExpirationWriter{cancel: cancel},
	}
	_, _, _, _, _, _, backlog, err := h.auditExpiredDispatchAssignments(ctx, &cursor)
	require.ErrorIs(t, err, context.Canceled)
	require.True(t, backlog)
	require.Equal(t, assignmentExpirationCursor{dispatchID: 6, unitID: 1}, cursor)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDispatchHousekeeperSchedules(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, schedule string
		want           time.Time
	}{
		{"missed dispatch assignment expiration audit", auditDispatchAssignmentsSchedule, time.Date(2026, time.January, 1, 0, 1, 0, 0, time.UTC)},
		{"targeted cancellation recovery", cancelOldDispatchesSchedule, time.Date(2026, time.January, 1, 0, 5, 0, 0, time.UTC)},
		{"empty unit dispatch recovery", auditEmptyUnitDispatchesSchedule, time.Date(2026, time.January, 1, 0, 5, 0, 0, time.UTC)},
		{"kv recovery audit", deleteOldDispatchesKVSchedule, time.Date(2026, time.January, 1, 0, 30, 0, 0, time.UTC)},
		{"authoritative user info recovery audit", reconcileUserInfoStateSchedule, time.Date(2026, time.January, 1, 4, 0, 0, 0, time.UTC)},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			next, err := gronx.NextTickAfter(
				test.schedule,
				time.Date(2026, time.January, 1, 0, 0, 1, 0, time.UTC),
				false,
			)
			require.NoError(t, err)
			assert.Equal(t, test.want, next)
		})
	}
}

func TestDispatchAssignmentExpirationAuditRegistration(t *testing.T) {
	t.Parallel()

	h := &Housekeeper{}
	for _, job := range h.cronjobs() {
		if job.name != cronjobDispatchAssignmentExpiration {
			continue
		}
		require.Equal(t, auditDispatchAssignmentsSchedule, job.schedule)
		require.Equal(t, 30*time.Second, job.timeout)
		return
	}
	t.Fatal("dispatch assignment expiration audit is not registered")
}

func TestCancelOldDispatchesSkipsWaitingAssignmentsBeforeBatchLimit(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches_status.*status NOT IN.*NOT \(EXISTS.*pending_assignment.*expires_at.*\).*LIMIT`).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch_id", "jobs", "status"}))
	h := &Housekeeper{db: db, logger: zap.NewNop()}
	cancelled, flagged, backlog, err := h.cancelOldDispatches(t.Context())
	require.NoError(t, err)
	require.Zero(t, cancelled)
	require.Zero(t, flagged)
	require.False(t, backlog)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCancelOldDispatchesRespectsLiveActivityAndContinuesScanning(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()
	kv, err := js.CreateOrUpdateKeyValue(
		ctx,
		jetstream.KeyValueConfig{
			Bucket:         "old_dispatch_activity",
			Storage:        jetstream.MemoryStorage,
			LimitMarkerTTL: time.Second,
		},
	)
	require.NoError(t, err)
	_, err = kv.Create(ctx, "idle.42", nil, jetstream.KeyTTL(time.Minute))
	require.NoError(t, err)
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	rows := sqlmock.NewRows([]string{"dispatch_id", "jobs", "status"})
	for id := 42; id <= 48; id++ {
		rows.AddRow(id, `[]`, 1)
	}
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches_status.*LIMIT`).
		WillReturnRows(rows)
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches_status.*LIMIT`).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch_id", "jobs", "status"}).AddRow(48, `[]`, 1))
	var cancelledIDs []int64
	h := &Housekeeper{
		db:                         db,
		logger:                     zap.NewNop(),
		assignmentExpirationSource: &assignmentExpirationSourceStub{kv: kv},
		dispatchLifecycle: fakeDispatchLifecycle{
			cancelOld: func(_ context.Context, id int64, _ []string) (bool, error) {
				cancelledIDs = append(cancelledIDs, id)
				return true, nil
			},
		},
	}
	cancelled, _, backlog, err := h.cancelOldDispatches(ctx)
	require.NoError(t, err)
	require.Equal(t, 5, cancelled)
	require.True(t, backlog)
	require.NotContains(t, cancelledIDs, int64(42))
	cancelled, _, backlog, err = h.cancelOldDispatches(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, cancelled)
	require.False(t, backlog)
	require.Contains(t, cancelledIDs, int64(48))
	require.Zero(t, h.oldDispatchCursor.Load())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCancelOldDispatchesDoesNotAssumeActivityMissingWhenNATSFails(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches_status.*LIMIT`).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch_id", "jobs", "status"}).AddRow(42, `[]`, 1))
	h := &Housekeeper{
		db:                         db,
		logger:                     zap.NewNop(),
		assignmentExpirationSource: &assignmentExpirationSourceStub{kv: failingActivityKV{}},
		dispatchLifecycle:          fakeDispatchLifecycle{},
	}
	cancelled, _, _, err := h.cancelOldDispatches(t.Context())
	require.NoError(t, err)
	require.Zero(t, cancelled)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDeleteOldDispatchesSelectsOldestFirst(t *testing.T) {
	t.Parallel()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectQuery("(?s)ORDER BY.*created_at.*ASC.*id.*ASC.*LIMIT \\?").
		WithArgs(75).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch_id"}))
	h := &Housekeeper{db: db}
	deleted, err := h.deleteOldDispatches(t.Context())
	require.NoError(t, err)
	assert.Zero(t, deleted)
	require.NoError(t, mock.ExpectationsWereMet())
}
