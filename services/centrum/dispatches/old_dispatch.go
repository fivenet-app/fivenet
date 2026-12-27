package dispatches

import (
	"context"
	"errors"

	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/timestamp"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	centrumutils "github.com/fivenet-app/fivenet/v2026/services/centrum/utils"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
	"github.com/nats-io/nats.go/jetstream"
)

const OldDispatchAssignmentGraceMinutes = 2

var ErrPendingDispatchAssignments = errors.New(
	"dispatch has pending assignments within the expiration grace period",
)

// CancelOldDispatch cancels only after pending offers have had two minutes to
// expire normally. The parent lock serializes the decision with acceptance.
func (s *DispatchDB) CancelOldDispatch(ctx context.Context, id int64, jobs []string) (bool, error) {
	unlock := s.lockProjection(id)
	defer unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	dispatches := table.FivenetCentrumDispatches.AS("dispatch")
	var dispatch centrumdispatches.Dispatch
	if err := dispatches.SELECT(dispatches.ID, dispatches.Attributes).FROM(dispatches).
		WHERE(dispatches.ID.EQ(mysql.Int64(id))).
		FOR(mysql.UPDATE()).QueryContext(ctx, tx, &dispatch); err != nil {
		if errors.Is(err, qrm.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	active, err := dispatchIsActive(ctx, tx, id)
	if err != nil || !active {
		return false, err
	}
	assignments := table.FivenetCentrumDispatchesAsgmts
	cutoff := mysql.CURRENT_TIMESTAMP().
		SUB(mysql.INTERVAL(OldDispatchAssignmentGraceMinutes, mysql.MINUTE))
	var pending struct {
		UnitID int64 `alias:"unit_id"`
	}
	err = assignments.SELECT(assignments.UnitID.AS("unit_id")).FROM(assignments).
		WHERE(mysql.AND(assignments.DispatchID.EQ(mysql.Int64(id)), assignments.ExpiresAt.IS_NOT_NULL(), assignments.ExpiresAt.GT(cutoff))).
		LIMIT(1).FOR(mysql.UPDATE()).QueryContext(ctx, tx, &pending)
	if err == nil {
		return false, ErrPendingDispatchAssignments
	}
	if !errors.Is(err, qrm.ErrNoRows) {
		return false, err
	}
	if _, err := assignments.DELETE().WHERE(mysql.AND(
		assignments.DispatchID.EQ(
			mysql.Int64(id),
		),
		assignments.ExpiresAt.IS_NOT_NULL(),
		assignments.ExpiresAt.LT_EQ(cutoff),
	)).ExecContext(ctx, tx); err != nil {
		return false, err
	}
	if dispatch.Attributes == nil {
		dispatch.Attributes = &centrumdispatches.DispatchAttributes{}
	}
	if dispatch.Attributes.Add(centrumdispatches.DispatchAttribute_DISPATCH_ATTRIBUTE_TOO_OLD) {
		if _, err := dispatches.UPDATE(dispatches.Attributes).SET(dispatch.Attributes).
			WHERE(dispatches.ID.EQ(mysql.Int64(id))).ExecContext(ctx, tx); err != nil {
			return false, err
		}
	}
	status, err := s.AddDispatchStatus(ctx, tx, &centrumdispatches.DispatchStatus{
		CreatedAt:  timestamp.Now(),
		DispatchId: id,
		Status:     centrumdispatches.StatusDispatch_STATUS_DISPATCH_CANCELLED,
	})
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	var sideEffectErr error
	if s.specStore != nil {
		if dispatch, err := s.Get(ctx, id); err == nil && dispatch != nil {
			if _, err := s.statusStore.PutIfChanged(
				ctx,
				centrumutils.IdKey(id),
				status,
			); err != nil {
				sideEffectErr = errors.Join(sideEffectErr, err)
			}
		} else if err != nil && !errors.Is(err, jetstream.ErrKeyNotFound) {
			sideEffectErr = errors.Join(sideEffectErr, err)
		}
	}
	if err := s.publishDispatchStatus(ctx, status, jobs); err != nil {
		sideEffectErr = errors.Join(sideEffectErr, err)
	}
	if s.specStore != nil {
		if err := s.deleteInKVLocked(ctx, id); err != nil {
			sideEffectErr = errors.Join(sideEffectErr, err)
		}
	}
	return true, sideEffectErr
}
