// Package store implements the server-side cache of the realtime list engine
// (docs/REALTIME_REDESIGN.md, section 5): realtime.Stores with scope
// resolution, the Store and its streaming Sink, and realtime.Objects.
package store

import (
	"context"
	"maps"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/realtime"
)

const (
	DefaultGrace  = 2 * time.Minute
	DefaultBudget = 1 << 30
	// DefaultMaxIdle bounds the Stores kept warm with no reference.
	DefaultMaxIdle = 64
)

// Config builds Stores. Zero values take the defaults.
type Config struct {
	Info      realtime.ClusterInfo
	Projector realtime.Projector
	Sources   realtime.SourceFactory
	// How long an unreferenced Store stays warm (section 5.4).
	Grace time.Duration
	// How many unreferenced Stores stay warm at once; past it the least
	// recently used one stops before its grace ends. Referenced Stores are
	// never evicted for it, so churn cannot deny anyone a Store.
	MaxIdle int
	// Global memory budget across all Stores, in estimated bytes (section
	// 3.3). Negative disables it.
	Budget int64
	// Ingest workers per Store; default min(GOMAXPROCS, 8).
	Workers int
	// Length of each worker's queue and of the commit queue.
	QueueSize int
	// Load plans of Stores without a field selector (realtime package
	// comment, "Load plans"); nil loads every Store by DefaultPlan.
	Plans realtime.LoadPlans
	// Replace realtime.RetireTimeout and realtime.AutoFullSweepLimit when
	// not zero (tests).
	RetireTimeout time.Duration
	AutoLimit     int
	// Start every Store in rows-only mode, as the budget would (tests).
	RowsOnly bool
	// Objects per backfill chunk (backfill.go); default DefaultBackfillChunk.
	BackfillChunk int
	// How long a backfill waits before it remaps Records that only drop
	// cells; default DefaultShrinkDelay, negative for none.
	ShrinkDelay time.Duration
}

// Stores is the realtime.Stores of the app: shared, reference-counted Stores
// with a grace period, a global memory budget, and scope resolution.
type Stores struct {
	ctx    context.Context
	cfg    Config
	budget *budget
	// Debug logging is on (section 21).
	dbg     bool
	nextCov atomic.Uint64

	mu        sync.Mutex
	stores    map[realtime.SourceKey]*Store
	denied    map[contextGVR]bool
	deniedNS  map[contextGVR]map[string]bool
	coverages map[*coverage]struct{}
	closed    bool

	cancels []func()
	wg      sync.WaitGroup
	stop    chan struct{}
}

var _ realtime.Stores = (*Stores)(nil)

// New starts Stores. ctx carries the logger only; Close stops everything.
func New(ctx context.Context, cfg Config) *Stores {
	if cfg.Grace == 0 {
		cfg.Grace = DefaultGrace
	}
	if cfg.Budget == 0 {
		cfg.Budget = DefaultBudget
	}
	if cfg.MaxIdle <= 0 {
		cfg.MaxIdle = DefaultMaxIdle
	}
	if cfg.Workers <= 0 {
		cfg.Workers = min(runtime.GOMAXPROCS(0), 8)
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 256
	}
	if cfg.BackfillChunk <= 0 {
		cfg.BackfillChunk = DefaultBackfillChunk
	}
	switch {
	case cfg.ShrinkDelay == 0:
		cfg.ShrinkDelay = DefaultShrinkDelay
	case cfg.ShrinkDelay < 0:
		cfg.ShrinkDelay = 0
	}
	s := &Stores{
		ctx:       context.WithoutCancel(ctx),
		cfg:       cfg,
		stores:    map[realtime.SourceKey]*Store{},
		denied:    map[contextGVR]bool{},
		deniedNS:  map[contextGVR]map[string]bool{},
		coverages: map[*coverage]struct{}{},
		stop:      make(chan struct{}),
		dbg:       realtime.DebugEnabled(ctx),
	}
	s.budget = newBudget(cfg.Budget)
	s.cancels = append(s.cancels,
		cfg.Projector.OnColumnsChanged(func(gvr string) {
			for _, st := range s.storesOf(func(k realtime.SourceKey) bool { return k.GVR == gvr }) {
				st.requestBackfill(false, nil)
				st.readAgain()
			}
		}),
		cfg.Projector.OnReproject(func(contextName, gvr string, keys []realtime.ObjectKey) {
			for _, st := range s.storesOf(func(k realtime.SourceKey) bool {
				return k.GVR == gvr && (contextName == "" || k.Context == contextName)
			}) {
				st.requestBackfill(true, keys)
			}
		}),
		cfg.Info.OnChange(func(context string) { go s.infoChanged(context) }),
	)
	if cfg.Plans != nil {
		s.cancels = append(s.cancels, cfg.Plans.OnChange(func(context string) { go s.planChanged(context) }))
	}
	s.wg.Go(s.enforceLoop)
	return s
}

