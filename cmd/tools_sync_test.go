package cmd

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestSyncStatusRequestError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		contains string
	}{
		{
			name:     "http 404",
			err:      status.Error(codes.Unimplemented, "unexpected HTTP status code received from server: 404 (Not Found)"),
			contains: "sync API endpoint returned HTTP 404",
		},
		{
			name:     "http2 unavailable",
			err:      status.Error(codes.Unavailable, "server does not support HTTP/2"),
			contains: "does not support HTTP/2",
		},
		{
			name:     "other error",
			err:      errors.New("connection refused"),
			contains: "sync status request failed\nunderlying error: connection refused",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := syncStatusRequestError(tt.err)

			assert.ErrorContains(t, err, tt.contains)
			assert.ErrorContains(t, err, "\nunderlying error: ")
			assert.ErrorIs(t, err, tt.err)
		})
	}
}
