package dbsync

import (
	"context"
	"io"
	"testing"
	"time"

	pbsync "github.com/fivenet-app/fivenet/v2026/gen/go/proto/services/sync"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type recordingUsersSyncer struct {
	userIDs     []int32
	identifiers []string
}

func (s *recordingUsersSyncer) Sync(context.Context) (int64, int64, string, *time.Time, error) {
	return 0, 0, "", nil, nil
}

func (s *recordingUsersSyncer) SyncUser(_ context.Context, userID int32) error {
	s.userIDs = append(s.userIDs, userID)
	return nil
}

func (s *recordingUsersSyncer) SyncUserByIdentifier(_ context.Context, identifier string) error {
	s.identifiers = append(s.identifiers, identifier)
	return nil
}

func TestProcessUserSyncRequestProcessesIDsAndIdentifiers(t *testing.T) {
	t.Parallel()

	users := &recordingUsersSyncer{}
	syncer := &Sync{
		logger: zap.NewNop(),
		users:  users,
	}

	syncer.processUserSyncRequest(t.Context(), &pbsync.UserSyncRequest{
		UserIds:     []int32{42, 43},
		Identifiers: []string{"license:one", "license:two"},
	})

	require.Equal(t, []int32{42, 43}, users.userIDs)
	require.Equal(t, []string{"license:one", "license:two"}, users.identifiers)
}

// closedSyncStream simulates a stream whose receive side has terminated.
type closedSyncStream struct {
	grpc.ClientStream

	err error
}

func (s *closedSyncStream) Send(*pbsync.StreamRequest) error      { return io.EOF }
func (s *closedSyncStream) Recv() (*pbsync.StreamResponse, error) { return nil, s.err }

func TestStreamSessionExitsWhenReceiveEnds(t *testing.T) {
	t.Parallel()

	for _, recvErr := range []error{
		io.EOF,
		status.Error(codes.Unknown, "malformed header: missing HTTP content-type"),
		status.Error(codes.Unknown, "unexpected HTTP status code received from server: 524"),
	} {
		t.Run(recvErr.Error(), func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s := &Sync{logger: zap.NewNop()}
			done := make(chan error, 1)
			go func() {
				done <- s.runStreamSession(ctx, cancel, &closedSyncStream{err: recvErr}, time.Hour, func() *pbsync.StreamRequest { return &pbsync.StreamRequest{} })
			}()
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(time.Second):
				t.Fatal("stream session did not terminate after receive ended")
			}
		})
	}
}
