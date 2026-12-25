package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/testenv"
)

func (w *world) knows(st realtime.PanelState) bool {
	_, ok := w.m.Shown(st.Revision)
	return ok
}

// A state is known while it is shown and for 30 s more, with what it was drawn
// from.
func TestStatesOfThePanelAreRemembered(t *testing.T) {
	scene(t, phaseTab, func(t *testing.T, w *world) {
		win := w.open(tab("t", "web"))
		synctest.Wait()
		testza.AssertFalse(t, w.knows(win.Current()), "it is loading")
		w.put(pod("web"), "u1", phase("Pending"))
		time.Sleep(Interval)
		synctest.Wait()
		first := win.Current()
		w.put(pod("web"), "u1", phase("Running"))
		time.Sleep(Interval)
		synctest.Wait()
		second := win.Current()

		shown, ok := w.m.Shown(first.Revision)
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, tab("t", "web"), shown.Request)
		testza.AssertEqual(t, "u1", shown.TargetUID)
		testza.AssertEqual(t, string(first.Model), string(ui.Evaluate(t.Context(), shown.Template, shown.Then).JSON))
		now, ok := shown.Live.Now()
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, string(second.Model), string(ui.Evaluate(t.Context(), shown.Template, now).JSON))

		time.Sleep(remembered - 2*Interval)
		testza.AssertTrue(t, w.knows(first))
		time.Sleep(2 * Interval)
		synctest.Wait()
		testza.AssertFalse(t, w.knows(first))
		testza.AssertTrue(t, w.knows(second), "the one that is shown never goes")

		// A state that shows the last model with an error is none to act on.
		w.set(pod("web"), nil, realtime.StateLive, "")
		synctest.Wait()
		testza.AssertFalse(t, w.knows(win.Current()))
		testza.AssertTrue(t, w.knows(second))

		// Closed, its last state is known for as long as another.
		w.put(pod("web"), "u1", phase("Running"))
		time.Sleep(Interval)
		synctest.Wait()
		third := win.Current()
		win.Close()
		synctest.Wait()
		testza.AssertTrue(t, w.knows(third))
		_, ok = shown.Live.Now()
		testza.AssertFalse(t, ok)
		time.Sleep(remembered)
		synctest.Wait()
		testza.AssertEqual(t, 0, len(w.m.shown.states)+len(w.m.shown.replaced)+w.m.shown.bytes)
		testza.AssertNil(t, w.m.shown.timer)
	})
}

func TestNowIsTheNewest(t *testing.T) {
	scene(t, map[string]string{"t": phaseTab["t"], "bad": expensive}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("1"))
		win := w.open(tab("t", "web"))
		synctest.Wait()
		shown, _ := w.m.Shown(win.Current().Revision)
		at := func(b *ui.Bindings) any { return b.Object["status"].(map[string]any)["phase"] }

		// The panel would draw it only at the end of its 50 ms.
		start := time.Now()
		w.put(pod("web"), "u1", phase("2"))
		now, ok := shown.Live.Now()
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, "2", at(now))
		testza.AssertEqual(t, time.Duration(0), time.Since(start))
		// The question waits for no quiet time either.
		w.put(pod("web"), "u1", phase("3"))
		synctest.Wait()
		now, _ = shown.Live.Now()
		testza.AssertEqual(t, "3", at(now))
		for range 3 {
			synctest.Wait()
			_, ok = shown.Live.Now()
			testza.AssertTrue(t, ok)
		}
		testza.AssertEqual(t, time.Duration(0), time.Since(start))
		testza.AssertEqual(t, "1", at(shown.Then), "what was given does not change")

		// Refresh evaluates again, and the same model is no new state.
		time.Sleep(Interval)
		was := win.Current()
		testza.AssertEqual(t, 1, w.evaluations(func() { shown.Live.Refresh(nil) }))
		testza.AssertEqual(t, was, win.Current())

		w.set(pod("web"), nil, realtime.StateLive, "")
		now, ok = shown.Live.Now()
		testza.AssertTrue(t, ok)
		testza.AssertNil(t, now.Object)
		testza.AssertEqual(t, "prod", now.Host.ClusterName)

		// Switched off, there is nothing to act on.
		w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"hostile": false}})
		bad := w.open(tab("bad", "web"))
		synctest.Wait()
		shown, ok = w.m.Shown(bad.Current().Revision)
		testza.AssertTrue(t, ok)
		w.m.switchOff(tab("bad", "web"), "ui/bad.yaml")
		_, ok = shown.Live.Now()
		testza.AssertFalse(t, ok)
	})
}

