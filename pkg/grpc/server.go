package grpc

import (
	"context"
	"fmt"
	"math"
	"time"

	"buf.build/go/protovalidate"
	"github.com/fivenet-app/fivenet/v2026/pkg/audit"
	"github.com/fivenet-app/fivenet/v2026/pkg/config"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc/auth"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc/errswrap"
	grpc_audit "github.com/fivenet-app/fivenet/v2026/pkg/grpc/interceptors/audit"
	grpc_auth "github.com/fivenet-app/fivenet/v2026/pkg/grpc/interceptors/auth"
	grpc_database "github.com/fivenet-app/fivenet/v2026/pkg/grpc/interceptors/database"
	grpc_permission "github.com/fivenet-app/fivenet/v2026/pkg/grpc/interceptors/permission"
	grpc_sanitizer "github.com/fivenet-app/fivenet/v2026/pkg/grpc/interceptors/sanitizer"
	"github.com/fivenet-app/fivenet/v2026/pkg/grpc/interceptors/tracing"
	"github.com/fivenet-app/fivenet/v2026/pkg/perms"
	"github.com/fivenet-app/fivenet/v2026/pkg/userinfo"
	grpcprom "github.com/grpc-ecosystem/go-grpc-middleware/providers/prometheus"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/logging"
	protovalidate_middleware "github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/protovalidate"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/recovery"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	otelmetric "go.opentelemetry.io/otel/metric"
	otelpropagation "go.opentelemetry.io/otel/propagation"
	tracesdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
	"go.uber.org/zap"
	"go.uber.org/zap/zapgrpc"
	"google.golang.org/grpc"
	oteltracing "google.golang.org/grpc/experimental/opentelemetry"
	"google.golang.org/grpc/grpclog"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/stats/opentelemetry"
)

// Setup metric for panic recoveries.
var panicsTotal = promauto.With(prometheus.DefaultRegisterer).
	NewCounter(prometheus.CounterOpts{
		Name: "grpc_req_panics_recovered_total",
		Help: "Total number of gRPC requests recovered from internal panic.",
	})

const gracefulStopTimeout = 5 * time.Second

func wrapLogger(log *zap.Logger) *zap.Logger {
	return log.Named("server.grpc")
}

var ServerModule = fx.Module("grpcserver",
	fx.Provide(
		NewServer,
	),
	fx.Decorate(wrapLogger),
)

type ServerParams struct {
	fx.In

	LC fx.Lifecycle

	Logger   *zap.Logger
	Config   *config.Config
	TP       *tracesdk.TracerProvider
	TokenMgr *auth.TokenMgr
	UserInfo userinfo.UserInfoRetriever
	Perms    perms.Permissions
	Audit    audit.IAuditer

	GRPCAuth *auth.GRPCAuth
	GRPCPerm *auth.GRPCPerm

	Services []Service `group:"grpcservices"`

	MeterProvider otelmetric.MeterProvider
}

type ServerResult struct {
	fx.Out

	Server *grpc.Server
}

