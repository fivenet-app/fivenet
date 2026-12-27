package centrum

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	centrumsettings "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/settings"
	livemapmarkers "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/livemap/markers"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/userinfo"
	pbcentrum "github.com/fivenet-app/fivenet/v2026/gen/go/proto/services/centrum"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc/auth"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	dispatchstore "github.com/fivenet-app/fivenet/v2026/services/centrum/dispatches"
	errorscentrum "github.com/fivenet-app/fivenet/v2026/services/centrum/errors"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

func newDispatchAssignmentFixture(t *testing.T) (*Server, *sql.DB, int64, int64) {
	t.Helper()

	srv, db, _ := newCentrumJoinUnitTestServer(t)
	ctx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
	)
	unit := createUnitForTest(t, srv, ctx, "Assignment-Test")
	require.NoError(
		t,
		srv.units.UpdateUnitAssignments(
			ctx,
			"ambulance",
			new(int32(1)),
			unit.GetId(),
			[]int32{1},
			nil,
		),
	)
	dispatch := createDispatchForTest(t, srv, ctx, "ambulance")
	return srv, db, unit.GetId(), dispatch.GetId()
}

func assignmentKeyForTest(dispatchID, unitID int64) string {
	return fmt.Sprintf("assignment.%d.%d", dispatchID, unitID)
}

func TestEmptyUnitCleanupPreservesCompletedDispatchAssignments(t *testing.T) {
	t.Parallel()

	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := t.Context()
	require.NoError(
		t,
		srv.dispatches.UpdateAssignments(
			ctx,
			nil,
			nil,
			dispatchID,
			[]int64{unitID},
			nil,
			time.Time{},
		),
	)

	// An old empty-unit event must not remove an assignment after a member joins.
	removed, err := srv.dispatches.RemoveEmptyUnitAssignment(ctx, nil, dispatchID, unitID)
	require.NoError(t, err)
	require.Zero(t, removed)

	members := table.FivenetCentrumUnitsUsers
	_, err = members.DELETE().WHERE(members.UnitID.EQ(mysql.Int64(unitID))).ExecContext(ctx, db)
	require.NoError(t, err)
	_, err = srv.dispatches.UpdateStatusInDB(ctx, dispatchID, &centrumdispatches.DispatchStatus{
		DispatchId: dispatchID,
		Status:     centrumdispatches.StatusDispatch_STATUS_DISPATCH_COMPLETED,
	})
	require.NoError(t, err)
	// The projection is intentionally stale; the SQL status is authoritative.
	removed, err = srv.dispatches.RemoveEmptyUnitAssignment(ctx, nil, dispatchID, unitID)
	require.NoError(t, err)
	require.Zero(t, removed)
	require.NoError(t, srv.dispatches.Delete(ctx, dispatchID, false))
	removed, err = srv.dispatches.RemoveEmptyUnitAssignment(ctx, nil, dispatchID, unitID)
	require.NoError(t, err)
	require.Zero(t, removed)
	assignments := table.FivenetCentrumDispatchesAsgmts
	var result struct {
		Count int64 `alias:"count"`
	}
	stmt := assignments.SELECT(mysql.COUNT(mysql.STAR).AS("count")).FROM(assignments).
		WHERE(assignments.DispatchID.EQ(mysql.Int64(dispatchID)).AND(assignments.UnitID.EQ(mysql.Int64(unitID))))
	require.NoError(t, stmt.QueryContext(ctx, db, &result))
	require.Equal(t, int64(1), result.Count)
}

func TestAssignmentMutationsPreserveCompletedDispatchHistory(t *testing.T) {
	t.Parallel()

	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := t.Context()
	require.NoError(
		t,
		srv.dispatches.UpdateAssignments(
			ctx,
			nil,
			nil,
			dispatchID,
			[]int64{unitID},
			nil,
			time.Time{},
		),
	)
	// SQL may be completed while the live projection is still stale.
	_, err := srv.dispatches.UpdateStatusInDB(ctx, dispatchID, &centrumdispatches.DispatchStatus{
		DispatchId: dispatchID, Status: centrumdispatches.StatusDispatch_STATUS_DISPATCH_COMPLETED,
	})
	require.NoError(t, err)
	err = srv.dispatches.UpdateAssignments(
		ctx,
		nil,
		nil,
		dispatchID,
		nil,
		[]int64{unitID},
		time.Time{},
	)
	require.ErrorIs(t, err, errorscentrum.ErrDispatchAlreadyCompleted)
	err = srv.dispatches.TakeDispatch(ctx, "ambulance", 1, unitID,
		centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_DECLINED, []int64{dispatchID})
	require.ErrorIs(t, err, errorscentrum.ErrDispatchAlreadyCompleted)
	assignments := table.FivenetCentrumDispatchesAsgmts
	var result struct {
		Count int64 `alias:"count"`
	}
	require.NoError(t, assignments.SELECT(mysql.COUNT(mysql.STAR).AS("count")).FROM(assignments).
		WHERE(assignments.DispatchID.EQ(mysql.Int64(dispatchID)).AND(assignments.UnitID.EQ(mysql.Int64(unitID)))).
		QueryContext(ctx, db, &result))
	require.Equal(t, int64(1), result.Count)
}

func TestEmptyUnitCleanupRepairsMissingLiveProjection(t *testing.T) {
	t.Parallel()

	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := t.Context()
	require.NoError(
		t,
		srv.dispatches.UpdateAssignments(
			ctx,
			nil,
			nil,
			dispatchID,
			[]int64{unitID},
			nil,
			time.Time{},
		),
	)
	members := table.FivenetCentrumUnitsUsers
	_, err := members.DELETE().WHERE(members.UnitID.EQ(mysql.Int64(unitID))).ExecContext(ctx, db)
	require.NoError(t, err)
	require.NoError(t, srv.dispatches.Delete(ctx, dispatchID, false))
	removed, err := srv.dispatches.RemoveEmptyUnitAssignment(ctx, nil, dispatchID, unitID)
	require.NoError(t, err)
	require.Equal(t, 1, removed)
	dispatch, err := srv.dispatches.Get(ctx, dispatchID)
	require.NoError(t, err)
	require.Empty(t, dispatch.GetUnits())
}

