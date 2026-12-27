package housekeeper

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	"github.com/fivenet-app/fivenet/v2026/services/centrum/dispatches"
	centrumutils "github.com/fivenet-app/fivenet/v2026/services/centrum/utils"
	"github.com/nats-io/nats.go/jetstream"
	"go.uber.org/zap"
)

// dispatchAssignmentExpirationWatcher reacts only to MaxAge purge markers.
// Explicit Delete calls cancel a timer and must not be mistaken for expiry.
func (s *Housekeeper) dispatchAssignmentExpirationWatcher(ctx context.Context) error {
	watch, err := s.assignmentExpirationSource.IdleStore().Watch(ctx, "assignment.*.*")
	if err != nil {
		return err
	}
	defer watch.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case event, ok := <-watch.Updates():
			if !ok {
				return watcherUpdatesClosedError(ctx)
			}
			if event == nil || event.Operation() != jetstream.KeyValuePurge {
				continue
			}

			parts := strings.Split(event.Key(), ".")
			if len(parts) != 3 {
				s.logger.Warn(
					"received invalid dispatch assignment timer key",
					zap.String("key", event.Key()),
				)
				continue
			}
			dispatchID, dispatchErr := strconv.ParseInt(parts[1], 10, 64)
			unitID, unitErr := strconv.ParseInt(parts[2], 10, 64)
			if dispatchErr != nil || unitErr != nil || dispatchID <= 0 || unitID <= 0 {
				s.logger.Warn(
					"received invalid dispatch assignment timer key",
					zap.String("key", event.Key()),
					zap.Error(errors.Join(dispatchErr, unitErr)),
				)
				continue
			}

			// The timer is only a wake-up signal. Re-read the authoritative
			// projection so an acceptance, reassignment, or cancellation that
			// raced the expiry marker is never removed.
			dispatch, err := s.assignmentExpirationSource.Get(ctx, dispatchID)
			if err != nil || dispatch == nil {
				continue
			}
			assignment := slices.IndexFunc(
				dispatch.GetUnits(),
				func(assignment *centrumdispatches.DispatchAssignment) bool {
					return assignment.GetUnitId() == unitID
				},
			)
			if assignment < 0 || dispatch.GetUnits()[assignment].GetExpiresAt() == nil ||
				dispatch.GetUnits()[assignment].GetExpiresAt().
					AsTime().
					After(time.Now().Add(-centrumutils.AssignmentExpirationGrace)) {
				continue
			}

			if _, err := s.assignmentExpirationSource.UpdateExpiredAssignments(
				ctx,
				nil,
				dispatchID,
				[]int64{unitID},
			); err != nil {
				s.logger.Error(
					"failed to remove expired dispatch assignment",
					zap.Int64("dispatch_id", dispatchID),
					zap.Int64("unit_id", unitID),
					zap.Error(err),
				)
				s.metrics.IncHousekeeperEvent("dispatch_assignment_expiration", "failed")
				continue
			}
			s.metrics.IncHousekeeperEvent("dispatch_assignment_expiration", "expired")
		}
	}
}

func (s *Housekeeper) idleWatcher(ctx context.Context) error {
	return s.watchIdle(ctx, s.dispatches.IdleStore())
}

func (s *Housekeeper) watchIdle(ctx context.Context, idleStore jetstream.KeyValue) error {
	watch, err := idleStore.Watch(ctx, "idle.*")
	if err != nil {
		return err
	}
	defer watch.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case e, ok := <-watch.Updates():
			if !ok {
				return watcherUpdatesClosedError(ctx)
			}
			// Ignore nil event
			if e == nil {
				continue
			}
			if e.Operation() != jetstream.KeyValuePurge {
				continue
			}
			if err := s.handleIdleExpiration(ctx, idleStore, e.Key()); err != nil {
				s.logger.Error(
					"failed to handle idle dispatch",
					zap.String("key", e.Key()),
					zap.Error(err),
				)
			}
		}
	}
}

