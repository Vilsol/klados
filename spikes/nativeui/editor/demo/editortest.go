package main

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/go-gui-org/go-gui/gui"
)

// editorTest is the scripted test of the large-file mode, for numbers on
// real hardware (SPIKE_EDITOR_TEST=1, with --big 20): it scrolls from the
// top to the end and back (SPIKE_EDITOR_SCROLL lines per frame; by default
// enough for about 1,000 frames each way, at least 40, so every frame
// shows lines it has not drawn before), scrolls sideways and back, then
// types 300 characters one per
// frame in the middle of the file (with a newline every 30, so the
// highlighter re-lexes across lines), and prints EDITORTEST lines with
// the frame figures of each phase and the per-keystroke edit cost.
type editorTest struct {
	on    bool
	phase int
	lines float32
	dir   float32
	n     int
	start time.Time
	typed int
	edits []time.Duration
}

func newEditorTest() *editorTest {
	return &editorTest{on: os.Getenv("SPIKE_EDITOR_TEST") != "", dir: 1}
}

func (t *editorTest) running() bool { return t.on && t.phase < 4 }

func (t *editorTest) step(a *App, w *gui.Window) {
	if !t.running() {
		return
	}
	v := &a.sess.View
	if !v.Ready() {
		return
	}
	switch t.phase {
	case 0: // settle a few frames, then start recording
		t.n++
		if t.n > 10 {
			t.lines = float32(max(40, a.sess.Doc.Text().Lines()/1000))
			if v, err := strconv.Atoi(os.Getenv("SPIKE_EDITOR_SCROLL")); err == nil && v > 0 {
				t.lines = float32(v)
			}
			fmt.Fprintf(os.Stderr, "EDITORTEST scrolling %d lines per frame\n", int(t.lines))
			t.phase, t.n = 1, 0
			a.meter.Record(true)
			t.start = time.Now()
		}
	case 1: // vertical: down to the end and back up
		before := v.ScrollY
		a.ed.ScrollBy(0, t.dir*t.lines*v.LineHeight)
		if v.ScrollY == before {
			if t.dir > 0 {
				t.dir = -1
			} else {
				t.report(a, "scroll-vertical")
				t.phase, t.dir = 2, 1
				a.sess.View.ScrollY = float32(a.sess.Doc.Text().Lines()/2) * v.LineHeight
			}
		}
	case 2: // sideways along the long last-applied lines and back
		before := v.ScrollX
		a.ed.ScrollBy(t.dir*8*v.CharWidth, 0)
		if v.ScrollX == before {
			if t.dir > 0 {
				t.dir = -1
			} else {
				t.report(a, "scroll-horizontal")
				t.phase = 3
				r := a.sess.Doc.Text()
				line := r.Lines() / 2
				a.sess.Doc.SetCursor(r.LineEnd(line), false)
				a.sess.RevealPrimary()
				a.ed.Invalidate()
			}
		}
	case 3: // typing in the middle of the file
		c := "x"
		if t.typed%30 == 29 {
			c = "\n"
		}
		t0 := time.Now()
		a.sess.Doc.Type(c)
		a.sess.RevealPrimary()
		r := a.sess.Doc.Text()
		_, last := a.sess.View.VisibleLines(r.Lines())
		a.sess.HL.Ensure(last, 0)
		t.edits = append(t.edits, time.Since(t0))
		a.ed.Invalidate()
		t.typed++
		if t.typed >= 300 {
			t.report(a, "typing")
			slices.Sort(t.edits)
			fmt.Fprintf(os.Stderr, "EDITORTEST keystroke (edit + undo record + re-highlight of the visible lines): avg %s ms  p95 %s ms  max %s ms over %d keystrokes in a %d-line document\n",
				ms(avg(t.edits)), ms(t.edits[len(t.edits)*95/100]), ms(t.edits[len(t.edits)-1]), len(t.edits), r.Lines())
			t.phase = 4
			a.meter.Record(false)
		}
	}
}

func (t *editorTest) report(a *App, name string) {
	s := a.meter.History()
	fmt.Fprintf(os.Stderr, "EDITORTEST %s: %d frames in %s s  build avg %s p95 %s max %s ms  submit avg %s max %s ms  interval avg %s p95 %s max %s ms  dropped %d  %d KB alloc/frame\n",
		name, s.Frames, strconv.FormatFloat(time.Since(t.start).Seconds(), 'f', 1, 64),
		ms(s.BuildAvg), ms(s.BuildP95), ms(s.BuildMax), ms(s.SubmitAvg), ms(s.SubmitMax),
		ms(s.IntervalAvg), ms(s.IntervalP95), ms(s.IntervalMax), s.Dropped, s.AllocAvg/1024)
	a.meter.Record(false)
	a.meter.Record(true)
	t.start = time.Now()
}

func ms(d time.Duration) string {
	return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 2, 64)
}

func avg(ds []time.Duration) time.Duration {
	var s time.Duration
	for _, d := range ds {
		s += d
	}
	return s / time.Duration(max(1, len(ds)))
}
