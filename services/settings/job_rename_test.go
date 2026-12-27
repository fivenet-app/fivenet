package settings

import (
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeRolesMapsSourceAndTargetIDs(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*id AS "role\.id".*grade AS "role\.grade".*FROM fivenet_rbac_roles`).
		WithArgs("source").
		WillReturnRows(sqlmock.NewRows([]string{"role.id", "role.grade"}).AddRow(15, 3))
	mock.ExpectQuery(`SELECT .*id AS "id".*FROM fivenet_rbac_roles`).
		WithArgs("target", int32(3), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec(`UPDATE fivenet_rbac_roles`).WithArgs("target", int64(15)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectRollback()
	tx, err := db.Begin()
	require.NoError(t, err)
	require.NoError(t, mergeRoles(t.Context(), tx, "source", "target"))
	require.NoError(t, tx.Rollback())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestMergeACLSubjectsMapsSourceIDs(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*subject_id AS "scope\.subject_id".*minimum_grade AS "scope\.minimum_grade".*FROM fivenet_acl_subject_job_grade_scopes`).
		WithArgs("source").
		WillReturnRows(sqlmock.NewRows([]string{"scope.subject_id", "scope.minimum_grade"}).AddRow(15, 3))
	mock.ExpectQuery(`SELECT .*subject_id AS "subject_id".*FROM fivenet_acl_subject_job_grade_scopes`).
		WithArgs("target", int32(3), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"subject_id"}))
	mock.ExpectExec(`UPDATE fivenet_acl_subject_job_grade_scopes`).WithArgs("target", int64(15)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectRollback()
	tx, err := db.Begin()
	require.NoError(t, err)
	require.NoError(t, mergeACLSubjects(t.Context(), tx, "source", "target"))
	require.NoError(t, tx.Rollback())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRewriteRoleJobAttributesMapsColumns(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*role_id AS "role_attribute\.role_id".*attr_id AS "role_attribute\.attr_id".*type AS "role_attribute\.type".*value AS "role_attribute\.value"`).
		WillReturnRows(sqlmock.NewRows([]string{"role_attribute.role_id", "role_attribute.attr_id", "role_attribute.type", "role_attribute.value"}).
			AddRow(15, 22, "JobList", `{"jobList":{"strings":["source"]}}`))
	mock.ExpectExec(`UPDATE fivenet_rbac_roles_attrs`).
		WithArgs(sqlmock.AnyArg(), int64(15), int64(22)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectRollback()
	tx, err := db.Begin()
	require.NoError(t, err)
	require.NoError(t, rewriteRoleJobAttributes(t.Context(), tx, "source", "target"))
	require.NoError(t, tx.Rollback())
	require.NoError(t, mock.ExpectationsWereMet())
}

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