// Close stops every Store and Source.
func (s *Stores) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	list := slices.Collect(maps.Values(s.stores))
	s.stores = map[realtime.SourceKey]*Store{}
	for _, st := range list {
		st.removed = true
		if st.grace != nil {
			st.grace.Stop()
		}
	}
	s.mu.Unlock()
	for _, c := range s.cancels {
		c()
	}
	close(s.stop)
	s.wg.Wait()
	var wg sync.WaitGroup
	for _, st := range list {
		wg.Go(st.shutdown)
	}
	wg.Wait()
}

func (s *Stores) storesOf(match func(realtime.SourceKey) bool) []*Store {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*Store
	for k, st := range s.stores {
		if match(k) {
			out = append(out, st)
		}
	}
	return out
}

func (s *Stores) Acquire(_ context.Context, key realtime.SourceKey) (realtime.Store, func(), error) {
	if err := validateKey(key.GVR, key.FieldSelector); err != nil {
		return nil, nil, err
	}
	st := s.acquire(key)
	var once sync.Once
	return st, func() { once.Do(func() { s.release(st) }) }, nil
}

func (s *Stores) AcquireExisting(_ context.Context, key realtime.SourceKey) (realtime.Store, func(), bool) {
	s.mu.Lock()
	_, ok := s.stores[key]
	if !ok {
		s.mu.Unlock()
		return nil, nil, false
	}
	st := s.acquireLocked(key)
	var once sync.Once
	return st, func() { once.Do(func() { s.release(st) }) }, true
}

func (s *Stores) acquire(key realtime.SourceKey) *Store {
	s.mu.Lock()
	return s.acquireLocked(key)
}

// acquireLocked is acquire with mu held; it unlocks.
func (s *Stores) acquireLocked(key realtime.SourceKey) *Store {
	st := s.stores[key]
	fresh := st == nil
	if fresh {
		st = newStore(s, key)
		if s.closed {
			st.removed = true
		} else {
			s.stores[key] = st
		}
	}
	st.refs++
	warm := !fresh && st.grace != nil
	if st.grace != nil {
		st.grace.Stop()
		st.grace = nil
	}
	closed := s.closed
	refs, idleFor := st.refs, time.Duration(0)
	if warm {
		idleFor = time.Since(st.lastUsed)
	}
	s.mu.Unlock()
	if s.dbg {
		status := st.Status()
		slox.Debug(s.ctx, "rt.store.acquire", "store", realtime.LogKey(key), "refs", refs, "fresh", fresh, "warm", warm,
			"idle_ms", realtime.Ms(idleFor), "state", realtime.StateName(status.State), "records", st.Len())
	}
	if fresh {
		if closed {
			go st.shutdown()
		} else {
			st.start()
		}
	}
	return st
}

