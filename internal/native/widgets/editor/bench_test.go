package editor

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	core "github.com/Vilsol/klados/internal/ui/editor"
)

// frames times each frame's build: view, layout and render list. What a GPU
// does with that is not in here.
type frames struct {
	*rig
	build  []time.Duration
	before runtime.MemStats
}

func newFrames(b *testing.B, src string) *frames {
	r := newRig(b, src, 3840, 2160)
	_, err := soft.NewRenderer(r.w, 1)
	testza.AssertNoError(b, err)
	b.Cleanup(func() { soft.Release(r.w) })
	r.w.InvalidateLayout()
	for range 20 {
		r.w.FrameFn()
	}
	f := &frames{rig: r}
	runtime.GC()
	runtime.ReadMemStats(&f.before)
	b.ResetTimer()
	return f
}

func (f *frames) draw() {
	if f.w.FrameFn() {
		t := f.w.Timings()
		f.build = append(f.build, t.ViewGen+t.LayoutArrange+t.RenderBuild)
	}
}

func (f *frames) report(b *testing.B) {
	b.StopTimer()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	n := max(len(f.build), 1)
	if slices.Sort(f.build); len(f.build) > 0 {
		b.ReportMetric(float64(f.build[n/2].Microseconds()), "µs-p50")
		b.ReportMetric(float64(f.build[n*95/100].Microseconds()), "µs-p95")
		b.ReportMetric(float64(f.build[n-1].Microseconds()), "µs-max")
	}
	b.ReportMetric(float64(after.TotalAlloc-f.before.TotalAlloc)/float64(n)/1024, "KiB/frame")
	b.ReportMetric(0, "ns/op")
}

// big is a stream of objects of about size bytes, each with a long line.
func big(size int) string {
	var out strings.Builder
	applied := strings.Repeat(`{"name":"app","image":"web:1","ports":[{"containerPort":8080}]},`, 11)
	for i := 0; out.Len() < size; i++ {
		fmt.Fprintf(&out, "%s  uid: %08d-7f35-4f5e\n  applied: '%s'\n---\n", object, i, applied)
	}
	return out.String()
}

// BenchmarkEditor is the editor at 4K against docs/NATIVE_PORT_PLAN.md 8.5: a
// build of 4 ms at most in 95 of 100 frames, and nothing at rest.
//
// With the fonts of the nix shell of spikes/nativeui (gogui), in internal/native:
//
//	go test -run '^$' -bench BenchmarkEditor -benchtime 300x -modfile "$(./gogui.sh)" ./widgets/editor
func BenchmarkEditor(b *testing.B) {
	twenty := big(20 << 20)
	b.Run("open-20MB", func(b *testing.B) {
		for b.Loop() {
			r := newRig(b, twenty, 3840, 2160)
			testza.AssertTrue(b, r.e.Draws > 0)
		}
	})
	secret := "apiVersion: v1\ndata:\n"
	for i := range 40 {
		secret += fmt.Sprintf("  part%d: %s\n", i, strings.Repeat("c2VjcmV0", 1<<15/8))
	}
	accents := strings.Repeat("héllo wörld ", 1<<12) + "\n"
	for _, c := range []struct {
		name, src string
		wrap      bool
	}{
		{"20MB", twenty, false},
		{"20MB-wrapped", twenty, true},
		{"300-lines", strings.Repeat(object, 14), false},
		{"long-lines", secret, false},
		{"long-lines-wrapped", secret, true},
		{"long-lines-of-accents", strings.Repeat("a: "+accents, 100), false},
	} {
		open := func(b *testing.B) *frames {
			f := newFrames(b, c.src)
			f.e.SetWrap(f.w, c.wrap)
			f.draw()
			f.build = nil
			return f
		}
		// Every frame shows text that the one before did not.
		b.Run(c.name+"/scroll", func(b *testing.B) {
			f := open(b)
			v := &f.e.S.View
			step := float64(v.Height)
			if c.name != "20MB" && c.name != "20MB-wrapped" {
				step = float64(3 * v.LineHeight)
			}
			for range b.N {
				was := v.ScrollY
				if f.e.scroll(f.w, 0, v.ScrollY+step); v.ScrollY == was {
					step = -step
				}
				f.w.InvalidateLayout()
				f.draw()
			}
			f.report(b)
		})
		if !c.wrap {
			b.Run(c.name+"/sideways", func(b *testing.B) {
				f := open(b)
				v := &f.e.S.View
				step := float64(9 * v.CharWidth)
				for range b.N {
					was := v.ScrollX
					if f.e.scroll(f.w, float64(v.ScrollX)+step, 0); v.ScrollX == was {
						step = -step
					}
					f.w.InvalidateLayout()
					f.draw()
				}
				f.report(b)
			})
		}
	}
	// From the key to the frame that shows the next match.
	for _, q := range []core.Query{{Text: "sidecar"}, {Text: `uid: \d+99-`, Regexp: true}} {
		b.Run("20MB/search/"+q.Text, func(b *testing.B) {
			f := newFrames(b, twenty)
			f.key(gui.KeyF, gui.ModCtrl)
			f.e.S.Search.Query = q
			start := time.Now()
			f.e.search(f.w)
			f.until("the matches", func() bool { return f.e.S.Search.Ready(f.e.S.Doc.TextVersion()) })
			b.ReportMetric(float64(time.Since(start).Milliseconds()), "ms-count")
			f.build = nil
			for i := range b.N {
				at := time.Now()
				f.e.next(f.w, i%7 == 0)
				f.w.FrameFn()
				f.build = append(f.build, time.Since(at))
			}
			f.report(b)
		})
	}
	// From a key that changes the text to the frame that shows it.
	for _, c := range []struct {
		name   string
		size   int
		wrap   bool
		folded bool
	}{{"1MB", 1 << 20, false, false}, {"1MB-wrapped-folded", 1 << 20, true, true}, {"20MB", 20 << 20, false, false}} {
		b.Run(c.name+"/type", func(b *testing.B) {
			f := newFrames(b, big(c.size))
			f.e.SetEditable(f.w, true)
			f.e.SetWrap(f.w, c.wrap)
			f.e.S.Fold(f.lineOf("spec:"), c.folded)
			f.e.S.Doc.SetCursor(f.e.S.Doc.Text().LineEnd(f.e.S.Doc.Text().Lines()/2), false)
			f.e.S.RevealPrimary()
			f.draw()
			f.build = nil
			for i := range b.N {
				at := time.Now()
				f.e.change(f.w, func() bool {
					if f.e.S.Doc.Type("x"); i%40 == 39 {
						f.e.S.Doc.Newline()
					}
					return true
				})
				f.w.FrameFn()
				f.build = append(f.build, time.Since(at))
			}
			f.report(b)
		})
	}
	b.Run("20MB/rest", func(b *testing.B) {
		f := newFrames(b, twenty)
		var before, after syscall.Rusage
		testza.AssertNoError(b, syscall.Getrusage(syscall.RUSAGE_SELF, &before))
		drawn := 0
		for range 300 {
			if f.w.FrameFn() {
				drawn++
			}
			time.Sleep(10 * time.Millisecond)
		}
		testza.AssertNoError(b, syscall.Getrusage(syscall.RUSAGE_SELF, &after))
		used := time.Duration(after.Utime.Nano() + after.Stime.Nano() - before.Utime.Nano() - before.Stime.Nano())
		b.ReportMetric(float64(drawn), "frames")
		b.ReportMetric(used.Seconds()/3*100, "%cpu")
		b.ReportMetric(0, "ns/op")
	})
}
