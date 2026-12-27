package housekeeper

import (
	"context"
	"errors"
	"fmt"
	"time"

	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	centrumunits "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/units"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	errorscentrum "github.com/fivenet-app/fivenet/v2026/services/centrum/errors"
	centrumutils "github.com/fivenet-app/fivenet/v2026/services/centrum/utils"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
	"github.com/nats-io/nats.go/jetstream"
	"go.uber.org/zap"
)

func (s *Housekeeper) runUnitAssignmentWatch(ctx context.Context) {
	for {
		if err := s.watchUnitAssignments(ctx); err != nil && !errors.Is(err, context.Canceled) {
			s.recordWatcherRestart("unit_assignments", err)
			s.logger.Error("unit assignment watcher stopped", zap.Error(err))
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (s *Housekeeper) watchUnitAssignments(ctx context.Context) error {
	watch, err := s.unitAssignmentWatchSource.WatchMembers(ctx)
	if err != nil {
		return err
	}
	defer watch.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case event, ok := <-watch.Updates():
			if !ok {
				return watcherUpdatesClosedError(ctx)
			}
			if event == nil || event.Operation() != jetstream.KeyValuePut {
				continue
			}

			members, err := event.Value()
			if err != nil {
				s.logger.Warn("cannot read unit assignment watch value", zap.Error(err))
				continue
			}
			if members == nil || members.GetUnitId() <= 0 || len(members.GetUsers()) > 0 {
				continue
			}
			unit := &centrumunits.Unit{Id: members.GetUnitId()}

			s.metrics.IncHousekeeperEvent("unit_assignments", "empty_unit")
			removed, err := s.emptyUnitCleaner.Remove(ctx, unit)
			s.metrics.AddHousekeeperEvents(
				"unit_assignments",
				"dispatch_assignments_removed",
				removed,
			)
			if err != nil {
				s.metrics.IncHousekeeperEvent(
					"unit_assignments",
					"dispatch_assignment_removal_failed",
				)
				s.logger.Error(
					"failed to remove empty unit from assigned dispatches",
					zap.Int64("unit_id", unit.GetId()),
					zap.Error(err),
				)
				continue
			}
		}
	}
}

func (s *Housekeeper) removeDispatchesFromEmptyUnit(
	ctx context.Context,
	unit *centrumunits.Unit,
) (int, error) {
	assignments := table.FivenetCentrumDispatchesAsgmts
	statuses := table.FivenetCentrumDispatchesStatus.AS("dispatch_status")
	lastStatus := table.FivenetCentrumDispatchesStatus.AS("last_status")
	lastStatusID := lastStatus.SELECT(mysql.MAX(lastStatus.ID)).FROM(lastStatus).
		WHERE(lastStatus.DispatchID.EQ(assignments.DispatchID).AND(centrumutils.DispatchStateStatus(lastStatus.Status)))
	stmt := assignments.
		SELECT(assignments.DispatchID.AS("dispatch_id")).
		FROM(assignments.LEFT_JOIN(statuses, statuses.ID.EQ(mysql.IntExp(lastStatusID)))).
		WHERE(mysql.AND(
			assignments.UnitID.EQ(mysql.Int64(unit.GetId())),
			statuses.ID.IS_NULL().OR(statuses.Status.NOT_IN(
				mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_COMPLETED)),
				mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_CANCELLED)),
				mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_ARCHIVED)),
				mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_DELETED)),
			)),
		))

	rows := []*struct {
		DispatchID int64 `alias:"dispatch_id"`
	}{}
	if err := stmt.QueryContext(ctx, s.db, &rows); err != nil && !errors.Is(err, qrm.ErrNoRows) {
		return 0, fmt.Errorf("failed to find dispatches assigned to unit %d. %w", unit.GetId(), err)
	}

	removed := 0
	var errs error
	for _, row := range rows {
		if row == nil || row.DispatchID <= 0 {
			continue
		}
		didRemove, err := s.removeUnitFromDispatch(ctx, row.DispatchID, unit.GetId(), nil)
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf(
				"failed to remove unit %d from dispatch %d. %w",
				unit.GetId(),
				row.DispatchID,
				err,
			))
			continue
		}
		if didRemove {
			removed++
		}
	}

	return removed, errs
}

// removeUnitFromDispatch applies the common assignment transition used by the
// immediate empty-unit watcher and the periodic reconciliation audit.
func (s *Housekeeper) removeUnitFromDispatch(
	ctx context.Context,
	dispatchID, unitID int64,
	creatorJob *string,
) (bool, error) {
	removed, err := s.unitDispatchAssignments.RemoveEmptyUnitAssignment(
		ctx,
		creatorJob,
		dispatchID,
		unitID,
	)
	if !errors.Is(err, errorscentrum.ErrDispatchNotFound) {
		return removed > 0, err
	}

	// A dispatch projection can be observed just before the backing SQL row is
	// deleted. Evict it so later reconciliation runs do not retry and log the
	// expected NotFound result.
	if err := s.unitDispatchAssignments.Delete(ctx, dispatchID, false); err != nil &&
		!errors.Is(err, jetstream.ErrKeyNotFound) {
		return false, fmt.Errorf(
			"failed to delete stale dispatch %d projection. %w",
			dispatchID,
			err,
		)
	}

	return false, nil
}
