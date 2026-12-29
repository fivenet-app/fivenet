// Package store provides a distributed, concurrent, and optionally lock-protected key-value store for protobuf messages.
//
//nolint:forcetypeassert // This package uses generics to allow caching of any protobuf message type that implements
package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fivenet-app/fivenet/v2026/pkg/events"
	"github.com/fivenet-app/fivenet/v2026/pkg/nats/locks"
	"github.com/fivenet-app/fivenet/v2026/pkg/retry"
	"github.com/fivenet-app/fivenet/v2026/pkg/server/admin"
	"github.com/fivenet-app/fivenet/v2026/pkg/utils/protoutils"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/puzpuzpuz/xsync/v4"
	"go.uber.org/multierr"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
)

// ErrPrefixAmbiguous is returned when more than one key matches the prefix.
var ErrPrefixAmbiguous = errors.New("multiple keys found with given prefix")

type storeMetrics struct {
	dataMapCount   *prometheus.GaugeVec
	kvValues       *prometheus.GaugeVec
	kvBytes        *prometheus.GaugeVec
	writeConflicts *prometheus.CounterVec
}

var (
	storeMetricsOnce sync.Once
	storeMetricsInst *storeMetrics
)

func getStoreMetrics() *storeMetrics {
	storeMetricsOnce.Do(func() {
		storeMetricsInst = &storeMetrics{
			dataMapCount: prometheus.NewGaugeVec(prometheus.GaugeOpts{
				Namespace: admin.MetricsNamespace,
				Subsystem: "nats_store",
				Name:      "datamap_count",
				Help:      "Count of data map entries.",
			}, []string{"bucket"}),
			kvValues: prometheus.NewGaugeVec(prometheus.GaugeOpts{
				Namespace: admin.MetricsNamespace,
				Subsystem: "nats_store",
				Name:      "kv_values",
				Help:      "Current messages retained by the backing JetStream KeyValue bucket.",
			}, []string{"bucket"}),
			kvBytes: prometheus.NewGaugeVec(prometheus.GaugeOpts{
				Namespace: admin.MetricsNamespace,
				Subsystem: "nats_store",
				Name:      "kv_bytes",
				Help:      "Current bytes retained by the backing JetStream KeyValue bucket.",
			}, []string{"bucket"}),
			writeConflicts: prometheus.NewCounterVec(prometheus.CounterOpts{
				Namespace: admin.MetricsNamespace,
				Subsystem: "nats_store",
				Name:      "write_conflicts_total",
				Help:      "Count of optimistic KV write conflicts retried.",
			}, []string{"bucket"}),
		}

		prometheus.MustRegister(
			storeMetricsInst.dataMapCount,
			storeMetricsInst.kvValues,
			storeMetricsInst.kvBytes,
			storeMetricsInst.writeConflicts,
		)
	})

	return storeMetricsInst
}

// StoreRO is a (mostly) read-only store interface for accessing cached and remote data.
type StoreRO[T any, U protoutils.ProtoMessageWithMerge[T]] interface {
	Get(key string) (U, error)
	GetBySegmentOne(prefix string) (U, error)

	Has(key string) bool
	Keys(prefix string) []string
	KeysFiltered(prefix string, filter func(key string) bool) []string

	List() []U
	ListFiltered(prefix string, filter func(key string, val U) bool) []U
	Range(fn func(key string, value U) bool)
	Count() int

	WatchAll(ctx context.Context) (IKVWatcher[T, U], error)
}

// Store provides a distributed, concurrent, and optionally lock-protected key-value store for protobuf messages.
type Store[T any, U protoutils.ProtoMessageWithMerge[T]] struct {
	// logger for store operations
	logger *zap.Logger
	// bucket name for the NATS KeyValue store
	bucket string
	// NATS JetStream KeyValue store instance
	kv jetstream.KeyValue
	// distributed lock manager
	l *locks.Locks
	// whether to create locks if not provided
	cl bool

	// prefix for all store keys (optional)
	prefix string
	// list of keys to ignore in store operations
	ignoredKeys []string
	// purgeMarkerTTL limits how long tombstones written by Delete are retained.
	purgeMarkerTTL time.Duration

	// concurrent map of per-key mutexes
	mu *xsync.Map[string, *sync.Mutex]
	// concurrent map holding cached entries
	data    *xsync.Map[string, U]
	metrics *storeMetrics

	// ready is closed once the watcher has completed its first snapshot. It lets
	// callers that start asynchronously wait for a consistent initial cache.
	ready     chan struct{}
	readyOnce sync.Once

	// appliedRevision is the latest KV revision applied to the local cache.
	// revisionSnapshotComplete ensures callers never treat
	// an in-progress initial/replacement snapshot as an ordered watermark.
	// revisionChanged wakes callers waiting for a cache barrier without polling.
	revisionMu               sync.Mutex
	appliedRevision          uint64
	revisionSnapshotComplete bool
	revisionChanged          chan struct{}

	// callback for update events
	onUpdate OnUpdateFn[T, U]
	// callback for delete events
	onDelete OnDeleteFn[T, U]
	// callback for create events
	onCreated OnCreatedFn[T, U]

	// callback for remote update events
	onRemoteUpdate OnUpdateFn[T, U]
	// callback for remote delete events
	onRemoteDeletion OnDeleteFn[T, U]
}

