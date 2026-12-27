package housekeeper

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/cron"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	dispatchstore "github.com/fivenet-app/fivenet/v2026/services/centrum/dispatches"
	centrumutils "github.com/fivenet-app/fivenet/v2026/services/centrum/utils"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/nats-io/nats.go/jetstream"
	"go.uber.org/multierr"
	"go.uber.org/zap"
)

const (
	cancelOldDispatchesCancelledAttr = "dispatches_cancelled"
	cancelOldDispatchesTooOldAttr    = "too_old_flagged"
	cancelOldDispatchesBacklogAttr   = "backlog_remaining"

	deleteOldDispatchesDeletedAttr = "dispatches_deleted"

	// Keep recovery work bounded even when no entries qualify for deletion.
	maxKVDispatchKeysScannedPerRun = 500
	maxKVDispatchDeletesPerRun     = 100

	dispatchAssignmentExpiredAttr        = "expired_assignments"
	dispatchAssignmentDeletedAttr        = "assignments_deleted"
	dispatchAssignmentArchivedAttr       = "archived_assignments_deleted"
	dispatchAssignmentAffectedAttr       = "dispatches_affected"
	dispatchAssignmentJobsAttr           = "jobs_affected"
	dispatchAssignmentUnitsAttr          = "units_affected"
	dispatchAssignmentBacklogAttr        = "backlog_remaining"
	dispatchAssignmentCursorDispatchAttr = "expiration_cursor_dispatch_id"
	dispatchAssignmentCursorUnitAttr     = "expiration_cursor_unit_id"

	maxExpiredDispatchAssignmentsPerRun = 100

	deleteOldDispatchesKVKeysScannedAttr = "kv_keys_scanned"
	deleteOldDispatchesKVDeletedAttr     = "kv_dispatches_deleted"
	deleteOldDispatchesKVInvalidAttr     = "kv_invalid_keys"
	deleteOldDispatchesKVScanLimitAttr   = "kv_scan_limit_reached"
)

func (s *Housekeeper) runCancelOldDispatches(ctx context.Context, data *cron.CronjobData) error {
	startedAt := time.Now()
	defer func() {
		s.metrics.ObserveHousekeeperDuration(
			"cancel_old_dispatches",
			time.Since(startedAt).Seconds(),
		)
	}()

	ctx, span := s.tracer.Start(ctx, "centrum.dispatch-cancel")
	defer span.End()

	dest := &cron.GenericCronData{
		Attributes: map[string]string{},
	}
	if err := data.Unmarshal(dest); err != nil {
		s.logger.Warn("failed to unmarshal cancel old dispatches cron data", zap.Error(err))
	}

	cancelled, flaggedTooOld, backlogRemaining, err := s.cancelOldDispatches(ctx)
	if err != nil {
		s.logger.Error("failed to archive dispatches", zap.Error(err))
		return fmt.Errorf("failed to archive dispatches. %w", err)
	}
	s.metrics.SetHousekeeperWork("cancel_old_dispatches", "cancelled", cancelled)
	s.metrics.SetHousekeeperWork("cancel_old_dispatches", "too_old_flagged", flaggedTooOld)
	s.metrics.SetHousekeeperWork(
		"cancel_old_dispatches",
		"backlog_remaining",
		boolToInt(backlogRemaining),
	)

	dest.SetAttribute(cancelOldDispatchesCancelledAttr, strconv.Itoa(cancelled))
	dest.SetAttribute(cancelOldDispatchesTooOldAttr, strconv.Itoa(flaggedTooOld))
	setBacklogAttribute(dest, cancelOldDispatchesBacklogAttr, backlogRemaining)

	if err := data.MarshalFrom(dest); err != nil {
		return fmt.Errorf("failed to marshal updated cancel old dispatches cron data. %w", err)
	}

	return nil
}

