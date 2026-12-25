package dispatches

import (
	"context"
	"errors"
	"fmt"
	"time"

	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/nats-io/nats.go/jetstream"
)

var errProjectionRecoveryDependency = errors.New("dispatch projection recovery dependency missing")

// GetForLiveOperation repairs an unexpectedly missing active projection before
// a live mutation. Historical dispatches stay outside the live projection.
func (s *DispatchDB) GetForLiveOperation(ctx context.Context, id int64) (*centrumdispatches.Dispatch, error) {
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
		// A missing unit or index during repair is not proof that the dispatch
		// itself is absent. In particular, do not trigger SQL-only cancellation.
		if errors.Is(err, jetstream.ErrKeyNotFound) {
			return nil, fmt.Errorf("%w for dispatch %d: %v", errProjectionRecoveryDependency, id, err)
		}
		return nil, err
	}
	if !restored {
		return nil, jetstream.ErrKeyNotFound
	}
	dispatch, err = s.Get(ctx, id)
	if err == nil && dispatch == nil {
		return nil, jetstream.ErrKeyNotFound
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
	if dispatch.GetCreatedAt() == nil || !time.Now().Before(dispatch.GetCreatedAt().AsTime().Add(ProjectionTTL)) {
		return false, nil
	}
	dispatch.Units, err = s.loadDispatchAssignments(ctx, tx, id)
	if err != nil {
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

// publishRecoveredProjection keeps the spec absent until indexing succeeds.
func (s *DispatchDB) publishRecoveredProjection(ctx context.Context, dispatch *centrumdispatches.Dispatch) error {
	if err := s.UpdateDispatchLocation(dispatch); err != nil {
		return err
	}
	if err := s.syncComponentsWithActivity(ctx, dispatch, false); err != nil {
		s.RemoveDispatchLocation(dispatch.GetId())
		return err
	}
	return nil
}
