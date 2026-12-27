package dispatches

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/common"
	jobscolleagues "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/jobs/colleagues"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/timestamp"
	"github.com/fivenet-app/fivenet/v2026/pkg/config"
	"github.com/fivenet-app/fivenet/v2026/pkg/config/appconfig"
	"github.com/fivenet-app/fivenet/v2026/pkg/coords"
	"github.com/fivenet-app/fivenet/v2026/pkg/coords/postals"
	"github.com/fivenet-app/fivenet/v2026/pkg/events"
	"github.com/fivenet-app/fivenet/v2026/pkg/mstlystcdata"
	"github.com/fivenet-app/fivenet/v2026/pkg/nats/store"
	"github.com/fivenet-app/fivenet/v2026/pkg/server/admin"
	"github.com/fivenet-app/fivenet/v2026/pkg/tracker"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	errorscentrum "github.com/fivenet-app/fivenet/v2026/services/centrum/errors"
	"github.com/fivenet-app/fivenet/v2026/services/centrum/settings"
	"github.com/fivenet-app/fivenet/v2026/services/centrum/units"
	centrumutils "github.com/fivenet-app/fivenet/v2026/services/centrum/utils"
	citizenshydrator "github.com/fivenet-app/fivenet/v2026/stores/citizens/hydrator"
	colleagueshydrator "github.com/fivenet-app/fivenet/v2026/stores/jobs/colleagues/hydrator"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/fx"
	"go.uber.org/zap"
)

type dispatchMetrics struct {
	lastID *prometheus.GaugeVec
}

var (
	dispatchMetricsOnce sync.Once
	dispatchMetricsInst *dispatchMetrics
)

func getDispatchMetrics() *dispatchMetrics {
	dispatchMetricsOnce.Do(func() {
		dispatchMetricsInst = &dispatchMetrics{
			lastID: prometheus.NewGaugeVec(prometheus.GaugeOpts{
				Namespace: admin.MetricsNamespace,
				Subsystem: "centrum",
				Name:      "dispatch_last_id",
				Help:      "Last dispatch ID.",
			}, []string{admin.MetricsJobNameLabel}),
		}

		prometheus.MustRegister(dispatchMetricsInst.lastID)
	})

	return dispatchMetricsInst
}

type DispatchDB struct {
	logger *zap.Logger

	db       *sql.DB
	js       *events.JSWrapper
	enricher mstlystcdata.IEnricher
	tracker  tracker.ITracker
	postals  postals.Postals
	appCfg   appconfig.IConfig

	colleagueshydrator colleagueshydrator.IHydrator
	hydrator           citizenshydrator.IHydrator

	settings *settings.SettingsDB
	units    *units.UnitDB

	dispatchLocationsMutex  *sync.Mutex
	dispatchLocations       map[string]*coords.Coords[*centrumdispatches.Dispatch]
	dispatchLocationEntries map[int64]map[string]*centrumdispatches.Dispatch
	projectionLocksMu       sync.Mutex
	projectionLocks         map[int64]*projectionLock

	specStore        *store.Store[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec]
	assignmentsStore *store.Store[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments]
	statusStore      *store.Store[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus]
	jobMapping       *store.Store[common.IDMapping, *common.IDMapping]
	idleKV           jetstream.KeyValue
	metrics          *dispatchMetrics
}

type Params struct {
	fx.In

	LC fx.Lifecycle

	Logger    *zap.Logger
	JS        *events.JSWrapper
	DB        *sql.DB
	Cfg       *config.Config
	Enricher  mstlystcdata.IEnricher
	Tracker   tracker.ITracker
	Postals   postals.Postals
	AppConfig appconfig.IConfig

	Colleagueshydrator colleagueshydrator.IHydrator
	Hydrator           citizenshydrator.IHydrator

	Settings *settings.SettingsDB
	Units    *units.UnitDB
}

