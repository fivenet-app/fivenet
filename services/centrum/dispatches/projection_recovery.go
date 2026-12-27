package dispatches

import (
	"context"
	"errors"
	"fmt"
	"time"

	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	centrumutils "github.com/fivenet-app/fivenet/v2026/services/centrum/utils"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
	"github.com/nats-io/nats.go/jetstream"
)

var (
	// ErrLiveDispatchUnavailable means no live projection could be restored,
	// including when the dispatch is terminal or past its live retention limit.
	ErrLiveDispatchUnavailable = errors.New("live dispatch projection unavailable")
	// ErrProjectionRecoveryFailed identifies a failed attempt to restore a projection.
	ErrProjectionRecoveryFailed = errors.New("dispatch projection recovery failed")
)

// GetForLiveOperation repairs an unexpectedly missing active projection before
// a live mutation. Historical dispatches stay outside the live projection.
// Callers should classify ErrLiveDispatchUnavailable and ErrProjectionRecoveryFailed
// rather than infer dispatch state from a lower-level key-not-found error.
func (s *DispatchDB) GetForLiveOperation(
	ctx context.Context,
	id int64,
) (*centrumdispatches.Dispatch, error) {
	dispatch, err := s.Get(ctx, id)
	if err == nil && dispatch != nil {
		return dispatch, nil
	}
	if err != nil && !errors.Is(err, jetstream.ErrKeyNotFound) {
		return nil, err
	}
	// A durable JetStream retry consumer could revisit transient failures;
	// currently callers receive the error and age-based cancellation remains
	// the fallback for dispatches that cannot be recovered.
	restored, err := s.restoreMissingLiveProjection(ctx, id)
	if err != nil {
		// A missing dependency is not proof that the dispatch itself is absent.
		return nil, fmt.Errorf("%w for dispatch %d: %w", ErrProjectionRecoveryFailed, id, err)
	}
	if !restored {
		return nil, ErrLiveDispatchUnavailable
	}
	dispatch, err = s.Get(ctx, id)
	if errors.Is(err, jetstream.ErrKeyNotFound) {
		return nil, fmt.Errorf("%w: %w", ErrLiveDispatchUnavailable, err)
	}
	if err == nil && dispatch == nil {
		return nil, ErrLiveDispatchUnavailable
	}
	return dispatch, err
}

// restoreMissingLiveProjection reads SQL without modifying the dispatch. The
// parent lock protects the snapshot against concurrent SQL status changes.
func (s *DispatchDB) restoreMissingLiveProjection(ctx context.Context, id int64) (bool, error) {
	unlock := s.lockProjection(id)
	defer unlock()
	if dispatch, err := s.Get(ctx, id); err == nil && dispatch != nil {
		return true, nil
	} else if err != nil && !errors.Is(err, jetstream.ErrKeyNotFound) {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	dispatches := table.FivenetCentrumDispatches.AS("dispatch")
	snapshots, err := s.loadDispatchSnapshots(ctx, tx, dispatches.ID.EQ(mysql.Int64(id)), 1, true)
	if err != nil {
		return false, err
	}
	if len(snapshots) == 0 {
		return false, nil
	}
	dispatch := snapshots[0]
	if dispatch.GetCreatedAt() == nil ||
		!time.Now().Before(dispatch.GetCreatedAt().AsTime().Add(ProjectionTTL)) {
		return false, nil
	}
	dispatch.Units, err = s.loadDispatchAssignments(ctx, tx, id)
	if err != nil {
		return false, err
	}
	if err := restoreOperationalStatus(ctx, tx, dispatch); err != nil {
		return false, err
	}
	if err := s.hydrateSnapshotCreators(ctx, tx, snapshots); err != nil {
		return false, err
	}
	// SQL retains the creator ID even when the live dispatch is anonymous.
	if dispatch.GetAnon() {
		dispatch.ClearCreator()
	}
	if !time.Now().Before(dispatch.GetCreatedAt().AsTime().Add(ProjectionTTL)) {
		return false, nil
	}
	s.EnrichJobLabels(dispatch)
	if err := s.ScheduleProjectionCleanup(ctx, id, dispatch.GetCreatedAt()); err != nil {
		return false, err
	}
	if err := s.publishRecoveredProjection(ctx, dispatch); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// Assignment events are stored in the status history even when they do not
// replace an operational status in KV. Recover that status from the latest
// dispatch-level transition, provided the unit response would preserve it.
func restoreOperationalStatus(
	ctx context.Context,
	db qrm.Queryable,
	dispatch *centrumdispatches.Dispatch,
) error {
	latest := dispatch.GetStatus()
	if latest == nil {
		return nil
	}
	switch latest.GetStatus() {
	case centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_ASSIGNED,
		centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_UNASSIGNED,
		centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_ACCEPTED,
		centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_DECLINED:
	default:
		return nil
	}
	if latest.GetStatus() == centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_DECLINED &&
		len(dispatch.GetUnits()) == 0 {
		return nil
	}
	// An earlier decline can itself have replaced the operational status when
	// it removed the last unit. Its historical assignment count is unavailable,
	// so stop there instead of assuming the older operational status survived.
	statuses := table.FivenetCentrumDispatchesStatus.AS("dispatch_status")
	stmt := statuses.SELECT(
		statuses.ID, statuses.CreatedAt, statuses.DispatchID, statuses.UnitID,
		statuses.Status, statuses.Reason, statuses.Code, statuses.UserID,
		statuses.X, statuses.Y, statuses.Postal, statuses.CreatorJob,
	).FROM(statuses).WHERE(mysql.AND(
		statuses.DispatchID.EQ(mysql.Int64(dispatch.GetId())),
		statuses.ID.LT(mysql.Int64(latest.GetId())),
		statuses.Status.NOT_IN(
			mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_ASSIGNED)),
			mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_UNASSIGNED)),
			mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_ACCEPTED)),
		),
	)).ORDER_BY(statuses.ID.DESC()).LIMIT(1)
	var prior centrumdispatches.DispatchStatus
	if err := stmt.QueryContext(ctx, db, &prior); err != nil {
		if errors.Is(err, qrm.ErrNoRows) {
			return nil
		}
		return err
	}
	if centrumutils.IsStatusDispatchOperational(prior.GetStatus()) {
		dispatch.Status = &prior
	}
	return nil
}

// publishRecoveredProjection keeps the spec absent until indexing succeeds.
func (s *DispatchDB) publishRecoveredProjection(
	ctx context.Context,
	dispatch *centrumdispatches.Dispatch,
) error {
	if err := s.UpdateDispatchLocation(dispatch); err != nil {
		return err
	}
	if err := s.syncComponentsWithActivity(ctx, dispatch, false); err != nil {
		s.RemoveDispatchLocation(dispatch.GetId())
		return err
	}
	return nil
}