func TestProjectionRecoveryPreservesDispatchAnonymity(t *testing.T) {
	t.Parallel()

	srv, db, _, dispatchID := newDispatchAssignmentFixture(t)
	ctx := t.Context()
	dispatches := table.FivenetCentrumDispatches
	_, err := dispatches.UPDATE().SET(dispatches.Anon.SET(mysql.Bool(true))).
		WHERE(dispatches.ID.EQ(mysql.Int64(dispatchID))).ExecContext(ctx, db)
	require.NoError(t, err)
	var persisted struct {
		CreatorID int32 `alias:"creator_id"`
	}
	require.NoError(t, dispatches.SELECT(dispatches.CreatorID.AS("creator_id")).FROM(dispatches).
		WHERE(dispatches.ID.EQ(mysql.Int64(dispatchID))).QueryContext(ctx, db, &persisted))
	require.Positive(t, persisted.CreatorID)
	require.NoError(t, srv.dispatches.Delete(ctx, dispatchID, false))
	dispatch, err := srv.dispatches.GetForLiveOperation(ctx, dispatchID)
	require.NoError(t, err)
	require.True(t, dispatch.GetAnon())
	require.Nil(t, dispatch.GetCreator())
}

func TestDeleteLocksDispatchBeforeRemovingProjection(t *testing.T) {
	t.Parallel()

	srv, db, _, dispatchID := newDispatchAssignmentFixture(t)
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	dispatches := table.FivenetCentrumDispatches
	var locked struct {
		ID int64 `alias:"id"`
	}
	require.NoError(t, dispatches.SELECT(dispatches.ID.AS("id")).FROM(dispatches).
		WHERE(dispatches.ID.EQ(mysql.Int64(dispatchID))).
		FOR(mysql.UPDATE()).QueryContext(ctx, tx, &locked))

	started := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		close(started)
		result <- srv.dispatches.Delete(ctx, dispatchID, true)
	}()
	<-started
	select {
	case err := <-result:
		t.Fatalf("delete returned while SQL row was locked: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	_, err = srv.dispatches.Get(ctx, dispatchID)
	require.NoError(t, err, "projection must remain until delete owns the SQL row lock")
	require.NoError(t, tx.Commit())
	require.NoError(t, <-result)
	_, err = srv.dispatches.Get(ctx, dispatchID)
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
}

func TestStaleEditCannotRepublishDeletedDispatch(t *testing.T) {
	t.Parallel()

	srv, _, _, dispatchID := newDispatchAssignmentFixture(t)
	ctx := t.Context()
	stale, err := srv.dispatches.Get(ctx, dispatchID)
	require.NoError(t, err)
	require.NoError(t, srv.dispatches.Delete(ctx, dispatchID, true))
	_, err = srv.dispatches.Update(ctx, nil, stale)
	require.ErrorIs(t, err, errorscentrum.ErrDispatchNotFound)
	_, err = srv.dispatches.Get(ctx, dispatchID)
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
}

func TestProjectionRecoveryWaitsForSQLDeletion(t *testing.T) {
	t.Parallel()

	srv, db, _, dispatchID := newDispatchAssignmentFixture(t)
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	dispatches := table.FivenetCentrumDispatches
	var locked struct {
		ID int64 `alias:"id"`
	}
	require.NoError(t, dispatches.SELECT(dispatches.ID.AS("id")).FROM(dispatches).
		WHERE(dispatches.ID.EQ(mysql.Int64(dispatchID))).
		FOR(mysql.UPDATE()).QueryContext(ctx, tx, &locked))
	// This models a second instance holding the SQL row lock while it removes
	// the live projection, before committing its dispatch deletion.
	require.NoError(t, srv.dispatches.Delete(ctx, dispatchID, false))
	result := make(chan error, 1)
	go func() {
		_, err := srv.dispatches.GetForLiveOperation(ctx, dispatchID)
		result <- err
	}()
	select {
	case err := <-result:
		t.Fatalf("recovery returned while SQL row was locked: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	_, err = dispatches.DELETE().
		WHERE(dispatches.ID.EQ(mysql.Int64(dispatchID))).
		ExecContext(ctx, tx)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	require.ErrorIs(t, <-result, dispatchstore.ErrLiveDispatchUnavailable)
	_, err = srv.dispatches.Get(ctx, dispatchID)
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
}

func TestProjectionRecoveryRetriesAfterLocationFailure(t *testing.T) {
	t.Parallel()

	srv, db, _, dispatchID := newDispatchAssignmentFixture(t)
	ctx := t.Context()
	dispatches := table.FivenetCentrumDispatches
	setX := func(x float64) {
		_, err := dispatches.UPDATE().SET(dispatches.X.SET(mysql.Float(x))).
			WHERE(dispatches.ID.EQ(mysql.Int64(dispatchID))).ExecContext(ctx, db)
		require.NoError(t, err)
	}
	setX(50000)
	require.NoError(t, srv.dispatches.Delete(ctx, dispatchID, false))
	_, err := srv.dispatches.GetForLiveOperation(ctx, dispatchID)
	require.Error(t, err)
	_, err = srv.dispatches.Get(ctx, dispatchID)
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)

	setX(0)
	dispatch, err := srv.dispatches.GetForLiveOperation(ctx, dispatchID)
	require.NoError(t, err)
	require.Equal(t, dispatchID, dispatch.GetId())
}

func TestLiveMutationsRecoverMissingDispatchProjection(t *testing.T) {
	t.Parallel()

	srv, _, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := t.Context()
	deleteProjection := func() { require.NoError(t, srv.dispatches.Delete(ctx, dispatchID, false)) }

	// Assignment changes must restore before mutating SQL.
	deleteProjection()
	require.NoError(
		t,
		srv.dispatches.UpdateAssignments(
			ctx,
			nil,
			nil,
			dispatchID,
			[]int64{unitID},
			nil,
			time.Time{},
		),
	)

	deleteProjection()
	_, err := srv.dispatches.UpdateStatus(ctx, dispatchID, &centrumdispatches.DispatchStatus{
		DispatchId: dispatchID, Status: centrumdispatches.StatusDispatch_STATUS_DISPATCH_EN_ROUTE,
	})
	require.NoError(t, err)

	deleteProjection()
	require.NoError(t, srv.dispatches.TakeDispatch(ctx, "ambulance", 1, unitID,
		centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_ACCEPTED, []int64{dispatchID}))

	// The edit endpoint must recover before checking access and applying edits.
	deleteProjection()
	dispatch, err := srv.dispatches.GetForLiveOperation(ctx, dispatchID)
	require.NoError(t, err)
	require.Equal(t, dispatchID, dispatch.GetId())
	dispatch.Message = "updated after recovery"
	deleteProjection()
	authCtx := auth.ContextWithUserInfo(
		ctx,
		&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
	)
	updated, err := srv.UpdateDispatch(
		authCtx,
		&pbcentrum.UpdateDispatchRequest{Dispatch: dispatch},
	)
	require.NoError(t, err)
	require.Equal(t, "updated after recovery", updated.GetDispatch().GetMessage())
}

func TestExpiredAssignmentRecoversMissingActiveProjection(t *testing.T) {
	t.Parallel()
	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := t.Context()
	assignments := table.FivenetCentrumDispatchesAsgmts
	_, err := assignments.INSERT(assignments.DispatchID, assignments.UnitID, assignments.ExpiresAt).
		VALUES(dispatchID, unitID, time.Now().Add(-time.Minute)).ExecContext(ctx, db)
	require.NoError(t, err)
	require.NoError(t, srv.dispatches.Delete(ctx, dispatchID, false))
	removed, err := srv.dispatches.UpdateExpiredAssignments(ctx, nil, dispatchID, []int64{unitID})
	require.NoError(t, err)
	require.Equal(t, 1, removed)
	dispatch, err := srv.dispatches.Get(ctx, dispatchID)
	require.NoError(t, err)
	require.Empty(t, dispatch.GetUnits())
}

func TestProjectionRecoveryPreservesOperationalStatusAfterAcceptance(t *testing.T) {
	t.Parallel()

	srv, _, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := t.Context()
	require.NoError(
		t,
		srv.dispatches.UpdateAssignments(
			ctx,
			nil,
			nil,
			dispatchID,
			[]int64{unitID},
			nil,
			time.Now().Add(time.Minute),
		),
	)
	_, err := srv.dispatches.UpdateStatus(ctx, dispatchID, &centrumdispatches.DispatchStatus{
		DispatchId: dispatchID, Status: centrumdispatches.StatusDispatch_STATUS_DISPATCH_EN_ROUTE,
	})
	require.NoError(t, err)
	require.NoError(t, srv.dispatches.TakeDispatch(ctx, "ambulance", 1, unitID,
		centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_ACCEPTED, []int64{dispatchID}))
	// Startup reloads must preserve the operational status both when a live
	// projection exists and when it has to be rebuilt entirely from SQL.
	tDispatch := table.FivenetCentrumDispatches.AS("dispatch")
	condition := tDispatch.ID.EQ(mysql.Int64(dispatchID))
	for _, missing := range []bool{false, true} {
		if missing {
			require.NoError(t, srv.dispatches.Delete(ctx, dispatchID, false))
		}
		count, err := srv.dispatches.LoadFromDB(ctx, condition)
		require.NoError(t, err)
		require.Equal(t, 1, count)
		dispatch, err := srv.dispatches.Get(ctx, dispatchID)
		require.NoError(t, err)
		require.Equal(
			t,
			centrumdispatches.StatusDispatch_STATUS_DISPATCH_EN_ROUTE,
			dispatch.GetStatus().GetStatus(),
		)
	}
	require.NoError(t, srv.dispatches.Delete(ctx, dispatchID, false))
	dispatch, err := srv.dispatches.GetForLiveOperation(ctx, dispatchID)
	require.NoError(t, err)
	require.Equal(
		t,
		centrumdispatches.StatusDispatch_STATUS_DISPATCH_EN_ROUTE,
		dispatch.GetStatus().GetStatus(),
	)
}

func TestExpiredAssignmentPreservesTerminalStatusAndHistory(t *testing.T) {
	t.Parallel()

	srv, db, acceptedUnit, dispatchID := newDispatchAssignmentFixture(t)
	ctx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
	)
	other := createUnitForTest(t, srv, ctx, "Pending-Expiration")
	require.NoError(
		t,
		srv.dispatches.UpdateAssignments(
			ctx,
			nil,
			nil,
			dispatchID,
			[]int64{acceptedUnit},
			nil,
			time.Time{},
		),
	)
	assignments := table.FivenetCentrumDispatchesAsgmts
	_, err := assignments.INSERT(assignments.DispatchID, assignments.UnitID, assignments.ExpiresAt).
		VALUES(dispatchID, other.GetId(), time.Now().Add(-time.Minute)).ExecContext(ctx, db)
	require.NoError(t, err)
	_, err = srv.dispatches.UpdateStatus(ctx, dispatchID, &centrumdispatches.DispatchStatus{
		DispatchId: dispatchID, Status: centrumdispatches.StatusDispatch_STATUS_DISPATCH_COMPLETED,
	})
	require.NoError(t, err)
	removed, err := srv.dispatches.UpdateExpiredAssignments(
		ctx,
		nil,
		dispatchID,
		[]int64{other.GetId()},
	)
	require.NoError(t, err)
	require.Equal(t, 1, removed)
	statuses := table.FivenetCentrumDispatchesStatus
	var latest struct {
		Status int32 `alias:"status"`
	}
	require.NoError(t, statuses.SELECT(statuses.Status.AS("status")).FROM(statuses).
		WHERE(statuses.DispatchID.EQ(mysql.Int64(dispatchID))).
		ORDER_BY(statuses.ID.DESC()).LIMIT(1).QueryContext(ctx, db, &latest))
	require.Equal(
		t,
		int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_COMPLETED),
		latest.Status,
	)

	// Older versions could append a unit event after completion. Neither empty
	// unit cleanup nor recovery may treat such a dispatch as active.
	_, err = srv.dispatches.UpdateStatusInDB(ctx, dispatchID, &centrumdispatches.DispatchStatus{
		DispatchId: dispatchID,
		Status:     centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_UNASSIGNED,
	})
	require.NoError(t, err)
	members := table.FivenetCentrumUnitsUsers
	_, err = members.DELETE().
		WHERE(members.UnitID.EQ(mysql.Int64(acceptedUnit))).
		ExecContext(ctx, db)
	require.NoError(t, err)
	removed, err = srv.dispatches.RemoveEmptyUnitAssignment(ctx, nil, dispatchID, acceptedUnit)
	require.NoError(t, err)
	require.Zero(t, removed)
	require.NoError(t, srv.dispatches.Delete(ctx, dispatchID, false))
	_, err = srv.dispatches.GetForLiveOperation(ctx, dispatchID)
	require.ErrorIs(t, err, dispatchstore.ErrLiveDispatchUnavailable)
	var remaining struct {
		Count int64 `alias:"count"`
	}
	require.NoError(t, assignments.SELECT(mysql.COUNT(mysql.STAR).AS("count")).FROM(assignments).
		WHERE(assignments.DispatchID.EQ(mysql.Int64(dispatchID)).AND(assignments.UnitID.EQ(mysql.Int64(acceptedUnit)))).
		QueryContext(ctx, db, &remaining))
	require.Equal(t, int64(1), remaining.Count)
}