func New(p Params) *DispatchDB {
	ctxCancel, cancel := context.WithCancel(context.Background())

	logger := p.Logger.Named("centrum.dispatches")
	d := &DispatchDB{
		logger:   logger,
		db:       p.DB,
		js:       p.JS,
		enricher: p.Enricher,
		tracker:  p.Tracker,
		postals:  p.Postals,
		appCfg:   p.AppConfig,

		colleagueshydrator: p.Colleagueshydrator,
		hydrator:           p.Hydrator,

		settings: p.Settings,
		units:    p.Units,

		dispatchLocationsMutex:  &sync.Mutex{},
		dispatchLocations:       map[string]*coords.Coords[*centrumdispatches.Dispatch]{},
		dispatchLocationEntries: map[int64]map[string]*centrumdispatches.Dispatch{},
		projectionLocks:         make(map[int64]*projectionLock),
		metrics:                 getDispatchMetrics(),
	}

	p.LC.Append(fx.StartHook(func(ctxStartup context.Context) error {
		idleKV, err := d.js.CreateOrUpdateKeyValue(ctxStartup, jetstream.KeyValueConfig{
			Bucket:         "centrum_dispatches_idle",
			Description:    "Timer keys for dispatch inactivity, cleanup, projections, and assignments",
			Storage:        jetstream.MemoryStorage,
			History:        1,
			MaxBytes:       0,
			TTL:            IdleKVTTL,
			LimitMarkerTTL: InactiveLimitMarkerTTL,
		})
		if err != nil {
			return fmt.Errorf("failed to create kv for idle dispatches. %w", err)
		}
		d.idleKV = idleKV

		jobSt, err := store.New[common.IDMapping, *common.IDMapping](
			ctxCancel,
			logger,
			p.JS,
			"centrum_dispatches",
			store.WithKVPrefix[common.IDMapping, *common.IDMapping](dispatchJobPrefix),
			store.WithLocks[common.IDMapping, *common.IDMapping](nil),
			store.WithKVConfig[common.IDMapping, *common.IDMapping](
				jetstream.KeyValueConfig{
					TTL:            DispatchKVTTL,
					LimitMarkerTTL: DispatchKVTTL,
				},
			),
			store.WithPurgeMarkerTTL[common.IDMapping, *common.IDMapping](DispatchPurgeMarkerTTL),
		)
		if err != nil {
			return err
		}

		if err := jobSt.Start(ctxCancel, true); err != nil {
			return err
		}
		d.jobMapping = jobSt
		componentConfig := func() jetstream.KeyValueConfig {
			return jetstream.KeyValueConfig{TTL: DispatchKVTTL, LimitMarkerTTL: DispatchKVTTL}
		}
		specSt, err := store.New[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](
			ctxCancel,
			logger,
			p.JS,
			"centrum_dispatches",
			store.WithKVPrefix[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](
				dispatchSpecPrefix,
			),
			store.WithKVConfig[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](
				componentConfig(),
			),
			store.WithPurgeMarkerTTL[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](
				DispatchPurgeMarkerTTL,
			),
		)
		if err != nil {
			return err
		}
		assignmentsSt, err := store.New[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments](
			ctxCancel,
			logger,
			p.JS,
			"centrum_dispatches",
			store.WithKVPrefix[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments](
				"assignments",
			),
			store.WithKVConfig[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments](
				componentConfig(),
			),
			store.WithPurgeMarkerTTL[centrumdispatches.DispatchAssignments, *centrumdispatches.DispatchAssignments](
				DispatchPurgeMarkerTTL,
			),
		)
		if err != nil {
			return err
		}
		statusSt, err := store.New[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](
			ctxCancel,
			logger,
			p.JS,
			"centrum_dispatches",
			store.WithKVPrefix[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](
				"status",
			),
			store.WithKVConfig[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](
				componentConfig(),
			),
			store.WithPurgeMarkerTTL[centrumdispatches.DispatchStatus, *centrumdispatches.DispatchStatus](
				DispatchPurgeMarkerTTL,
			),
		)
		if err != nil {
			return err
		}
		for _, component := range []interface {
			Start(context.Context, bool) error
		}{specSt, assignmentsSt, statusSt} {
			if err := component.Start(ctxCancel, true); err != nil {
				return err
			}
		}
		d.specStore, d.assignmentsStore, d.statusStore = specSt, assignmentsSt, statusSt

		return nil
	}))

	p.LC.Append(fx.StopHook(func(_ context.Context) error {
		cancel()

		return nil
	}))

	return d
}

