package filestore

import (
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMoveFileInTxCopiesUpdatesAndFinalizes(t *testing.T) {
	t.Parallel()
	db, mock := newFilestoreDB(t)
	st := &uploadStorage{getData: "logo-bytes", getType: "image/png"}

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*file_path.*FROM fivenet_files.*WHERE .*id = \?.*FOR UPDATE;`).
		WithArgs(int64(44)).
		WillReturnRows(sqlmock.NewRows([]string{"file_path"}).AddRow("joblogos/police.png"))
	mock.ExpectQuery(`SELECT .*id.*FROM fivenet_files.*WHERE .*file_path = \?.*LIMIT \?.*FOR UPDATE;`).
		WithArgs("joblogos/sheriff.png", int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec(`UPDATE fivenet_files SET .*file_path.*WHERE .*id = \?.*file_path = \?.*LIMIT \?;`).
		WithArgs("joblogos/sheriff.png", int64(44), "joblogos/police.png", int64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	tx, err := db.Begin()
	require.NoError(t, err)
	move, err := MoveFileInTx(
		t.Context(),
		tx,
		st,
		44,
		"joblogos/police.png",
		"joblogos/sheriff.png",
	)
	require.NoError(t, err)
	assert.Equal(t, "logo-bytes", st.putData)
	assert.Equal(t, "image/png", st.putType)
	require.NoError(t, tx.Commit())
	require.NoError(t, move.Finalize(t.Context()))
	assert.Equal(t, "joblogos/police.png", st.deleted)
}

func TestMoveFileInTxDestinationCollisionDoesNotTouchStorage(t *testing.T) {
	t.Parallel()
	db, mock := newFilestoreDB(t)
	st := &uploadStorage{getData: "logo-bytes", getType: "image/png"}

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*file_path.*FROM fivenet_files.*WHERE .*id = \?.*FOR UPDATE;`).
		WithArgs(int64(44)).
		WillReturnRows(sqlmock.NewRows([]string{"file_path"}).AddRow("joblogos/police.png"))
	mock.ExpectQuery(`SELECT .*id.*FROM fivenet_files.*WHERE .*file_path = \?.*LIMIT \?.*FOR UPDATE;`).
		WithArgs("joblogos/sheriff.png", int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(45)))
	mock.ExpectRollback()

	tx, err := db.Begin()
	require.NoError(t, err)
	_, err = MoveFileInTx(
		t.Context(),
		tx,
		st,
		44,
		"joblogos/police.png",
		"joblogos/sheriff.png",
	)
	require.ErrorIs(t, err, ErrMoveDestinationExists)
	assert.Empty(t, st.putData)
	require.NoError(t, tx.Rollback())
}

func TestMoveFileInTxCleansUpPartialDestinationAfterCopyFailure(t *testing.T) {
	t.Parallel()
	db, mock := newFilestoreDB(t)
	copyErr := errors.New("copy failed")
	st := &uploadStorage{
		getData: "logo-bytes",
		getType: "image/png",
		putErrs: []error{copyErr},
	}

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*file_path.*FROM fivenet_files.*WHERE .*id = \?.*FOR UPDATE;`).
		WithArgs(int64(44)).
		WillReturnRows(sqlmock.NewRows([]string{"file_path"}).AddRow("joblogos/police.png"))
	mock.ExpectQuery(`SELECT .*id.*FROM fivenet_files.*WHERE .*file_path = \?.*LIMIT \?.*FOR UPDATE;`).
		WithArgs("joblogos/sheriff.png", int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectRollback()

	tx, err := db.Begin()
	require.NoError(t, err)
	_, err = MoveFileInTx(
		t.Context(),
		tx,
		st,
		44,
		"joblogos/police.png",
		"joblogos/sheriff.png",
	)
	require.ErrorIs(t, err, copyErr)
	assert.Equal(t, "joblogos/sheriff.png", st.deleted)
	require.NoError(t, tx.Rollback())
}

func TestMoveRollbackDeletesCopiedDestination(t *testing.T) {
	t.Parallel()
	st := &uploadStorage{}
	move := &Move{
		store:       st,
		destination: "joblogos/sheriff.png",
	}

	require.NoError(t, move.Rollback(t.Context()))
	assert.Equal(t, "joblogos/sheriff.png", st.deleted)
}

func TestMoveFileInTxRejectsChangedSource(t *testing.T) {
	t.Parallel()
	db, mock := newFilestoreDB(t)

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*file_path.*FROM fivenet_files.*WHERE .*id = \?.*FOR UPDATE;`).
		WithArgs(int64(44)).
		WillReturnRows(sqlmock.NewRows([]string{"file_path"}).AddRow("joblogos/updated.png"))
	mock.ExpectRollback()

	tx, err := db.Begin()
	require.NoError(t, err)
	_, err = MoveFileInTx(
		t.Context(),
		tx,
		&uploadStorage{},
		44,
		"joblogos/police.png",
		"joblogos/sheriff.png",
	)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrMoveSourceChanged)
	require.NoError(t, tx.Rollback())
}
