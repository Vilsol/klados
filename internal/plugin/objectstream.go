package plugin

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/Vilsol/klados/internal/realtime"
)

// ObjectStreamLimit caps a frontend plugin's ctx.k8s.watch: a stream whose
// scope holds more objects fails and the plugin should use a view instead.
// Assumed for question 10 of docs/REALTIME_REDESIGN.md, not yet confirmed by
// the owner.
const ObjectStreamLimit = 2000

var ErrTooManyObjects = errors.New("too many objects for an object stream")

// ObjectEvent is one delivery of an object stream. Object is the stripped
// object JSON; empty for DELETED and in rows-only Stores. Fidelity is what
// Object holds (realtime.ObjectEvent).
type ObjectEvent struct {
	Type      string
	UID       string
	Namespace string
	Name      string
	Object    []byte
	Fidelity  realtime.Fidelity
}

// ObjectStream is the server side of a frontend plugin's ctx.k8s.watch
// (section 9, "object stream"): a Store subscription turned into a snapshot
// followed by changes, latest-wins per object, pulled by the Session when it
// has credit. The Store calls OnChanges on its publisher goroutine; that only
// records the newest state per UID and calls notify. A delivery may still
// arrive once after Close (package rule 5 of internal/realtime); closed is
// checked first.
type ObjectStream struct {
	limit   int
	notify  func()
	release func()

	mu       sync.Mutex
	cancel   func()
	snapshot []ObjectEvent
	snapDone bool
	pending  map[string]ObjectEvent
	order    []string
	count    int
	err      error
	closed   bool
}

// OpenObjectStream acquires key's Store and starts the stream. notify is
// called (from any goroutine, quickly) whenever Next has something new.
func OpenObjectStream(ctx context.Context, stores realtime.Stores, key realtime.SourceKey, limit int, notify func()) (*ObjectStream, error) {
	if stores == nil {
		return nil, fmt.Errorf("object streams require the realtime list engine")
	}
	if limit <= 0 {
		limit = ObjectStreamLimit
	}
	st, release, err := stores.Acquire(ctx, key)
	if err != nil {
		return nil, err
	}
	s := &ObjectStream{limit: limit, notify: notify, release: release, pending: map[string]ObjectEvent{}}
	snapshot, cancel := st.Subscribe(s)
	s.mu.Lock()
	s.cancel = cancel
	s.count += len(snapshot) // what changed since it was taken is counted already
	if s.count > limit {
		s.fail()
	} else {
		s.snapshot = make([]ObjectEvent, 0, len(snapshot))
		for _, rec := range snapshot {
			s.snapshot = append(s.snapshot, event("ADDED", rec))
		}
	}
	s.mu.Unlock()
	notify()
	return s, nil
}

func event(typ string, rec *realtime.Record) ObjectEvent {
	ev := ObjectEvent{Type: typ, UID: rec.UID, Namespace: rec.Namespace, Name: rec.Name}
	if typ != "DELETED" {
		ev.Object, ev.Fidelity = rec.Object.JSON(), rec.Fidelity()
	}
	return ev
}

// fail ends the stream with ErrTooManyObjects. Callers hold mu.
func (s *ObjectStream) fail() {
	s.err = fmt.Errorf("%w: %w", ErrTooManyObjects, realtime.Errorf(realtime.CodeResourceExhausted, "more than %d objects; use a view", s.limit))
	s.snapshot, s.pending, s.order = nil, map[string]ObjectEvent{}, nil
}

func (s *ObjectStream) OnChanges(changes []realtime.Change) {
	s.mu.Lock()
	if s.closed || s.err != nil {
		s.mu.Unlock()
		return
	}
	for _, c := range changes {
		var ev ObjectEvent
		switch {
		case c.New == nil:
			s.count--
			ev = event("DELETED", c.Old)
		case c.Old == nil:
			s.count++
			ev = event("ADDED", c.New)
		default:
			ev = event("MODIFIED", c.New)
		}
		if _, queued := s.pending[ev.UID]; !queued {
			s.order = append(s.order, ev.UID)
		}
		s.pending[ev.UID] = ev
	}
	if s.count > s.limit {
		s.fail()
	}
	s.mu.Unlock()
	s.notify()
}

func (s *ObjectStream) OnStatus(realtime.Status) {}

// Next returns up to max queued events (the snapshot first); snapshotEnd is
// true on the call that hands out the snapshot's last event. Once the scope
// exceeds the limit it returns ErrTooManyObjects and nothing more.
func (s *ObjectStream) Next(max int) (events []ObjectEvent, snapshotEnd bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, false, s.err
	}
	if !s.snapDone {
		n := min(max, len(s.snapshot))
		events = s.snapshot[:n:n]
		s.snapshot = s.snapshot[n:]
		if len(s.snapshot) == 0 {
			s.snapDone, s.snapshot = true, nil
			return events, true, nil
		}
		return events, false, nil
	}
	for len(events) < max && len(s.order) > 0 {
		uid := s.order[0]
		s.order = s.order[1:]
		events = append(events, s.pending[uid])
		delete(s.pending, uid)
	}
	return events, false, nil
}

// Close ends the stream. Idempotent.
func (s *ObjectStream) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.release()
}