// LoadFromDB loads up to the 200 newest nonterminal dispatches. Dispatches
// beyond that limit are not restored by this startup pass.
//
// The SQL snapshots are not locked through publication, so concurrent edits or
// deletion during startup can race with restoration and be overwritten or
// republished.
func (s *DispatchDB) LoadFromDB(ctx context.Context, cond mysql.BoolExpression) (int, error) {
	if cond == nil {
		if err := s.removeOrphanedProjections(ctx); err != nil {
			return 0, err
		}
	}

	dsps, err := s.loadDispatchSnapshots(ctx, s.db, cond, 200, false)
	if err != nil {
		return 0, err
	}

	if len(dsps) == 0 {
		return 0, nil
	}

	for i := range dsps {
		dsp := dsps[i]
		// A healthy live projection is authoritative. Replaying a SQL history
		// snapshot here can overwrite a newer operational status or refresh its
		// idle timer merely because another server started.
		complete, err := s.hasCompleteProjection(ctx, dsp.GetId())
		if err != nil {
			return 0, err
		}
		if complete {
			if err := s.EnsureJobMappings(ctx, dsp.GetId()); err != nil {
				s.logger.Warn(
					"failed to repair dispatch job mappings at startup",
					zap.Int64("dispatch_id", dsp.GetId()),
					zap.Error(err),
				)
			}
			// Recreate a lost hard-limit timer without extending its deadline.
			if err := s.ScheduleProjectionCleanup(
				ctx,
				dsp.GetId(),
				dsp.GetCreatedAt(),
			); err != nil {
				return 0, err
			}
			continue
		}
		if dsp.GetCreatedAt() == nil ||
			!time.Now().Before(dsp.GetCreatedAt().AsTime().Add(ProjectionTTL)) {
			continue
		}
		dsp.Units, err = s.LoadDispatchAssignments(ctx, dsp.GetId())
		if err != nil {
			return 0, err
		}
		if err := restoreOperationalStatus(ctx, s.db, dsp); err != nil {
			return 0, err
		}

		if dsp.Postal == nil {
			if postal, ok := s.postals.Closest(dsp.GetX(), dsp.GetY()); postal != nil &&
				ok {
				dsp.Postal = postal.Code
			}
		}

		// Ensure dispatch has a status
		if dsp.GetStatus() == nil {
			dsp.Status, err = s.AddDispatchStatus(ctx, s.db, &centrumdispatches.DispatchStatus{
				CreatedAt:  timestamp.Now(),
				DispatchId: dsp.GetId(),
				Status:     centrumdispatches.StatusDispatch_STATUS_DISPATCH_NEW,
				Postal:     dsp.Postal,
				X:          &dsp.X,
				Y:          &dsp.Y,
			})
			if err != nil {
				return 0, fmt.Errorf(
					"failed to add dispatch (id: %d) status. %w",
					dsp.GetId(),
					err,
				)
			}
		}

		if err := s.hydrateSnapshotCreators(
			ctx,
			s.db,
			[]*centrumdispatches.Dispatch{dsp},
		); err != nil {
			return 0, err
		}
		if dsp.GetAnon() {
			dsp.ClearCreator()
		}
		s.EnrichJobLabels(dsp)
		if err := s.ScheduleProjectionCleanup(ctx, dsp.GetId(), dsp.GetCreatedAt()); err != nil {
			return 0, err
		}

		// Update dispatch in db and in kv
		if _, err := s.Update(ctx, nil, dsp); err != nil {
			return 0, err
		}
		if err := s.syncComponents(ctx, dsp); err != nil {
			return 0, err
		}

		if err := s.UpdateDispatchLocation(dsp); err != nil {
			return 0, err
		}
	}

	return len(dsps), nil
}

