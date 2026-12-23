package tmpl

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"
)

// fields40 is a panel of forty fields of all kinds, labels500 one of a map with
// as many labels.
func fields40(phase string) string {
	kinds := []string{
		`{"t":"badge","text":"` + phase + `","tone":"ok","copy":"x"}`, `{"t":"text","text":"registry.example.com/shop/web@sha256:0f3c0f3c0f3c","mono":true,"copy":"x"}`,
		`{"t":"time","at":"2026-12-17T12:00:00Z","copy":"x"}`, `{"t":"ref","ref":{"gvr":"core.v1.nodes","name":"worker-a","kind":"Node"},"copy":"x"}`,
		`{"t":"progress","fraction":0.4,"tone":"ok"}`, `{"t":"quantity","raw":"65Gi","text":"65 GiB","copy":"x"}`,
		`{"t":"chips","items":[{"text":"a.example.com"},{"text":"b.example.com"}]}`, `{"t":"bool","value":true}`,
	}
	var pairs []string
	for i := range 40 {
		pairs = append(pairs, fmt.Sprintf("Field %d", i), kinds[i%len(kinds)])
	}
	return page(`{"t":"section","k":"0","title":"Details","blocks":[` + fieldsOf("0.0", pairs...) + `]}`)
}

func labels500(phase string) string {
	items := []string{`{"key":"phase","value":"` + phase + `"}`}
	for i := range 499 {
		items = append(items, fmt.Sprintf(`{"key":"example.com/label-%d","value":"value-%d"}`, i, i))
	}
	return page(`{"t":"section","k":"0","title":"Labels","blocks":[` + fieldsOf("0.0", "Labels", `{"t":"labels","gvr":"core.v1.pods","items":[`+strings.Join(items, ",")+`]}`) + `]}`)
}

func code3000(phase string) string {
	return page(fieldsOf("0", "Phase", `{"t":"text","text":"`+phase+`"}`) + `,{"t":"code","k":"1","language":"yaml","maxLines":6000,"text":"` + strings.Repeat(`key: \"value\" # note\n`, 3000) + `"}`)
}

func rows200(phase string) string {
	return strings.Replace(tableOf(200, 16, "Running"), "Running", phase, 1)
}

// texts2000 is a map with as many keys, all of them asked for.
func texts2000(phase string) string {
	items := make([]string, 2000)
	for i := range items {
		items[i] = fmt.Sprintf(`{"k":"%d","blocks":[{"t":"code","k":"0[%d]","title":"key-%d.yaml","language":"yaml","text":"phase: %s\n%s"}]}`, i, i, i, phase, strings.Repeat(`key: \"value\" # note\n`, 5))
	}
	return page(`{"t":"repeat","k":"0","total":2000,"items":[` + strings.Join(items, ",") + `]}`)
}

// The build of a frame (view, layout and render list; what a GPU does with it
// is not in here) after an update that changes one value. The budget is 4 ms at
// the 95th percentile (docs/NATIVE_PORT_PLAN.md 8.5).
//
//	go test -run '^$' -bench Panel -benchtime 200x -modfile "$(./gogui.sh)" ./widgets/tmpl
func BenchmarkPanel(b *testing.B) {
	for name, model := range map[string]func(string) string{"40 fields": fields40, "500 labels": labels500, "3000 lines of code": code3000, "200 rows of 16 columns": rows200, "2000 texts": texts2000, "graph of 300 nodes": manyNodes} {
		b.Run(name, func(b *testing.B) {
			r := newRig(b, 3840, 2160, model("Running"))
			if _, err := soft.RenderToImage(r.w, 1); err != nil {
				b.Fatal(err)
			}
			r.frames(3)
			models := [2]string{model("Pending"), model("Running")}
			builds := make([]time.Duration, 0, b.N)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			b.ResetTimer()
			for i := range b.N {
				r.set(models[i%2])
				if !r.w.FrameFn() {
					b.Fatal("the update was not drawn")
				}
				t := r.w.Timings()
				builds = append(builds, t.ViewGen+t.LayoutArrange+t.RenderBuild)
			}
			b.StopTimer()
			runtime.ReadMemStats(&after)
			slices.Sort(builds)
			b.ReportMetric(float64(builds[len(builds)/2].Microseconds()), "µs-build-p50")
			b.ReportMetric(float64(builds[len(builds)*95/100].Microseconds()), "µs-build-p95")
			b.ReportMetric(float64(after.Mallocs-before.Mallocs)/float64(b.N), "mallocs/update")
		})
		b.Run(name+", unchanged", func(b *testing.B) {
			data := model("Running")
			r := newRig(b, 3840, 2160, data)
			b.ResetTimer()
			for range b.N {
				r.set(data)
				if r.w.FrameFn() {
					b.Fatal("drew what is there already")
				}
			}
		})
	}
}

// What the same model costs again is what the reading of it does: no frame.
func TestUnchangedDrawsNothing(t *testing.T) {
	for _, model := range []string{fields40("Running"), labels500("Running")} {
		r := newRig(t, 1280, 800, model)
		for range 5 {
			r.set(model)
			if r.w.FrameFn() {
				t.Fatal("drew what is there already")
			}
		}
		n := len(r.w.Renderers())
		r.w.TestRender(func(w *gui.Window) gui.View { return r.p.View(w) })
		if n == 0 {
			t.Fatal("nothing is drawn")
		}
	}
}
