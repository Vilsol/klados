package core

import (
	"time"

	"github.com/Vilsol/klados/internal/realtime"
)

// Overscan is how many rows past each edge of the screen Rows fetches, so a
// scroll within it needs no new View.Window call.
const Overscan = 16

// Rows is the one windowing strategy both spikes use against the View: at
// the start of each frame, one View.Window for the rows on screen plus
// Overscan on each side; during the frame, rows come from that slice, and
// only a row outside it (the toolkit moved the scroll position while
// laying out) costs another call, centred on that row. The frame never
// waits for anything but these in-process calls.
type Rows struct {
	T     *Table
	Total int

	off  int
	recs []*realtime.Record
	n    int

	calls     int64
	callsAt   time.Time
	callsRate float64
}

// Frame fetches the window for a frame whose first visible row is first,
// with visible rows on screen.
func (r *Rows) Frame(first, visible int) {
	r.n = visible + 2*Overscan
	r.fetch(first - Overscan)
}

func (r *Rows) fetch(from int) {
	w := r.T.Window(max(from, 0), r.n)
	r.off, r.recs, r.Total = w.Offset, w.Records, w.Total
}

// At returns row i, or nil past the end.
func (r *Rows) At(i int) *realtime.Record {
	if i < r.off || i >= r.off+len(r.recs) {
		r.fetch(i - r.n/2)
	}
	if j := i - r.off; j >= 0 && j < len(r.recs) {
		return r.recs[j]
	}
	return nil
}

// Window returns the rows fetched for this frame and the index of the
// first one.
func (r *Rows) Window() (int, []*realtime.Record) { return r.off, r.recs }

// WindowsPerSecond is the rate of View.Window calls over the last second
// or so.
func (r *Rows) WindowsPerSecond() float64 {
	now := time.Now()
	if r.callsAt.IsZero() {
		r.callsAt, r.calls = now, r.T.windows.Load()
		return 0
	}
	if d := now.Sub(r.callsAt); d >= time.Second {
		c := r.T.windows.Load()
		r.callsRate = float64(c-r.calls) / d.Seconds()
		r.callsAt, r.calls = now, c
	}
	return r.callsRate
}
