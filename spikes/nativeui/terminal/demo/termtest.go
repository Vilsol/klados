package main

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/core/podstreams"
	"github.com/Vilsol/klados/spikes/nativeui/terminal/demo/kconn"
	"github.com/Vilsol/klados/spikes/nativeui/terminal/logview"
)

// termTest is the scripted measurement (SPIKE_TERM_TEST=1), stepped once
// per presented frame, printing one TERMTEST line per scenario:
//
//	throughput       64 MB of coloured output parsed while frames render
//	throughput-exec  the same through klados' exec path (fake cluster's
//	                 klados-stream, SPDY, internal/exec, the in-process conn)
//	fullscreen       a full-screen redraw of new coloured cells every frame
//	scrollback       scrolling the scrollback top to bottom and back
//	resize           the terminal resized every frame (reflow)
//	logs-load        the million-line log history through internal/logs
//	logs-scroll      scrolling the million lines top to bottom
//	logs-filter      filter and search over them
//	logs-follow      follow mode with 2,000 new lines per frame
//
// SPIKE_TERM_MB sets the throughput size, SPIKE_TERM_TEST_EXIT=1 quits at
// the end, SPIKE_REFRESH_HZ the refresh rate dropped frames count against.
type termTest struct {
	on     bool
	exit   bool
	mb     int
	phase  int
	n      int
	start  time.Time
	done   atomic.Bool
	bytes  atomic.Int64
	dur    []time.Duration
	dir    int
	stride int
	extra  *kconn.Exec
	want   int64
}

func newTermTest() *termTest {
	t := &termTest{on: os.Getenv("SPIKE_TERM_TEST") != "", exit: os.Getenv("SPIKE_TERM_TEST_EXIT") == "1", mb: 64}
	if v, err := strconv.Atoi(os.Getenv("SPIKE_TERM_MB")); err == nil && v > 0 {
		t.mb = v
	}
	return t
}

func (t *termTest) running() bool { return t.on && t.phase < 100 }

// termWriter feeds the terminal like a session's reader goroutine does.
type termWriter struct {
	a *App
	t *termTest
}

func (w termWriter) Write(p []byte) (int, error) {
	w.a.term.Write(p)
	w.t.bytes.Add(int64(len(p)))
	w.a.tw.Wake()
	return len(p), nil
}

type counter struct{ n int64 }

func (c *counter) Write(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

func (t *termTest) begin(a *App, name string) {
	fmt.Fprintf(os.Stderr, "TERMTEST %s: start\n", name)
	t.dur, t.start, t.want = t.dur[:0], time.Now(), 0
	t.done.Store(false)
	t.bytes.Store(0)
	a.meter.Record(true)
}

func (t *termTest) frames(a *App) string {
	s := a.meter.History()
	return fmt.Sprintf("%d frames in %s s  build avg %s p95 %s max %s ms  submit avg %s max %s ms  interval avg %s p95 %s max %s ms  dropped %d  %d KB alloc/frame",
		s.Frames, strconv.FormatFloat(time.Since(t.start).Seconds(), 'f', 1, 64),
		ms(s.BuildAvg), ms(s.BuildP95), ms(s.BuildMax), ms(s.SubmitAvg), ms(s.SubmitMax),
		ms(s.IntervalAvg), ms(s.IntervalP95), ms(s.IntervalMax), s.Dropped, s.AllocAvg/1024)
}

func (t *termTest) report(a *App, name, extra string) {
	fmt.Fprintf(os.Stderr, "TERMTEST %s: %s  %s\n", name, extra, t.frames(a))
	a.meter.Record(false)
	t.phase++
	t.n = 0
}

func ms(d time.Duration) string {
	return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 2, 64)
}

func durStats(ds []time.Duration) string {
	if len(ds) == 0 {
		return "n/a"
	}
	s := slices.Clone(ds)
	slices.Sort(s)
	var sum time.Duration
	for _, d := range s {
		sum += d
	}
	return fmt.Sprintf("avg %s p95 %s max %s ms", ms(sum/time.Duration(len(s))), ms(s[len(s)*95/100]), ms(s[len(s)-1]))
}

