package store

import (
	"sync"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
)

// sink is a Store's write side for one run of one step's Source. Calls are
// serialised by mu, so a Source that strays from its Run goroutine stays
// safe; calls from a stopped step or a replaced run (gen) are ignored.
type sink struct {
	st   *Store
	step *step
	gen  uint64

	mu   sync.Mutex
	open bool
	// Unchanged objects of the open snapshot not even queued (debug log).
	skipped int
	// seen holds the UIDs upserted since BeginReplace. It is owned by the
	// Source side and handed to the committer at EndReplace.
	seen map[string]struct{}
	// The number of the last delete queued: until it is applied the index
	// may still hold what it deletes, so the unchanged shortcut is off.
	lastDelete uint64
}

var _ realtime.Sink = (*sink)(nil)

func (s *sink) stale() bool { return s.step.dead.Load() || s.step.gen.Load() != s.gen }

func (s *sink) BeginReplace() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stale() {
		return
	}
	s.open = true
	s.step.listing.Store(true)
	s.seen = make(map[string]struct{}, max(64, s.st.stepLen(s.step)))
	if d := s.st.d; d != nil {
		s.skipped = 0
		d.beginLoad(s.step.load)
	}
}

// ReportLoad takes the Source's totals for the debug log's load summary.
func (s *sink) ReportLoad(l realtime.LoadStats) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.st.d; d != nil && !s.stale() {
		d.reportSource(s.step.load, l)
	}
}

func (s *sink) Upsert(obj *unstructured.Unstructured) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stale() || obj == nil {
		return
	}
	uid := string(obj.GetUID())
	if uid == "" {
		return
	}
	st := s.st
	if s.open {
		s.seen[uid] = struct{}{}
	}
	// Fast path for relists: an object unchanged in this step, computed
	// against the current column set, is not even queued. The committer
	// repeats the check for objects that raced through.
	if rv := obj.GetResourceVersion(); rv != "" && st.applied.Load() >= s.lastDelete {
		if cur := st.entry(s.step, uid); cur != nil && cur.ResourceVersion == rv && cur.Columns == st.parent.cfg.Projector.Columns(st.key.GVR) && st.complete(cur) {
			if s.open && st.d != nil {
				s.skipped++
			}
			return
		}
	}
	st.enqueue(st.shardOf(uid), job{kind: jobUpsert, step: s.step, obj: obj})
}

func (s *sink) Delete(uid, resourceVersion string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stale() || uid == "" {
		return
	}
	if s.open {
		delete(s.seen, uid)
	}
	s.lastDelete = s.st.enqueueSeq(s.st.shardOf(uid), job{kind: jobDelete, step: s.step, uid: uid, rv: resourceVersion})
}

func (s *sink) EndReplace(resourceVersion string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stale() || !s.open {
		return
	}
	seen, skipped, step := s.seen, s.skipped, s.step
	s.open, s.seen = false, nil
	st := s.st
	st.barrier(func(t *tx) {
		if step.dead.Load() {
			return
		}
		st.relistPending.Store(false)
		step.listing.Store(false)
		removed := 0
		if st.multi {
			step.advance(resourceVersion)
			// Tombstones past RetireTimeout may wait for this list only.
			defer t.pruneAllTombs()
			for uid := range step.entries {
				if _, ok := seen[uid]; !ok {
					t.dropEntry(step, uid)
					removed++
				}
			}
		} else {
			for uid, rec := range st.byUID {
				if _, ok := seen[uid]; !ok {
					t.remove(rec)
					removed++
				}
			}
		}
		if d := st.d; d != nil {
			records := len(st.byUID)
			t.after = append(t.after, func() { d.endLoad(st.key, step, records, removed, skipped) })
		}
	})
}

// progress is Status.Loaded and Expected for a status set while a snapshot
// with loaded objects is open, or not.
func progress(open bool, loaded int, expected int64) (int64, int64) {
	if !open {
		return 0, 0
	}
	if expected > 0 {
		expected = max(expected, int64(loaded))
	}
	return int64(loaded), expected
}

func (s *sink) SetStatus(status realtime.Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stale() {
		return
	}
	status.Loaded, status.Expected = progress(s.open, len(s.seen), status.Expected)
	step := s.step
	s.st.barrier(func(t *tx) { t.stepStatus(step, status) })
}

// stepStatus applies a status step's Source set.
func (t *tx) stepStatus(s *step, status realtime.Status) {
	st := t.st
	if s.dead.Load() || st.status.State == realtime.StateTooLarge {
		return
	}
	s.status = status
	realtime.KeepProgress(&s.last, status)
	// A list that failed has no snapshot open any more: its retry lists again
	// from after whatever was deleted meanwhile (a step that keeps failing
	// must not hold tombstones).
	if listFailed(status.State) && s.listing.CompareAndSwap(true, false) && st.multi {
		t.pruneAllTombs()
		t.armNextTomb()
	}
	if status.State == realtime.StateInvalidQuery && !st.fellBack && !st.plan.IsDefault() {
		t.fallBack("fallback_400")
		return
	}
	prev := st.status.State
	if st.multi {
		t.advance()
		t.refresh(true)
	} else {
		t.setStatus(status)
	}
	// A 403 is reported again even when the Store already was FORBIDDEN:
	// after a permissions refresh forgot the mark, a Source restarted on the
	// same Store may refuse straight away.
	if cur := st.status.State; cur != prev || (cur == realtime.StateForbidden && status.State == realtime.StateForbidden) {
		t.after = append(t.after, func() { go st.parent.storeStateChanged(st, cur) })
	}
}

// listFailed reports whether a step's state means no list of it is under
// way: anything but loading (SYNCING, RELISTING) or not yet reported. LIVE
// and POLLING follow an EndReplace, which closed the snapshot already.
func listFailed(state realtime.SourceState) bool {
	switch state {
	case realtime.StateSyncing, realtime.StateRelisting, realtime.StateUnspecified:
		return false
	}
	return true
}

// entry is s's entry for uid: the visible Record in single mode.
func (st *Store) entry(s *step, uid string) *realtime.Record {
	st.mu.RLock()
	defer st.mu.RUnlock()
	if s.entries == nil {
		return st.byUID[uid]
	}
	return s.entries[uid]
}

// stepLen is how many entries s holds: the Store's Records in single mode.
func (st *Store) stepLen(s *step) int {
	st.mu.RLock()
	defer st.mu.RUnlock()
	if s.entries == nil {
		return len(st.byUID)
	}
	return len(s.entries)
}
