package housekeeper

import (
	"context"
	"errors"
	"fmt"
	"time"

	centrumunits "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/units"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	errorscentrum "github.com/fivenet-app/fivenet/v2026/services/centrum/errors"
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
			if s.units != nil {
				unit, err = s.units.Get(ctx, members.GetUnitId())
			}
			if err != nil || unit == nil {
				s.logger.Warn(
					"cannot compose unit after membership update",
					zap.Int64("unit_id", members.GetUnitId()),
					zap.Error(err),
				)
				continue
			}

			s.metrics.IncHousekeeperEvent("unit_assignments", "empty_unit")
			removed, err := s.emptyUnitCleaner.Remove(ctx, unit)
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
			s.metrics.AddHousekeeperEvents(
				"unit_assignments",
				"dispatch_assignments_removed",
				removed,
			)
		}
	}
}

func (s *Housekeeper) removeDispatchesFromEmptyUnit(
	ctx context.Context,
	unit *centrumunits.Unit,
) (int, error) {
	assignments := table.FivenetCentrumDispatchesAsgmts
	stmt := assignments.
		SELECT(assignments.DispatchID.AS("dispatch_id")).
		FROM(assignments).
		WHERE(assignments.UnitID.EQ(mysql.Int64(unit.GetId())))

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
		if err := s.removeUnitFromDispatch(ctx, row.DispatchID, unit.GetId(), nil); err != nil {
			errs = errors.Join(errs, fmt.Errorf(
				"failed to remove unit %d from dispatch %d. %w",
				unit.GetId(),
				row.DispatchID,
				err,
			))
			continue
		}
		removed++
	}

	return removed, errs
}

// removeUnitFromDispatch applies the common assignment transition used by the
// immediate empty-unit watcher and the periodic reconciliation audit.
func (s *Housekeeper) removeUnitFromDispatch(
	ctx context.Context,
	dispatchID, unitID int64,
	creatorJob *string,
) error {
	err := s.unitDispatchAssignments.UpdateAssignments(
		ctx,
		creatorJob,
		nil,
		dispatchID,
		nil,
		[]int64{unitID},
		time.Time{},
	)
	if !errors.Is(err, errorscentrum.ErrDispatchNotFound) {
		return err
	}

	// A dispatch projection can be observed just before the backing SQL row is
	// deleted. Evict it so later reconciliation runs do not retry and log the
	// expected NotFound result.
	if err := s.unitDispatchAssignments.Delete(ctx, dispatchID, false); err != nil &&
		!errors.Is(err, jetstream.ErrKeyNotFound) {
		return fmt.Errorf("failed to delete stale dispatch %d projection. %w", dispatchID, err)
	}

	return nil
}