// Option is a functional option for configuring the Store.
type Option[T any, U protoutils.ProtoMessageWithMerge[T]] func(s *Store[T, U], kvConfig *jetstream.KeyValueConfig)

// OnUpdateFn is a callback for update events.
type OnUpdateFn[T any, U protoutils.ProtoMessageWithMerge[T]] func(ctx context.Context, oldValue U, newValue U) (U, error)

// OnDeleteFn is a callback for delete events.
type OnDeleteFn[T any, U protoutils.ProtoMessageWithMerge[T]] func(ctx context.Context, key string, value U) error

// OnCreatedFn is a callback for create events.
type OnCreatedFn[T any, U protoutils.ProtoMessageWithMerge[T]] func(ctx context.Context, key string, value U) error

// mutexCompute returns a new mutex for use in the per-key mutex map.
func mutexCompute() (*sync.Mutex, bool) {
	return &sync.Mutex{}, false
}

// New creates a new Store instance with the given options and bucket.
func New[T any, U protoutils.ProtoMessageWithMerge[T]](
	ctx context.Context,
	logger *zap.Logger,
	js *events.JSWrapper,
	bucket string,
	opts ...Option[T, U],
) (*Store[T, U], error) {
	s := &Store[T, U]{
		logger: logger.Named("store").With(zap.String("bucket", bucket)),
		bucket: bucket,

		cl: true,

		mu:              xsync.NewMap[string, *sync.Mutex](),
		data:            xsync.NewMap[string, U](),
		metrics:         getStoreMetrics(),
		ready:           make(chan struct{}),
		revisionChanged: make(chan struct{}),
	}

	kvConfig := jetstream.KeyValueConfig{
		Bucket:      bucket,
		Description: fmt.Sprintf("%s Store", bucket),
		History:     1,
		Storage:     jetstream.MemoryStorage,
	}

	for _, opt := range opts {
		opt(s, &kvConfig)
	}

	if s.kv == nil {
		storeKV, err := js.CreateOrUpdateKeyValue(ctx, kvConfig)
		if err != nil {
			return nil, fmt.Errorf("failed to create kv (bucket %s) for store. %w", bucket, err)
		}

		s.kv = storeKV
	}

	if s.purgeMarkerTTL != 0 {
		if s.purgeMarkerTTL < 0 {
			return nil, errors.New("purge marker TTL must be positive")
		}

		status, err := s.kv.Status(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to get kv status for purge marker TTL: %w", err)
		}
		if status.Config().LimitMarkerTTL == 0 {
			return nil, errors.New("purge marker TTL requires LimitMarkerTTL to be enabled")
		}
	}

	// Create locks only if not overridden by option
	if s.cl && s.l == nil {
		l, err := locks.New(ctx, logger, js, bucket, 2*locks.LockTimeout)
		if err != nil {
			return nil, err
		}
		s.l = l
	}

	if s.prefix != "" {
		s.prefix = strings.TrimSuffix(s.prefix, ".") + "."
	}

	return s, nil
}

