package dispatches

import (
	"context"
	"errors"
	"strings"

	centrumdispatches "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/centrum/dispatches"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/common"
	"github.com/fivenet-app/fivenet/v2026/pkg/events"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	centrumutils "github.com/fivenet-app/fivenet/v2026/services/centrum/utils"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/proto"
)

// EnsureJobMappings repairs missing index entries without producing updates for
// mappings that already exist. Normal spec updates still use Put so their
// mapping events continue to notify subscribers.
func (s *DispatchDB) EnsureJobMappings(ctx context.Context, id int64) error {
	return s.reconcileJobMappings(ctx, id, false)
}

// AuditJobMappings also finds obsolete mappings left by interrupted deletes.
func (s *DispatchDB) AuditJobMappings(ctx context.Context, id int64) error {
	return s.reconcileJobMappings(ctx, id, true)
}

func (s *DispatchDB) reconcileJobMappings(ctx context.Context, id int64, audit bool) error {
	key := centrumutils.IdKey(id)
	spec, err := s.loadCurrentDispatchSpec(ctx, key)
	if errors.Is(err, jetstream.ErrKeyNotFound) || (err == nil && spec == nil) {
		return nil
	}
	if err != nil {
		return err
	}
	missing := false
	for _, job := range spec.GetJobs().GetJobStrings() {
		if strings.TrimSpace(job) == "" {
			continue
		}
		entry, err := s.jobMapping.KV().
			Get(ctx, dispatchJobPrefix+"."+events.SanitizeKey(centrumutils.JobIdKey(job, id)))
		if errors.Is(err, jetstream.ErrKeyNotFound) {
			missing = true
			continue
		}
		if err != nil {
			return err
		}
		var mapping common.IDMapping
		if err := proto.Unmarshal(entry.Value(), &mapping); err != nil {
			return err
		}
		if mapping.GetId() != id {
			missing = true
		}
	}
	if !missing && audit {
		current := make(map[string]struct{})
		for _, job := range spec.GetJobs().GetJobStrings() {
			if strings.TrimSpace(job) != "" {
				current[events.SanitizeKey(centrumutils.JobIdKey(job, id))] = struct{}{}
			}
		}
		missing = len(s.jobMapping.KeysFiltered("", func(k string) bool {
			mappedID, err := centrumutils.ExtractID(k)
			_, valid := current[k]
			return err == nil && mappedID == id && !valid
		})) > 0
	}
	if !missing {
		return nil
	}

	// Match deletion and projection recovery's lock order. Once the parent row
	// is locked, deletion on another instance cannot leave a resurrected index.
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
	if err := dispatches.SELECT(dispatches.ID.AS("id")).FROM(dispatches).
		WHERE(dispatches.ID.EQ(mysql.Int64(id))).
		FOR(mysql.UPDATE()).QueryContext(ctx, tx, &existing); err != nil {
		if errors.Is(err, qrm.ErrNoRows) {
			return nil
		}
		return err
	}
	// Bypass the local cache here: another instance may have purged the spec
	// while this process was waiting for the SQL row lock.
	spec, err = s.loadCurrentDispatchSpec(ctx, key)
	if errors.Is(err, jetstream.ErrKeyNotFound) || (err == nil && spec == nil) {
		return nil
	}
	if err != nil {
		return err
	}
	currentJobs := make(map[string]struct{}, len(spec.GetJobs().GetJobStrings()))
	for _, job := range spec.GetJobs().GetJobStrings() {
		if strings.TrimSpace(job) != "" {
			currentJobs[events.SanitizeKey(centrumutils.JobIdKey(job, id))] = struct{}{}
		}
	}
	// An interrupted job change may have left an old mapping as well as a
	// missing new one. Remove stale entries first, so a failed removal leaves
	// the missing entry in place and the next audit can retry the repair.
	for _, mappingKey := range s.jobMapping.KeysFiltered("", func(mappingKey string) bool {
		mappedID, err := centrumutils.ExtractID(mappingKey)
		return err == nil && mappedID == id
	}) {
		if _, ok := currentJobs[mappingKey]; ok {
			continue
		}
		if err := s.jobMapping.Delete(
			ctx,
			mappingKey,
		); err != nil &&
			!errors.Is(err, jetstream.ErrKeyNotFound) {
			return err
		}
	}
	repaired := false
	for _, job := range spec.GetJobs().GetJobStrings() {
		if strings.TrimSpace(job) == "" {
			continue
		}
		changed, err := s.jobMapping.PutIfChanged(
			ctx,
			centrumutils.JobIdKey(job, id),
			&common.IDMapping{Id: id},
		)
		if err != nil {
			return err
		}
		repaired = repaired || changed
	}
	if repaired {
		// Index puts do not carry dispatch updates to clients. Re-emit the
		// current spec with CAS so subscribers learn about the repaired entry
		// without replacing a concurrent spec edit with our earlier snapshot.
		if _, err := s.specStore.ComputeUpdate(
			ctx,
			key,
			func(_ string, current *centrumdispatches.DispatchSpec) (*centrumdispatches.DispatchSpec, bool, error) {
				return current, current != nil, nil
			},
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *DispatchDB) loadCurrentDispatchSpec(
	ctx context.Context,
	key string,
) (*centrumdispatches.DispatchSpec, error) {
	entry, err := s.specStore.KV().Get(ctx, dispatchSpecPrefix+"."+key)
	if err != nil {
		return nil, err
	}
	spec := &centrumdispatches.DispatchSpec{}
	if err := proto.Unmarshal(entry.Value(), spec); err != nil {
		return nil, err
	}
	return spec, nil
}

// CurrentJobs reads the authoritative spec for a mapping deletion feed event.
func (s *DispatchDB) CurrentJobs(ctx context.Context, id int64) ([]string, error) {
	spec, err := s.loadCurrentDispatchSpec(ctx, centrumutils.IdKey(id))
	if err != nil {
		return nil, err
	}
	return spec.GetJobs().GetJobStrings(), nil
}