func (s *DispatchDB) hasCompleteProjection(ctx context.Context, id int64) (bool, error) {
	key := centrumutils.IdKey(id)
	spec, err := s.specStore.GetOrLoad(ctx, key)
	if errors.Is(err, jetstream.ErrKeyNotFound) || (err == nil && spec == nil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	assignments, err := s.assignmentsStore.GetOrLoad(ctx, key)
	if errors.Is(err, jetstream.ErrKeyNotFound) || (err == nil && assignments == nil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	status, err := s.statusStore.GetOrLoad(ctx, key)
	if errors.Is(err, jetstream.ErrKeyNotFound) || (err == nil && status == nil) {
		return false, nil
	}
	return err == nil, err
}

// hydrateSnapshotCreators applies the same creator privacy rules to startup and recovery snapshots.
func (s *DispatchDB) hydrateSnapshotCreators(
	ctx context.Context,
	db qrm.DB,
	dsps []*centrumdispatches.Dispatch,
) error {
	creatorTargets := make([]citizenshydrator.BasicTarget, 0, len(dsps))
	for _, dsp := range dsps {
		if dsp.GetCreatorId() > 0 {
			creatorTargets = append(
				creatorTargets,
				citizenshydrator.BasicTarget{UserID: dsp.GetCreatorId(), Set: dsp.SetCreator},
			)
		}
	}
	if len(creatorTargets) == 0 {
		return nil
	}
	if err := s.hydrator.HydrateBasicTargetsSafeFunc(nil)(ctx, db, creatorTargets); err != nil {
		return err
	}
	publicJobs := s.appCfg.Get().JobInfo.GetPublicJobs()
	for _, dsp := range dsps {
		if dsp.GetCreator() == nil {
			continue
		}
		if !slices.Contains(publicJobs, dsp.GetCreator().GetJob()) {
			dsp.Creator.Job = ""
		}
		dsp.Creator.JobGrade = 0
	}
	return nil
}

// loadDispatchSnapshots reads nonterminal dispatches and their latest status
// without changing either store. Callers must use the "dispatch" table alias
// in cond; repair requests a locking read to serialize with SQL writers.
func (s *DispatchDB) loadDispatchSnapshots(
	ctx context.Context,
	db qrm.Queryable,
	cond mysql.BoolExpression,
	limit int64,
	lock bool,
) ([]*centrumdispatches.Dispatch, error) {
	tDispatch := table.FivenetCentrumDispatches.AS("dispatch")
	tDispatchStatus := table.FivenetCentrumDispatchesStatus.AS("dispatch_status")
	lastStatus := table.FivenetCentrumDispatchesStatus.AS("dispatchstatus")
	stateStatus := table.FivenetCentrumDispatchesStatus.AS("dispatch_state")
	lastState := table.FivenetCentrumDispatchesStatus.AS("last_dispatch_state")
	lastStateID := lastState.SELECT(mysql.MAX(lastState.ID)).FROM(lastState).WHERE(
		lastState.DispatchID.EQ(tDispatch.ID).
			AND(centrumutils.DispatchStateStatus(lastState.Status)),
	)
	lastStatusID := lastStatus.SELECT(mysql.MAX(lastStatus.ID)).
		FROM(lastStatus).
		WHERE(lastStatus.DispatchID.EQ(tDispatch.ID))
	condition := tDispatchStatus.ID.IS_NULL().
		OR(tDispatchStatus.ID.EQ(mysql.IntExp(lastStatusID))).
		AND(
			stateStatus.ID.IS_NULL().OR(stateStatus.Status.NOT_IN(
				mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_ARCHIVED)),
				mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_CANCELLED)),
				mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_COMPLETED)),
				mysql.Int32(int32(centrumdispatches.StatusDispatch_STATUS_DISPATCH_DELETED)),
			)),
		)

	if cond != nil {
		condition = condition.AND(cond)
	}

	stmt := tDispatch.
		SELECT(
			tDispatch.ID,
			tDispatch.CreatedAt,
			tDispatch.UpdatedAt,
			tDispatch.Jobs,
			tDispatch.Message,
			tDispatch.Description,
			tDispatch.Attributes,
			tDispatch.References,
			tDispatch.X,
			tDispatch.Y,
			tDispatch.Postal,
			tDispatch.Anon,
			tDispatch.CreatorID,
			tDispatchStatus.ID,
			tDispatchStatus.CreatedAt,
			tDispatchStatus.DispatchID,
			tDispatchStatus.UnitID,
			tDispatchStatus.Status,
			tDispatchStatus.Reason,
			tDispatchStatus.Code,
			tDispatchStatus.UserID,
			tDispatchStatus.X,
			tDispatchStatus.Y,
			tDispatchStatus.Postal,
			tDispatchStatus.CreatorJob,
		).
		FROM(
			tDispatch.
				LEFT_JOIN(tDispatchStatus,
					tDispatchStatus.DispatchID.EQ(tDispatch.ID),
				).LEFT_JOIN(stateStatus, stateStatus.ID.EQ(mysql.IntExp(lastStateID))),
		).
		WHERE(condition).
		ORDER_BY(
			tDispatch.ID.DESC(),
		).
		LIMIT(limit)
	if lock {
		stmt = stmt.FOR(mysql.UPDATE())
	}

	dsps := []*centrumdispatches.Dispatch{}
	if err := stmt.QueryContext(ctx, db, &dsps); err != nil {
		if !errors.Is(err, qrm.ErrNoRows) {
			return nil, err
		}
	}

	return dsps, nil
}

