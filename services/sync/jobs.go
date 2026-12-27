package sync

import (
	"context"
	"regexp"
	"time"

	pbsync "github.com/fivenet-app/fivenet/v2026/gen/go/proto/services/sync"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var syncedJobNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func (s *Server) SendJobs(
	ctx context.Context,
	req *pbsync.SendJobsRequest,
) (*pbsync.SendDataResponse, error) {
	for _, job := range req.GetJobs() {
		if job == nil || !syncedJobNamePattern.MatchString(job.GetName()) {
			return nil, status.Error(
				codes.InvalidArgument,
				"job names must contain only letters, digits, underscores, and hyphens",
			)
		}
	}
	s.lastSyncedData.Store(time.Now().Unix())
	return s.store.SendJobs(ctx, req)
}
