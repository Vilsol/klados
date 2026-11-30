package store

import (
	"cmp"
	"math"
	"slices"
	"sync/atomic"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/realtime"
)

const tooLargeMessage = "Too large to cache; narrow the namespace selection"

// budget is the global estimate of cache memory (section 3.3). Committers add
// to it; the enforcement loop acts when it is exceeded and when it frees up.
type budget struct {
	limitB atomic.Int64
	bytes  atomic.Int64
	kick   chan struct{}
}

func newBudget(limit int64) *budget {
	b := &budget{kick: make(chan struct{}, 1)}
	b.limitB.Store(limit)
	return b
}

func (b *budget) used() int64  { return b.bytes.Load() }
func (b *budget) limit() int64 { return b.limitB.Load() }

func (b *budget) add(delta int64) {
	if limit := b.limit(); b.bytes.Add(delta) > limit && limit > 0 {
		b.signal()
	}
}

// SetBudget changes the cache budget at runtime (a settings change); a
// negative limit disables it.
func (s *Stores) SetBudget(limit int64) {
	s.budget.limitB.Store(limit)
	s.budget.signal()
}

func (b *budget) signal() {
	select {
	case b.kick <- struct{}{}:
	default:
	}
}

func (s *Stores) kickBudget() { s.budget.signal() }

func (s *Stores) enforceLoop() {
	for {
		select {
		case <-s.stop:
			return
		case <-s.budget.kick:
		}
		s.enforce()
	}
}

// enforce brings the cache under budget in the order of section 3.3: evict
// idle Stores, least recently used first; then drop the object bytes of
// first-sweep entries a step already replaced (section 22.4: they are never
// shown again unless the step deletes the object, and cost no relist); then
// drop the stored objects of the largest Stores (rows-only mode); then
// refuse the newest Stores with TOO_LARGE. Afterwards Stores refused earlier retry, and rows-only Stores
// get their objects back, if they now fit.
func (s *Stores) enforce() {
	for s.budget.limit() > 0 && s.budget.used() > s.budget.limit() {
		if st := s.pick(func(st *Store) bool { return st.refs == 0 }, func(a, b *Store) bool { return a.lastUsed.Before(b.lastUsed) }); st != nil {
			slox.Info(s.ctx, "realtime cache over budget: evicting an idle store", "key", st.key, "bytes", st.Bytes())
			s.budgetLine("evict", st)
			s.mu.Lock()
			s.removeLocked(st)
			s.mu.Unlock()
			st.shutdown()
			continue
		}
		if st := s.mostSuperseded(); st != nil {
			s.budgetLine("drop_superseded", st)
			st.wait(st.dropSuperseded())
			continue
		}
		if st := s.pick(func(st *Store) bool { return !st.RowsOnly() && st.objectBytes() > 0 }, func(a, b *Store) bool { return a.objectBytes() > b.objectBytes() }); st != nil {
			slox.Info(s.ctx, "realtime cache over budget: switching a store to rows-only", "key", st.key, "bytes", st.Bytes())
			s.budgetLine("rows_only", st)
			// The first sweep's bytes go at retirement anyway: the restore
			// rule compares what the steps hold.
			dropped := st.objectBytes() - st.firstObjectBytes()
			s.mu.Lock()
			st.droppedSize = dropped
			s.mu.Unlock()
			st.wait(st.dropObjects())
			continue
		}
		if st := s.pick(func(st *Store) bool { return !st.tooLarge && st.Bytes() > 0 }, func(a, b *Store) bool { return a.created.After(b.created) }); st != nil {
			slox.Warn(s.ctx, "realtime cache over budget: refusing a store", "key", st.key, "bytes", st.Bytes())
			s.budgetLine("refuse", st)
			s.cut(st)
			continue
		}
		break
	}
	s.retryTooLarge()
	s.restoreRowsOnly()
}

// mostSuperseded is the Store with the most object bytes in first-sweep
// entries a step has replaced, or nil.
func (s *Stores) mostSuperseded() *Store {
	s.mu.Lock()
	list := make([]*Store, 0, len(s.stores))
	for _, st := range s.stores {
		if !st.removed {
			list = append(list, st)
		}
	}
	s.mu.Unlock()
	var best *Store
	var most int64
	for _, st := range list {
		if n := st.supersededBytes(); n > most {
			best, most = st, n
		}
	}
	return best
}

// budgetLine is the debug log's line for one budget decision.
func (s *Stores) budgetLine(action string, st *Store) {
	if s.dbg {
		slox.Debug(s.ctx, "rt.store.budget", "action", action, "store", realtime.LogKey(st.key), "bytes", st.Bytes(),
			"object_bytes", st.objectBytes(), "used", s.budget.used(), "limit", s.budget.limit())
	}
}

func (s *Stores) free() int64 {
	if s.budget.limit() <= 0 {
		return math.MaxInt64
	}
	return s.budget.limit() - s.budget.used()
}

