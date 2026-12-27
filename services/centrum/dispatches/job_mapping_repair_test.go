package dispatches

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	centrum "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum"
	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/common"
	"github.com/fivenet-app/fivenet/v2026/internal/tests/nats"
	"github.com/fivenet-app/fivenet/v2026/pkg/nats/store"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestEnsureJobMappingsRepairsMissingAndKeepsNormalUpdateEvents(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	js := nats.NewServer(t, nats.ServerOptions{InProcess: true}).GetJS()
	var updates, specUpdates atomic.Int32
	spec, err := store.New[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](
		ctx,
		zap.NewNop(),
		js,
		"repair_job_mapping",
		store.WithKVPrefix[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec]("spec"),
		store.WithLocks[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](nil),
		store.WithOnUpdateFn[centrumdispatches.DispatchSpec, *centrumdispatches.DispatchSpec](
			func(_ context.Context, _, next *centrumdispatches.DispatchSpec) (*centrumdispatches.DispatchSpec, error) {
				specUpdates.Add(1)
				return next, nil
			},
		),
	)
	require.NoError(t, err)
	jobs, err := store.New[common.IDMapping, *common.IDMapping](
		ctx,
		zap.NewNop(),
		js,
		"repair_job_mapping",
		store.WithKVPrefix[common.IDMapping, *common.IDMapping]("job"),
		store.WithLocks[common.IDMapping, *common.IDMapping](nil),
		store.WithOnUpdateFn[common.IDMapping, *common.IDMapping](
			func(_ context.Context, _, next *common.IDMapping) (*common.IDMapping, error) {
				updates.Add(1)
				return next, nil
			},
		),
	)
	require.NoError(t, err)
	require.NoError(t, spec.Start(ctx, true))
	require.NoError(t, jobs.Start(ctx, true))
	require.NoError(
		t,
		spec.Put(
			ctx,
			"42",
			&centrumdispatches.DispatchSpec{
				Id:   42,
				Jobs: &centrum.JobList{Jobs: []*centrum.JobListEntry{{Name: "police"}}},
			},
		),
	)
	specUpdates.Store(0)
	// An interrupted job change left the old job indexed but not the new one.
	require.NoError(t, jobs.Put(ctx, "fire.42", &common.IDMapping{Id: 42}))
	updates.Store(0)
	beforeSpec, err := spec.KV().Get(ctx, "spec.42")
	require.NoError(t, err)
	watch, err := jobs.KV().Watch(ctx, "job.police.42")
	require.NoError(t, err)
	defer watch.Stop()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
	mock.ExpectCommit()
	dispatches := &DispatchDB{db: db, specStore: spec, jobMapping: jobs}
	currentJobs, err := dispatches.CurrentJobs(ctx, 42)
	require.NoError(t, err)
	require.Equal(t, []string{"police"}, currentJobs)
	_, err = dispatches.CurrentJobs(ctx, 999)
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
	require.NoError(t, dispatches.EnsureJobMappings(ctx, 42))
	for {
		select {
		case event := <-watch.Updates():
			if event != nil && event.Operation() == jetstream.KeyValuePut {
				goto found
			}
		case <-time.After(5 * time.Second):
			t.Fatal("mapping repair did not publish a KV update")
		}
	}
found:
	entry, err := jobs.KV().Get(ctx, "job.police.42")
	require.NoError(t, err)
	_, err = jobs.KV().Get(ctx, "job.fire.42")
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
	republishedSpec, err := spec.KV().Get(ctx, "spec.42")
	require.NoError(t, err)
	require.Greater(t, republishedSpec.Revision(), beforeSpec.Revision())
	require.EqualValues(t, 1, specUpdates.Load())
	require.NoError(t, dispatches.EnsureJobMappings(ctx, 42))
	again, err := jobs.KV().Get(ctx, "job.police.42")
	require.NoError(t, err)
	require.Equal(t, entry.Revision(), again.Revision())
	require.EqualValues(t, 1, specUpdates.Load())
	// An interrupted deletion can leave only an obsolete mapping; the audit
	// must remove it even when every current mapping already exists.
	require.NoError(t, jobs.Put(ctx, "fire.42", &common.IDMapping{Id: 42}))
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
	mock.ExpectCommit()
	require.NoError(t, dispatches.AuditJobMappings(ctx, 42))
	_, err = jobs.KV().Get(ctx, "job.fire.42")
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
	updates.Store(0)
	require.NoError(t, jobs.Put(ctx, "police.42", &common.IDMapping{Id: 42}))
	require.EqualValues(t, 1, updates.Load())
	require.NoError(t, mock.ExpectationsWereMet())

	// A stale spec must not recreate an index after SQL deletion.
	require.NoError(t, jobs.Delete(ctx, "police.42"))
	mock.ExpectBegin()
	mock.ExpectQuery(`(?s)SELECT .*id.*FROM fivenet_centrum_dispatches WHERE .*FOR UPDATE`).
		WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectRollback()
	require.NoError(t, dispatches.EnsureJobMappings(ctx, 42))
	_, err = jobs.KV().Get(ctx, "job.police.42")
	require.ErrorIs(t, err, jetstream.ErrKeyNotFound)
	require.NoError(t, mock.ExpectationsWereMet())

	// Legacy data may predate sync API validation. Its stored key is
	// sanitized and must not trigger repeated repairs or update events.
	require.NoError(
		t,
		spec.Put(
			ctx,
			"42",
			&centrumdispatches.DispatchSpec{
				Id:   42,
				Jobs: &centrum.JobList{Jobs: []*centrum.JobListEntry{{Name: "ems=west"}}},
			},
		),
	)
	require.NoError(t, jobs.Put(ctx, "ems=west.42", &common.IDMapping{Id: 42}))
	beforeLegacy, err := spec.KV().Get(ctx, "spec.42")
	require.NoError(t, err)
	require.NoError(t, dispatches.EnsureJobMappings(ctx, 42))
	afterLegacy, err := spec.KV().Get(ctx, "spec.42")
	require.NoError(t, err)
	require.Equal(t, beforeLegacy.Revision(), afterLegacy.Revision())
	require.NoError(t, mock.ExpectationsWereMet())
}
