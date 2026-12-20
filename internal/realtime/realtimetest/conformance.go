package realtimetest

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
)

// Eventually fails t unless cond holds within 30 s. It returns as soon as
// cond holds; the deadline only bounds a hang, and is long because listing a
// few thousand objects under -race on a loaded machine can take over 5 s.
func Eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// Never fails t if cond holds at any point during d.
func Never(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			t.Fatalf("unexpected: %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Recorder is a StoreListener that checks package rule 4 (one call at a time)
// and keeps everything it was told.
type Recorder struct {
	t        *testing.T
	inFlight atomic.Int32
	mu       sync.Mutex
	batches  [][]realtime.Change
	statuses []realtime.Status
	onChange func([]realtime.Change)
}

func NewRecorder(t *testing.T) *Recorder { return &Recorder{t: t} }

func (r *Recorder) enter() {
	if r.inFlight.Add(1) != 1 {
		r.t.Error("listener called concurrently for one Store")
	}
}

func (r *Recorder) OnChanges(changes []realtime.Change) {
	r.enter()
	defer r.inFlight.Add(-1)
	r.mu.Lock()
	r.batches = append(r.batches, append([]realtime.Change(nil), changes...))
	fn := r.onChange
	r.mu.Unlock()
	if fn != nil {
		fn(changes)
	}
}

func (r *Recorder) OnStatus(s realtime.Status) {
	r.enter()
	defer r.inFlight.Add(-1)
	r.mu.Lock()
	r.statuses = append(r.statuses, s)
	r.mu.Unlock()
}

// Changes returns every change received so far, flattened.
func (r *Recorder) Changes() []realtime.Change {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []realtime.Change
	for _, b := range r.batches {
		out = append(out, b...)
	}
	return out
}

func (r *Recorder) Batches() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.batches)
}

func (r *Recorder) LastStatus() realtime.Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.statuses) == 0 {
		return realtime.Status{}
	}
	return r.statuses[len(r.statuses)-1]
}

// Apply replays the recorded changes onto snapshot, as a View would.
func (r *Recorder) Apply(snapshot []*realtime.Record) map[string]*realtime.Record {
	m := map[string]*realtime.Record{}
	for _, rec := range snapshot {
		m[rec.UID] = rec
	}
	for _, c := range r.Changes() {
		if c.Old != nil {
			delete(m, c.Old.UID)
		}
		if c.New != nil {
			m[c.New.UID] = c.New
		}
	}
	return m
}