func TestCancelOldDispatchWaitsForPendingAssignmentsAndPreservesAccepted(t *testing.T) {
	t.Parallel()

	srv, db, acceptedUnit, dispatchID := newDispatchAssignmentFixture(t)
	ctx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
	)
	other := createUnitForTest(t, srv, ctx, "Pending-Old")
	require.NoError(
		t,
		srv.dispatches.UpdateAssignments(
			ctx,
			nil,
			nil,
			dispatchID,
			[]int64{acceptedUnit},
			nil,
			time.Time{},
		),
	)
	assignments := table.FivenetCentrumDispatchesAsgmts
	_, err := assignments.INSERT(assignments.DispatchID, assignments.UnitID, assignments.ExpiresAt).
		VALUES(dispatchID, other.GetId(), time.Now().Add(-time.Minute)).ExecContext(ctx, db)
	require.NoError(t, err)
	cancelled, err := srv.dispatches.CancelOldDispatch(ctx, dispatchID, []string{"ambulance"})
	require.ErrorIs(t, err, dispatchstore.ErrPendingDispatchAssignments)
	require.False(t, cancelled)
	_, err = assignments.UPDATE().
		SET(assignments.ExpiresAt.SET(mysql.TimestampT(time.Now().Add(-4*time.Minute)))).
		WHERE(assignments.DispatchID.EQ(mysql.Int64(dispatchID)).AND(assignments.UnitID.EQ(mysql.Int64(other.GetId())))).
		ExecContext(ctx, db)
	require.NoError(t, err)
	cancelled, err = srv.dispatches.CancelOldDispatch(ctx, dispatchID, []string{"ambulance"})
	require.NoError(t, err)
	require.True(t, cancelled)
	dispatchTable := table.FivenetCentrumDispatches.AS("dispatch")
	var archived centrumdispatches.Dispatch
	require.NoError(
		t,
		dispatchTable.SELECT(dispatchTable.ID, dispatchTable.Attributes).FROM(dispatchTable).
			WHERE(dispatchTable.ID.EQ(mysql.Int64(dispatchID))).QueryContext(ctx, db, &archived),
	)
	require.True(
		t,
		archived.GetAttributes().
			Has(centrumdispatches.DispatchAttribute_DISPATCH_ATTRIBUTE_TOO_OLD),
	)
	var remaining []struct {
		UnitID int64 `alias:"unit_id"`
	}
	require.NoError(t, assignments.SELECT(assignments.UnitID.AS("unit_id")).FROM(assignments).
		WHERE(assignments.DispatchID.EQ(mysql.Int64(dispatchID))).QueryContext(ctx, db, &remaining))
	require.Len(t, remaining, 1)
	require.Equal(t, acceptedUnit, remaining[0].UnitID)

	// An acceptance that commits while cancellation is waiting on the parent
	// lock must keep the assignment even if its old deadline is overdue.
	second := createDispatchForTest(t, srv, ctx, "ambulance")
	_, err = assignments.INSERT(assignments.DispatchID, assignments.UnitID, assignments.ExpiresAt).
		VALUES(second.GetId(), acceptedUnit, time.Now().Add(-4*time.Minute)).ExecContext(ctx, db)
	require.NoError(t, err)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	dispatches := table.FivenetCentrumDispatches
	var locked struct {
		ID int64 `alias:"id"`
	}
	require.NoError(t, dispatches.SELECT(dispatches.ID.AS("id")).FROM(dispatches).
		WHERE(dispatches.ID.EQ(mysql.Int64(second.GetId()))).
		FOR(mysql.UPDATE()).QueryContext(ctx, tx, &locked))
	type result struct {
		cancelled bool
		err       error
	}
	results := make(chan result, 1)
	started := make(chan struct{})
	go func() {
		close(started)
		cancelled, err := srv.dispatches.CancelOldDispatch(
			ctx,
			second.GetId(),
			[]string{"ambulance"},
		)
		results <- result{cancelled, err}
	}()
	<-started
	select {
	case r := <-results:
		t.Fatalf("cancellation returned while the dispatch row was locked: %+v", r)
	case <-time.After(100 * time.Millisecond):
	}
	_, err = assignments.UPDATE().SET(assignments.ExpiresAt.SET(mysql.TimestampExp(mysql.NULL))).
		WHERE(assignments.DispatchID.EQ(mysql.Int64(second.GetId())).AND(assignments.UnitID.EQ(mysql.Int64(acceptedUnit)))).
		ExecContext(ctx, tx)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	r := <-results
	require.NoError(t, r.err)
	require.True(t, r.cancelled)
	remaining = nil
	require.NoError(t, assignments.SELECT(assignments.UnitID.AS("unit_id")).FROM(assignments).
		WHERE(assignments.DispatchID.EQ(mysql.Int64(second.GetId()))).
		QueryContext(ctx, db, &remaining))
	require.Len(t, remaining, 1)
	require.Equal(t, acceptedUnit, remaining[0].UnitID)
}

