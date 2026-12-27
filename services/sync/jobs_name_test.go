package sync

import (
	"testing"

	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/jobs"
	pbsync "github.com/fivenet-app/fivenet/v2026/gen/go/proto/services/sync"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestSendJobsRejectsInvalidNames(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "police.eu", "police=eu", "police/eu", "police eu"} {
		_, err := (&Server{}).SendJobs(
			t.Context(),
			&pbsync.SendJobsRequest{Jobs: []*jobs.Job{{Name: name}}},
		)
		require.Equal(t, codes.InvalidArgument, status.Code(err), name)
	}
	for _, name := range []string{"Police", "police_2", "ems-1"} {
		require.True(t, syncedJobNamePattern.MatchString(name), name)
	}
}