// WaitForReady blocks until the watcher has applied its initial KV snapshot.
// It is useful for consumers that deliberately start the store asynchronously
// but need a stable cache before continuing.
func (s *Store[T, U]) WaitForReady(ctx context.Context) error {
	select {
	case <-s.ready:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// WaitForRevision blocks until the local cache has completed its current
// snapshot and applied at least revision. It is useful when a caller consumes
// a KV update directly but needs a subsequent cache-backed read to include it.
func (s *Store[T, U]) WaitForRevision(ctx context.Context, revision uint64) error {
	if revision == 0 {
		return nil
	}

	for {
		s.revisionMu.Lock()
		if s.revisionSnapshotComplete && s.appliedRevision >= revision {
			s.revisionMu.Unlock()
			return nil
		}
		changed := s.revisionChanged
		s.revisionMu.Unlock()

		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (s *Store[T, U]) markRevisionApplied(revision uint64) {
	if revision == 0 {
		return
	}

	s.revisionMu.Lock()
	defer s.revisionMu.Unlock()
	if revision <= s.appliedRevision {
		return
	}
	s.appliedRevision = revision
	close(s.revisionChanged)
	s.revisionChanged = make(chan struct{})
}

func (s *Store[T, U]) setRevisionSnapshotComplete(complete bool) {
	s.revisionMu.Lock()
	defer s.revisionMu.Unlock()
	if s.revisionSnapshotComplete == complete {
		return
	}
	s.revisionSnapshotComplete = complete
	close(s.revisionChanged)
	s.revisionChanged = make(chan struct{})
}

func (s *Store[T, U]) Start(ctx context.Context, wait bool) error {
	watcher, err := s.kv.Watch(ctx, s.prefix+">")
	if err != nil {
		return fmt.Errorf("failed to start store kv. %w", err)
	}

	markReady := func() {
		s.readyOnce.Do(func() { close(s.ready) })
	}
	go func() {
		for {
			updateCh := watcher.Updates()
			// Watch replays the current KV state before its nil sentinel. Track
			// that snapshot so a restarted watcher can remove cached keys whose
			// expiry or delete tombstone was pruned while it was unavailable.
			seen := make(map[string]struct{})
		watcherLoop:
			for {
				select {
				case <-ctx.Done():
					if err := watcher.Stop(); err != nil {
						if !errors.Is(err, nats.ErrConsumerNotFound) &&
							!errors.Is(err, nats.ErrBadSubscription) {
							s.logger.Error("error while stopping watcher", zap.Error(err))
						}
					}
					markReady()
					return

				case entry, ok := <-updateCh:
					if !ok {
						s.logger.Warn("store watcher channel closed; restarting watcher")
						s.setRevisionSnapshotComplete(false)
						// A closed channel before the initial nil sentinel means the
						// cache has not finished loading; retry the watcher.
						break watcherLoop
					}

					// After all initial keys have been received, a nil entry is returned
					// by the JetStream KV watcher.
					if entry == nil {
						s.reconcileWatcherSnapshot(ctx, seen)
						s.setRevisionSnapshotComplete(true)
						markReady()
						continue
					}

					key := entry.Key()
					if s.ignoredKeys != nil && slices.Contains(s.ignoredKeys, key) {
						continue
					}
					seen[key] = struct{}{}

					switch entry.Operation() {
					case jetstream.KeyValueDelete, jetstream.KeyValuePurge:
						s.handleWatcherDelete(ctx, key, entry)
						s.markRevisionApplied(entry.Revision())

					case jetstream.KeyValuePut:
						if s.handleWatcherPut(ctx, key, entry) {
							s.markRevisionApplied(entry.Revision())
						}
					}
				}
			}

			if err := watcher.Stop(); err != nil &&
				!errors.Is(err, nats.ErrConsumerNotFound) &&
				!errors.Is(err, nats.ErrBadSubscription) {
				s.logger.Error("error while stopping closed store watcher", zap.Error(err))
			}
			select {
			case <-ctx.Done():
				markReady()
				return
			case <-time.After(time.Second):
			}

			for {
				nextWatcher, err := s.kv.Watch(ctx, s.prefix+">")
				if err == nil {
					watcher = nextWatcher
					break
				}
				if ctx.Err() != nil {
					markReady()
					return
				}
				s.logger.Error("failed to restart store watcher", zap.Error(err))
				select {
				case <-ctx.Done():
					markReady()
					return
				case <-time.After(time.Second):
				}
			}
		}
	}()

	go func() {
		for {
			s.metrics.dataMapCount.WithLabelValues(s.bucket).Set(float64(s.data.Size()))

			statusCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			status, err := s.kv.Status(statusCtx)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					s.logger.Debug(
						"failed to get key-value bucket status for metrics",
						zap.Error(err),
					)
				}
			} else {
				s.metrics.kvValues.WithLabelValues(s.bucket).Set(float64(status.Values()))
				s.metrics.kvBytes.WithLabelValues(s.bucket).Set(float64(status.Bytes()))
			}

			select {
			case <-ctx.Done():
				return

			case <-time.After(15 * time.Second):
			}
		}
	}()

	if wait {
		<-s.ready
	}

	return nil
}

// reconcileWatcherSnapshot removes cached keys missing from a completed watcher
// snapshot. A normal delete is replayed by Watch, but KV expiry and pruned delete
// markers are absent from a later snapshot and would otherwise leave stale cache
// entries after a watcher restart.
func (s *Store[T, U]) reconcileWatcherSnapshot(ctx context.Context, seen map[string]struct{}) {
	for key := range s.data.All() {
		if s.ignoredKeys != nil && slices.Contains(s.ignoredKeys, key) {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}

		s.handleWatcherDelete(ctx, key, nil)
	}
}

func (s *Store[T, U]) handleWatcherDelete(
	ctx context.Context,
	key string,
	_ jetstream.KeyValueEntry,
) {
	mu, _ := s.mu.LoadOrCompute(key, mutexCompute)
	mu.Lock()
	defer mu.Unlock()

	if s.onRemoteDeletion != nil {
		item, _ := s.data.Load(key)
		if err := s.onRemoteDeletion(ctx, key, item); err != nil {
			s.logger.Error(
				"failed to react to remote delete event from watcher",
				zap.String("key", key),
				zap.Error(err),
			)
		}
	}

	s.data.Delete(key)
	s.mu.Delete(key)

	// Do NOT trigger onDelete hook — watcher = remote change
}

func (s *Store[T, U]) handleWatcherPut(
	ctx context.Context,
	key string,
	entry jetstream.KeyValueEntry,
) bool {
	mu, _ := s.mu.LoadOrCompute(key, mutexCompute)
	mu.Lock()
	defer mu.Unlock()

	oldItem, err := s.get(key)
	if err != nil && !errors.Is(err, jetstream.ErrKeyNotFound) {
		s.logger.Error(
			"failed to get old item for watcher update",
			zap.String("key", key),
			zap.Error(err),
		)
	}

	item, err := s.update(ctx, entry, oldItem, false)
	if err != nil {
		s.logger.Error(
			"failed to apply update from watcher",
			zap.String("key", key),
			zap.Error(err),
		)
		return false
	}

	if s.onRemoteUpdate != nil {
		if _, err := s.onRemoteUpdate(ctx, oldItem, item); err != nil {
			s.logger.Error(
				"failed to call onRemoteUpdate",
				zap.String("key", key),
				zap.Error(err),
			)
		}
	}

	return true
}

// Get copy of data from local data.
func (s *Store[T, U]) Get(key string) (U, error) {
	key = s.prefixed(key)

	mu, _ := s.mu.LoadOrCompute(key, mutexCompute)
	mu.Lock()
	defer mu.Unlock()

	return s.get(key)
}

func (s *Store[T, U]) get(key string) (U, error) {
	i, ok := s.data.Load(key)
	if !ok {
		return nil, jetstream.ErrKeyNotFound
	}

	//nolint:errcheck // We know that i is of type U as we only store U in the data map.
	return proto.Clone(i).(U), nil
}

// GetBySegmentOne finds exactly one entry whose key segments
// start with the given prefix.  E.g. prefix="JOB.GRADE" will match
// only "JOB.GRADE.USER_ID", not "JOB.GRADE2.X" or "JOB.GRADE_USER_ID".
func (s *Store[T, U]) GetBySegmentOne(prefix string) (U, error) {
	// Ensure we only match whole segments:
	//   "JOB.GRADE" -> "JOB.GRADE."
	//   ""          -> "" (no prefix => match everything)
	seg := prefix
	if seg != "" && !strings.HasSuffix(seg, ".") {
		seg += "."
	}

	// 1) Find matching keys in-memory
	var candidates []string
	for internalKey := range s.data.All() {
		// strip your store.prefix to get the user-key
		userKey := internalKey
		if s.prefix != "" {
			userKey = strings.TrimPrefix(internalKey, s.prefix)
		}
		if seg == "" || strings.HasPrefix(userKey, seg) {
			candidates = append(candidates, userKey)

			if len(candidates) > 1 {
				break // Stop early if we have more than 1 candidate
			}
		}
	}

	switch len(candidates) {
	case 0:
		var zero U
		return zero, jetstream.ErrKeyNotFound

	case 1:
		// Delegate your normal Get (cache -> KV)
		return s.Get(candidates[0])

	default:
		return *new(U), fmt.Errorf("%w: %v", ErrPrefixAmbiguous, candidates)
	}
}

func (s *Store[T, U]) Has(key string) bool {
	key = s.prefixed(key)

	_, ok := s.data.Load(key)
	return ok
}

func (s *Store[T, U]) GetOrLoad(ctx context.Context, key string) (U, error) {
	key = s.prefixed(key)

	mu, _ := s.mu.LoadOrCompute(key, mutexCompute)
	mu.Lock()
	defer mu.Unlock()

	item, err := s.get(key)
	if err != nil || item == nil {
		var err error
		item, err = s.load(ctx, key, nil)
		if err != nil {
			return nil, err
		}

		return s.updateFromType(key, item, true), nil
	}

	return item, nil
}

func (s *Store[T, U]) load(ctx context.Context, key string, oldItem U) (U, error) {
	entry, err := s.kv.Get(ctx, key)
	if err != nil {
		return nil, err
	}

	return s.update(ctx, entry, oldItem, true)
}

func (s *Store[T, U]) update(
	ctx context.Context,
	entry jetstream.KeyValueEntry,
	oldItem U,
	triggerHook bool,
) (U, error) {
	data := U(new(T))
	if err := proto.Unmarshal(entry.Value(), data); err != nil {
		return nil, fmt.Errorf("failed to unmarshal store watcher update. %w", err)
	}

	var err error
	item := s.updateFromType(entry.Key(), data, triggerHook)
	//nolint:errcheck // We know that i is of type U as we only store U in the data map.
	item = proto.Clone(item).(U)
	if triggerHook && s.onUpdate != nil {
		item, err = s.onUpdate(ctx, oldItem, item)
	}

	return item, err
}

func (s *Store[T, U]) updateFromType(key string, incoming U, _ bool) U {
	current, loaded := s.data.LoadOrStore(key, incoming)
	if loaded && current != nil {
		// KV values are complete snapshots. Replace the cached protobuf in place
		// so callers holding it see the current state without retaining fields
		// which are absent from the incoming snapshot.
		if !proto.Equal(current, incoming) {
			proto.Reset(current)
			proto.Merge(current, incoming)
		}

		// Note: onUpdate must be triggered externally after this call if needed
		return current
	}

	return incoming
}

func (s *Store[T, U]) Keys(prefix string) []string {
	hasPrefix := (s.prefix + prefix) != ""
	if hasPrefix {
		if prefix != "" {
			prefix += "."
		}
		prefix = s.prefix + events.SanitizeKey(prefix)
	}

	keys := []string{}
	for key := range s.data.All() {
		if hasPrefix {
			if strings.HasPrefix(key, prefix) {
				if s.prefix != "" {
					after, _ := strings.CutPrefix(key, s.prefix)
					key = after
				}

				if s.ignoredKeys != nil && slices.Contains(s.ignoredKeys, key) {
					continue
				}

				keys = append(keys, key)
			}
		} else {
			keys = append(keys, key)
		}
	}

	return keys
}

// KeysFiltered streams directly over the cache and applies both
// the prefix and the arbitrary filter in one pass.
func (s *Store[T, U]) KeysFiltered(prefix string, filter func(string) bool) []string {
	// Prepare the full internal prefix
	full := s.prefix
	if prefix != "" {
		full += events.SanitizeKey(prefix) + "."
	}

	var out []string
	for internalKey := range s.data.All() {
		// must start with the bucket-prefix + user prefix
		if full != "" && !strings.HasPrefix(internalKey, full) {
			continue
		}

		// strip off store.prefix so we return the "user" key
		userKey := internalKey
		if s.prefix != "" {
			userKey = strings.TrimPrefix(internalKey, s.prefix)
		}

		if s.ignoredKeys != nil && slices.Contains(s.ignoredKeys, userKey) {
			continue
		}

		if filter(userKey) {
			out = append(out, userKey)
		}
	}

	return out
}

func (s *Store[T, U]) List() []U {
	list := []U{}

	for key, value := range s.data.All() {
		if value == nil {
			continue
		}

		if s.prefix != "" {
			key, _ = strings.CutPrefix(key, s.prefix)
		}

		if s.ignoredKeys != nil && slices.Contains(s.ignoredKeys, key) {
			continue
		}

		item, err := s.Get(key)
		if err != nil {
			continue
		}

		list = append(list, item)
	}

	return list
}

func (s *Store[T, U]) ListFiltered(prefix string, filter func(key string, val U) bool) []U {
	// Prepare the full internal prefix
	full := s.prefix
	if prefix != "" {
		full += events.SanitizeKey(prefix) + "."
	}

	var list []U
	for internalKey, val := range s.data.All() {
		// must start with the bucket-prefix + user prefix
		if full != "" && !strings.HasPrefix(internalKey, full) {
			continue
		}

		// strip off store.prefix so we return the "user" key
		userKey := internalKey
		if s.prefix != "" {
			userKey = strings.TrimPrefix(internalKey, s.prefix)
		}

		if s.ignoredKeys != nil && slices.Contains(s.ignoredKeys, userKey) {
			continue
		}

		if filter == nil || filter(userKey, val) {
			list = append(list, val)
		}
	}

	return list
}

func (s *Store[T, U]) Count() int {
	return s.data.Size()
}

// Range calls fn on each cached value that passes the ignore/prefix check.
// It touches every entry exactly once and never clones unless the caller asks.
func (s *Store[T, U]) Range(fn func(key string, value U) bool) {
	if s.data == nil {
		return
	}

	var skip map[string]struct{}
	if len(s.ignoredKeys) > 0 {
		skip = make(map[string]struct{}, len(s.ignoredKeys))
		for _, k := range s.ignoredKeys {
			skip[k] = struct{}{}
		}
	}

	for internalKey := range s.data.All() {
		// strip store prefix so we expose the "user key"
		userKey := internalKey
		if s.prefix != "" {
			userKey = strings.TrimPrefix(internalKey, s.prefix)
		}
		if _, ok := skip[userKey]; ok {
			continue // Ignore
		}
		// Get expects the caller-facing key and applies s.prefix itself.
		// Passing internalKey here would prefix an already-prefixed key again.
		v, err := s.Get(userKey)
		if err != nil {
			continue // Ignore errors, just skip this entry
		}

		// Clone the value to ensure no parallel access issues
		//nolint:errcheck // We know that v is of type U as we only store U in the data map.
		v = proto.Clone(v).(U)
		if !fn(userKey, v) {
			return
		}
	}
}

// Put upload the message to kv and local.
func (s *Store[T, U]) Put(ctx context.Context, key string, msg U) error {
	key = s.prefixed(key)
	mu, _ := s.mu.LoadOrCompute(key, mutexCompute)
	mu.Lock()
	defer mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 2*locks.LockTimeout)
	defer cancel()

	if s.l != nil {
		if err := s.l.Lock(ctx, key); err != nil {
			return fmt.Errorf("failed to lock key %s for put. %w", key, err)
		}
		defer s.l.Unlock(ctx, key)
	}

	oldItem, err := s.get(key)
	if err != nil && !errors.Is(err, jetstream.ErrKeyNotFound) {
		s.logger.Error(
			"failed to get old item for watcher update",
			zap.String("key", key),
			zap.Error(err),
		)
	}

	if err := s.put(ctx, key, msg, oldItem); err != nil {
		return err
	}

	return nil
}

const maxPutWriteAttempts = 3

var kvCASRetryBackoff = retry.BackoffConfig{
	InitialDelay: 5 * time.Millisecond,
	MaxDelay:     100 * time.Millisecond,
	Multiplier:   2,
	Jitter:       0.2,
}

func isKVWriteConflict(err error) bool {
	return errors.Is(err, jetstream.ErrKeyExists) ||
		errors.Is(err, jetstream.ErrKeyRevisionMismatch)
}

// PutWithRetry writes a KV value using optimistic CAS and retries transient
// create/update conflicts caused by concurrent writers. Create options apply
// only when the key does not exist, which allows callers to set a TTL.
func PutWithRetry(
	ctx context.Context,
	kv jetstream.KeyValue,
	key string,
	value []byte,
	opts ...jetstream.KVCreateOpt,
) (uint64, int, error) {
	var revision uint64
	retries, err := retry.DoWithBackoff(
		ctx,
		maxPutWriteAttempts,
		retry.NewBackoff(kvCASRetryBackoff),
		func() error {
			entry, err := kv.Get(ctx, key)
			if err == nil {
				revision, err = kv.Update(ctx, key, value, entry.Revision())
				return err
			}
			if errors.Is(err, jetstream.ErrKeyNotFound) {
				revision, err = kv.Create(ctx, key, value, opts...)
			}

			return err
		},
		isKVWriteConflict,
	)

	return revision, retries, err
}

func (s *Store[T, U]) put(ctx context.Context, key string, msg U, oldItem U) error {
	data, err := proto.Marshal(msg)
	if err != nil {
		return fmt.Errorf("failed to marshal proto msg for key %s put. %w", key, err)
	}

	// Concurrent workers may read the same revision before writing. Refresh and
	// retry a bounded number of optimistic-CAS conflicts instead of dropping a
	// logically idempotent projection update.

	rev, retries, err := PutWithRetry(ctx, s.kv, key, data)
	if err != nil {
		return fmt.Errorf("failed to write value for key %s in put. %w", key, err)
	}
	if retries > 0 {
		s.metrics.writeConflicts.WithLabelValues(s.bucket).Add(float64(retries))
		s.logger.Debug(
			"retrying kv write after revision conflict",
			zap.String("key", key),
			zap.Int("retries", retries),
		)
	}

	item := s.updateFromType(key, msg, true)
	// revision == 1 means brand new key created
	if rev == 1 && s.onCreated != nil {
		if err := s.onCreated(ctx, key, item); err != nil {
			s.logger.Error("onCreated hook failed", zap.String("key", key), zap.Error(err))
		}
	} else {
		if s.onUpdate != nil {
			if _, err := s.onUpdate(ctx, oldItem, item); err != nil {
				s.logger.Error("onUpdate hook failed", zap.String("key", key), zap.Error(err))
			}
		}
	}

	return nil
}

// PutIfChanged writes msg only when its protobuf content differs from the
// current value. It avoids redundant KV revisions from idempotent index hooks.
// The returned boolean reports that msg differed during an attempt; a
// concurrent writer can make a later retry a no-op after it was set to true.
func (s *Store[T, U]) PutIfChanged(ctx context.Context, key string, msg U) (bool, error) {
	changed := false
	_, err := s.ComputeUpdate(ctx, key, func(_ string, existing U) (U, bool, error) {
		if existing != nil && proto.Equal(existing, msg) {
			return existing, false, nil
		}
		changed = true
		return msg, true, nil
	})

	return changed, err
}

// ComputeUpdate applies fn to the latest KV snapshot and returns the resulting
// committed/current snapshot as a clone. The function may be invoked again
// when a concurrent writer causes an optimistic-CAS conflict.
func (s *Store[T, U]) ComputeUpdate(
	ctx context.Context,
	key string,
	fn func(key string, existing U) (U, bool, error),
) (U, error) {
	key = s.prefixed(key)

	mu, _ := s.mu.LoadOrCompute(key, mutexCompute)
	mu.Lock()
	defer mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 2*locks.LockTimeout)
	defer cancel()

	if s.l != nil {
		if err := s.l.Lock(ctx, key); err != nil {
			return nil, fmt.Errorf("failed to lock key %s for compute update. %w", key, err)
		}
		defer s.l.Unlock(ctx, key)
	}

	// Always compute from the current KV value. A retry must re-run fn after a
	// revision conflict: reusing the previously marshaled message can otherwise
	// overwrite fields written by another worker with a stale local projection.
	var result U
	_, err := retry.DoWithBackoff(
		ctx,
		maxPutWriteAttempts,
		retry.NewBackoff(kvCASRetryBackoff),
		func() error {
			// A previous attempt may have computed a value but lost its CAS race.
			// Never return that uncommitted result.
			result = nil

			entry, err := s.kv.Get(ctx, key)
			var existing U
			if err == nil {
				existing = U(new(T))
				if err := proto.Unmarshal(entry.Value(), existing); err != nil {
					return fmt.Errorf("failed to unmarshal current value for key %s. %w", key, err)
				}
			} else if !errors.Is(err, jetstream.ErrKeyNotFound) {
				return fmt.Errorf("failed to load current value for key %s. %w", key, err)
			}

			var previous U
			if existing != nil {
				previous = proto.Clone(existing).(U)
			}

			computed, changed, err := fn(key, existing)
			if err != nil {
				return fmt.Errorf("store compute update function call returned error. %w", err)
			}
			if computed == nil {
				s.logger.Error(
					"compute update returned nil, skipping store put",
					zap.String("key", key),
				)
				return nil
			}
			if !changed {
				item := s.updateFromType(key, computed, false)
				result = proto.Clone(item).(U)
				s.logger.Debug("store compute update has not changed state", zap.String("key", key))
				return nil
			}

			data, err := proto.Marshal(computed)
			if err != nil {
				return fmt.Errorf(
					"failed to marshal proto msg for key %s compute update. %w",
					key,
					err,
				)
			}

			if entry == nil {
				_, err = s.kv.Create(ctx, key, data)
			} else {
				_, err = s.kv.Update(ctx, key, data, entry.Revision())
			}
			if err != nil {
				if isKVWriteConflict(err) {
					s.metrics.writeConflicts.WithLabelValues(s.bucket).Inc()
				}
				return fmt.Errorf(
					"failed to write value for key %s in compute update. %w",
					key,
					err,
				)
			}

			item := proto.Clone(computed).(U)
			item = s.updateFromType(key, item, false)
			result = proto.Clone(item).(U)
			if previous == nil && s.onCreated != nil {
				if err := s.onCreated(ctx, key, item); err != nil {
					s.logger.Error("onCreated hook failed", zap.String("key", key), zap.Error(err))
				}
			} else if previous != nil && s.onUpdate != nil {
				if _, err := s.onUpdate(ctx, previous, item); err != nil {
					s.logger.Error("onUpdate hook failed", zap.String("key", key), zap.Error(err))
				}
			}

			return nil
		},
		isKVWriteConflict,
	)
	if err != nil {
		if isKVWriteConflict(err) {
			return nil, fmt.Errorf(
				"failed to write value for key %s in compute update after %d conflicts: %w",
				key,
				maxPutWriteAttempts,
				err,
			)
		}

		return nil, err
	}

	return result, nil
}