// What is remembered is bounded, in number and in memory, and a Secret's plugin
// output is let go with its panel.
func TestMemoryOfStatesIsBounded(t *testing.T) {
	secretTab := "slot: detailTab\ngvr: core.v1.secrets\nblocks: [{text: \"${plugins.testPlugin.n}\"}]\n"
	scene(t, map[string]string{"t": phaseTab["t"], "s": secretTab}, func(t *testing.T, w *world) {
		big := strings.Repeat("x", 4<<20-1024)
		win := w.open(tab("t", "web"))
		var states []realtime.PanelState
		for i := range 8 {
			w.put(pod("web"), "u1", map[string]any{"status": map[string]any{"phase": fmt.Sprint(i)}, "data": big})
			time.Sleep(Interval)
			synctest.Wait()
			states = append(states, win.Current())
		}
		known := 0
		for _, st := range states {
			if w.knows(st) {
				known++
			}
		}
		// Just under 16 MiB each, and the one that is shown.
		testza.AssertEqual(t, 5, known)
		testza.AssertTrue(t, w.knows(states[7]) && w.knows(states[3]) && !w.knows(states[2]))
		testza.AssertTrue(t, w.m.shown.bytes <= maxReplacedBytes)

		req := tab("s", "key")
		req.Target.GVR = "core.v1.secrets"
		ref := outputRef("s1")
		ref.GVR = "core.v1.secrets"
		w.put(secretRef("key"), "s1", nil)
		output := func(n int64) {
			w.locked(func() {
				w.outputs[ref] = plugin.Output{State: plugin.OutputFresh, Value: map[string]any{"n": n}}
			})
			w.outputSub(ref).tell()
			time.Sleep(Interval)
			synctest.Wait()
		}
		sec := w.open(req)
		output(1)
		first := sec.Current()
		testza.AssertTrue(t, w.knows(first))
		output(2)
		testza.AssertFalse(t, w.knows(first))
		second := sec.Current()
		testza.AssertTrue(t, w.knows(second))
		sec.Close()
		synctest.Wait()
		testza.AssertFalse(t, w.knows(second))
	})
}

func TestRowOfAViewTable(t *testing.T) {
	scene(t, map[string]string{"t": `blocks:
  - text: "${plugins.testPlugin.n}"
  - table:
      view: {gvr: apps.v1.deployments, namespaces: "[metadata.namespace]"}
      columns: [{label: Name, value: {text: metadata.name}}]
`}, func(t *testing.T, w *world) {
		view := w.views.View("apps.v1.deployments")
		view.SetStatus(realtime.Status{State: realtime.StateSyncing})
		w.put(pod("web"), "u1", nil)
		w.setOutput("u1", plugin.Output{State: plugin.OutputFresh, Value: map[string]any{"n": int64(1)}})
		win := w.open(tab("t", "web"))
		synctest.Wait()
		shown, ok := w.m.Shown(win.Current().Revision)
		testza.AssertTrue(t, ok)

		one := services.ActionRow{Namespace: "default", Name: "one", UID: "d1"}
		type answer struct {
			row ui.Row
			ok  bool
			err error
		}
		ask := func(table string, row services.ActionRow) chan answer {
			ch := make(chan answer, 1)
			go func() {
				r, ok, err := shown.Live.Row(t.Context(), table, row)
				ch <- answer{r, ok, err}
			}()
			synctest.Wait()
			return ch
		}
		// The table is still loading, then its plugin's output.
		ref := outputRef("d1")
		ref.GVR = "apps.v1.deployments"
		ch := ask("1", one)
		testza.AssertEqual(t, 0, len(ch))
		view.Set(realtimetest.Rec("d1", "one", 1, 1))
		synctest.Wait()
		testza.AssertEqual(t, 0, len(ch))
		w.locked(func() { w.outputs[ref] = plugin.Output{State: plugin.OutputFresh, Value: "out"} })
		w.outputSub(ref).tell()
		a := <-ch
		testza.AssertNoError(t, a.err)
		testza.AssertTrue(t, a.ok)
		testza.AssertEqual(t, "one", a.row.Object["metadata"].(map[string]any)["name"])
		testza.AssertEqual(t, ui.Output{State: ui.OutputFresh, Value: "out"}, a.row.Output)
		testza.AssertEqual(t, view.Get("d1").Version, a.row.Version, "that of the view's Record, as its windows have it")

		view.SetStatus(realtime.Status{State: realtime.StateLive})
		other := one
		other.UID = "d2"
		testza.AssertFalse(t, (<-ask("1", other)).ok)
		other = one
		other.Name = "two"
		testza.AssertFalse(t, (<-ask("1", other)).ok)
		testza.AssertEqual(t, errNoTable, (<-ask("0", one)).err)

		// The list of a large kind holds no objects: it is read by itself.
		view.Set(&realtime.Record{UID: "d1", Name: "one", Namespace: "default"})
		ch = ask("1", one)
		dep := realtime.ObjectRef{Context: "k1", GVR: "apps.v1.deployments", Namespace: "default", Name: "one"}
		testza.AssertEqual(t, 1, w.object(dep).holds)
		w.put(dep, "d1", map[string]any{"spec": map[string]any{"replicas": 3}})
		a = <-ch
		testza.AssertTrue(t, a.ok)
		testza.AssertEqual(t, int64(3), a.row.Object["spec"].(map[string]any)["replicas"])
		testza.AssertEqual(t, 0, w.object(dep).holds)

		view.Set()
		view.SetStatus(realtime.Status{State: realtime.StateForbidden})
		testza.AssertEqual(t, ui.ErrForbidden, (<-ask("1", one)).err)
		view.SetStatus(realtime.Status{State: realtime.StateSyncing})
		start := time.Now()
		testza.AssertEqual(t, context.DeadlineExceeded, (<-ask("1", one)).err)
		testza.AssertEqual(t, rowTime, time.Since(start))

		win.Close()
		synctest.Wait()
		testza.AssertEqual(t, errClosed, (<-ask("1", one)).err)
	})
}