func (s *DispatchDB) removeOrphanedProjections(ctx context.Context) error {
	tDispatch := table.FivenetCentrumDispatches
	var orphaned []*centrumdispatches.DispatchSpec

	s.specStore.Range(func(_ string, spec *centrumdispatches.DispatchSpec) bool {
		if spec != nil {
			orphaned = append(orphaned, spec)
		}
		return true
	})

	for _, dispatch := range orphaned {
		var existing struct {
			ID int64 `alias:"id"`
		}
		stmt := tDispatch.
			SELECT(tDispatch.ID).
			WHERE(tDispatch.ID.EQ(mysql.Int64(dispatch.GetId())))

		err := stmt.QueryContext(ctx, s.db, &existing)
		if err == nil {
			continue
		}
		if !errors.Is(err, qrm.ErrNoRows) {
			return fmt.Errorf("failed to check dispatch projection %d: %w", dispatch.GetId(), err)
		}

		unlock := s.lockProjection(dispatch.GetId())
		if err := s.deleteComponents(ctx, dispatch.GetId()); err != nil &&
			!errors.Is(err, jetstream.ErrKeyNotFound) {
			unlock()
			return fmt.Errorf(
				"failed to remove orphaned dispatch projection %d: %w",
				dispatch.GetId(),
				err,
			)
		}

		for _, job := range dispatch.GetJobs().GetJobStrings() {
			if strings.TrimSpace(job) == "" {
				continue
			}
			if err := s.jobMapping.Delete(
				ctx,
				centrumutils.JobIdKey(job, dispatch.GetId()),
			); err != nil &&
				!errors.Is(err, jetstream.ErrKeyNotFound) {
				unlock()
				return fmt.Errorf(
					"failed to remove orphaned dispatch job mapping %d: %w",
					dispatch.GetId(),
					err,
				)
			}
		}
		unlock()
	}

	return nil
}