// Cancel dispatches that haven't been worked on for some time.
func (s *Housekeeper) cancelOldDispatches(ctx context.Context) (int, int, bool, error) {
	tDispatch := table.FivenetCentrumDispatches.AS("dispatch")
	tDispatchStatus := table.FivenetCentrumDispatchesStatus
	lastState := table.FivenetCentrumDispatchesStatus.AS("dispatchstatus")
	lastStateID := lastState.SELECT(mysql.MAX(lastState.ID)).FROM(lastState).WHERE(
		lastState.DispatchID.EQ(tDispatch.ID).
			AND(centrumutils.DispatchStateStatus(lastState.Status)),
	)
	pending := table.FivenetCentrumDispatchesAsgmts.AS("pending_assignment")
	waiting := pending.SELECT(pending.UnitID).FROM(pending).WHERE(mysql.AND(
		pending.DispatchID.EQ(tDispatch.ID),
		pending.ExpiresAt.IS_NOT_NULL(),
		pending.ExpiresAt.GT(
			mysql.CURRENT_TIMESTAMP().
				SUB(mysql.INTERVAL(dispatchstore.OldDispatchAssignmentGraceMinutes, mysql.MINUTE)),
		),
	))

	stmt := tDispatchStatus.
		SELECT(
			tDispatchStatus.DispatchID.AS("dispatch_id"),
			tDispatch.Jobs.AS("jobs"),
			tDispatchStatus.Status.AS("status"),
		).
		FROM(
			tDispatchStatus.
				INNER_JOIN(tDispatch,
					tDispatch.ID.EQ(tDispatchStatus.DispatchID),
				),
		).
		// Skip terminal dispatches and offers still within their expiration grace period.
		WHERE(mysql.AND(
			tDispatchStatus.ID.EQ(mysql.IntExp(lastStateID)),
			tDispatchStatus.Status.NOT_IN(
				mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_COMPLETED)),
				mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_CANCELLED)),
				mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_ARCHIVED)),
				mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_DELETED)),
			),
			tDispatch.CreatedAt.LT_EQ(
				mysql.CURRENT_TIMESTAMP().SUB(mysql.INTERVAL(30, mysql.MINUTE)),
			),
			mysql.NOT(mysql.EXISTS(waiting)),
			tDispatchStatus.DispatchID.GT(mysql.Int64(s.oldDispatchCursor.Load())),
		)).
		ORDER_BY(
			tDispatchStatus.DispatchID.ASC(),
		).
		LIMIT(MaxCancelledDispatchesPerRun + 1)

	var dest []*struct {
		DispatchID int64
		Jobs       []string
		Status     centrumdispatches.StatusDispatch
	}
	if err := stmt.QueryContext(ctx, s.db, &dest); err != nil {
		return 0, 0, false, err
	}
	dest, backlogRemaining := capWorkItems(dest, MaxCancelledDispatchesPerRun)
	if backlogRemaining {
		s.oldDispatchCursor.Store(dest[len(dest)-1].DispatchID)
	} else {
		s.oldDispatchCursor.Store(0)
	}

	s.logger.Debug("canceling expired dispatches", zap.Int("dispatch_count", len(dest)))
	cancelled := 0
	flaggedTooOld := 0
	for _, ds := range dest {
		// Ignore already cancelled dispatches
		if ds.Status == centrumdispatches.StatusDispatch_STATUS_DISPATCH_CANCELLED {
			continue
		}

		// Creation age is only a fallback. A live idle key means NATS has
		// observed more recent activity, so leave this dispatch to the watcher.
		_, err := s.assignmentExpirationSource.IdleStore().
			Get(ctx, fmt.Sprintf("idle.%d", ds.DispatchID))
		if err == nil {
			continue
		}
		if !errors.Is(err, jetstream.ErrKeyNotFound) {
			s.logger.Warn(
				"failed to check dispatch activity",
				zap.Int64("dispatch_id", ds.DispatchID),
				zap.Error(err),
			)
			continue
		}
		didCancel, err := s.dispatchLifecycle.CancelOldDispatch(ctx, ds.DispatchID, ds.Jobs)
		if errors.Is(err, dispatchstore.ErrPendingDispatchAssignments) {
			continue
		}
		if err != nil {
			s.logger.Error(
				"failed to cancel old dispatch or update its projection",
				zap.Int64("dispatch_id", ds.DispatchID),
				zap.Error(err),
			)
		}
		if didCancel {
			cancelled++
			flaggedTooOld++
		}
	}

	return cancelled, flaggedTooOld, backlogRemaining, nil
}