// Retry markers use the existing idle.* watcher but never replace the normal
// idle timer. A fresh idle timer means activity has resumed since the marker.
func (s *Housekeeper) handleIdleExpiration(
	ctx context.Context,
	idleStore jetstream.KeyValue,
	key string,
) error {
	idStr := strings.TrimPrefix(key, "idle.")
	idStr = strings.TrimPrefix(idStr, "retry-")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("invalid idle dispatch key %q", key)
	}
	if _, err := idleStore.Get(ctx, fmt.Sprintf("idle.%d", id)); err == nil {
		return nil
	} else if !errors.Is(err, jetstream.ErrKeyNotFound) {
		return err
	}
	dsp, err := s.dispatchLifecycle.Get(ctx, id)
	if errors.Is(err, jetstream.ErrKeyNotFound) || (err == nil && dsp == nil) {
		return nil
	}
	if err != nil {
		return err
	}
	if centrumutils.IsStatusDispatchComplete(dsp.GetStatus().GetStatus()) {
		return nil
	}
	_, err = s.dispatchLifecycle.CancelOldDispatch(ctx, id, dsp.GetJobs().GetJobStrings())
	if !errors.Is(err, dispatches.ErrPendingDispatchAssignments) {
		return err
	}
	_, err = idleStore.Create(ctx, fmt.Sprintf("idle.retry-%d", id), nil,
		jetstream.KeyTTL(time.Duration(dispatches.OldDispatchAssignmentGraceMinutes)*time.Minute))
	if errors.Is(err, jetstream.ErrKeyExists) {
		return nil
	}
	return err
}

func (s *Housekeeper) dispatchCleanupWatcher(ctx context.Context) error {
	return s.watchDispatchCleanup(ctx, s.dispatches.IdleStore())
}

func (s *Housekeeper) watchDispatchCleanup(
	ctx context.Context,
	idleStore jetstream.KeyValue,
) error {
	watch, err := idleStore.Watch(ctx, "cleanup.*")
	if err != nil {
		return err
	}
	defer watch.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case e, ok := <-watch.Updates():
			if !ok {
				return watcherUpdatesClosedError(ctx)
			}
			// A regular Delete cancels the timer when a completed dispatch becomes
			// active again. KeyTTL expiry emits a Purge marker, which is the only
			// operation that must remove the completed projection.
			if e == nil || e.Operation() != jetstream.KeyValuePurge {
				continue
			}

			id, err := strconv.ParseInt(strings.TrimPrefix(e.Key(), "cleanup."), 10, 64)
			if err != nil || id <= 0 {
				s.logger.Warn(
					"received invalid dispatch cleanup timer key",
					zap.String("key", e.Key()),
					zap.Error(err),
				)
				continue
			}

			dsp, err := s.dispatchLifecycle.Get(ctx, id)
			if err != nil || dsp == nil ||
				!centrumutils.IsStatusDispatchComplete(dsp.GetStatus().GetStatus()) {
				continue
			}

			if err := s.dispatchLifecycle.Delete(ctx, id, false); err != nil {
				s.logger.Error(
					"failed to delete completed dispatch",
					zap.Int64("dispatch_id", id),
					zap.Error(err),
				)
				s.metrics.IncHousekeeperEvent("dispatch_cleanup", "failed")
			} else {
				s.metrics.IncHousekeeperEvent("dispatch_cleanup", "deleted")
			}
		}
	}
}

func (s *Housekeeper) projectionCleanupWatcher(ctx context.Context) error {
	watch, err := s.dispatches.IdleStore().Watch(ctx, "projection.*")
	if err != nil {
		return err
	}
	defer watch.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case e, ok := <-watch.Updates():
			if !ok {
				return watcherUpdatesClosedError(ctx)
			}
			if e == nil ||
				(e.Operation() != jetstream.KeyValueDelete && e.Operation() != jetstream.KeyValuePurge) {
				continue
			}

			id, err := strconv.ParseInt(strings.TrimPrefix(e.Key(), "projection."), 10, 64)
			if err != nil || id <= 0 {
				s.logger.Warn(
					"received invalid dispatch projection cleanup key",
					zap.String("key", e.Key()),
					zap.Error(err),
				)
				continue
			}

			s.handleProjectionCleanup(ctx, id)
		}
	}
}

func (s *Housekeeper) handleProjectionCleanup(ctx context.Context, id int64) {
	dsp, err := s.dispatchLifecycle.Get(ctx, id)
	if err != nil || dsp == nil {
		return
	}

	if dsp.GetCreatedAt() != nil &&
		time.Until(dsp.GetCreatedAt().AsTime().Add(dispatches.ProjectionTTL)) > 0 {
		if err := s.dispatchLifecycle.ScheduleProjectionCleanup(
			ctx,
			id,
			dsp.GetCreatedAt(),
		); err != nil {
			s.logger.Error(
				"failed to reschedule dispatch projection cleanup",
				zap.Int64("dispatch_id", id),
				zap.Error(err),
			)
		}
		return
	}

	if err := s.dispatchLifecycle.Delete(ctx, id, false); err != nil {
		s.logger.Error(
			"failed to delete expired dispatch projection",
			zap.Int64("dispatch_id", id),
			zap.Error(err),
		)
		s.metrics.IncHousekeeperEvent("projection_cleanup", "failed")
	} else {
		s.metrics.IncHousekeeperEvent("projection_cleanup", "deleted")
	}
}