func (s *DispatchDB) Create(
	ctx context.Context,
	dsp *centrumdispatches.Dispatch,
) (*centrumdispatches.Dispatch, error) {
	if dsp.GetJobs() == nil || len(dsp.GetJobs().GetJobs()) == 0 {
		return nil, errorscentrum.ErrDispatchNoJobs
	}

	for _, job := range dsp.GetJobs().GetJobs() {
		if strings.TrimSpace(job.GetName()) == "" {
			return nil, errorscentrum.ErrDispatchNoJobs
		}
	}
	if dsp.GetCreatedAt() == nil {
		dsp.CreatedAt = timestamp.Now()
	}
	s.EnrichJobLabels(dsp)

	if dsp.Postal == nil || dsp.GetPostal() == "" {
		if postal, ok := s.postals.Closest(dsp.GetX(), dsp.GetY()); postal != nil && ok {
			dsp.Postal = postal.Code
		}
	}

	if dsp.GetCreatorId() > 0 {
		getShortByUserID := s.hydrator.GetBasicByUserIDSafeFunc(nil)
		var err error
		creator, err := getShortByUserID(ctx, s.db, dsp.GetCreatorId())
		if err != nil {
			return nil, fmt.Errorf("failed to retrieve user for dispatch creator. %w", err)
		}
		// Unset creator in case we don't have a user
		if creator == nil {
			dsp.ClearCreatorId()
		} else {
			dsp.SetCreator(creator)
		}
	}

	// Begin transaction
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	// Defer a rollback in case anything fails
	defer tx.Rollback()

	tDispatch := table.FivenetCentrumDispatches
	stmt := tDispatch.
		INSERT(
			tDispatch.CreatedAt,
			tDispatch.Jobs,
			tDispatch.Message,
			tDispatch.Description,
			tDispatch.Attributes,
			tDispatch.References,
			tDispatch.X,
			tDispatch.Y,
			tDispatch.Postal,
			tDispatch.Anon,
			tDispatch.CreatorID,
		).
		VALUES(
			dsp.GetCreatedAt(),
			dsp.GetJobs(),
			dsp.GetMessage(),
			dsp.Description,
			dsp.GetAttributes(),
			dsp.GetReferences(),
			dsp.GetX(),
			dsp.GetY(),
			dsp.Postal,
			dsp.GetAnon(),
			dsp.CreatorId,
		)

	result, err := stmt.ExecContext(ctx, tx)
	if err != nil {
		return nil, err
	}

	lastId, err := result.LastInsertId()
	if err != nil {
		return nil, err
	}
	dsp.SetId(lastId)

	var userId *int32
	if !dsp.GetAnon() && dsp.CreatorId != nil {
		userId = dsp.CreatorId
	}

	var statusUser *jobscolleagues.Colleague
	if dsp.GetCreator() != nil {
		statusUser = dsp.GetCreator().Colleague()
	}

	if dsp.Status, err = s.AddDispatchStatus(ctx, tx, &centrumdispatches.DispatchStatus{
		CreatedAt:  timestamp.Now(),
		DispatchId: dsp.GetId(),
		UserId:     userId,
		User:       statusUser,
		Status:     centrumdispatches.StatusDispatch_STATUS_DISPATCH_NEW,
		X:          &dsp.X,
		Y:          &dsp.Y,
		Postal:     dsp.Postal,
	}); err != nil {
		return nil, err
	}

	// Commit the transaction
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	for _, job := range dsp.GetJobs().GetJobStrings() {
		s.metrics.lastID.WithLabelValues(job).Set(float64(lastId))
	}

	// Hide user info when dispatch is anonymous
	if dsp.GetAnon() {
		dsp.ClearCreator()
	}

	if err := s.updateInKV(ctx, dsp.GetId(), dsp); err != nil {
		return nil, err
	}

	return dsp, nil
}

