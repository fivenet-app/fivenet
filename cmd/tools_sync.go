//nolint:forbidigo // This is part of a CLI tool that uses `fmt.Println` for output
package cmd

import (
	"context"
	"crypto/tls"
	"fmt"
	"strings"

	"github.com/alecthomas/kong"
	pbsync "github.com/fivenet-app/fivenet/v2026/gen/go/proto/services/sync"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc/auth"
	"github.com/fivenet-app/fivenet/v2026/pkg/utils/protoutils"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
)

type ToolsSyncCmd struct {
	Status SyncStatusCmd `cmd:"" help:"Check sync status"`
}

type SyncStatusCmd struct {
	Host     string `help:"Host to sync with"`
	Port     int    `help:"Port to sync with"            default:"8080"`
	Insecure bool   `help:"Skip TLS verification"`
	APIToken string `help:"API token for authentication"`
}

func (c *SyncStatusCmd) Run(_ *kong.Context) error {
	gCli, err := c.createGRPCClient(c.Host, c.Port, c.Insecure, c.APIToken)
	if err != nil {
		return err
	}
	cli := pbsync.NewSyncServiceClient(gCli)

	ctx := context.Background()

	resp, err := cli.GetStatus(ctx, &pbsync.GetStatusRequest{})
	if err != nil {
		return syncStatusRequestError(err)
	}

	out, err := protoutils.MarshalToPrettyJSON(resp)
	if err != nil {
		return err
	}
	fmt.Println("Sync Status:\n", string(out))

	return nil
}

func syncStatusRequestError(err error) error {
	errMessage := err.Error()

	if strings.Contains(errMessage, "HTTP status code received from server: 404") {
		return fmt.Errorf(
			"sync status request failed: the sync API endpoint returned HTTP 404 (Not Found); the sync API may be disabled or the host/port points to a different service\nunderlying error: %w",
			err,
		)
	}

	if strings.Contains(strings.ToLower(errMessage), "http2") ||
		strings.Contains(errMessage, "HTTP/2") {
		return fmt.Errorf(
			"sync status request failed: the target does not support HTTP/2; gRPC requires HTTP/2, so configure the proxy or load balancer to accept and forward HTTP/2 (gRPC) traffic\nunderlying error: %w",
			err,
		)
	}

	return fmt.Errorf("sync status request failed\nunderlying error: %w", err)
}

func (s *SyncStatusCmd) createGRPCClient(
	host string,
	port int,
	skipTlsVerify bool,
	apiToken string,
) (*grpc.ClientConn, error) {
	// Create GRPC client for sync if destination is given
	transportCreds := insecure.NewCredentials()
	if !skipTlsVerify {
		transportCreds = credentials.NewTLS(&tls.Config{
			MinVersion: tls.VersionTLS13,
			ClientAuth: tls.NoClientCert,
		})
	}

	cli, err := grpc.NewClient(fmt.Sprintf("%s:%d", host, port),
		grpc.WithTransportCredentials(transportCreds),
		// Require transport security for release mode
		grpc.WithPerRPCCredentials(auth.NewClientTokenAuth(apiToken, !skipTlsVerify)),
	)
	if err != nil {
		return nil, err
	}

	return cli, nil
}