func (s *Housekeeper) runDeleteOldDispatches(ctx context.Context, data *cron.CronjobData) error {
	startedAt := time.Now()
	defer func() {
		s.metrics.ObserveHousekeeperDuration(
			"delete_old_dispatches",
			time.Since(startedAt).Seconds(),
		)
	}()

	ctx, span := s.tracer.Start(ctx, "centrum.dispatch-old-delete")
	defer span.End()

	if data == nil {
		data = &cron.CronjobData{}
	}

	dest := &cron.GenericCronData{
		Attributes: map[string]string{},
	}
	if err := data.Unmarshal(dest); err != nil {
		s.logger.Warn("failed to unmarshal delete old dispatches cron data", zap.Error(err))
	}

	deleted, err := s.deleteOldDispatches(ctx)
	if err != nil {
		s.logger.Error("failed to remove old dispatches", zap.Error(err))
		return err
	}
	s.metrics.SetHousekeeperWork("delete_old_dispatches", "deleted", deleted)

	dest.SetAttribute(deleteOldDispatchesDeletedAttr, strconv.Itoa(deleted))
	if err := data.MarshalFrom(dest); err != nil {
		return fmt.Errorf("failed to marshal updated delete old dispatches cron data. %w", err)
	}

	return nil
}

// deleteOldDispatches deletes dispatches that are older than a certain number of days.
// This can probably be moved into the general housekeeper service.
func (s *Housekeeper) deleteOldDispatches(ctx context.Context) (int, error) {
	tDispatch := table.FivenetCentrumDispatches

	stmt := tDispatch.
		SELECT(
			tDispatch.ID.AS("dispatch_id"),
		).
		FROM(
			tDispatch,
		).
		WHERE(mysql.AND(
			tDispatch.CreatedAt.LT_EQ(
				mysql.CURRENT_TIMESTAMP().SUB(mysql.INTERVAL(DeleteDispatchDays, mysql.DAY)),
			),
		)).
		ORDER_BY(
			tDispatch.CreatedAt.ASC(),
			tDispatch.ID.ASC(),
		).
		// Get 75 at a time
		LIMIT(75)

	var dest []*struct {
		DispatchID int64
	}
	if err := stmt.QueryContext(ctx, s.db, &dest); err != nil {
		return 0, err
	}

	errs := multierr.Combine()
	deleted := 0
	for _, ds := range dest {
		if err := s.dispatches.Delete(ctx, ds.DispatchID, true); err != nil {
			errs = multierr.Append(errs, err)
			continue
		}
		deleted++
	}

	return deleted, errs
}

func (s *Housekeeper) runAuditExpiredDispatchAssignments(
	ctx context.Context,
	data *cron.CronjobData,
) error {
	ctx, span := s.tracer.Start(ctx, "centrum.dispatch-assignment-expiration")
	defer span.End()

	dest := &cron.GenericCronData{Attributes: map[string]string{}}
	if err := data.Unmarshal(dest); err != nil {
		s.logger.Warn(
			"failed to unmarshal dispatch assignment expiration cron data",
			zap.Error(err),
		)
	}
	cursor := readAssignmentExpirationCursor(dest)

	expired, deleted, archivedDeleted, dispatchesAffected, jobsAffected, unitsAffected, backlog, err := s.auditExpiredDispatchAssignments(
		ctx,
		&cursor,
	)
	s.metrics.SetHousekeeperWork("dispatch_assignment_expiration", "expired", expired)
	s.metrics.SetHousekeeperWork("dispatch_assignment_expiration", "deleted", deleted)
	s.metrics.SetHousekeeperWork(
		"dispatch_assignment_expiration",
		"archived_deleted",
		archivedDeleted,
	)
	dest.SetAttribute(dispatchAssignmentExpiredAttr, strconv.Itoa(expired))
	dest.SetAttribute(dispatchAssignmentDeletedAttr, strconv.Itoa(deleted))
	dest.SetAttribute(dispatchAssignmentArchivedAttr, strconv.Itoa(archivedDeleted))
	dest.SetAttribute(dispatchAssignmentAffectedAttr, strconv.Itoa(dispatchesAffected))
	dest.SetAttribute(dispatchAssignmentJobsAttr, strconv.Itoa(jobsAffected))
	dest.SetAttribute(dispatchAssignmentUnitsAttr, strconv.Itoa(unitsAffected))
	s.metrics.SetHousekeeperWork(
		"dispatch_assignment_expiration",
		"backlog_remaining",
		boolToInt(backlog),
	)
	setBacklogAttribute(dest, dispatchAssignmentBacklogAttr, backlog)
	if cursor.dispatchID > 0 {
		dest.SetAttribute(
			dispatchAssignmentCursorDispatchAttr,
			strconv.FormatInt(cursor.dispatchID, 10),
		)
		dest.SetAttribute(dispatchAssignmentCursorUnitAttr, strconv.FormatInt(cursor.unitID, 10))
	} else {
		dest.DeleteAttribute(dispatchAssignmentCursorDispatchAttr)
		dest.DeleteAttribute(dispatchAssignmentCursorUnitAttr)
	}
	// Cron persists completion data on failed runs too; save progress before
	// returning per-dispatch errors so later rows still get a turn.
	if marshalErr := data.MarshalFrom(dest); marshalErr != nil {
		return errors.Join(err, fmt.Errorf(
			"failed to marshal updated dispatch assignment expiration cron data. %w",
			marshalErr,
		))
	}
	if err != nil {
		s.logger.Error("failed to handle expired dispatch assignments", zap.Error(err))
	}
	return err
}

