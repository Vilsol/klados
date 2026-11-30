package store

import (
	"sync"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
)

// sink is a Store's write side for one run of its Source. Calls are
// serialised by mu, so a Source that strays from its Run goroutine stays
// safe; calls from a replaced run (gen) are ignored.
type sink struct {
	st  *Store
	gen uint64

	mu   sync.Mutex
	open bool
	// Unchanged objects of the open snapshot not even queued (debug log).
	skipped int
	// seen holds the UIDs upserted since BeginReplace. It is owned by the
	// Source side and handed to the committer at EndReplace.
	seen map[string]struct{}
}

var _ realtime.Sink = (*sink)(nil)

func (s *sink) stale() bool { return s.st.srcGen.Load() != s.gen }

func (s *sink) BeginReplace() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stale() {
		return
	}
	s.open = true
	s.seen = make(map[string]struct{}, max(64, s.st.Len()))
	if d := s.st.d; d != nil {
		s.skipped = 0
		d.beginLoad()
	}
}

// ReportLoad takes the Source's totals for the debug log's load summary.
func (s *sink) ReportLoad(l realtime.LoadStats) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.st.d; d != nil && !s.stale() {
		d.reportSource(l)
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
	// Fast path for relists: an unchanged object computed against the
	// current column set is not even queued. The committer repeats the check
	// for objects that raced through.
	if rv := obj.GetResourceVersion(); rv != "" {
		if cur := st.Get(uid); cur != nil && cur.ResourceVersion == rv && cur.Columns == st.parent.cfg.Projector.Columns(st.key.GVR) && st.complete(cur) {
			if s.open && st.d != nil {
				s.skipped++
			}
			return
		}
	}
	st.enqueue(st.shardOf(uid), job{kind: jobUpsert, obj: obj})
}

func (s *sink) Delete(uid, _ string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stale() || uid == "" {
		return
	}
	if s.open {
		delete(s.seen, uid)
	}
	s.st.enqueue(s.st.shardOf(uid), job{kind: jobDelete, uid: uid})
}

func (s *sink) EndReplace(string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stale() || !s.open {
		return
	}
	seen, skipped := s.seen, s.skipped
	s.open, s.seen = false, nil
	st := s.st
	st.barrier(func(t *tx) {
		st.relistPending.Store(false)
		removed := 0
		for uid, rec := range st.byUID {
			if _, ok := seen[uid]; !ok {
				t.remove(rec)
				removed++
			}
		}
		if d := st.d; d != nil {
			records := len(st.byUID)
			t.after = append(t.after, func() { d.endLoad(st.key, records, removed, skipped) })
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
	st := s.st
	st.barrier(func(t *tx) {
		if st.status.State == realtime.StateTooLarge {
			return
		}
		prev := st.status.State
		t.setStatus(status)
		// A 403 is reported again even when the Store already was
		// FORBIDDEN: after a permissions refresh forgot the mark, a Source
		// restarted on the same Store may refuse straight away.
		if status.State != prev || status.State == realtime.StateForbidden {
			t.after = append(t.after, func() { go st.parent.storeStateChanged(st, status.State) })
		}
	})
}
