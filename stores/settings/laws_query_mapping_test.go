package settingsstore

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLawSortOrderQueryMapping(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		run  func(context.Context, *Store) (int32, error)
	}{
		{"lawbook", func(ctx context.Context, s *Store) (int32, error) {
			return s.nextLawBookSortOrder(ctx, s.db)
		}},
		{"law", func(ctx context.Context, s *Store) (int32, error) {
			return s.nextLawSortOrder(ctx, s.db, 7)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			mock.ExpectQuery(`(?i)SELECT .* AS "sort_order_result\.sort_order" FROM`).
				WillReturnRows(sqlmock.NewRows([]string{"sort_order_result.sort_order"}).AddRow(12))
			order, err := tc.run(t.Context(), &Store{db: db})
			require.NoError(t, err)
			assert.Equal(t, int32(13), order)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
