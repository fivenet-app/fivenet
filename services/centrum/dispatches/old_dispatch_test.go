package dispatches

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestCancelOldDispatchWaitsForPendingAssignment(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches AS dispatch WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch.id", "dispatch.attributes"}).AddRow(42, nil))
	mock.ExpectQuery(`(?s)SELECT .*status.*FROM fivenet_centrum_dispatches_status.*FOR UPDATE`).
		WithArgs(int64(42), int32(4), int32(5), int32(6), int32(7), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(1))
	mock.ExpectQuery(`(?s)SELECT .*unit_id.*FROM fivenet_centrum_dispatches_asgmts.*expires_at.*FOR UPDATE`).
		WillReturnRows(sqlmock.NewRows([]string{"unit_id"}).AddRow(7))
	mock.ExpectRollback()
	dispatches := &DispatchDB{db: db}
	cancelled, err := dispatches.CancelOldDispatch(t.Context(), 42, nil)
	require.ErrorIs(t, err, ErrPendingDispatchAssignments)
	require.False(t, cancelled)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestCancelOldDispatchRetainsAssignmentAcceptedBeforeLock(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches AS dispatch WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch.id", "dispatch.attributes"}).AddRow(42, nil))
	mock.ExpectQuery(`(?s)SELECT .*status.*FROM fivenet_centrum_dispatches_status.*FOR UPDATE`).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow(1))
	// An accepted assignment has NULL expires_at and cannot match either
	// the waiting query or the subsequent expiration-filtered delete.
	mock.ExpectQuery(`(?s)SELECT .*unit_id.*FROM fivenet_centrum_dispatches_asgmts.*expires_at.*FOR UPDATE`).
		WillReturnRows(sqlmock.NewRows([]string{"unit_id"}))
	mock.ExpectExec(`(?s)DELETE FROM fivenet_centrum_dispatches_asgmts.*expires_at IS NOT NULL.*expires_at <=`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`(?s)UPDATE fivenet_centrum_dispatches AS dispatch`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`(?s)INSERT INTO fivenet_centrum_dispatches_status`).
		WillReturnResult(sqlmock.NewResult(99, 1))
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches_status AS dispatch_status.*`).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch_status.id", "dispatch_status.dispatch_id", "dispatch_status.status"}).AddRow(99, 42, 12))
	mock.ExpectCommit()
	dispatches := &DispatchDB{db: db}
	cancelled, err := dispatches.CancelOldDispatch(t.Context(), 42, nil)
	require.NoError(t, err)
	require.True(t, cancelled)
	require.NoError(t, mock.ExpectationsWereMet())
}