func (t *termTest) step(a *App, w *gui.Window) {
	if !t.running() {
		return
	}
	t.n++
	cols, rows := a.term.Size()
	switch t.phase {
	case 0: // settle: the shell prompt, sizes known
		if t.n > 60 {
			fmt.Fprintf(os.Stderr, "TERMTEST setup: window %dx%d logical px, terminal %dx%d cells, GOMAXPROCS %d\n", a.w, a.h, cols, rows, runtime.GOMAXPROCS(0))
			t.phase = 1
			t.n = 0
		}

	case 1: // throughput, direct
		if t.n == 1 {
			t.begin(a, "throughput")
			go func() {
				_ = podstreams.StreamColored(termWriter{a, t}, int64(t.mb)<<20)
				t.done.Store(true)
			}()
		}
		if t.done.Load() {
			sec := time.Since(t.start).Seconds()
			t.report(a, "throughput", fmt.Sprintf("%.1f MB parsed in %.2f s = %.1f MB/s while rendering;", float64(t.bytes.Load())/(1<<20), sec, float64(t.bytes.Load())/(1<<20)/sec))
		}

	case 2: // throughput through klados' exec path
		if t.n == 1 {
			t.begin(a, "throughput-exec")
			var c counter
			_ = podstreams.StreamColored(&c, int64(t.mb)<<20)
			t.want = c.n
			ex, err := kconn.OpenExec(a.deps, a.eng.Context, a.ns, a.pod, "app", fmt.Sprintf("klados-stream %d", t.mb), func(b []byte) {
				a.term.Write(b)
				t.bytes.Add(int64(len(b)))
				a.tw.Wake()
			}, func() { t.done.Store(true) })
			if err != nil {
				fmt.Fprintf(os.Stderr, "TERMTEST throughput-exec: %v\n", err)
				t.phase++
				return
			}
			ex.Resize(cols, rows)
			t.extra = ex
		}
		if t.done.Load() {
			sec := time.Since(t.start).Seconds()
			got := t.bytes.Load()
			t.report(a, "throughput-exec", fmt.Sprintf("%.1f of %.1f MB arrived in %.2f s = %.1f MB/s; %d bytes lost in internal/exec's output buffer;",
				float64(got)/(1<<20), float64(t.want)/(1<<20), sec, float64(got)/(1<<20)/sec, t.want-got))
			t.extra.Close()
		}

	case 3: // full-screen redraw every frame
		if t.n == 1 {
			t.begin(a, "fullscreen")
		}
		var b strings.Builder
		b.WriteString("\x1b[?2026h\x1b[H")
		for y := range rows {
			fmt.Fprintf(&b, "\x1b[%d;1H\x1b[48;5;%dm\x1b[38;5;%dm", y+1, (t.n+y)%24+232, (t.n*3+y)%216+16)
			for x := range cols {
				b.WriteByte(byte('A' + (x+y+t.n)%58))
			}
		}
		b.WriteString("\x1b[0m\x1b[?2026l")
		t0 := time.Now()
		a.term.WriteString(b.String())
		t.dur = append(t.dur, time.Since(t0))
		a.tw.Wake()
		if t.n >= 600 {
			t.report(a, "fullscreen", fmt.Sprintf("%dx%d cells (%d KB) new every frame; parse %s;", cols, rows, b.Len()/1024, durStats(t.dur)))
			a.term.WriteString("\x1b[2J\x1b[H")
		}

	case 4: // scrollback: to the top, then back down
		if t.n == 1 {
			a.term.Lock()
			sb := a.term.ScrollbackLines()
			a.term.Unlock()
			t.stride = max(rows, sb/1000)
			t.dir = -1
			t.begin(a, "scrollback")
			fmt.Fprintf(os.Stderr, "TERMTEST scrollback: %d lines kept, %d rows per frame\n", sb, t.stride)
		}
		first, top, screen := a.tw.ScrollState()
		if t.dir < 0 {
			a.tw.ScrollRows(-t.stride)
			if top <= first && t.n > 2 {
				t.dir = 1
			}
		} else {
			a.tw.ScrollRows(t.stride)
			if a.tw.Following() && top >= screen {
				t.report(a, "scrollback", fmt.Sprintf("%d rows per frame top to end and back;", t.stride))
			}
		}

	case 5: // resize every frame: reflow of screen and scrollback
		if t.n == 1 {
			t.begin(a, "resize")
			t.want = int64(cols)
		}
		c := int(t.want)
		if t.n%2 == 1 {
			c -= 17
		}
		t0 := time.Now()
		a.term.Resize(c, rows)
		t.dur = append(t.dur, time.Since(t0))
		a.tw.Wake()
		if t.n >= 120 {
			a.term.Lock()
			sb := a.term.ScrollbackLines()
			a.term.Unlock()
			a.term.Resize(int(t.want), rows)
			t.report(a, "resize", fmt.Sprintf("%d resizes between %d and %d columns with %d scrollback lines; reflow %s;", t.n, t.want-17, t.want, sb, durStats(t.dur)))
		}

	case 6: // the logs tab: wait for the history
		if t.n == 1 {
			a.setTab(w, 1)
		}
		if d := a.logsLoaded.Load(); d > 0 {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			sec := time.Duration(d).Seconds()
			mb := float64(a.store.Bytes()) / (1 << 20)
			fmt.Fprintf(os.Stderr, "TERMTEST logs-load: %d lines, %.1f MB through internal/logs in %.2f s = %.1f MB/s; process heap %.0f MB\n",
				a.store.Len(), mb, sec, mb/sec, float64(m.HeapInuse)/(1<<20))
			t.phase++
			t.n = 0
		} else if t.n > 60*120 {
			fmt.Fprintf(os.Stderr, "TERMTEST logs-load: timed out at %d lines\n", a.store.Len())
			t.phase++
			t.n = 0
		}

	case 7: // scroll the million lines from the top to the end
		v := a.lv.V
		if t.n == 1 {
			t.begin(a, "logs-scroll")
			v.ScrollFraction(0)
			_, total := v.Position()
			t.stride = max(60, total/1000)
		}
		v.ScrollRows(t.stride, 60)
		a.lv.Wake()
		if top, total := v.Position(); v.Follow || top >= total-1 {
			t.report(a, "logs-scroll", fmt.Sprintf("%d lines, %d rows per frame, wrap %v;", total, t.stride, v.Wrap))
		}

	case 8: // filter and search
		v := a.lv.V
		if t.n == 1 {
			t.begin(a, "logs-filter")
			t.done.Store(false)
			_ = v.SetFilter(logview.Query{Text: "error"}, func() { t.done.Store(true) })
		}
		if t.n > 1 && t.done.Load() && t.want == 0 {
			_, _, _, took := v.FilterState()
			t.dur = append(t.dur, took)
			t.want = int64(v.VisibleLen())
			t.done.Store(false)
			_ = v.SetSearch(logview.Query{Text: `items/9\d\d`, Regex: true}, func() { t.done.Store(true) })
		}
		if t.want != 0 && t.done.Load() {
			ms0, _, _, _, took := v.SearchState()
			filtered := t.want
			t.want = 0
			_ = v.SetFilter(logview.Query{}, nil)
			_ = v.SetSearch(logview.Query{}, nil)
			t.report(a, "logs-filter", fmt.Sprintf("filter \"error\" %s ms (%d lines); regexp search %s ms (%d matches);", ms(t.dur[0]), filtered, ms(took), len(ms0)))
		}

	case 9: // follow with a fast stream
		v := a.lv.V
		if t.n == 1 {
			t.begin(a, "logs-follow")
			v.Follow = true
		}
		var buf []byte
		base := int(a.store.Bytes())
		for i := range 2000 {
			buf = append(buf, "2026-12-15T09:00:00.000000000Z "...)
			buf = podstreams.AppendLogLine(buf, a.pod, "app", base+i)
			buf = append(buf, '\n')
		}
		a.store.Append(buf)
		a.lv.Wake()
		if t.n >= 300 {
			t.report(a, "logs-follow", fmt.Sprintf("2,000 lines appended per frame, %d lines kept;", a.store.Len()))
		}

	default:
		fmt.Fprintln(os.Stderr, "TERMTEST done")
		t.phase = 100
		a.setTab(w, 0)
		if t.exit {
			w.QueueCommand(func(w *gui.Window) { go func() { a.close(); os.Exit(0) }() })
		}
	}
}