func (s *Stores) release(st *Store) {
	s.mu.Lock()
	st.refs--
	st.lastUsed = time.Now()
	if s.dbg {
		grace := s.cfg.Grace
		if st.key.IsSingleObject() {
			grace = 0
		}
		slox.Debug(s.ctx, "rt.store.release", "store", realtime.LogKey(st.key), "refs", st.refs, "removed", st.removed,
			"grace_s", grace.Seconds())
	}
	if st.refs > 0 || st.removed {
		s.mu.Unlock()
		return
	}
	if st.key.IsSingleObject() {
		s.removeLocked(st)
		s.mu.Unlock()
		if s.dbg {
			slox.Debug(s.ctx, "rt.store.expire", "store", realtime.LogKey(st.key), "idle_ms", 0, "reason", "single_object")
		}
		go st.shutdown()
		return
	}
	// Timers are compared by identity: a release, re-acquire and release
	// within the grace period must not let the first timer stop the Store.
	var timer *time.Timer
	timer = time.AfterFunc(s.cfg.Grace, func() {
		s.mu.Lock()
		if st.grace != timer || st.refs > 0 || st.removed {
			s.mu.Unlock()
			return
		}
		st.grace = nil
		s.removeLocked(st)
		s.mu.Unlock()
		if s.dbg {
			slox.Debug(s.ctx, "rt.store.expire", "store", realtime.LogKey(st.key), "idle_ms", realtime.Ms(time.Since(st.lastUsed)))
		}
		st.shutdown()
	})
	st.grace = timer
	evicted := s.trimIdleLocked()
	s.mu.Unlock()
	// Shutting down waits for the Source; the releasing Session must not.
	for _, e := range evicted {
		go e.shutdown()
	}
}

// trimIdleLocked takes the least recently used unreferenced Stores out while
// more than MaxIdle are warm, and returns them for shutting down after
// unlocking. Only unreferenced Stores count, so a client churning watches
// costs other windows at most their warm Stores, never a Store they hold or
// a new one. Callers hold mu.
func (s *Stores) trimIdleLocked() []*Store {
	var idle []*Store
	for _, st := range s.stores {
		if st.refs == 0 && !st.removed {
			idle = append(idle, st)
		}
	}
	if len(idle) <= s.cfg.MaxIdle {
		return nil
	}
	slices.SortFunc(idle, func(a, b *Store) int { return a.lastUsed.Compare(b.lastUsed) })
	evict := idle[:len(idle)-s.cfg.MaxIdle]
	for _, st := range evict {
		s.removeLocked(st)
		if s.dbg {
			slox.Debug(s.ctx, "rt.store.evict", "store", realtime.LogKey(st.key), "reason", "max_idle", "max_idle", s.cfg.MaxIdle)
		}
	}
	return evict
}

// removeLocked takes st out of the map; the caller shuts it down after
// unlocking. Callers hold mu.
func (s *Stores) removeLocked(st *Store) {
	st.removed = true
	if st.grace != nil {
		st.grace.Stop()
		st.grace = nil
	}
	if s.stores[st.key] == st {
		delete(s.stores, st.key)
	}
}

func (s *Stores) Lookup(key realtime.SourceKey) realtime.Store {
	s.mu.Lock()
	st := s.stores[key]
	s.mu.Unlock()
	if st == nil || st.Status().State != realtime.StateLive {
		return nil
	}
	return st
}

func (s *Stores) Normalize(sc realtime.Scope) realtime.Scope {
	ns := slices.Clone(sc.Namespaces)
	slices.Sort(ns)
	ns = slices.Compact(ns)
	if namespaced, known := s.cfg.Info.Namespaced(sc.Context, sc.GVR); (known && !namespaced) || len(ns) == 0 {
		ns = nil
	}
	sc.Namespaces = ns
	return sc
}