func TestConcurrentEmptyUnitCleanupRepairsOnce(t *testing.T) {
	t.Parallel()

	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := t.Context()
	require.NoError(
		t,
		srv.dispatches.UpdateAssignments(
			ctx,
			nil,
			nil,
			dispatchID,
			[]int64{unitID},
			nil,
			time.Time{},
		),
	)
	members := table.FivenetCentrumUnitsUsers
	_, err := members.DELETE().WHERE(members.UnitID.EQ(mysql.Int64(unitID))).ExecContext(ctx, db)
	require.NoError(t, err)
	require.NoError(t, srv.dispatches.Delete(ctx, dispatchID, false))

	type result struct {
		removed int
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for range 2 {
		go func() {
			<-start
			removed, err := srv.dispatches.RemoveEmptyUnitAssignment(ctx, nil, dispatchID, unitID)
			results <- result{removed, err}
		}()
	}
	close(start)
	total := 0
	for range 2 {
		r := <-results
		require.NoError(t, r.err)
		total += r.removed
	}
	require.Equal(t, 1, total)
	dispatch, err := srv.dispatches.Get(ctx, dispatchID)
	require.NoError(t, err)
	require.Empty(t, dispatch.GetUnits())
}

func TestEmptyUnitCleanupWaitsForConcurrentCompletion(t *testing.T) {
	t.Parallel()

	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := t.Context()
	require.NoError(
		t,
		srv.dispatches.UpdateAssignments(
			ctx,
			nil,
			nil,
			dispatchID,
			[]int64{unitID},
			nil,
			time.Time{},
		),
	)
	members := table.FivenetCentrumUnitsUsers
	_, err := members.DELETE().WHERE(members.UnitID.EQ(mysql.Int64(unitID))).ExecContext(ctx, db)
	require.NoError(t, err)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	dispatches := table.FivenetCentrumDispatches
	var locked struct {
		ID int64 `alias:"id"`
	}
	require.NoError(t, dispatches.SELECT(dispatches.ID.AS("id")).FROM(dispatches).
		WHERE(dispatches.ID.EQ(mysql.Int64(dispatchID))).
		FOR(mysql.UPDATE()).QueryContext(ctx, tx, &locked))
	type result struct {
		removed int
		err     error
	}
	results := make(chan result, 1)
	go func() {
		removed, err := srv.dispatches.RemoveEmptyUnitAssignment(ctx, nil, dispatchID, unitID)
		results <- result{removed, err}
	}()
	select {
	case r := <-results:
		t.Fatalf("cleanup finished while dispatch was locked: %+v", r)
	case <-time.After(100 * time.Millisecond):
	}
	statuses := table.FivenetCentrumDispatchesStatus
	_, err = statuses.INSERT(statuses.DispatchID, statuses.Status).
		VALUES(dispatchID, int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_COMPLETED)).
		ExecContext(ctx, tx)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	r := <-results
	require.NoError(t, r.err)
	require.Zero(t, r.removed)
	assignments := table.FivenetCentrumDispatchesAsgmts
	var count struct {
		Count int64 `alias:"count"`
	}
	require.NoError(t, assignments.SELECT(mysql.COUNT(mysql.STAR).AS("count")).FROM(assignments).
		WHERE(assignments.DispatchID.EQ(mysql.Int64(dispatchID)).AND(assignments.UnitID.EQ(mysql.Int64(unitID)))).
		QueryContext(ctx, db, &count))
	require.Equal(t, int64(1), count.Count)
}