type assignmentExpirationCursor struct {
	dispatchID int64
	unitID     int64
}

func readAssignmentExpirationCursor(data *cron.GenericCronData) assignmentExpirationCursor {
	dispatchID, dispatchErr := strconv.ParseInt(
		data.GetAttribute(dispatchAssignmentCursorDispatchAttr),
		10,
		64,
	)
	unitID, unitErr := strconv.ParseInt(data.GetAttribute(dispatchAssignmentCursorUnitAttr), 10, 64)
	if dispatchErr != nil || unitErr != nil || dispatchID <= 0 || unitID <= 0 {
		return assignmentExpirationCursor{}
	}
	return assignmentExpirationCursor{dispatchID: dispatchID, unitID: unitID}
}

// auditExpiredDispatchAssignments recovers expirations missed by the NATS
// watcher. It scans by assignment primary key and wraps after the last batch,
// so failed rows are retried without blocking later assignments.
func (s *Housekeeper) auditExpiredDispatchAssignments(
	ctx context.Context,
	cursor *assignmentExpirationCursor,
) (int, int, int, int, int, int, bool, error) {
	assignmentsTable := table.FivenetCentrumDispatchesAsgmts
	unitsTable := table.FivenetCentrumUnits
	condition := mysql.AND(
		assignmentsTable.ExpiresAt.IS_NOT_NULL(),
		assignmentsTable.ExpiresAt.LT_EQ(
			mysql.CURRENT_TIMESTAMP().
				SUB(mysql.INTERVAL(centrumutils.AssignmentExpirationGraceSeconds, mysql.SECOND)),
		),
	)
	if cursor.dispatchID > 0 {
		condition = condition.AND(mysql.OR(
			assignmentsTable.DispatchID.GT(mysql.Int64(cursor.dispatchID)),
			mysql.AND(
				assignmentsTable.DispatchID.EQ(mysql.Int64(cursor.dispatchID)),
				assignmentsTable.UnitID.GT(mysql.Int64(cursor.unitID)),
			),
		))
	}
	stmt := assignmentsTable.SELECT(
		assignmentsTable.DispatchID.AS(
			"dispatch_id",
		),
		assignmentsTable.UnitID.AS("unit_id"),
		unitsTable.Job.AS("job"),
	).FROM(assignmentsTable.INNER_JOIN(unitsTable, unitsTable.ID.EQ(assignmentsTable.UnitID))).
		WHERE(condition).
		ORDER_BY(assignmentsTable.DispatchID.ASC(), assignmentsTable.UnitID.ASC()).
		LIMIT(maxExpiredDispatchAssignmentsPerRun + 1)

	var rows []*struct {
		DispatchID int64
		UnitID     int64
		Job        string
	}
	if err := stmt.QueryContext(ctx, s.db, &rows); err != nil {
		return 0, 0, 0, 0, 0, 0, false, err
	}
	rows, backlog := capWorkItems(rows, maxExpiredDispatchAssignmentsPerRun)
	type groupKey struct {
		job        string
		dispatchID int64
	}
	type group struct {
		key   groupKey
		units []int64
	}
	grouped := make(map[groupKey]*group)
	var groups []*group
	dispatchIDs, jobs := map[int64]struct{}{}, map[string]struct{}{}
	for _, row := range rows {
		key := groupKey{job: row.Job, dispatchID: row.DispatchID}
		g := grouped[key]
		if g == nil {
			g = &group{key: key}
			grouped[key] = g
			groups = append(groups, g)
		}
		g.units = append(g.units, row.UnitID)
		dispatchIDs[row.DispatchID] = struct{}{}
		jobs[row.Job] = struct{}{}
	}
	errs := multierr.Combine()
	deleted := 0
	archivedDeleted := 0
	attempted := make(map[groupKey]struct{}, len(groups))
	for _, g := range groups {
		if err := ctx.Err(); err != nil {
			errs = multierr.Append(errs, err)
			break
		}
		job, dispatchID, units := g.key.job, g.key.dispatchID, g.units
		liveDeleted, err := s.assignmentExpirationWriter.UpdateExpiredAssignments(
			ctx,
			new(job),
			dispatchID,
			units,
		)
		attempted[g.key] = struct{}{}
		if err != nil {
			if errors.Is(err, dispatchstore.ErrMissingDispatchProjection) {
				cleanupDeleted, cleanupErr := s.assignmentExpirationWriter.DeleteExpiredAssignments(
					ctx,
					dispatchID,
					units,
				)
				if cleanupErr != nil {
					errs = multierr.Append(errs, fmt.Errorf(
						"failed to delete expired assignments for archived dispatch %d. %w",
						dispatchID,
						cleanupErr,
					))
					continue
				}
				deleted += int(cleanupDeleted)
				archivedDeleted += int(cleanupDeleted)
				if cleanupDeleted > 0 {
					s.logger.Debug(
						"deleted expired assignments for archived dispatch",
						zap.Int64("dispatch_id", dispatchID),
						zap.Int("requested_assignments", len(units)),
						zap.Int64("deleted_assignments", cleanupDeleted),
					)
				}
				continue
			}
			errs = multierr.Append(errs, fmt.Errorf(
				"failed to update dispatch %d assignments. %w",
				dispatchID,
				err,
			))
			continue
		}
		deleted += liveDeleted
	}
	// On timeout, advance only through the contiguous prefix of attempted
	// groups; interrupted work is retried when the scan wraps around.
	if ctxErr := ctx.Err(); ctxErr != nil {
		if !errors.Is(errs, ctxErr) {
			errs = multierr.Append(errs, ctxErr)
		}
		for _, row := range rows {
			if _, ok := attempted[groupKey{job: row.Job, dispatchID: row.DispatchID}]; !ok {
				backlog = true
				break
			}
			*cursor = assignmentExpirationCursor{dispatchID: row.DispatchID, unitID: row.UnitID}
		}
	} else {
		*cursor = assignmentExpirationCursor{}
		if backlog {
			last := rows[len(rows)-1]
			*cursor = assignmentExpirationCursor{dispatchID: last.DispatchID, unitID: last.UnitID}
		}
	}
	return len(
			rows,
		), deleted, archivedDeleted, len(
			dispatchIDs,
		), len(
			jobs,
		), len(
			rows,
		), backlog, errs
}

