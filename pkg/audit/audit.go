package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"sync"
	"unicode/utf8"

	codegenaudit "github.com/fivenet-app/fivenet/v2026/gen/go/proto/codegen/audit"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/audit"
	"github.com/fivenet-app/fivenet/v2026/pkg/config"
	"github.com/fivenet-app/fivenet/v2026/pkg/dbutils"
	"github.com/fivenet-app/fivenet/v2026/pkg/housekeeper"
	"github.com/fivenet-app/fivenet/v2026/pkg/server/admin"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	"github.com/prometheus/client_golang/prometheus"
	tracesdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/fx"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

// tAudit is a reference to the audit log table in the database.
var tAudit = table.FivenetAuditLog

// Default values for audit system.
const (
	bufferSize  = 128
	workerCount = 4
)

// Module provides the fx module for audit logging.
var Module = fx.Module("audit",
	fx.Provide(
		New,
	),
	// Retention housekeeping must be registered even in worker-only processes.
	// Those processes execute cron jobs but do not necessarily construct the
	// audit writer itself.
	fx.Invoke(registerHousekeeping),
)

type auditMetrics struct {
	dropCount prometheus.Gauge
}

var (
	auditMetricsOnce sync.Once
	auditMetricsInst *auditMetrics
)

func getAuditMetrics() *auditMetrics {
	auditMetricsOnce.Do(func() {
		auditMetricsInst = &auditMetrics{
			dropCount: prometheus.NewGauge(prometheus.GaugeOpts{
				Namespace: admin.MetricsNamespace,
				Subsystem: "audit",
				Name:      "drop_count",
				Help:      "Number of audit entries dropped by the store (e.g., channel full).",
			}),
		}

		prometheus.MustRegister(auditMetricsInst.dropCount)
	})

	return auditMetricsInst
}

// FilterFn is a callback function type for filtering or modifying audit entries before logging.
type FilterFn func(in *audit.AuditEntry, data any)

// IAuditer defines the interface for logging audit entries.
type IAuditer interface {
	// Log records an audit entry with optional data.
	Log(in *audit.AuditEntry, data any)
}

// AuditStorer implements IAuditer and manages asynchronous audit log storage.
type AuditStorer struct {
	// logger is used for logging errors and information.
	logger *zap.Logger
	// tracer is used for tracing audit log operations.
	tracer trace.Tracer
	// db is the database connection for storing audit logs.
	db *sql.DB
	// input is the channel for incoming audit entries to be processed.
	input   chan *audit.AuditEntry
	metrics *auditMetrics
}

// Params contains dependencies for constructing an AuditStorer instance.
type Params struct {
	fx.In

	// LC is the application lifecycle for registering hooks.
	LC fx.Lifecycle

	// Logger is the logger instance for logging.
	Logger *zap.Logger
	// TP is the tracer provider for distributed tracing.
	TP *tracesdk.TracerProvider
	// DB is the database connection.
	DB *sql.DB
	// Config is the application configuration.
	Config *config.Config
}

// registerHousekeeping registers audit-log retention independently from the
// audit writer lifecycle. A dedicated worker runs the housekeeper cron handler
// without serving gRPC requests, so New is not guaranteed to be constructed
// there.
func registerHousekeeping(cfg *config.Config) {
	housekeeper.AddTable(&housekeeper.Table{
		Table:           tAudit,
		IDColumn:        tAudit.ID,
		DeletedAtColumn: tAudit.CreatedAt,

		MinDays: cfg.Audit.RetentionDays,
	})
}

// New creates a new AuditStorer and starts worker goroutines.
func New(p Params) IAuditer {
	ctxCancel, cancel := context.WithCancel(context.Background())

	a := &AuditStorer{
		logger:  p.Logger.Named("audit"),
		tracer:  p.TP.Tracer("audit"),
		db:      p.DB,
		input:   make(chan *audit.AuditEntry, bufferSize),
		metrics: getAuditMetrics(),
	}

	wg := sync.WaitGroup{}
	// Start worker goroutines for processing audit entries.
	p.LC.Append(fx.StartHook(func(ctxStartup context.Context) error {
		for range workerCount {
			wg.Go(func() { a.worker(ctxCancel) })
		}
		return nil
	}))
	// Stop workers and wait for completion on shutdown.
	p.LC.Append(fx.StopHook(func(_ context.Context) error {
		cancel()
		wg.Wait()
		close(a.input)
		return nil
	}))

	return a
}

// worker processes audit entries from the input channel and stores them in the database.
func (a *AuditStorer) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return

		case in := <-a.input:
			if in == nil {
				continue
			}

			if err := a.store(ctx, in); err != nil {
				a.logStoreFailure(in, err)
				continue
			}
		}
	}
}

