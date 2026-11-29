package store

import (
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
		if s.budget.limit() > 0 {
			s.enforce()
		}
	}
}

// enforce brings the cache under budget in the order of section 3.3: evict
// idle Stores, least recently used first; then drop the stored objects of the
// largest Stores (rows-only mode); then refuse the newest Stores with
// TOO_LARGE. Afterwards Stores refused earlier retry if they now fit.
func (s *Stores) enforce() {
	for s.budget.used() > s.budget.limit() {
		if st := s.pick(func(st *Store) bool { return st.refs == 0 }, func(a, b *Store) bool { return a.lastUsed.Before(b.lastUsed) }); st != nil {
			slox.Info(s.ctx, "realtime cache over budget: evicting an idle store", "key", st.key, "bytes", st.Bytes())
			s.mu.Lock()
			s.removeLocked(st)
			s.mu.Unlock()
			st.shutdown()
			continue
		}
		if st := s.pick(func(st *Store) bool { return !st.RowsOnly() && st.objectBytes() > 0 }, func(a, b *Store) bool { return a.objectBytes() > b.objectBytes() }); st != nil {
			slox.Info(s.ctx, "realtime cache over budget: switching a store to rows-only", "key", st.key, "bytes", st.Bytes())
			st.wait(st.dropObjects())
			continue
		}
		if st := s.pick(func(st *Store) bool { return !st.tooLarge && st.Bytes() > 0 }, func(a, b *Store) bool { return a.created.After(b.created) }); st != nil {
			slox.Warn(s.ctx, "realtime cache over budget: refusing a store", "key", st.key, "bytes", st.Bytes())
			s.cut(st)
			continue
		}
		break
	}
	s.retryTooLarge()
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

// cut stops st's Source and empties it with StateTooLarge.
func (s *Stores) cut(st *Store) {
	size := st.Bytes()
	s.mu.Lock()
	st.tooLarge = true
	st.cutSize = max(st.cutSize, size)
	s.mu.Unlock()
	st.srcMu.Lock()
	st.stopSourceLocked()
	st.srcMu.Unlock()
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
	free := s.budget.limit() - s.budget.used()
	var retry []*Store
	for _, st := range refused {
		need := st.cutSize + st.cutSize/2
		if need > free {
			break
		}
		free -= need
		st.tooLarge = false
		retry = append(retry, st)
	}
	s.mu.Unlock()
	for _, st := range retry {
		slox.Info(s.ctx, "realtime cache: budget freed, retrying a refused store", "key", st.key)
		st.srcMu.Lock()
		st.stopSourceLocked()
		st.wait(st.barrier(func(t *tx) { t.setStatus(realtime.Status{State: realtime.StateSyncing}) }))
		st.startSourceLocked()
		st.srcMu.Unlock()
	}
}