func (s *Housekeeper) runDeleteOldDispatchesFromKV(
	ctx context.Context,
	data *cron.CronjobData,
) error {
	startedAt := time.Now()
	defer func() {
		s.metrics.ObserveHousekeeperDuration(
			"delete_old_dispatches_from_kv",
			time.Since(startedAt).Seconds(),
		)
	}()

	ctx, span := s.tracer.Start(ctx, "centrum.dispatch-old-delete-kv")
	defer span.End()

	dest := &cron.GenericCronData{Attributes: map[string]string{}}
	if err := data.Unmarshal(dest); err != nil {
		s.logger.Warn("failed to unmarshal delete old dispatches from kv cron data", zap.Error(err))
	}
	keysScanned, deleted, invalid, scanLimitReached, err := s.deleteOldDispatchesFromKV(ctx)
	if err != nil {
		s.logger.Error("failed to remove old dispatches from kv", zap.Error(err))
		return err
	}
	s.metrics.SetHousekeeperWork("delete_old_dispatches_from_kv", "keys_scanned", keysScanned)
	s.metrics.SetHousekeeperWork("delete_old_dispatches_from_kv", "deleted", deleted)
	s.metrics.SetHousekeeperWork("delete_old_dispatches_from_kv", "invalid", invalid)
	s.metrics.SetHousekeeperWork(
		"delete_old_dispatches_from_kv",
		"scan_limit_reached",
		boolToInt(scanLimitReached),
	)
	s.metrics.SetHousekeeperWork(
		"delete_old_dispatches_from_kv",
		"delete_limit_reached",
		boolToInt(deleted >= maxKVDispatchDeletesPerRun),
	)
	dest.SetAttribute(deleteOldDispatchesKVKeysScannedAttr, strconv.Itoa(keysScanned))
	dest.SetAttribute(deleteOldDispatchesKVDeletedAttr, strconv.Itoa(deleted))
	dest.SetAttribute(deleteOldDispatchesKVInvalidAttr, strconv.Itoa(invalid))
	setBacklogAttribute(dest, deleteOldDispatchesKVScanLimitAttr, scanLimitReached)
	if err := data.MarshalFrom(dest); err != nil {
		return fmt.Errorf(
			"failed to marshal updated delete old dispatches from kv cron data. %w",
			err,
		)
	}
	return nil
}