func (a *AuditStorer) logStoreFailure(in *audit.AuditEntry, err error) {
	fields := []zap.Field{
		zap.String("service", in.GetService()),
		zap.String("method", in.GetMethod()),
		zap.Error(err),
	}
	if meta := in.GetMeta(); meta != nil {
		encoded, marshalErr := meta.Value()
		if marshalErr != nil {
			fields = append(fields, zap.NamedError("meta_marshal_error", marshalErr))
		} else if serialized, ok := encoded.(string); ok {
			// Serialization may vary slightly between calls, so this is an estimate.
			fields = append(
				fields,
				zap.Int("meta_json_chars_approx", utf8.RuneCountInString(serialized)),
			)
		}
	}
	a.logger.Error("failed to store audit log", fields...)
}

// Log records an audit entry, applies filter callbacks, serializes data, and queues it for storage.
func (a *AuditStorer) Log(in *audit.AuditEntry, data any) {
	if in == nil {
		return
	}

	// GLOBAL REDACTION: If payload is a protobuf message, redact fields with the custom option.
	if pm, ok := data.(proto.Message); ok {
		data = RedactProto(pm)
	}

	in.Data = a.toJson(data)

	// Prevent panic if channel is closed
	select {
	case a.input <- in:
		// sent successfully

	default:
		// channel full, drop or log warning
		a.logger.Warn("audit log channel full, dropping entry")

		a.metrics.dropCount.Inc()
	}
}

// store saves an audit entry to the database, extracting the service name and tracing the operation.
func (a *AuditStorer) store(ctx context.Context, in *audit.AuditEntry) error {
	if in == nil {
		return nil
	}

	ctx, span := a.tracer.Start(ctx, "audit-store")
	defer span.End()

	in.Service, _ = strings.CutPrefix(in.GetService(), "services.")

	stmt := tAudit.
		INSERT(
			tAudit.UserID,
			tAudit.UserJob,
			tAudit.AccountID,
			tAudit.TargetUserID,
			tAudit.TargetUserJob,
			tAudit.Service,
			tAudit.Method,
			tAudit.Action,
			tAudit.Result,
			tAudit.Meta,
			tAudit.Data,
		).
		VALUES(
			dbutils.Int32P(in.GetUserId()),
			dbutils.StringEmpty(in.GetUserJob()),
			dbutils.Int64P(in.GetAccountId()),
			dbutils.Int32P(in.GetTargetUserId()),
			dbutils.StringEmpty(in.GetTargetUserJob()),
			in.GetService(),
			in.GetMethod(),
			in.GetAction(),
			in.GetResult(),
			in.GetMeta(),
			in.GetData(),
		)

	if _, err := stmt.ExecContext(ctx, a.db); err != nil {
		return err
	}

	return nil
}

var (
	noDataMsg     = "{\"aud.msg\":\"No request data\"}"
	marshalErrMsg = "{\"aud.err\":\"Failed to marshal data\"}"
)

// toJson serializes the provided data to a JSON string pointer for storage in the audit log.
func (a *AuditStorer) toJson(data any) *string {
	if data == nil {
		return &noDataMsg
	}

	outB, err := json.Marshal(data)
	if err != nil {
		return &marshalErrMsg
	}
	out := string(outB)
	return &out
}

// RedactProto returns a redacted copy of msg (zeroing fields tagged with (codegen.audit.redacted)=true).
func RedactProto(msg proto.Message) proto.Message {
	if msg == nil {
		return nil
	}
	cp := proto.Clone(msg)
	redactMessage(cp.ProtoReflect())
	return cp
}

// isFieldRedacted checks the custom option (audit.annotations.redacted) on a field.
func isFieldRedacted(fd protoreflect.FieldDescriptor) bool {
	opts, ok := fd.Options().(*descriptorpb.FieldOptions)
	if !ok || opts == nil {
		return false
	}
	if !proto.HasExtension(opts, codegenaudit.E_Redacted) {
		return false
	}
	v, ok := proto.GetExtension(opts, codegenaudit.E_Redacted).(bool)
	return ok && v
}

func redactMessage(m protoreflect.Message) {
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		// Check if the field has the (codegen.audit.redacted) option set to true
		if isFieldRedacted(fd) {
			// Zero this field
			m.Clear(fd)
			return true
		}

		switch {
		case fd.IsList():
			l := m.Get(fd).List()
			if fd.Kind() == protoreflect.MessageKind {
				length := l.Len()
				for i := range length {
					redactMessage(l.Get(i).Message())
				}
			}

		case fd.IsMap():
			mv := fd.MapValue()
			if mv.Kind() == protoreflect.MessageKind {
				mp := m.Get(fd).Map()
				mp.Range(func(k protoreflect.MapKey, v protoreflect.Value) bool {
					redactMessage(v.Message())
					return true
				})
			}

		case fd.Kind() == protoreflect.MessageKind:
			redactMessage(m.Get(fd).Message())
		}

		return true
	})
}