func assignmentExpiryForTest(t *testing.T, db *sql.DB, dispatchID, unitID int64) sql.NullTime {
	t.Helper()

	var expiresAt sql.NullTime
	err := db.QueryRow(
		"SELECT expires_at FROM fivenet_centrum_dispatches_asgmts WHERE dispatch_id = ? AND unit_id = ?",
		dispatchID,
		unitID,
	).Scan(&expiresAt)
	require.NoError(t, err)
	return expiresAt
}

func takeDispatchForTest(
	t *testing.T,
	srv *Server,
	dispatchID int64,
	resp centrumdispatches.TakeDispatchResp,
) error {
	t.Helper()
	return takeDispatchForUserForTest(t, srv, 1, dispatchID, resp)
}

func takeDispatchForUserForTest(
	t *testing.T,
	srv *Server,
	userID int32,
	dispatchID int64,
	resp centrumdispatches.TakeDispatchResp,
) error {
	t.Helper()
	ctx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: userID, Job: "ambulance", JobGrade: 1},
	)
	_, err := srv.TakeDispatch(ctx, &pbcentrum.TakeDispatchRequest{
		DispatchIds: []int64{dispatchID},
		Resp:        resp,
	})
	return err
}

func newAdditiveDispatchFixture(
	t *testing.T,
) (*Server, *sql.DB, context.Context, context.Context, int64, int64, int64) {
	t.Helper()

	srv, db, _ := newCentrumJoinUnitTestServer(t)
	ctx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
	)
	secondCtx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: 2, Job: "ambulance", JobGrade: 1},
	)
	trackerStub := srv.tracker.(*centrumJoinUnitTestTracker)
	trackerStub.markers[2] = &livemapmarkers.UserMarker{UserId: 2, Job: "ambulance"}
	upsertUserJobForTest(t, db, 2, "ambulance", 1)

	firstUnit := createUnitForTest(t, srv, ctx, "Assignment-Test-First")
	secondUnit := createUnitForTest(t, srv, ctx, "Assignment-Test-Second")
	require.NoError(t, srv.units.UpdateUnitAssignments(
		ctx,
		"ambulance",
		new(int32(1)),
		firstUnit.GetId(),
		[]int32{1},
		nil,
	))
	require.NoError(t, srv.units.UpdateUnitAssignments(
		secondCtx,
		"ambulance",
		new(int32(2)),
		secondUnit.GetId(),
		[]int32{2},
		nil,
	))

	dispatch := createDispatchForTest(t, srv, ctx, "ambulance")
	_, err := srv.AssignDispatch(
		ctx,
		&pbcentrum.AssignDispatchRequest{
			DispatchId: dispatch.GetId(),
			ToAdd:      []int64{firstUnit.GetId()},
		},
	)
	require.NoError(t, err)
	require.NoError(t, takeDispatchForTest(
		t,
		srv,
		dispatch.GetId(),
		centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_ACCEPTED,
	))

	return srv, db, ctx, secondCtx, firstUnit.GetId(), secondUnit.GetId(), dispatch.GetId()
}

func TestAssignDispatchCreatesThirtySecondPendingAssignment(t *testing.T) {
	t.Parallel()

	srv, _, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
	)

	_, err := srv.AssignDispatch(
		ctx,
		&pbcentrum.AssignDispatchRequest{DispatchId: dispatchID, ToAdd: []int64{unitID}},
	)
	require.NoError(t, err)

	dsp, err := srv.dispatches.Get(ctx, dispatchID)
	require.NoError(t, err)
	require.Len(t, dsp.GetUnits(), 1)
	require.NotNil(t, dsp.GetUnits()[0].GetExpiresAt())
	require.InDelta(t, 30, time.Until(dsp.GetUnits()[0].GetExpiresAt().AsTime()).Seconds(), 2)

	_, err = srv.dispatches.IdleStore().Get(ctx, assignmentKeyForTest(dispatchID, unitID))
	require.NoError(t, err)
}