// storeStateChanged reacts to a Source's new state: a 403 on a list that is
// not narrowed by a field selector marks that scope as denied, and every
// Coverage using the Store is resolved again (section 5.2).
func (s *Stores) storeStateChanged(st *Store, state realtime.SourceState) {
	if state != realtime.StateForbidden || st.key.FieldSelector != "" {
		return
	}
	cg := contextGVR{st.key.Context, st.key.GVR}
	s.mu.Lock()
	if s.stores[st.key] != st {
		s.mu.Unlock()
		return
	}
	if st.key.Namespace == "" {
		s.denied[cg] = true
	} else {
		if s.deniedNS[cg] == nil {
			s.deniedNS[cg] = map[string]bool{}
		}
		s.deniedNS[cg][st.key.Namespace] = true
	}
	s.mu.Unlock()
	slox.Info(s.ctx, "realtime store: list forbidden, resolving scopes again", "context", cg.context, "gvr", cg.gvr, "namespace", st.key.Namespace)
	s.reresolve("forbidden", func(c *coverage) bool { return c.uses(st.key) })
}

// infoChanged handles a discovery or permissions refresh of context: the
// 403 marks are forgotten, Stores that gave up (forbidden, unsupported, or
// no Source at all) retry, and every Coverage of the context resolves again.
// Sources in StateError are already retrying with backoff.
func (s *Stores) infoChanged(context string) {
	s.mu.Lock()
	for cg := range s.denied {
		if cg.context == context {
			delete(s.denied, cg)
		}
	}
	for cg := range s.deniedNS {
		if cg.context == context {
			delete(s.deniedNS, cg)
		}
	}
	var retry []*Store
	for k, st := range s.stores {
		if k.Context != context || st.tooLarge {
			continue
		}
		switch st.Status().State {
		case realtime.StateForbidden, realtime.StateUnsupported:
			retry = append(retry, st)
		case realtime.StateError:
			if !st.sourceRunning() {
				retry = append(retry, st)
			}
		}
	}
	s.mu.Unlock()
	for _, st := range retry {
		st.restartSource()
	}
	s.reresolve("cluster_info_changed", func(c *coverage) bool { return c.scope.Context == context })
}

func (s *Stores) reresolve(trigger string, match func(*coverage) bool) {
	s.mu.Lock()
	list := slices.Collect(maps.Keys(s.coverages))
	s.mu.Unlock()
	for _, c := range list {
		if match(c) {
			c.resolve(s.ctx, trigger)
		}
	}
}

func (s *Stores) AcquireScope(ctx context.Context, sc realtime.Scope) (realtime.Coverage, func(), error) {
	if err := validateKey(sc.GVR, sc.FieldSelector); err != nil {
		return nil, nil, err
	}
	c := &coverage{parent: s, scope: s.Normalize(sc), id: s.nextCov.Add(1)}
	s.mu.Lock()
	s.coverages[c] = struct{}{}
	s.mu.Unlock()
	c.resolve(ctx, "acquire")
	if info, ok := s.cfg.Info.(realtime.AccessRechecker); ok && c.Current().Status.State == realtime.StateForbidden {
		info.RecheckAccess(c.scope.Context)
	}
	var once sync.Once
	return c, func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.coverages, c)
			s.mu.Unlock()
			c.close()
		})
	}, nil
}

// Stats is a snapshot of the cache for diagnostics and tests.
type Stats struct {
	Stores   int
	Records  int
	Bytes    int64
	Budget   int64
	RowsOnly int
	TooLarge int
}

func (s *Stores) Stats() Stats {
	s.mu.Lock()
	list := slices.Collect(maps.Values(s.stores))
	s.mu.Unlock()
	out := Stats{Stores: len(list), Bytes: s.budget.used(), Budget: s.budget.limit()}
	for _, st := range list {
		out.Records += st.Len()
		if st.RowsOnly() {
			out.RowsOnly++
		}
		if st.Status().State == realtime.StateTooLarge {
			out.TooLarge++
		}
	}
	return out
}
