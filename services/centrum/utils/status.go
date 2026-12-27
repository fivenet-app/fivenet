package centrumutils

import (
	"time"

	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	"github.com/go-jet/jet/v2/mysql"
)

// AssignmentExpirationGrace gives acceptance and expiration the same cutoff.
const (
	AssignmentExpirationGraceSeconds = 2
	AssignmentExpirationGrace        = AssignmentExpirationGraceSeconds * time.Second
)

// DispatchStateStatus excludes assignment history events, which may be
// recorded without changing the dispatch's lifecycle state.
func DispatchStateStatus(status mysql.ColumnInteger) mysql.BoolExpression {
	return status.NOT_IN(
		mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_ASSIGNED)),
		mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_UNASSIGNED)),
		mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_ACCEPTED)),
		mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_DECLINED)),
	)
}

func IsStatusDispatchComplete(in centrumdispatches.StatusDispatch) bool {
	return in == centrumdispatches.StatusDispatch_STATUS_DISPATCH_ARCHIVED ||
		in == centrumdispatches.StatusDispatch_STATUS_DISPATCH_CANCELLED ||
		in == centrumdispatches.StatusDispatch_STATUS_DISPATCH_COMPLETED ||
		in == centrumdispatches.StatusDispatch_STATUS_DISPATCH_DELETED
}

func IsStatusDispatchUnassigned(in centrumdispatches.StatusDispatch) bool {
	return in == centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNSPECIFIED ||
		in == centrumdispatches.StatusDispatch_STATUS_DISPATCH_NEW ||
		in == centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNASSIGNED
}

// IsStatusDispatchOperational reports statuses that represent active work on
// a dispatch. Unit assignment response events must not regress these statuses
// when another unit joins or leaves an already active dispatch.
func IsStatusDispatchOperational(in centrumdispatches.StatusDispatch) bool {
	return in == centrumdispatches.StatusDispatch_STATUS_DISPATCH_EN_ROUTE ||
		in == centrumdispatches.StatusDispatch_STATUS_DISPATCH_ON_SCENE ||
		in == centrumdispatches.StatusDispatch_STATUS_DISPATCH_NEED_ASSISTANCE
}

func IsDispatchUnassigned(in *centrumdispatches.Dispatch) bool {
	if in == nil {
		return false
	}

	// Ignore dispatches with no status
	if in.GetStatus() == nil {
		return false
	}

	// Ignore completed dispatches
	if IsStatusDispatchComplete(in.GetStatus().GetStatus()) {
		return false
	}

	// Dispatch is "new" or unassgined, and no units assigned to it
	return (IsStatusDispatchUnassigned(in.GetStatus().GetStatus()) || in.GetStatus().GetStatus() == centrumdispatches.StatusDispatch_STATUS_DISPATCH_UNIT_DECLINED) &&
		len(in.GetUnits()) == 0
}