func (s *DispatchDB) Update(
	ctx context.Context,
	_ *int32,
	dsp *centrumdispatches.Dispatch,
) (*centrumdispatches.Dispatch, error) {
	// Labels are derived presentation data and are not retained in the SQL job
	// list. Restore them before persisting the projection and publishing it.
	s.EnrichJobLabels(dsp)
	dsp.UpdatedAt = timestamp.Now()

	tDispatch := table.FivenetCentrumDispatches
	stmt := tDispatch.
		UPDATE(
			tDispatch.UpdatedAt,
			tDispatch.Jobs,
			tDispatch.Message,
			tDispatch.Description,
			tDispatch.Attributes,
			tDispatch.References,
			tDispatch.X,
			tDispatch.Y,
			tDispatch.Postal,
			tDispatch.Anon,
			tDispatch.CreatorID,
		).
		SET(
			mysql.CURRENT_TIMESTAMP(),
			dsp.GetJobs(),
			dsp.GetMessage(),
			dsp.Description,
			dsp.GetAttributes(),
			dsp.GetReferences(),
			dsp.GetX(),
			dsp.GetY(),
			dsp.Postal,
			dsp.GetAnon(),
			dsp.CreatorId,
		).
		WHERE(mysql.AND(
			tDispatch.ID.EQ(mysql.Int64(dsp.GetId())),
		)).
		LIMIT(1)

	if _, err := stmt.ExecContext(ctx, s.db); err != nil {
		return nil, err
	}

	// SQL may have been deleted after the initial live read. Serialize the
	// projection write with deletion, and do not republish a missing row.
	unlock := s.lockProjection(dsp.GetId())
	defer unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var existing struct {
		ID int64 `alias:"id"`
	}
	lockStmt := tDispatch.SELECT(tDispatch.ID.AS("id")).FROM(tDispatch).
		WHERE(tDispatch.ID.EQ(mysql.Int64(dsp.GetId()))).FOR(mysql.UPDATE())
	if err := lockStmt.QueryContext(ctx, tx, &existing); err != nil {
		if errors.Is(err, qrm.ErrNoRows) {
			return nil, errorscentrum.ErrDispatchNotFound
		}
		return nil, err
	}
	if err := s.syncSpec(ctx, dsp); err != nil {
		return nil, err
	}
	current, err := s.Get(ctx, dsp.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.UpdateDispatchLocation(current); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return dsp, nil
}

func (s *DispatchDB) AddAttributeToDispatch(
	ctx context.Context,
	dsp *centrumdispatches.Dispatch,
	attribute centrumdispatches.DispatchAttribute,
) error {
	var update bool
	if dsp.GetAttributes() == nil {
		dsp.Attributes = &centrumdispatches.DispatchAttributes{
			List: []centrumdispatches.DispatchAttribute{attribute},
		}

		update = true
	} else {
		update = dsp.GetAttributes().Add(attribute)
	}

	if update {
		if _, err := s.Update(ctx, nil, dsp); err != nil {
			return err
		}
	}

	return nil
}

func (s *DispatchDB) AddReferencesToDispatch(
	ctx context.Context,
	dsp *centrumdispatches.Dispatch,
	refs ...*centrumdispatches.DispatchReference,
) error {
	update := false
	if dsp.GetReferences() == nil {
		dsp.References = &centrumdispatches.DispatchReferences{
			References: refs,
		}

		update = true
	} else {
		for _, ref := range refs {
			upd := dsp.GetReferences().Add(ref)
			if upd {
				update = true
			}
		}
	}

	if update {
		if _, err := s.Update(ctx, nil, dsp); err != nil {
			return err
		}
	}

	return nil
}

func (s *DispatchDB) Delete(ctx context.Context, id int64, removeFromDB bool) error {
	if !removeFromDB {
		err := s.deleteInKV(ctx, id)
		if errors.Is(err, jetstream.ErrKeyNotFound) {
			return nil
		}
		return err
	}

	// Use the same lock order as projection recovery. The SQL row remains
	// locked until deletion commits, so another instance cannot restore it
	// after the projection has been removed.
	unlock := s.lockProjection(id)
	defer unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	dispatches := table.FivenetCentrumDispatches
	var existing struct {
		ID int64 `alias:"id"`
	}
	lockStmt := dispatches.SELECT(dispatches.ID.AS("id")).FROM(dispatches).
		WHERE(dispatches.ID.EQ(mysql.Int64(id))).FOR(mysql.UPDATE())
	if err := lockStmt.QueryContext(
		ctx,
		tx,
		&existing,
	); err != nil &&
		!errors.Is(err, qrm.ErrNoRows) {
		return err
	}
	if err := s.deleteInKVLocked(ctx, id); err != nil && !errors.Is(err, jetstream.ErrKeyNotFound) {
		return err
	}
	stmt := dispatches.DELETE().WHERE(dispatches.ID.EQ(mysql.Int64(id))).LIMIT(1)
	if _, err := stmt.ExecContext(ctx, tx); err != nil {
		return errorscentrum.ErrFailedQuery
	}
	return tx.Commit()
}
