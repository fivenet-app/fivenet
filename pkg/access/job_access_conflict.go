package access

import (
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// JobAccessConflictError reports conflicting grants after a deleted grade is repaired.
type JobAccessConflictError struct {
	Job   string
	Grade int32
}

func (e *JobAccessConflictError) Error() string {
	return fmt.Sprintf(
		"job %q grade %d has both blocked and allowed access after grade cleanup; remove or change one entry",
		e.Job,
		e.Grade,
	)
}

// PublicGRPCStatus exposes this actionable validation error to API clients.
func (e *JobAccessConflictError) PublicGRPCStatus() *status.Status {
	return status.New(codes.InvalidArgument, e.Error())
}
