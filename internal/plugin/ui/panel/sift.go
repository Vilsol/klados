package panel

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
)

// maxSifted is how many objects of a kind the filter of a lookupAll is asked
// about at most, and maxSiftedBytes how much of them it reads at a time. Tests
// have less.
var (
	maxSifted      = 20_000
	maxSiftedBytes = 64 << 20
)

const (
	// A plugin has its turn for this long; then its panels have theirs.
	siftTurn = 5 * time.Millisecond
	// After each pass it rests this many times as long, so that a kind that
	// changes all the time costs a tenth of a processor.
	siftRest = 9
)

// sift are the objects of a View that the filter of a lookupAll wants, for the
// panels of one plugin. It reads them aside from the panels: there may be many,
// and an object is decoded and judged once per version of it.
type sift struct {
	m    *Manager
	req  realtime.PanelRequest
	view realtime.View
	q    ui.ListQuery
	// What the filter said of the version of each object. run owns it.
	known map[string]verdict

	mu    sync.Mutex
	found []*realtime.Record
	st    realtime.Status
	why   string // it lacks some
	next  int
	tell  map[int]func()
}

type verdict struct {
	raw            realtime.Packed
	wanted, failed bool
}

func (s *sift) current() ([]*realtime.Record, realtime.Status, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.found, s.st, s.why
}

func (s *sift) subscribe(fn func()) (cancel func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.next
	s.next++
	if s.tell == nil {
		s.tell = map[int]func(){}
	}
	s.tell[id] = fn
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.tell, id)
	}
}

func (s *sift) publish(found []*realtime.Record, st realtime.Status, why string) {
	s.mu.Lock()
	s.found, s.st, s.why = found, st, why
	tell := make([]func(), 0, len(s.tell))
	for _, fn := range s.tell {
		tell = append(tell, fn)
	}
	s.mu.Unlock()
	for _, fn := range tell {
		fn()
	}
}

func (s *sift) run(ctx context.Context) {
	changed := make(chan struct{}, 1)
	defer s.view.Subscribe(func() { signal(changed) })()
	for {
		took, more := s.pass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(took * siftRest):
		}
		if more {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
	}
}

// pass asks the filter about the objects that are new, for how long it says; more
// when it did not get to all of them.
func (s *sift) pass(ctx context.Context) (took time.Duration, more bool) {
	st := s.view.Status()
	w := s.view.Window(realtime.WindowRequest{Limit: maxSifted})
	if loadingFirst(st.State) || len(w.Records) == 0 {
		s.publish(nil, st, "")
		return 0, false
	}
	kind, sieve := resourceOf(s.q.GVR), s.q.Filter.Sift(ctx)
	known := make(map[string]verdict, len(w.Records))
	var found []*realtime.Record
	wanted, failed, read, at := 0, 0, 0, 0
	for at < len(w.Records) && !more {
		if !s.m.turn(ctx, s.req, func() {
			start := time.Now()
			for ; at < len(w.Records) && time.Since(start) < siftTurn; at++ {
				rec := w.Records[at]
				if rec.Fidelity() != realtime.FidelityFull {
					// reading.failure says what becomes of it.
					found, wanted, at = []*realtime.Record{rec}, 1, len(w.Records)
					return
				}
				v, ok := s.known[rec.UID]
				if !ok || !v.raw.Equal(rec.Object) {
					if read += rec.Object.Len(); read > maxSiftedBytes {
						more = true
						return
					}
					obj, err := decode(rec.Object.JSON())
					before := sieve.Failed
					v = verdict{raw: rec.Object, wanted: err == nil && sieve.Wants(obj)}
					if sieve.Over() {
						more = true
						return
					}
					v.failed = err != nil || sieve.Failed > before
				}
				known[rec.UID] = v
				if v.failed {
					failed++
				}
				if v.wanted {
					if wanted++; wanted <= s.q.Max {
						found = append(found, rec)
					}
				}
			}
			took += time.Since(start)
		}) {
			return 0, false
		}
	}
	// What was not reached this time is known from the last.
	for _, rec := range w.Records[at:] {
		if v, ok := s.known[rec.UID]; ok {
			known[rec.UID] = v
		}
	}
	progress := len(known) > len(s.known) || !more
	s.known = known
	why := ""
	switch {
	case more && progress:
		why = fmt.Sprintf("Not all of the %s were searched yet.", kind)
	case more:
		why, more = fmt.Sprintf("Not all of the %s can be searched: that is too expensive.", kind), false
	case w.Total > len(w.Records):
		why = fmt.Sprintf("Only %d of the %d %s were searched.", len(w.Records), w.Total, kind)
	case wanted > len(found):
		why = fmt.Sprintf("Only %d of the %d %s that match are here.", len(found), wanted, kind)
	case failed > 0:
		why = fmt.Sprintf("The filter failed for %d of the %s.", failed, kind)
	}
	s.publish(found, st, why)
	return took, more
}
