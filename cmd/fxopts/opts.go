package fxopts

import (
	"context"
	"time"

	"github.com/fivenet-app/fivenet/v2026/pkg/croner"
	"github.com/fivenet-app/fivenet/v2026/pkg/demo"
	pkggrpc "github.com/fivenet-app/fivenet/v2026/pkg/grpc"
	"github.com/fivenet-app/fivenet/v2026/pkg/housekeeper"
	"github.com/fivenet-app/fivenet/v2026/pkg/server"
	"github.com/fivenet-app/fivenet/v2026/pkg/server/admin"
	"github.com/fivenet-app/fivenet/v2026/pkg/tracker/manager"
	pbcalendar "github.com/fivenet-app/fivenet/v2026/services/calendar"
	centrumbot "github.com/fivenet-app/fivenet/v2026/services/centrum/bot"
	centrumhousekeeper "github.com/fivenet-app/fivenet/v2026/services/centrum/housekeeper"
	pbcitizens "github.com/fivenet-app/fivenet/v2026/services/citizens"
	pbdocuments "github.com/fivenet-app/fivenet/v2026/services/documents"
	pbjobs "github.com/fivenet-app/fivenet/v2026/services/jobs"
	pbvehicles "github.com/fivenet-app/fivenet/v2026/services/vehicles"
	"go.uber.org/fx"
	"go.uber.org/zap"
	grpcgo "google.golang.org/grpc"
)

const DefaultStopTimeout = time.Minute

// Option groups for fx modules, to be reused across commands.

func FxServerOpts() []fx.Option {
	return []fx.Option{
		fx.Invoke(func(server.HTTPServer) {}),
		fx.Invoke(pbcalendar.StartPersonalReminderWorker),
		// The HTTP server owns gRPC's transport. This hook is registered after
		// the HTTP server's hook, so Fx runs it first during shutdown and active
		// gRPC streams cannot keep http.Server.Shutdown waiting.
		fx.Invoke(func(
			lc fx.Lifecycle,
			_ server.HTTPServer,
			srv *grpcgo.Server,
			readiness *admin.Readiness,
			logger *zap.Logger,
		) {
			lc.Append(fx.StopHook(func(ctx context.Context) error {
				readiness.SetReady(false)
				return pkggrpc.GracefulStop(ctx, srv, logger.Named("server.grpc.grpc"))
			}))
		}),
	}
}

// FxReadinessOpts marks commands without the main HTTP server as ready after
// their other lifecycle start hooks have completed.
func FxReadinessOpts() []fx.Option {
	return []fx.Option{
		fx.Invoke(func(lc fx.Lifecycle, readiness *admin.Readiness) {
			lc.Append(fx.StartHook(func(ctx context.Context) error {
				select {
				case <-time.After(3 * time.Second):
				case <-ctx.Done():
					return ctx.Err()
				}
				readiness.SetReady(true)
				return nil
			}))
			lc.Append(fx.StopHook(func(context.Context) error {
				readiness.SetReady(false)
				return nil
			}))
		}),
	}
}

func FxDemoOpts() []fx.Option {
	return []fx.Option{
		fx.Invoke(func(*demo.Demo) {}),
	}
}

func FxCronerOpts() []fx.Option {
	return []fx.Option{
		fx.Invoke(func(*croner.Scheduler) {}),
		fx.Invoke(func(*croner.Executor) {}),
	}
}

func FxHousekeeperOpts() []fx.Option {
	return []fx.Option{
		fx.Invoke(func(*housekeeper.Housekeeper) {}),
	}
}

func FxCentrumOpts() []fx.Option {
	return []fx.Option{
		fx.Invoke(func(*centrumbot.Manager) {}),
		fx.Invoke(func(*centrumhousekeeper.Housekeeper) {}),
	}
}

func FxTrackerOpts() []fx.Option {
	return []fx.Option{
		fx.Invoke(func(*manager.Manager) {}),
	}
}

func FxServiceHousekeeperOpts() []fx.Option {
	return []fx.Option{
		fx.Invoke(func(*pbcitizens.Housekeeper) {}),
		fx.Invoke(func(*pbjobs.Housekeeper) {}),
		fx.Invoke(func(*pbvehicles.Housekeeper) {}),
		fx.Invoke(func(*pbdocuments.Workflow) {}),
		fx.Invoke(func(*pbcalendar.BirthdaySyncer) {}),
	}
}