// restoreRowsOnly gives rows-only Stores their objects back, smallest first,
// while the free budget holds half again what each dropped; the Store
// relists to get them. The headroom keeps a Store from flapping between the
// two modes.
func (s *Stores) restoreRowsOnly() {
	if s.cfg.RowsOnly {
		return
	}
	free := s.free()
	s.mu.Lock()
	var list []*Store
	for _, st := range s.stores {
		if st.RowsOnly() && !st.tooLarge && !st.removed {
			list = append(list, st)
		}
	}
	slices.SortFunc(list, func(a, b *Store) int { return cmp.Compare(a.droppedSize, b.droppedSize) })
	var restore []*Store
	for _, st := range list {
		need := st.droppedSize + st.droppedSize/2
		if need > free {
			break
		}
		free -= need
		restore = append(restore, st)
	}
	s.mu.Unlock()
	for _, st := range restore {
		slox.Info(s.ctx, "realtime cache: budget freed, relisting a rows-only store with its objects", "key", st.key)
		s.budgetLine("restore_objects", st)
		st.rowsOnly.Store(false)
		st.requestRelist()
	}
}

// pick returns the best Store by less among those matching ok, which runs
// under mu.
func (s *Stores) pick(ok func(*Store) bool, less func(a, b *Store) bool) *Store {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best *Store
	for _, st := range s.stores {
		if st.removed || !ok(st) {
			continue
		}
		if best == nil || less(st, best) {
			best = st
		}
	}
	return best
}

func (st *Store) objectBytes() int64 {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.objBytes
}

// superseded reports whether rec, the first sweep's entry of its UID, is
// replaced by a step's entry and not shown. Callers hold mu.
func (st *Store) superseded(rec *realtime.Record) bool {
	return rec.Object != nil && st.byUID[rec.UID] != rec && st.heldByStep(rec.UID)
}

// supersededBytes is the object bytes of first-sweep entries a step has
// replaced.
func (st *Store) supersededBytes() int64 {
	st.mu.RLock()
	defer st.mu.RUnlock()
	var n int64
	if f := st.first; f != nil {
		for _, rec := range f.entries {
			if st.superseded(rec) {
				n += int64(len(rec.Object))
			}
		}
	}
	return n
}

// firstObjectBytes is the object bytes the first sweep's entries hold.
func (st *Store) firstObjectBytes() int64 {
	st.mu.RLock()
	defer st.mu.RUnlock()
	var n int64
	for _, f := range []*step{st.first, st.frozen} {
		if f == nil {
			continue
		}
		for _, rec := range f.entries {
			n += int64(len(rec.Object))
		}
	}
	return n
}

// dropSuperseded drops the object bytes of first-sweep entries a step has
// replaced. They are not shown; should one be shown again (its step deletes
// the object), it is reprojected by remapping or relisted, like a rows-only
// Record.
func (st *Store) dropSuperseded() chan struct{} {
	return st.barrier(func(t *tx) {
		f := st.first
		if f == nil {
			return
		}
		for uid, rec := range f.entries {
			if !st.superseded(rec) {
				continue
			}
			cp := *rec
			cp.Object = nil
			f.entries[uid] = &cp
			t.account(rec, &cp)
		}
	})
}

// cut stops st's Sources and empties it with StateTooLarge.
func (s *Stores) cut(st *Store) {
	size := st.Bytes()
	s.mu.Lock()
	st.tooLarge = true
	st.refused.Store(true)
	st.cutSize = max(st.cutSize, size)
	s.mu.Unlock()
	st.stopSources(true)
	st.wait(st.clearRecords(realtime.Status{State: realtime.StateTooLarge, Message: tooLargeMessage}))
}

// retryTooLarge restarts refused Stores, smallest first, while the free
// budget holds half again what each had reached when it was refused.
func (s *Stores) retryTooLarge() {
	s.mu.Lock()
	var refused []*Store
	for _, st := range s.stores {
		if st.tooLarge && !st.removed {
			refused = append(refused, st)
		}
	}
	slices.SortFunc(refused, func(a, b *Store) int { return int(a.cutSize - b.cutSize) })
	free := s.free()
	var retry []*Store
	for _, st := range refused {
		need := st.cutSize + st.cutSize/2
		if need > free {
			break
		}
		free -= need
		st.tooLarge = false
		st.refused.Store(false)
		retry = append(retry, st)
	}
	s.mu.Unlock()
	for _, st := range retry {
		slox.Info(s.ctx, "realtime cache: budget freed, retrying a refused store", "key", st.key)
		s.budgetLine("retry_refused", st)
		// It holds no Records any more, so it starts over by its plan,
		// with objects. rowsOnly is reset here, not only in the restart, so
		// restoreRowsOnly below does not relist it as well.
		st.rowsOnly.Store(st.parent.cfg.RowsOnly)
		st.sourcesOn()
		st.barrier(func(t *tx) { t.restart(st.plan, "retry_refused") })
	}
}