// deleteOldDispatchesFromKV starts each bounded scan from the beginning, so
// keys beyond the scan limit may be skipped repeatedly on busy systems.
func (s *Housekeeper) deleteOldDispatchesFromKV(ctx context.Context) (int, int, int, bool, error) {
	errs := multierr.Combine()
	keysScanned, deleted, invalid := 0, 0, 0

	listCtx, cancelList := context.WithCancel(ctx)
	defer cancelList()

	keyIter, err := s.dispatches.SpecStore().KV().ListKeysFiltered(listCtx, "spec.*")
	if err != nil {
		s.logger.Error("failed to list dispatches from KV", zap.Error(err))
		return 0, 0, 0, false, err
	}

	scanLimitReached := false
	keysCh := keyIter.Keys()
	for key := range keysCh {
		if keysScanned >= maxKVDispatchKeysScannedPerRun {
			scanLimitReached = true
			cancelList()
			for range keysCh {
			}
			break
		}
		keysScanned++
		if key == "" {
			continue
		}

		dispatchID, err := strconv.ParseInt(strings.TrimPrefix(key, "spec."), 10, 64)
		if err != nil {
			invalid++
			continue
		}
		dispatch, err := s.dispatches.Get(ctx, dispatchID)
		if err != nil {
			s.logger.Error("failed to get dispatch from KV", zap.String("key", key), zap.Error(err))
			if !errors.Is(err, jetstream.ErrKeyNotFound) {
				errs = multierr.Append(
					errs,
					fmt.Errorf("failed to load dispatch %d from KV: %w", dispatchID, err),
				)
				continue
			}
			if err := s.deleteStaleDispatchProjection(ctx, dispatchID); err != nil {
				errs = multierr.Append(
					errs,
					fmt.Errorf("failed to delete unavailable dispatch %d: %w", dispatchID, err),
				)
				continue
			}
			deleted++
			if deleted >= maxKVDispatchDeletesPerRun {
				cancelList()
				for range keysCh {
				}
				break
			}
			continue
		}

		if dispatchProjectionExpired(dispatch, time.Now()) {
			s.logger.Debug(
				"old dispatch deleted from kv",
				zap.Int64("dispatch_id", dispatch.GetId()),
			)
			if err := s.dispatches.Delete(ctx, dispatch.GetId(), false); err != nil {
				errs = multierr.Append(
					errs,
					fmt.Errorf("failed to delete dispatch from KV. %w", err),
				)
				continue
			}
			deleted++
			if deleted >= maxKVDispatchDeletesPerRun {
				cancelList()
				for range keysCh {
				}
				break
			}
		} else if err := s.dispatches.AuditJobMappings(ctx, dispatchID); err != nil {
			errs = multierr.Append(
				errs,
				fmt.Errorf("failed to repair dispatch %d job mappings: %w", dispatchID, err),
			)
		}
	}

	return keysScanned, deleted, invalid, scanLimitReached, errs
}

func dispatchProjectionExpired(dispatch *centrumdispatches.Dispatch, now time.Time) bool {
	if dispatch == nil {
		return false
	}
	if dispatch.GetCreatedAt() != nil &&
		now.Sub(dispatch.GetCreatedAt().AsTime()) >= dispatchstore.ProjectionTTL {
		return true
	}
	status := dispatch.GetStatus()
	return status != nil && status.GetCreatedAt() != nil &&
		centrumutils.IsStatusDispatchComplete(status.GetStatus()) &&
		now.Sub(status.GetCreatedAt().AsTime()) >= dispatchstore.CompletedTTL
}
