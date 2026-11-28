package settings

import (
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlanJobLogoMove(t *testing.T) {
	t.Parallel()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = db.Close()
		require.NoError(t, mock.ExpectationsWereMet())
	})

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*logo_file_id.*FROM fivenet_job_props.*WHERE .*job = \?.*LIMIT \?.*FOR UPDATE;`).
		WithArgs("police", int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"logo_file_id"}).AddRow(int64(44)))
	mock.ExpectQuery(`SELECT .*job.*FROM fivenet_job_props.*WHERE .*job = \?.*LIMIT \?.*FOR UPDATE;`).
		WithArgs("sheriff", int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"job"}))
	mock.ExpectQuery(`SELECT .*file_path.*FROM fivenet_files.*WHERE .*id = \?.*LIMIT \?.*FOR UPDATE;`).
		WithArgs(int64(44), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"file_path"}).AddRow("joblogos/police.webp"))
	mock.ExpectRollback()

	tx, err := db.Begin()
	require.NoError(t, err)
	plan, err := planJobLogoMove(t.Context(), tx, "police", "sheriff")
	require.NoError(t, err)
	require.NotNil(t, plan)
	assert.Equal(t, int64(44), plan.fileID)
	assert.Equal(t, "joblogos/police.webp", plan.sourcePath)
	assert.Equal(t, "joblogos/sheriff.webp", plan.destinationPath)
	require.NoError(t, tx.Rollback())
}

func TestPlanJobLogoMoveLeavesTargetWinningLogoAlone(t *testing.T) {
	t.Parallel()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = db.Close()
		require.NoError(t, mock.ExpectationsWereMet())
	})

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*logo_file_id.*FROM fivenet_job_props.*WHERE .*job = \?.*LIMIT \?.*FOR UPDATE;`).
		WithArgs("police", int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"logo_file_id"}).AddRow(int64(44)))
	mock.ExpectQuery(`SELECT .*job.*FROM fivenet_job_props.*WHERE .*job = \?.*LIMIT \?.*FOR UPDATE;`).
		WithArgs("sheriff", int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"job"}).AddRow("sheriff"))
	mock.ExpectRollback()

	tx, err := db.Begin()
	require.NoError(t, err)
	plan, err := planJobLogoMove(t.Context(), tx, "police", "sheriff")
	require.NoError(t, err)
	assert.Nil(t, plan)
	require.NoError(t, tx.Rollback())
}

func TestPlanJobLogoMoveReturnsSourceQueryError(t *testing.T) {
	t.Parallel()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = db.Close()
		require.NoError(t, mock.ExpectationsWereMet())
	})

	queryErr := errors.New("database unavailable")
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*logo_file_id.*FROM fivenet_job_props.*WHERE .*job = \?.*LIMIT \?.*FOR UPDATE;`).
		WithArgs("police", int64(1)).
		WillReturnError(queryErr)
	mock.ExpectRollback()

	tx, err := db.Begin()
	require.NoError(t, err)
	_, err = planJobLogoMove(t.Context(), tx, "police", "sheriff")
	require.ErrorIs(t, err, queryErr)
	require.NoError(t, tx.Rollback())
}
