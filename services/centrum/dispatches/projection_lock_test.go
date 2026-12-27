package dispatches

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestProjectionLockRetainsWaitersAndCleansUp(t *testing.T) {
	t.Parallel()
	s := &DispatchDB{}
	release := s.lockProjection(42)
	acquired := make(chan func(), 1)
	go func() { acquired <- s.lockProjection(42) }()
	require.Eventually(t, func() bool {
		s.projectionLocksMu.Lock()
		defer s.projectionLocksMu.Unlock()
		return s.projectionLocks[42].refs == 2
	}, time.Second, time.Millisecond)
	release()
	var releaseWaiter func()
	select {
	case releaseWaiter = <-acquired:
	case <-time.After(time.Second):
		t.Fatal("waiter failed to acquire lock")
	}
	s.projectionLocksMu.Lock()
	require.Len(t, s.projectionLocks, 1)
	s.projectionLocksMu.Unlock()
	releaseWaiter()
	s.projectionLocksMu.Lock()
	defer s.projectionLocksMu.Unlock()
	require.Empty(t, s.projectionLocks)
}