// The bindings that are given hold no secret: a Store blanks what a Secret
// holds, and a lookup does it again.
func TestGivenInputsHoldNoSecret(t *testing.T) {
	scene(t, map[string]string{"t": lookupTab}, func(t *testing.T, w *world) {
		w.views.View("apps.v1.deployments")
		w.put(secretRef("a"), "s1", map[string]any{"data": map[string]any{"password": "aHVudGVyMg=="}, "stringData": map[string]any{"p": "hunter2"}})
		w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"secret": "a"}})
		win := w.open(tab("t", "web"))
		time.Sleep(Interval)
		synctest.Wait()
		shown, ok := w.m.Shown(win.Current().Revision)
		testza.AssertTrue(t, ok)
		b, err := json.Marshal(shown.Then.Data)
		testza.AssertNoError(t, err)
		testza.AssertContains(t, string(b), "password")
		testza.AssertNotContains(t, string(b)+string(win.Current().Model), "aHVudGVyMg==")
		testza.AssertNotContains(t, string(b), "hunter2")
	})
}

// What closed panels leave for RunAction is bounded by what it takes, the
// models and the params included.
func TestKeptStatesAreBoundedInMemory(t *testing.T) {
	prose := strings.Repeat(strings.Repeat("lorem ipsum ", 80)+"\n", 60)
	var b strings.Builder
	b.WriteString("blocks:\n")
	for range 4 {
		b.WriteString("  - text: |\n      " + strings.ReplaceAll(strings.TrimSpace(prose), "\n", "\n      ") + "\n")
	}
	w := newWorld(t)
	defer w.m.Close()
	w.install("test-plugin", map[string]string{"t": b.String()})
	w.put(pod("web"), "u1", nil)
	heap := func() int64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	before, model := heap(), 0
	const n = 700
	for i := range n {
		req := tab("t", "web")
		req.Host.Locale = fmt.Sprintf("en-x-%d", i)
		p, err := w.m.Open(t.Context(), req, func() {})
		testza.AssertNoError(t, err)
		testenv.Eventually(t, "the panel", func() bool { return p.Current().Status == realtime.PanelLive })
		model = len(p.Current().Model)
		p.Close()
	}
	time.Sleep(50 * time.Millisecond)
	kept := heap() - before
	w.m.shown.mu.Lock()
	defer w.m.shown.mu.Unlock()
	t.Logf("%d panels closed, model %d KiB, counted %d KiB in %d states, kept %d MiB", n, model>>10, w.m.shown.bytes>>10, len(w.m.shown.replaced), kept>>20)
	testza.AssertTrue(t, kept < 2*maxReplacedBytes, "closed panels keep more than twice the bound")
}

// What a window contributes is counted too: the params, the namespaces and the
// settings, which may be larger than the object.
func TestKeptStatesCountWhatTheWindowContributes(t *testing.T) {
	scene(t, phaseTab, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("Running"))
		counted := func(req realtime.PanelRequest) int {
			before := w.m.shown.bytes
			win := w.open(req)
			synctest.Wait()
			testza.AssertEqual(t, realtime.PanelLive, win.Current().Status)
			win.Close()
			synctest.Wait()
			return w.m.shown.bytes - before
		}
		plain := counted(tab("t", "web"))
		big := strings.Repeat("x", 60<<10)
		params := tab("t", "web")
		params.Params = []byte(`{"p": "` + big + `"}`)
		testza.AssertTrue(t, counted(params) >= plain+2*len(big))
		names := tab("t", "web")
		for i := range realtime.MaxPanelNamespaces {
			names.Host.Namespaces = append(names.Host.Namespaces, fmt.Sprint("namespace-", i))
		}
		testza.AssertTrue(t, counted(names) >= plain+realtime.MaxPanelNamespaces*2*len("namespace-0000"))
		w.locked(func() { w.settings = map[string]any{"s": big} })
		w.install("test-plugin", map[string]string{"s": "blocks: [{text: \"${size(host.settings.s)}\"}]\n"})
		testza.AssertTrue(t, counted(tab("s", "web")) >= plain+len(big))

		w.install("test-plugin", phaseTab)
		before := w.m.shown.bytes
		win := w.open(tab("t", "web"))
		time.Sleep(Interval)
		win.input(1, typed(big))
		synctest.Wait()
		win.Close()
		synctest.Wait()
		testza.AssertTrue(t, w.m.shown.bytes-before >= plain+len(big))
	})
}