func (s *Store[T, U]) Delete(ctx context.Context, key string) error {
	key = s.prefixed(key)

	mu, _ := s.mu.LoadOrCompute(key, mutexCompute)
	mu.Lock()
	defer mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 2*locks.LockTimeout)
	defer cancel()

	if s.l != nil {
		if err := s.l.Lock(ctx, key); err != nil {
			return fmt.Errorf("failed to lock key %s for delete. %w", key, err)
		}
		defer s.l.Unlock(ctx, key)
	}

	item, _ := s.data.Load(key)
	var opts []jetstream.KVDeleteOpt
	if s.purgeMarkerTTL > 0 {
		opts = append(opts, jetstream.PurgeTTL(s.purgeMarkerTTL))
	}
	if err := s.kv.Purge(ctx, key, opts...); err != nil {
		return fmt.Errorf("failed to purge key %s. %w", key, err)
	}

	s.data.Delete(key)
	s.mu.Delete(key)

	if s.onDelete != nil {
		if err := s.onDelete(ctx, key, item); err != nil {
			s.logger.Error("onDelete hook failed", zap.String("key", key), zap.Error(err))
		}
	}

	return nil
}

func (s *Store[T, U]) Clear(ctx context.Context) error {
	keys := s.Keys("")

	errs := multierr.Combine()
	for _, key := range keys {
		if s.ignoredKeys != nil && slices.Contains(s.ignoredKeys, key) {
			continue
		}

		if err := s.Delete(ctx, key); err != nil {
			errs = multierr.Append(errs, err)
		}
	}

	return errs
}