func TestAssignDispatchReturnsNotFoundWhenDispatchWasDeleted(t *testing.T) {
	t.Parallel()

	srv, _, _, dispatchID := newDispatchAssignmentFixture(t)
	ctx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
	)
	require.NoError(t, srv.dispatches.Delete(ctx, dispatchID, true))

	_, err := srv.AssignDispatch(ctx, &pbcentrum.AssignDispatchRequest{
		DispatchId: dispatchID,
		ToAdd:      []int64{1},
	})
	require.ErrorIs(t, err, errorscentrum.ErrDispatchNotFound)
}

func TestTakeDispatchAcceptsUnassignedDispatch(t *testing.T) {
	t.Parallel()

	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)

	require.NoError(
		t,
		takeDispatchForTest(
			t,
			srv,
			dispatchID,
			centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_ACCEPTED,
		),
	)

	require.False(t, assignmentExpiryForTest(t, db, dispatchID, unitID).Valid)
	dsp, err := srv.dispatches.Get(t.Context(), dispatchID)
	require.NoError(t, err)
	require.Len(t, dsp.GetUnits(), 1)
	require.Equal(t, unitID, dsp.GetUnits()[0].GetUnitId())
}

func TestTakeDispatchRejectsSelfTakeInCentralCommand(t *testing.T) {
	t.Parallel()

	srv, _, _, dispatchID := newDispatchAssignmentFixture(t)
	_, err := srv.settings.Update(t.Context(), "ambulance", &centrumsettings.Settings{
		Mode: centrumsettings.CentrumMode_CENTRUM_MODE_CENTRAL_COMMAND,
	})
	require.NoError(t, err)

	err = takeDispatchForTest(
		t,
		srv,
		dispatchID,
		centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_ACCEPTED,
	)
	require.ErrorIs(t, err, errorscentrum.ErrModeForbidsAction)
}

func TestTakeDispatchRejectsDeclineWithoutAssignment(t *testing.T) {
	t.Parallel()

	srv, _, _, dispatchID := newDispatchAssignmentFixture(t)
	err := takeDispatchForTest(
		t,
		srv,
		dispatchID,
		centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_DECLINED,
	)
	require.ErrorIs(t, err, errorscentrum.ErrNotPartOfDispatch)

	dsp, err := srv.dispatches.Get(t.Context(), dispatchID)
	require.NoError(t, err)
	require.Empty(t, dsp.GetUnits())
	require.Equal(
		t,
		centrumdispatches.StatusDispatch_STATUS_DISPATCH_NEW,
		dsp.GetStatus().GetStatus(),
	)
}

func TestTakeDispatchAddsUnitToAssignedDispatch(t *testing.T) {
	t.Parallel()

	srv, _, ctx, _, unitID, secondUnitID, dispatchID := newAdditiveDispatchFixture(t)
	_, err := srv.UpdateDispatchStatus(ctx, &pbcentrum.UpdateDispatchStatusRequest{
		DispatchId: dispatchID,
		Status:     centrumdispatches.StatusDispatch_STATUS_DISPATCH_EN_ROUTE,
	})
	require.NoError(t, err)

	require.NoError(t, takeDispatchForUserForTest(
		t,
		srv,
		2,
		dispatchID,
		centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_ACCEPTED,
	))

	dsp, err := srv.dispatches.Get(ctx, dispatchID)
	require.NoError(t, err)
	require.Len(t, dsp.GetUnits(), 2)
	require.Equal(
		t,
		centrumdispatches.StatusDispatch_STATUS_DISPATCH_EN_ROUTE,
		dsp.GetStatus().GetStatus(),
	)
	require.Equal(t, unitID, dsp.GetUnits()[0].GetUnitId())
	require.Equal(t, secondUnitID, dsp.GetUnits()[1].GetUnitId())

	require.NoError(t, takeDispatchForUserForTest(
		t,
		srv,
		2,
		dispatchID,
		centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_DECLINED,
	))
	dsp, err = srv.dispatches.Get(ctx, dispatchID)
	require.NoError(t, err)
	require.Len(t, dsp.GetUnits(), 1)
	require.Equal(t, unitID, dsp.GetUnits()[0].GetUnitId())
	require.Equal(
		t,
		centrumdispatches.StatusDispatch_STATUS_DISPATCH_EN_ROUTE,
		dsp.GetStatus().GetStatus(),
	)
}

func TestTakeDispatchPreservesOperationalStatusForAdditiveChanges(t *testing.T) {
	t.Parallel()

	for _, status := range []centrumdispatches.StatusDispatch{
		centrumdispatches.StatusDispatch_STATUS_DISPATCH_EN_ROUTE,
		centrumdispatches.StatusDispatch_STATUS_DISPATCH_ON_SCENE,
		centrumdispatches.StatusDispatch_STATUS_DISPATCH_NEED_ASSISTANCE,
	} {
		t.Run(status.String(), func(t *testing.T) {
			t.Parallel()

			srv, _, ctx, _, firstUnitID, secondUnitID, dispatchID := newAdditiveDispatchFixture(t)
			_, err := srv.UpdateDispatchStatus(ctx, &pbcentrum.UpdateDispatchStatusRequest{
				DispatchId: dispatchID,
				Status:     status,
			})
			require.NoError(t, err)
			require.NoError(t, takeDispatchForUserForTest(
				t,
				srv,
				2,
				dispatchID,
				centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_ACCEPTED,
			))

			dsp, err := srv.dispatches.Get(ctx, dispatchID)
			require.NoError(t, err)
			require.Equal(t, status, dsp.GetStatus().GetStatus())
			require.ElementsMatch(t, []int64{firstUnitID, secondUnitID}, unitIDsForTest(dsp))

			require.NoError(t, takeDispatchForUserForTest(
				t,
				srv,
				2,
				dispatchID,
				centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_DECLINED,
			))
			dsp, err = srv.dispatches.Get(ctx, dispatchID)
			require.NoError(t, err)
			require.Equal(t, status, dsp.GetStatus().GetStatus())
			require.Equal(t, []int64{firstUnitID}, unitIDsForTest(dsp))
		})
	}
}

