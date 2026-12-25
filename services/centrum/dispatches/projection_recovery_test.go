package dispatches

import (
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

func TestGetForLiveOperationDistinguishesMissingRecoveryDependency(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches AS dispatch.*FOR UPDATE`).
		WithArgs(int32(13), int32(12), int32(11), int32(14), int64(42), int64(1)).
		WillReturnError(jetstream.ErrKeyNotFound)
	mock.ExpectRollback()
	dispatches := &DispatchDB{db: db}
	_, err = dispatches.GetForLiveOperation(t.Context(), 42)
	require.ErrorIs(t, err, errProjectionRecoveryDependency)
	require.NotErrorIs(t, err, jetstream.ErrKeyNotFound)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRestoreMissingProjectionDoesNotReviveExpiredDispatch(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches AS dispatch.*FOR UPDATE`).
		WithArgs(int32(13), int32(12), int32(11), int32(14), int64(42), int64(1)).WillReturnRows(sqlmock.NewRows([]string{"dispatch.id", "dispatch.created_at"}).
		AddRow(42, time.Now().Add(-ProjectionTTL-time.Minute)))
	mock.ExpectRollback()
	dispatches := &DispatchDB{db: db}
	restored, err := dispatches.restoreMissingLiveProjection(t.Context(), 42)
	require.NoError(t, err)
	require.False(t, restored)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRestoreMissingProjectionPropagatesDatabaseFailure(t *testing.T) {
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
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*FROM fivenet_centrum_dispatches AS dispatch.*FOR UPDATE`).
		WithArgs(int32(13), int32(12), int32(11), int32(14), int64(42), int64(1)).WillReturnRows(sqlmock.NewRows([]string{"dispatch.id", "dispatch.created_at"}))
	mock.ExpectRollback()
	dispatches := &DispatchDB{db: db}
	restored, err := dispatches.restoreMissingLiveProjection(t.Context(), 42)
	require.NoError(t, err)
	require.False(t, restored)
	require.NoError(t, mock.ExpectationsWereMet())
}