func (s *Store[T, U]) ReadOnly() StoreRO[T, U] {
	return s
}

func (s *Store[T, U]) WatchAll(ctx context.Context) (IKVWatcher[T, U], error) {
	watcher, err := s.kv.Watch(ctx, s.prefix+">", jetstream.UpdatesOnly())
	if err != nil {
		return nil, fmt.Errorf("failed to start kv watch in store. %w", err)
	}

	w := &KVWatcher[T, U]{
		watcher: watcher,
		ch:      make(chan *KeyValueEntry[T, U], 128),
	}

	go func() {
		updateCh := watcher.Updates()
		for {
			select {
			case <-ctx.Done():
				if err := watcher.Stop(); err != nil {
					// Ignore consumer not found and bad subscription errors, as they indicate the watcher is already stopped or invalid.
					if !errors.Is(err, nats.ErrConsumerNotFound) &&
						!errors.Is(err, nats.ErrBadSubscription) {
						s.logger.Error("error while stopping watcher", zap.Error(err))
					}
				} else {
					s.logger.Debug("store watcher done")
				}
				close(w.ch)
				return

			case entry, ok := <-updateCh:
				if !ok {
					s.logger.Warn("store update watcher closed")
					close(w.ch)
					return
				}
				if entry == nil {
					continue
				}

				key := entry.Key()
				if s.ignoredKeys != nil && slices.Contains(s.ignoredKeys, key) {
					continue
				}

				select {
				case w.ch <- &KeyValueEntry[T, U]{
					key:       key,
					operation: entry.Operation(),
					value:     entry.Value(),
					revision:  entry.Revision(),
				}:
				case <-ctx.Done():
					close(w.ch)
					return
				}
			}
		}
	}()

	return w, nil
}

