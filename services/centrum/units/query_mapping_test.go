package units

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnitAssignmentUserQueryMapping(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	mock.ExpectQuery(`(?i)SELECT .*user_id.* AS "user_id" FROM`).
		WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(12).AddRow(34))

	users, err := loadUnitAssignmentUsers(t.Context(), db, 7)
	require.NoError(t, err)
	assert.Equal(t, map[int32]struct{}{12: {}, 34: {}}, users)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUnitIDForUserQueryMapping(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	mock.ExpectQuery(`(?i)SELECT .*unit_id.* AS "unit_id" FROM`).
		WithArgs(int32(12), int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"unit_id"}).AddRow(7))

	id, err := (&UnitDB{db: db}).LoadUnitIDForUserID(t.Context(), 12)
	require.NoError(t, err)
	assert.Equal(t, int64(7), id)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestNextSortOrderQueryMapping(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	mock.ExpectQuery(`(?i)SELECT .* AS "sort_order_result\.sort_order" FROM`).
		WillReturnRows(sqlmock.NewRows([]string{"sort_order_result.sort_order"}).AddRow(12))

	order, err := (&UnitDB{}).nextSortOrder(t.Context(), db, "police")
	require.NoError(t, err)
	assert.Equal(t, int32(13), order)
	require.NoError(t, mock.ExpectationsWereMet())
}