func TestTakeDispatchDecliningLastUnitUsesDeclinedStatus(t *testing.T) {
	t.Parallel()

	srv, _, ctx, _, _, _, dispatchID := newAdditiveDispatchFixture(t)
	_, err := srv.UpdateDispatchStatus(ctx, &pbcentrum.UpdateDispatchStatusRequest{
		DispatchId: dispatchID,
		Status:     centrumdispatches.StatusDispatch_STATUS_DISPATCH_EN_ROUTE,
	})
	require.NoError(t, err)
	require.NoError(t, takeDispatchForTest(
		t,
		srv,
		dispatchID,
		centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_DECLINED,
	))

	dsp, err := srv.dispatches.Get(ctx, dispatchID)
	require.NoError(t, err)
	require.Empty(t, dsp.GetUnits())
	require.Equal(
		t,
		centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_DECLINED,
		dsp.GetStatus().GetStatus(),
	)
}

func TestTakeDispatchConcurrentDifferentUnitsPreservesBothAssignments(t *testing.T) {
	t.Parallel()

	srv, _, ctx, secondCtx, firstUnitID, secondUnitID, dispatchID := newAdditiveDispatchFixture(t)
	start := make(chan struct{})
	errs := make(chan error, 2)
	for _, takeCtx := range []context.Context{ctx, secondCtx} {
		go func(takeCtx context.Context) {
			<-start
			_, err := srv.TakeDispatch(takeCtx, &pbcentrum.TakeDispatchRequest{
				DispatchIds: []int64{dispatchID},
				Resp:        centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_ACCEPTED,
			})
			errs <- err
		}(takeCtx)
	}
	close(start)

	require.NoError(t, <-errs)
	require.NoError(t, <-errs)
	dsp, err := srv.dispatches.Get(ctx, dispatchID)
	require.NoError(t, err)
	require.ElementsMatch(t, []int64{firstUnitID, secondUnitID}, unitIDsForTest(dsp))
}

func unitIDsForTest(dsp *centrumdispatches.Dispatch) []int64 {
	unitIDs := make([]int64, 0, len(dsp.GetUnits()))
	for _, assignment := range dsp.GetUnits() {
		unitIDs = append(unitIDs, assignment.GetUnitId())
	}
	return unitIDs
}

func TestTakeDispatchConcurrentSelfTakeCreatesOneAssignment(t *testing.T) {
	t.Parallel()

	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
	start := make(chan struct{})
	errs := make(chan error, 2)

	for range 2 {
		go func() {
			<-start
			errs <- takeDispatchForTest(
				t,
				srv,
				dispatchID,
				centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_ACCEPTED,
			)
		}()
	}
	close(start)

	for range 2 {
		require.NoError(t, <-errs)
	}

	var count int
	require.NoError(
		t,
		db.QueryRow(
			"SELECT COUNT(*) FROM fivenet_centrum_dispatches_asgmts WHERE dispatch_id = ? AND unit_id = ?",
			dispatchID,
			unitID,
		).Scan(&count),
	)
	require.Equal(t, 1, count)
}

func TestForcedAssignDispatchCreatesAcceptedAssignmentWithoutExpiry(t *testing.T) {
	t.Parallel()

	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
	)

	_, err := srv.AssignDispatch(ctx, &pbcentrum.AssignDispatchRequest{
		DispatchId: dispatchID,
		ToAdd:      []int64{unitID},
		Forced:     new(true),
	})
	require.NoError(t, err)

	dsp, err := srv.dispatches.Get(ctx, dispatchID)
	require.NoError(t, err)
	require.Len(t, dsp.GetUnits(), 1)
	require.Nil(t, dsp.GetUnits()[0].GetExpiresAt())
	require.False(t, assignmentExpiryForTest(t, db, dispatchID, unitID).Valid)
	_, err = srv.dispatches.IdleStore().Get(ctx, assignmentKeyForTest(dispatchID, unitID))
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
}

func TestTakeDispatchAcceptanceCancelsTimerAndClearsExpiry(t *testing.T) {
	t.Parallel()

	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
	)
	_, err := srv.AssignDispatch(
		ctx,
		&pbcentrum.AssignDispatchRequest{DispatchId: dispatchID, ToAdd: []int64{unitID}},
	)
	require.NoError(t, err)

	require.NoError(
		t,
		takeDispatchForTest(
			t,
			srv,
			dispatchID,
			centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_ACCEPTED,
		),
	)
	require.False(t, assignmentExpiryForTest(t, db, dispatchID, unitID).Valid)
	dsp, err := srv.dispatches.Get(ctx, dispatchID)
	require.NoError(t, err)
	require.Nil(t, dsp.GetUnits()[0].GetExpiresAt())
	_, err = srv.dispatches.IdleStore().Get(ctx, assignmentKeyForTest(dispatchID, unitID))
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
}

func TestTakeDispatchDeclineRemovesAssignmentAndTimer(t *testing.T) {
	t.Parallel()

	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
	)
	_, err := srv.AssignDispatch(
		ctx,
		&pbcentrum.AssignDispatchRequest{DispatchId: dispatchID, ToAdd: []int64{unitID}},
	)
	require.NoError(t, err)

	require.NoError(
		t,
		takeDispatchForTest(
			t,
			srv,
			dispatchID,
			centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_DECLINED,
		),
	)
	var count int
	require.NoError(
		t,
		db.QueryRow("SELECT COUNT(*) FROM fivenet_centrum_dispatches_asgmts WHERE dispatch_id = ? AND unit_id = ?", dispatchID, unitID).
			Scan(&count),
	)
	require.Zero(t, count)
	_, err = srv.dispatches.IdleStore().Get(ctx, assignmentKeyForTest(dispatchID, unitID))
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
}