func NewServer(p ServerParams) (ServerResult, error) {
	logger := p.Logger.Named("grpc")

	extraLogFields := func(ctx context.Context) logging.Fields {
		if span := trace.SpanContextFromContext(ctx); span.IsSampled() {
			return logging.Fields{"traceID", span.TraceID().String()}
		}
		return nil
	}

	// Setup metrics
	srvMetrics := grpcprom.NewServerMetrics(
		grpcprom.WithServerHandlingTimeHistogram(
			grpcprom.WithHistogramBuckets(
				[]float64{0.001, 0.01, 0.1, 0.3, 0.6, 1, 3, 6, 9, 20, 30, 60, 90, 120},
			),
		),
	)
	prometheus.MustRegister(srvMetrics)
	exemplarFromContext := func(ctx context.Context) prometheus.Labels {
		if span := trace.SpanContextFromContext(ctx); span.IsSampled() {
			return prometheus.Labels{"traceID": span.TraceID().String()}
		}
		return nil
	}

	// Create a Protovalidate Validator
	validator, err := protovalidate.New()
	if err != nil {
		return ServerResult{}, fmt.Errorf("failed to create protovalidate validator. %w", err)
	}

	// Configure W3C Trace Context Propagator for traces
	textMapPropagator := otelpropagation.TraceContext{}
	so := opentelemetry.ServerOption(opentelemetry.Options{
		MetricsOptions: opentelemetry.MetricsOptions{MeterProvider: p.MeterProvider},
		TraceOptions: oteltracing.TraceOptions{
			TracerProvider:    p.TP,
			TextMapPropagator: textMapPropagator,
		},
	})

	// Setup GRPC server with custom options interceptors, and tracing
	srv := grpc.NewServer(so,
		grpc.KeepaliveParams(keepalive.ServerParameters{
			MaxConnectionIdle:     0,
			MaxConnectionAge:      time.Duration(math.MaxInt64),
			MaxConnectionAgeGrace: time.Duration(math.MaxInt64),
			Time:                  60 * time.Minute,
			Timeout:               20 * time.Second,
		}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             15 * time.Second,
			PermitWithoutStream: false,
		}),
		grpc.MaxConcurrentStreams(1024),

		grpc.ChainUnaryInterceptor(
			srvMetrics.UnaryServerInterceptor(
				grpcprom.WithExemplarFromContext(exemplarFromContext),
			),
			logging.UnaryServerInterceptor(InterceptorLogger(logger),
				logging.WithFieldsFromContext(extraLogFields),
				logging.WithLogOnEvents(logging.StartCall, logging.FinishCall),
			),
			tracing.UnaryServerInterceptor(),
			grpc_auth.UnaryServerInterceptor(p.GRPCAuth.GRPCAuthFunc),
			grpc_permission.UnaryServerInterceptor(p.GRPCPerm.GRPCPermissionUnaryFunc),
			protovalidate_middleware.UnaryServerInterceptor(validator),
			grpc_sanitizer.UnaryServerInterceptor(),
			recovery.UnaryServerInterceptor(
				recovery.WithRecoveryHandler(grpcPanicRecoveryHandler(logger)),
			),
			grpc_audit.NewUnary(grpc_audit.Options{
				Logger:      p.Audit,
				RecordFirst: true,
			}),
			grpc_database.PaginationInterceptor(0),
		),
		grpc.ChainStreamInterceptor(
			srvMetrics.StreamServerInterceptor(
				grpcprom.WithExemplarFromContext(exemplarFromContext),
			),
			logging.StreamServerInterceptor(InterceptorLogger(logger),
				logging.WithFieldsFromContext(extraLogFields),
				logging.WithLogOnEvents(logging.StartCall, logging.FinishCall),
			),
			tracing.StreamServerInterceptor(),
			grpc_auth.StreamServerInterceptor(p.GRPCAuth.GRPCAuthFunc),
			grpc_permission.StreamServerInterceptor(p.GRPCPerm.GRPCPermissionStreamFunc),
			protovalidate_middleware.StreamServerInterceptor(validator),
			grpc_sanitizer.StreamServerInterceptor(),
			grpc_audit.NewStream(grpc_audit.Options{
				Logger:      p.Audit,
				RecordFirst: true,
			}),
			recovery.StreamServerInterceptor(
				recovery.WithRecoveryHandler(grpcPanicRecoveryHandler(logger)),
			),
		),
	)
	grpclog.SetLoggerV2(zapgrpc.NewLogger(logger))

	for _, service := range p.Services {
		if service == nil {
			continue
		}

		service.RegisterServer(srv)
	}

	p.LC.Append(fx.StopHook(func(ctx context.Context) error {
		return GracefulStop(ctx, srv, logger)
	}))

	return ServerResult{
		Server: srv,
	}, nil
}

// GracefulStop drains active RPCs for up to five seconds before force-stopping
// the server. It is safe to call again after the server has stopped.
func GracefulStop(ctx context.Context, srv *grpc.Server, logger *zap.Logger) error {
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.GracefulStop()
	}()

	timer := time.NewTimer(gracefulStopTimeout)
	defer timer.Stop()

	select {
	case <-done:
		return nil

	case <-timer.C:
		logger.Warn("grpc server couldn't stop gracefully in time. Doing force stop.")
		srv.Stop()
		<-done
		return nil

	case <-ctx.Done():
		srv.Stop()
		<-done
		return ctx.Err()
	}
}

func grpcPanicRecoveryHandler(logger *zap.Logger) recovery.RecoveryHandlerFunc {
	return func(pa any) error {
		panicsTotal.Inc()

		if e, ok := pa.(error); ok {
			logger.Error("recovered from panic", zap.Error(e))
			return errswrap.NewError(e, errswrap.ErrInternalServer)
		} else {
			logger.Error("recovered from panic", zap.Any("err", pa), zap.Stack("stacktrace"))
		}

		return errswrap.ErrInternalServer
	}
}

// InterceptorLogger adapts zap logger to interceptor logger.
func InterceptorLogger(l *zap.Logger) logging.Logger {
	return logging.LoggerFunc(
		func(ctx context.Context, lvl logging.Level, msg string, fields ...any) {
			f := make([]zap.Field, 0, len(fields)/2)
			i := logging.Fields(fields).Iterator()
			for i.Next() {
				k, v := i.At()

				// Fast path for common types
				switch v := v.(type) {
				case string:
					f = append(f, zap.String(k, v))
				case int:
					f = append(f, zap.Int(k, v))
				case int32:
					f = append(f, zap.Int32(k, v))
				case int64:
					f = append(f, zap.Int64(k, v))
				case uint64:
					f = append(f, zap.Uint64(k, v))
				case bool:
					f = append(f, zap.Bool(k, v))
				default:
					f = append(f, zap.Any(k, v))
				}
			}

			logger := l.WithOptions(zap.AddCallerSkip(1)).With(f...)

			switch lvl {
			case logging.LevelDebug:
				logger.Debug(msg)
			case logging.LevelInfo:
				logger.Info(msg)
			case logging.LevelWarn:
				logger.Warn(msg)
			case logging.LevelError:
				logger.Error(msg)
			default:
				panic(fmt.Sprintf("unknown level %v", lvl))
			}
		},
	)
}