func (s *Store[T, U]) prefixed(key string) string {
	return s.prefix + events.SanitizeKey(key)
}

func (s *Store[T, U]) KV() jetstream.KeyValue {
	return s.kv
}

type IKVWatcher[T any, U protoutils.ProtoMessageWithMerge[T]] interface {
	Stop() error
	Updates() <-chan *KeyValueEntry[T, U]
}

type KVWatcher[T any, U protoutils.ProtoMessageWithMerge[T]] struct {
	watcher jetstream.KeyWatcher
	ch      chan *KeyValueEntry[T, U]
}

func (k *KVWatcher[T, U]) Stop() error {
	return k.watcher.Stop()
}

func (k *KVWatcher[T, U]) Updates() <-chan *KeyValueEntry[T, U] {
	return k.ch
}

type KeyValueEntry[T any, U protoutils.ProtoMessageWithMerge[T]] struct {
	key       string
	operation jetstream.KeyValueOp
	value     []byte
	revision  uint64
}

// Key is the name of the key that was retrieved.
func (k *KeyValueEntry[T, U]) Key() string {
	return k.key
}

// Operation is the operation that was performed on the key.
func (k *KeyValueEntry[T, U]) Operation() jetstream.KeyValueOp {
	return k.operation
}

// Revision is the JetStream KV revision associated with this update.
func (k *KeyValueEntry[T, U]) Revision() uint64 {
	return k.revision
}

// Value is the value of the key that was retrieved.
func (k *KeyValueEntry[T, U]) Value() (U, error) {
	data := U(new(T))
	if err := proto.Unmarshal(k.value, data); err != nil {
		return nil, fmt.Errorf("failed to unmarshal store watcher update. %w", err)
	}

	return data, nil
}
