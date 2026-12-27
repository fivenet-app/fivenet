package dispatches

import (
	"database/sql"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	"github.com/fivenet-app/fivenet/v2026/internal/tests/nats"
	"github.com/fivenet-app/fivenet/v2026/pkg/nats/store"
	errorscentrum "github.com/fivenet-app/fivenet/v2026/services/centrum/errors"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestEmptyUnitCleanupDoesNotRetryPostCommitMissingKey(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()
	spec, err := store.New[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](
		ctx,
		zap.NewNop(),
		js,
		"cleanup_post_commit_test",
		store.WithKVPrefix[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec]("spec"),
		store.WithLocks[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](nil),
	)
	require.NoError(t, err)
	assignments, err := store.New[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments](
		ctx,
		zap.NewNop(),
		js,
		"cleanup_post_commit_test",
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
		"cleanup_post_commit_test",
		store.WithKVPrefix[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](
			"status",
		),
		store.WithLocks[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](nil),
	)
	require.NoError(t, err)
	require.NoError(t, spec.Start(ctx, true))
	require.NoError(t, assignments.Start(ctx, true))
	require.NoError(t, statuses.Start(ctx, true))
	require.NoError(t, spec.Put(ctx, "42", &centrumdispatches.DispatchSpec{Id: 42}))

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_units WHERE .*FOR UPDATE`).
		WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectQuery(`(?s)SELECT .*user_id.*FROM fivenet_centrum_units_users.*FOR UPDATE`).
		WithArgs(int64(7), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"user_id"}))
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"fivenet_centrum_dispatches.id"}).AddRow(42))
	mock.ExpectQuery(`(?s)SELECT .*status.*FROM fivenet_centrum_dispatches_status.*FOR UPDATE`).
		WithArgs(int64(42), int32(4), int32(5), int32(6), int32(7), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(1))
	mock.ExpectQuery(`(?s)SELECT .*unit_id.*FROM fivenet_centrum_dispatches_asgmts.*`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"unit_id"}))
	mock.ExpectCommit()
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches_asgmts AS dispatch_assignment.*`).
		WithArgs(int64(42)).
		WillReturnError(jetstream.ErrKeyNotFound)

	dispatches := &DispatchDB{
		db:               db,
		logger:           zap.NewNop(),
		specStore:        spec,
		assignmentsStore: assignments,
		statusStore:      statuses,
	}
	_, err = dispatches.RemoveEmptyUnitAssignment(ctx, nil, 42, 7)
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
	require.NoError(t, mock.ExpectationsWereMet())

	// The general assignment path must not retry a committed transition for
	// the same unrelated post-commit error either.
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"fivenet_centrum_dispatches.id"}).AddRow(42))
	mock.ExpectQuery(`(?s)SELECT .*status.*FROM fivenet_centrum_dispatches_status.*FOR UPDATE`).
		WithArgs(int64(42), int32(4), int32(5), int32(6), int32(7), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(1))
	mock.ExpectQuery(`(?s)SELECT .*unit_id.*FROM fivenet_centrum_dispatches_asgmts.*`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"unit_id"}))
	mock.ExpectCommit()
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches_asgmts AS dispatch_assignment.*`).
		WithArgs(int64(42)).
		WillReturnError(jetstream.ErrKeyNotFound)
	err = dispatches.UpdateAssignments(ctx, nil, nil, 42, nil, []int64{7}, time.Time{})
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
	require.NoError(t, mock.ExpectationsWereMet())

	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"fivenet_centrum_dispatches.id"}).AddRow(42))
	mock.ExpectQuery(`(?s)SELECT .*status.*FROM fivenet_centrum_dispatches_status.*FOR UPDATE`).
		WithArgs(int64(42), int32(4), int32(5), int32(6), int32(7), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(11))
	mock.ExpectRollback()
	err = dispatches.UpdateAssignments(ctx, nil, nil, 42, nil, []int64{7}, time.Time{})
	require.ErrorIs(t, err, errorscentrum.ErrDispatchAlreadyCompleted)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDeclineDispatchAssignmentChecksTerminalStatusBeforeDelete(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
	mock.ExpectQuery(`(?s)SELECT .*status.*FROM fivenet_centrum_dispatches_status.*FOR UPDATE`).
		WithArgs(int64(42), int32(4), int32(5), int32(6), int32(7), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(11))
	mock.ExpectRollback()
	dispatches := &DispatchDB{db: db}
	_, err = dispatches.declineDispatchAssignment(t.Context(), 42, 7)
	require.ErrorIs(t, err, errorscentrum.ErrDispatchAlreadyCompleted)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestEmptyUnitCleanupSkipsTerminalDispatchWithoutProjection(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_units WHERE .*FOR UPDATE`).
		WithArgs(int64(7)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectQuery(`(?s)SELECT .*user_id.*FROM fivenet_centrum_units_users.*FOR UPDATE`).
		WithArgs(int64(7), int64(1)).WillReturnRows(sqlmock.NewRows([]string{"user_id"}))
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"fivenet_centrum_dispatches.id"}).AddRow(42))
	mock.ExpectQuery(`(?s)SELECT .*status.*FROM fivenet_centrum_dispatches_status.*FOR UPDATE`).
		WithArgs(int64(42), int32(4), int32(5), int32(6), int32(7), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(11))
	mock.ExpectRollback()
	// An uninitialized spec store behaves like a missing projection in Get.
	dispatches := &DispatchDB{db: db, logger: zap.NewNop()}
	removed, err := dispatches.RemoveEmptyUnitAssignment(t.Context(), nil, 42, 7)
	require.NoError(t, err)
	require.Zero(t, removed)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestExpiredAssignmentMissingSpecHasDistinctError(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches AS dispatch.*FOR UPDATE`).
		WithArgs(int32(4), int32(5), int32(6), int32(7), int32(13), int32(12), int32(11), int32(14), int64(42), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch.id"}))
	mock.ExpectRollback()
	dispatches := &DispatchDB{db: db, logger: zap.NewNop()}
	_, err = dispatches.UpdateExpiredAssignments(t.Context(), nil, 42, []int64{7})
	require.ErrorIs(t, err, ErrMissingDispatchProjection)
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestExpiredAssignmentRecoveryDependencyFailureIsNotArchived(t *testing.T) {
	t.Parallel()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches AS dispatch.*FOR UPDATE`).
		WithArgs(int32(4), int32(5), int32(6), int32(7), int32(13), int32(12), int32(11), int32(14), int64(42), int64(1)).
		WillReturnError(jetstream.ErrKeyNotFound)
	mock.ExpectRollback()
	_, err = (&DispatchDB{db: db, logger: zap.NewNop()}).UpdateExpiredAssignments(
		t.Context(),
		nil,
		42,
		[]int64{7},
	)
	require.ErrorIs(t, err, ErrProjectionRecoveryFailed)
	require.NotErrorIs(t, err, ErrMissingDispatchProjection)
	require.NotErrorIs(t, err, ErrLiveDispatchUnavailable)
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUpdateDoesNotRepublishDeletedDispatch(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectExec(`(?s)UPDATE .*fivenet_centrum_dispatches.*`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectRollback()
	dispatches := &DispatchDB{db: db}
	_, err = dispatches.Update(t.Context(), nil, &centrumdispatches.Dispatch{Id: 42})
	require.ErrorIs(t, err, errorscentrum.ErrDispatchNotFound)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestEmptyUnitCleanupSkipsNonemptyUnitWithoutProjection(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_units WHERE .*FOR UPDATE`).
		WithArgs(int64(7)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectQuery(`(?s)SELECT .*user_id.*FROM fivenet_centrum_units_users.*FOR UPDATE`).
		WithArgs(int64(7), int64(1)).WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(3))
	mock.ExpectRollback()
	dispatches := &DispatchDB{db: db, logger: zap.NewNop()}
	removed, err := dispatches.RemoveEmptyUnitAssignment(t.Context(), nil, 42, 7)
	require.NoError(t, err)
	require.Zero(t, removed)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestEmptyUnitCleanupRetainsActiveAssignmentWhenProjectionMissing(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_units WHERE .*FOR UPDATE`).
		WithArgs(int64(7)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectQuery(`(?s)SELECT .*user_id.*FROM fivenet_centrum_units_users.*FOR UPDATE`).
		WithArgs(int64(7), int64(1)).WillReturnRows(sqlmock.NewRows([]string{"user_id"}))
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"fivenet_centrum_dispatches.id"}).AddRow(42))
	mock.ExpectQuery(`(?s)SELECT .*status.*FROM fivenet_centrum_dispatches_status.*FOR UPDATE`).
		WithArgs(int64(42), int32(4), int32(5), int32(6), int32(7), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(1))
	mock.ExpectRollback()
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches AS dispatch.*FOR UPDATE`).
		WithArgs(int32(4), int32(5), int32(6), int32(7), int32(13), int32(12), int32(11), int32(14), int64(42), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch.id"}))
	mock.ExpectRollback()
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_units WHERE .*FOR UPDATE`).
		WithArgs(int64(7)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectQuery(`(?s)SELECT .*user_id.*FROM fivenet_centrum_units_users.*FOR UPDATE`).
		WithArgs(int64(7), int64(1)).WillReturnRows(sqlmock.NewRows([]string{"user_id"}))
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"fivenet_centrum_dispatches.id"}).AddRow(42))
	mock.ExpectQuery(`(?s)SELECT .*status.*FROM fivenet_centrum_dispatches_status.*FOR UPDATE`).
		WithArgs(int64(42), int32(4), int32(5), int32(6), int32(7), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(1))
	mock.ExpectRollback()
	dispatches := &DispatchDB{db: db, logger: zap.NewNop()}
	removed, err := dispatches.RemoveEmptyUnitAssignment(t.Context(), nil, 42, 7)
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
	require.Zero(t, removed)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestEmptyUnitCleanupChecksCurrentMembershipAndStatus(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		members bool
		status  int
		want    bool
	}{
		{name: "active empty unit", status: 1, want: true},
		{name: "completed dispatch", status: 11},
		{name: "unit gained a member", members: true, status: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT .*id.*FROM fivenet_centrum_units WHERE .*id = \\? FOR UPDATE").
				WithArgs(int64(7)).
				WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
			members := sqlmock.NewRows([]string{"user_id"})
			if tc.members {
				members.AddRow(3)
			}
			mock.ExpectQuery("SELECT .*user_id.*FROM fivenet_centrum_units_users.*FOR UPDATE").
				WithArgs(int64(7), int64(1)).
				WillReturnRows(members)
			if !tc.members {
				mock.ExpectQuery("SELECT .*status.*FROM fivenet_centrum_dispatches_status.*FOR UPDATE").
					WithArgs(int64(42), int32(4), int32(5), int32(6), int32(7), int64(1)).
					WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(tc.status))
			}
			mock.ExpectRollback()
			tx, err := db.BeginTx(t.Context(), &sql.TxOptions{})
			require.NoError(t, err)
			empty, err := lockEmptyUnit(t.Context(), tx, 7)
			require.NoError(t, err)
			eligible := false
			if empty {
				eligible, err = dispatchIsActive(t.Context(), tx, 42)
				require.NoError(t, err)
			}
			require.Equal(t, tc.want, eligible)
			require.NoError(t, tx.Rollback())
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestDeleteExpiredAssignmentsKeepsExpiryPredicate(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	mock.ExpectBegin()
	expectTerminalDispatchForExpiry(mock, 42)
	mock.ExpectQuery("(?s)SELECT.*unit_id.*FROM.*fivenet_centrum_dispatches_asgmts.*expires_at.*CURRENT_TIMESTAMP.*FOR UPDATE").
		WithArgs(int64(42), int64(7), int64(8)).
		WillReturnRows(sqlmock.NewRows([]string{"unit_id"}).AddRow(7))
	mock.ExpectExec("(?s)DELETE FROM.*fivenet_centrum_dispatches_asgmts").
		WithArgs(int64(42), int64(7), int64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	dispatches := &DispatchDB{db: db}
	deleted, err := dispatches.DeleteExpiredAssignments(t.Context(), 42, []int64{7, 8})
	require.NoError(t, err)
	require.Equal(t, int64(1), deleted)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDeleteExpiredAssignmentsPreservesAcceptedAssignment(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	// Acceptance has cleared expires_at before the expiration worker locks
	// the row. The expiry-filtered locking read must find nothing to delete.
	mock.ExpectBegin()
	expectTerminalDispatchForExpiry(mock, 42)
	mock.ExpectQuery("(?s)SELECT.*unit_id.*FROM.*fivenet_centrum_dispatches_asgmts.*expires_at.*CURRENT_TIMESTAMP.*FOR UPDATE").
		WithArgs(int64(42), int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"unit_id"}))
	mock.ExpectCommit()

	dispatches := &DispatchDB{db: db}
	deleted, err := dispatches.DeleteExpiredAssignments(t.Context(), 42, []int64{7})
	require.NoError(t, err)
	require.Zero(t, deleted)
	require.NoError(t, mock.ExpectationsWereMet())
}

func expectTerminalDispatchForExpiry(mock sqlmock.Sqlmock, id int64) {
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches WHERE .*FOR UPDATE`).
		WithArgs(id).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(id))
	mock.ExpectQuery(`(?s)SELECT .*status.*FROM fivenet_centrum_dispatches_status.*FOR UPDATE`).
		WithArgs(id, int32(4), int32(5), int32(6), int32(7), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(11))
}

func TestDeleteExpiredAssignmentsSkipsActiveDispatch(t *testing.T) {
	t.Parallel()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
	mock.ExpectQuery(`(?s)SELECT .*status.*FROM fivenet_centrum_dispatches_status.*FOR UPDATE`).
		WithArgs(int64(42), int32(4), int32(5), int32(6), int32(7), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(1))
	mock.ExpectRollback()
	deleted, err := (&DispatchDB{db: db}).DeleteExpiredAssignments(t.Context(), 42, []int64{7})
	require.NoError(t, err)
	require.Zero(t, deleted)
	require.NoError(t, mock.ExpectationsWereMet())
}