func TestTakeDispatchTwoSecondGraceBoundary(t *testing.T) {
	t.Parallel()

	t.Run("within grace", func(t *testing.T) {
		t.Parallel()

		srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
		ctx := auth.ContextWithUserInfo(
			t.Context(),
			&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
		)
		_, err := srv.AssignDispatch(
			ctx,
			&pbcentrum.AssignDispatchRequest{DispatchId: dispatchID, ToAdd: []int64{unitID}},
		)
		require.NoError(t, err)
		_, err = db.Exec(
			"UPDATE fivenet_centrum_dispatches_asgmts SET expires_at = DATE_SUB(CURRENT_TIMESTAMP(), INTERVAL 1 SECOND) WHERE dispatch_id = ? AND unit_id = ?",
			dispatchID,
			unitID,
		)
		require.NoError(t, err)
		require.NoError(
			t,
			takeDispatchForTest(
				t,
				srv,
				dispatchID,
				centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_ACCEPTED,
			),
		)
		require.False(t, assignmentExpiryForTest(t, db, dispatchID, unitID).Valid)
	})

	t.Run("after grace", func(t *testing.T) {
		t.Parallel()

		srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
		ctx := auth.ContextWithUserInfo(
			t.Context(),
			&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
		)
		_, err := srv.AssignDispatch(
			ctx,
			&pbcentrum.AssignDispatchRequest{DispatchId: dispatchID, ToAdd: []int64{unitID}},
		)
		require.NoError(t, err)
		_, err = db.Exec(
			"UPDATE fivenet_centrum_dispatches_asgmts SET expires_at = DATE_SUB(CURRENT_TIMESTAMP(), INTERVAL 3 SECOND) WHERE dispatch_id = ? AND unit_id = ?",
			dispatchID,
			unitID,
		)
		require.NoError(t, err)
		err = takeDispatchForTest(
			t,
			srv,
			dispatchID,
			centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_ACCEPTED,
		)
		require.ErrorIs(t, err, errorscentrum.ErrNotPartOfDispatch)
	})
}

func TestUpdateExpiredAssignmentsRemovesOnlyExpiredRows(t *testing.T) {
	t.Parallel()

	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
	)
	_, err := srv.AssignDispatch(
		ctx,
		&pbcentrum.AssignDispatchRequest{DispatchId: dispatchID, ToAdd: []int64{unitID}},
	)
	require.NoError(t, err)

	_, err = db.Exec(
		"UPDATE fivenet_centrum_dispatches_asgmts SET expires_at = DATE_SUB(CURRENT_TIMESTAMP(), INTERVAL 3 SECOND) WHERE dispatch_id = ? AND unit_id = ?",
		dispatchID,
		unitID,
	)
	require.NoError(t, err)
	var expired bool
	require.NoError(t, db.QueryRow(
		"SELECT expires_at <= DATE_SUB(CURRENT_TIMESTAMP(), INTERVAL 2 SECOND) FROM fivenet_centrum_dispatches_asgmts WHERE dispatch_id = ? AND unit_id = ?",
		dispatchID,
		unitID,
	).Scan(&expired))
	require.True(t, expired)
	deleted, err := srv.dispatches.UpdateExpiredAssignments(
		ctx,
		new("ambulance"),
		dispatchID,
		[]int64{unitID},
	)
	require.NoError(t, err)
	require.Equal(t, 1, deleted)

	var count int
	require.NoError(t, db.QueryRow(
		"SELECT COUNT(*) FROM fivenet_centrum_dispatches_asgmts WHERE dispatch_id = ? AND unit_id = ?",
		dispatchID,
		unitID,
	).Scan(&count))
	require.Zero(t, count)
}

func TestUpdateExpiredAssignmentsSkipsAssignmentsWithinGracePeriod(t *testing.T) {
	t.Parallel()

	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
	)
	_, err := srv.AssignDispatch(
		ctx,
		&pbcentrum.AssignDispatchRequest{DispatchId: dispatchID, ToAdd: []int64{unitID}},
	)
	require.NoError(t, err)

	_, err = db.Exec(
		"UPDATE fivenet_centrum_dispatches_asgmts SET expires_at = DATE_SUB(CURRENT_TIMESTAMP(), INTERVAL 1 SECOND) WHERE dispatch_id = ? AND unit_id = ?",
		dispatchID,
		unitID,
	)
	require.NoError(t, err)
	_, err = srv.dispatches.UpdateExpiredAssignments(
		ctx,
		new("ambulance"),
		dispatchID,
		[]int64{unitID},
	)
	require.NoError(t, err)
	require.True(t, assignmentExpiryForTest(t, db, dispatchID, unitID).Valid)
}

func TestDeleteExpiredAssignmentsRetainsValidRows(t *testing.T) {
	t.Parallel()

	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
	)
	_, err := srv.AssignDispatch(
		ctx,
		&pbcentrum.AssignDispatchRequest{DispatchId: dispatchID, ToAdd: []int64{unitID}},
	)
	require.NoError(t, err)

	deleted, err := srv.dispatches.DeleteExpiredAssignments(ctx, dispatchID, []int64{unitID})
	require.NoError(t, err)
	require.Zero(t, deleted)
	require.True(t, assignmentExpiryForTest(t, db, dispatchID, unitID).Valid)

	err = takeDispatchForTest(
		t,
		srv,
		dispatchID,
		centrumdispatches.TakeDispatchResp_TAKE_DISPATCH_RESP_ACCEPTED,
	)
	require.NoError(t, err)
	deleted, err = srv.dispatches.DeleteExpiredAssignments(ctx, dispatchID, []int64{unitID})
	require.NoError(t, err)
	require.Zero(t, deleted)
	require.False(t, assignmentExpiryForTest(t, db, dispatchID, unitID).Valid)
}

func TestEmptyUnitCleanupRemovesAssignmentAndTimer(t *testing.T) {
	t.Parallel()

	srv, db, unitID, dispatchID := newDispatchAssignmentFixture(t)
	ctx := auth.ContextWithUserInfo(
		t.Context(),
		&userinfo.UserInfo{UserId: 1, Job: "ambulance", JobGrade: 1},
	)
	_, err := srv.AssignDispatch(
		ctx,
		&pbcentrum.AssignDispatchRequest{DispatchId: dispatchID, ToAdd: []int64{unitID}},
	)
	require.NoError(t, err)

	require.NoError(
		t,
		srv.units.RemoveUnitAssignments(ctx, "ambulance", new(int32(1)), unitID, []int32{1}),
	)
	removed, err := srv.dispatches.RemoveEmptyUnitAssignment(
		ctx,
		new("ambulance"),
		dispatchID,
		unitID,
	)
	require.NoError(t, err)
	require.Equal(t, 1, removed)

	var count int
	require.NoError(
		t,
		db.QueryRow("SELECT COUNT(*) FROM fivenet_centrum_dispatches_asgmts WHERE dispatch_id = ? AND unit_id = ?", dispatchID, unitID).
			Scan(&count),
	)
	require.Zero(t, count)
	_, err = srv.dispatches.IdleStore().Get(ctx, assignmentKeyForTest(dispatchID, unitID))
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
}
