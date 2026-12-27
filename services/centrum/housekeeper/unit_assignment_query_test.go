package housekeeper

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	centrumunits "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/units"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRemoveDispatchesFromEmptyUnitMapsDispatchIDs(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectQuery(`(?is)SELECT .*dispatch_id AS "dispatch_id" FROM.*LEFT JOIN.*SELECT MAX\(last_status.id\).*last_status.dispatch_id = fivenet_centrum_dispatches_asgmts.dispatch_id.*status.*NOT IN`).
		WithArgs(int32(4), int32(5), int32(6), int32(7), int64(7), int32(11), int32(12), int32(13), int32(14)).
		WillReturnRows(sqlmock.NewRows([]string{"dispatch_id"}).AddRow(12).AddRow(34))

	var dispatchIDs []int64
	h := &Housekeeper{db: db, unitDispatchAssignments: fakeUnitDispatchAssignments{
		update: func(_ context.Context, _ *string, _ *int32, id int64, _ []int64, removed []int64, _ time.Time) error {
			dispatchIDs = append(dispatchIDs, id)
			assert.Equal(t, []int64{7}, removed)
			return nil
		},
	}}
	removed, err := h.removeDispatchesFromEmptyUnit(t.Context(), &centrumunits.Unit{Id: 7})
	require.NoError(t, err)
	assert.Equal(t, 2, removed)
	assert.Equal(t, []int64{12, 34}, dispatchIDs)
	require.NoError(t, mock.ExpectationsWereMet())
}
