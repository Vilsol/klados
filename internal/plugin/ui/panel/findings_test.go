package panel

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// heldUp is a world where opening a watch of a Secret takes longer than an
// evaluation may, as on a busy machine.
type heldUp struct {
	fakeObjects
	on bool
}

func (h *heldUp) Watch(ctx context.Context, ref realtime.ObjectRef, need realtime.Fidelity, cells []string) (realtime.ObjectWatch, func(), error) {
	if h.on && ref.GVR == "core.v1.secrets" {
		time.Sleep(2 * Deadline)
	}
	return h.fakeObjects.Watch(ctx, ref, need, cells)
}

const secretNameTab = `data:
  tls: {lookup: {gvr: core.v1.secrets, namespace: metadata.namespace, name: spec.secret}}
blocks:
  - text: "${metadata.uid} ${data.tls == null}"
`

// An evaluation that a busy machine held up is no strike. Until it is tried
// again the panel may show its last model, but not as that of another object.
func TestHeldUpEvaluationShowsNoOtherObjectsModel(t *testing.T) {
	scene(t, map[string]string{"t": secretNameTab}, func(t *testing.T, w *world) {
		slow := &heldUp{fakeObjects: fakeObjects{w}}
		w.m.cfg.Objects, w.m.sources.cfg.Objects = slow, slow
		for _, name := range []string{"a", "b"} {
			w.set(secretRef(name), nil, realtime.StateLive, "")
		}
		w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"secret": "a"}})
		win := w.open(tab("t", "web"))
		win.expect("live: u1 true")
		time.Sleep(time.Second)

		// Deleted and created anew, naming another Secret.
		slow.on = true
		w.put(pod("web"), "u2", map[string]any{"spec": map[string]any{"secret": "b"}})
		time.Sleep(3 * Deadline)
		synctest.Wait()
		slow.on = false
		st := win.Current()
		if st.TargetUID == "u2" {
			testza.AssertNotContains(t, string(st.Model), "u1", "the model of u1 is shown as that of u2: "+describe(t, st))
		}
		if shown, ok := w.m.Shown(st.Revision); ok {
			uid := shown.Then.Object["metadata"].(map[string]any)["uid"]
			testza.AssertEqual(t, shown.TargetUID, uid, "RunAction is told of another object than the state was drawn from")
		}
		time.Sleep(2 * time.Second)
		win.expect("live: u2 true")
	})
}

// While the new object of a name waits for the plugin, the panel does not show
// the old one's model as its own.
func TestPendingPanelShowsNoOtherObjectsModel(t *testing.T) {
	scene(t, map[string]string{"t": "when: \"plugins.testPlugin.n > 0\"\nblocks: [{text: \"${metadata.uid}\"}]\n"}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", nil)
		w.setOutput("u1", plugin.Output{State: plugin.OutputFresh, Value: map[string]any{"n": int64(1)}})
		win := w.open(tab("t", "web"))
		win.expect("live: u1")
		time.Sleep(time.Second)
		w.setOutput("u2", plugin.Output{State: plugin.OutputPending})
		w.put(pod("web"), "u2", nil)
		synctest.Wait()
		st := win.Current()
		testza.AssertEqual(t, "u2", st.TargetUID)
		testza.AssertNotContains(t, string(st.Model), "u1", describe(t, st))
	})
}

// What the user may not read any more does not come back with the next error.
func TestModelIsGoneAfterARefusal(t *testing.T) {
	scene(t, phaseTab, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("Running"))
		win := w.open(tab("t", "web"))
		win.expect("live: Running | web")
		w.set(pod("web"), nil, realtime.StateForbidden, "")
		time.Sleep(Interval)
		win.expect("error: (none) [Not permitted: get on core.v1.pods]")
		w.set(pod("web"), nil, realtime.StateDisconnected, "the watch ended")
		time.Sleep(Interval)
		win.expect("error: (none) [the watch ended]")
	})
}

// What the arguments of data sources cost is a part of what the template costs:
// half of the budget there and a bit more than half in the blocks is too much.
func TestExpensiveSourceArgumentsAreStrikes(t *testing.T) {
	const nothing = "size(toJson(spec)) == 0 ? 'x' : ''"
	var data strings.Builder
	data.WriteString("data:\n")
	for i := range 16 {
		fmt.Fprintf(&data, "  s%d: {lookupAll: {gvr: apps.v1.deployments, namespace: \"%s\", ownerUid: \"%s\", labelSelector: \"%s\"}, when: \"(%s) == ''\"}\n", i, nothing, nothing, nothing, nothing)
	}
	scene(t, map[string]string{"t": data.String() + bigTab + "  - text: \"${size(data.s0)}\"\n", "blocks": bigTab, "data": data.String() + "blocks: [{text: \"${size(data.s0)}\"}]\n"}, func(t *testing.T, w *world) {
		w.views.View("apps.v1.deployments")
		w.put(pod("web"), "u1", bigObject(0, 350))
		win, blocks, sources := w.open(tab("t", "web")), w.open(tab("blocks", "web")), w.open(tab("data", "web"))
		for n := range maxStrikes {
			testza.AssertEqual(t, 0, len(w.warnings))
			w.put(pod("web"), "u1", bigObject(n, 350))
			time.Sleep(Interval)
			synctest.Wait()
		}
		testza.AssertEqual(t, 1, len(w.warnings))
		testza.AssertContains(t, win.Current().Message, "switched off")
		testza.AssertEqual(t, realtime.PanelLive, blocks.Current().Status)
		testza.AssertEqual(t, realtime.PanelLive, sources.Current().Status)
	})
}

// A template that is always late is never switched off, and costs next to
// nothing however often its object changes.
func TestLateTemplateIsTriedLessAndLessOften(t *testing.T) {
	scene(t, map[string]string{"t": bigTab}, func(t *testing.T, w *world) {
		var late atomic.Bool
		late.Store(true)
		w.locked(func() { w.kinds = lateKinds{&late} })
		w.put(pod("web"), "u1", bigObject(0, 300))
		win := w.open(tab("t", "web"))
		win.expect("loading: (none)")
		change := func(d time.Duration) {
			for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Second / 4) {
				w.put(pod("web"), "u1", bigObject(int(time.Now().UnixMilli()), 300))
			}
		}
		// After 1, 2, 4, 8, 16 and 32 s, then every minute.
		testza.AssertEqual(t, 6, w.evaluations(func() { change(64 * time.Second) }))
		testza.AssertEqual(t, 5, w.evaluations(func() { change(5 * time.Minute) }))
		win.expect("error: (none) [This view takes too long to draw (plugin test-plugin). klados goes on trying, but not often.]")

		// It is up to date as soon as it can be.
		late.Store(false)
		change(time.Minute + time.Second)
		synctest.Wait()
		st := win.Current()
		testza.AssertEqual(t, realtime.PanelLive, st.Status)
		// The next that is late is the first again, over the last model.
		late.Store(true)
		w.put(pod("web"), "u1", bigObject(1, 300))
		synctest.Wait()
		time.Sleep(3 * Deadline)
		synctest.Wait()
		now := win.Current()
		testza.AssertEqual(t, realtime.PanelStale, now.Status)
		testza.AssertEqual(t, "klados is busy: this view is not up to date", now.Message)
		testza.AssertEqual(t, string(st.Model), string(now.Model))
		// An action has the newest inputs at once, which delays nothing more.
		shown, ok := w.m.Shown(now.Revision)
		testza.AssertTrue(t, ok)
		testza.AssertNotEqual(t, int64(1), shown.Then.Object["spec"].(map[string]any)["n"])
		b, ok := shown.Live.Now()
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, int64(1), b.Object["spec"].(map[string]any)["n"])
		late.Store(false)
		time.Sleep(lateRetry)
		synctest.Wait()
		testza.AssertEqual(t, realtime.PanelLive, win.Current().Status)
		testza.AssertEqual(t, 0, len(w.warnings))
	})
}

// ownViews declares ten views whose scope the object decides.
func ownViews() string {
	var b strings.Builder
	b.WriteString("views:\n")
	for i := range 10 {
		fmt.Fprintf(&b, "  v%d: {gvr: apps.v1.deployments, namespaces: \"[spec.ns, 'n%d']\"}\n", i, i)
	}
	b.WriteString("blocks:\n")
	for i := range 10 {
		fmt.Fprintf(&b, "  - text: \"${views.v%d.state}\"\n", i)
	}
	return b.String()
}

// The views that an object named before do not count against those it names now.
func TestViewsOfAnotherScopeReplaceTheOld(t *testing.T) {
	scene(t, map[string]string{"t": ownViews()}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"ns": "one"}})
		win := w.open(tab("t", "web"))
		want := "live: live" + strings.Repeat(" | live", 9)
		win.expect(want)
		w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"ns": "two"}})
		time.Sleep(10 * time.Second)
		win.expect(want)
		held := w.views.Queries()
		testza.AssertEqual(t, 10, len(held))
		for _, q := range held {
			testza.AssertEqual(t, "two", q.Namespaces[0])
		}
	})
}

// A panel counts at most 16 views, those of its expressions first.
func TestCountedViewsAreBounded(t *testing.T) {
	var tables strings.Builder
	for i := range 10 {
		fmt.Fprintf(&tables, "  - table: {view: {gvr: apps.v1.deployments, namespaces: \"['t%d']\"}, title: \"T (${total})\", columns: [{label: Name, value: {text: metadata.name}}]}\n", i)
	}
	scene(t, map[string]string{"t": ownViews() + tables.String()}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"ns": "one"}})
		win := w.open(tab("t", "web"))
		synctest.Wait()
		own := 0
		for _, q := range w.views.Queries() {
			if len(q.Namespaces) == 2 {
				own++
			}
		}
		testza.AssertEqual(t, 10, own)
		testza.AssertEqual(t, maxViews, w.views.Acquired("apps.v1.deployments"))
		testza.AssertEqual(t, maxViews-10, strings.Count(string(win.Current().Model), "T (0)"))
	})
}

// A window that is slow to move to the plugin's new load does not have the new
// load's template switched off for what the old one costs.
func TestOldLoadDoesNotSwitchOffTheNew(t *testing.T) {
	scene(t, map[string]string{"bad": expensive}, func(t *testing.T, w *world) {
		spec := func(hostile bool, n int) map[string]any {
			return map[string]any{"spec": map[string]any{"hostile": hostile, "n": n}}
		}
		w.put(pod("web"), "u1", spec(false, 0))
		w.put(pod("small"), "u2", spec(false, 0))
		w.open(tab("bad", "web")).expect("live: web")
		moved := tab("bad", "small")
		moved.PluginLoad = 2
		win := w.open(moved)
		win.expect("live: small")
		for n := range maxStrikes {
			time.Sleep(Interval)
			w.put(pod("web"), "u1", spec(true, n))
			synctest.Wait()
		}
		w.put(pod("small"), "u2", spec(false, 1))
		time.Sleep(Interval)
		win.expect("live: small")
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
		for p.Current().Status != realtime.PanelLive {
			time.Sleep(100 * time.Microsecond)
		}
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
	})
}

// lateKinds holds an evaluation up in its middle, as a busy machine does.
type lateKinds struct{ late *atomic.Bool }

func (k lateKinds) Resolve(string, string) (string, bool) { return "", false }

func (k lateKinds) Served(string) bool {
	if k.late.Load() {
		time.Sleep(2 * Deadline)
	}
	return true
}

// A template that costs less than half of its budget and takes 7 ms is late
// because the machine is busy. That is neither a strike nor the last word.
func TestBusyMachineIsNoStrike(t *testing.T) {
	for _, changes := range []int{1, 2 * maxStrikes} {
		t.Run(fmt.Sprint(changes), func(t *testing.T) {
			scene(t, map[string]string{"t": bigTab}, func(t *testing.T, w *world) {
				var late atomic.Bool
				w.locked(func() { w.kinds = lateKinds{&late} })
				w.put(pod("web"), "u1", bigObject(-1, 300))
				win := w.open(tab("t", "web"))
				synctest.Wait()
				testza.AssertEqual(t, realtime.PanelLive, win.Current().Status)
				testza.AssertTrue(t, win.Current().Model != nil)
				late.Store(true)
				for n := range changes {
					time.Sleep(4 * Interval)
					w.put(pod("web"), "u1", bigObject(n, 300))
				}
				time.Sleep(4 * Interval)
				synctest.Wait()
				late.Store(false)
				time.Sleep(time.Minute)
				testza.AssertEqual(t, 0, len(w.warnings), strings.Join(w.warnings, "; "))
				st := win.Current()
				testza.AssertEqual(t, realtime.PanelLive, st.Status, "a minute after the machine is quiet: "+st.Message)
			})
		})
	}
}

// bigTab shows sizes of parts of a large object.
var bigTab = "blocks:\n" + strings.Repeat("  - text: \"${size(toJson(spec))} bytes\"\n", 60) +
	"  - fields: {items: [{label: Node, value: {ref: \"ref('core.v1.nodes', '', 'n')\"}}]}\n  - text: \"${size(toJson(spec))} bytes\"\n"

// bigObject holds ten texts of so many lines.
func bigObject(n, lines int) map[string]any {
	files := make(map[string]any, 10)
	for i := range 10 {
		files[fmt.Sprintf("file-%d", i)] = strings.Repeat("a line of text; ", lines)
	}
	return map[string]any{"metadata": map[string]any{"name": "web", "uid": "u1"}, "spec": map[string]any{"n": n, "files": files}}
}

// Nobody looks at a panel that every window hides: it reads and evaluates
// nothing until one shows it, or an action asks for its inputs.
func TestHiddenPanelIsNotEvaluated(t *testing.T) {
	scene(t, phaseTab, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("0"))
		req := tab("t", "web")
		req.Host.Hidden = true
		win := w.open(req)
		testza.AssertEqual(t, 0, w.evaluations(func() { time.Sleep(time.Minute) }))
		win.expect("loading: (none)")
		testza.AssertEqual(t, 0, w.object(pod("web")).holds)

		hidden, shown := req.Host, realtime.PanelHost{Locale: "en"}
		win.Update(shown)
		win.expect("live: 0 | web")
		first := win.Current()
		win.Update(hidden)
		change := func(from int) func() {
			return func() {
				for i := range 20 {
					w.put(pod("web"), "u1", phase(fmt.Sprint(from+i)))
					time.Sleep(Interval)
				}
			}
		}
		testza.AssertEqual(t, 0, w.evaluations(change(1)))
		testza.AssertEqual(t, 1, w.evaluations(func() { win.Update(shown) }))
		win.expect("live: 20 | web")

		win.Update(hidden)
		testza.AssertEqual(t, 0, w.evaluations(change(21)))
		clicked, ok := w.m.Shown(first.Revision)
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, 1, w.evaluations(func() {
			now, ok := clicked.Live.Now()
			testza.AssertTrue(t, ok)
			testza.AssertEqual(t, "40", now.Object["status"].(map[string]any)["phase"])
		}))
	})
}

// waitingPlugins is a plugin service that is busy: whoever asks it waits.
type waitingPlugins struct {
	*world
	asked, busy chan struct{}
}

func (p waitingPlugins) Plugin(name string) (Plugin, bool) {
	p.asked <- struct{}{}
	<-p.busy
	return p.world.Plugin(name)
}

// While one window's Open waits for the plugin service, the open panels answer,
// change what they contribute and close: their windows' goroutines, one of them
// the UI's, never wait for it.
func TestOpenThatWaitsHoldsUpNoOtherPanel(t *testing.T) {
	scene(t, phaseTab, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("Running"))
		win := w.open(tab("t", "web"))
		win.expect("live: Running | web")
		service := waitingPlugins{w, make(chan struct{}), make(chan struct{})}
		w.m.cfg.Plugins = service
		opened := make(chan realtime.Panel, 2)
		for range 2 {
			go func() {
				p, err := w.m.Open(t.Context(), tab("t", "db"), func() {})
				testza.AssertNoError(t, err)
				opened <- p
			}()
			<-service.asked
		}
		win.expect("live: Running | web")
		win.Update(realtime.PanelHost{Locale: "de"})
		win.expect("live: Running | web")
		win.Close()
		w.put(pod("db"), "u2", phase("Running"))
		close(service.busy)
		a, b := <-opened, <-opened
		synctest.Wait()
		testza.AssertEqual(t, "live: Running | db", describe(t, a.Current()))
		testza.AssertEqual(t, a.Current(), b.Current())
		testza.AssertEqual(t, uint64(1), w.m.Stats().Panels)
	})
}

type waitingWarnings struct {
	*world
	busy chan struct{}
}

func (p waitingWarnings) Warn(name, text string) {
	<-p.busy
	p.world.Warn(name, text)
}

// A warning about a template goes through the plugin service too: no panel waits
// for its turn meanwhile.
func TestWarningHoldsUpNoOtherPanel(t *testing.T) {
	scene(t, map[string]string{"bad": expensive, "t": phaseTab["t"]}, func(t *testing.T, w *world) {
		w.m.turns = make(chan struct{}, 1)
		busy := make(chan struct{})
		w.m.cfg.Plugins = waitingWarnings{w, busy}
		w.open(tab("bad", "web"))
		for n := range maxStrikes {
			w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"hostile": true, "n": n}})
			time.Sleep(Interval)
			synctest.Wait()
		}
		w.put(pod("good"), "u2", phase("Running"))
		w.open(tab("t", "good")).expect("live: Running | good")
		close(busy)
	})
}

// Decoding what a plugin's lookups list may take seconds. Another plugin's
// panels do not wait for it.
func TestLongDecodeHoldsUpNoOtherPlugin(t *testing.T) {
	w := newWorld(t)
	defer w.m.Close()
	w.m.turns = make(chan struct{}, 1)
	w.install("test-plugin", map[string]string{"t": "data: {sets: {lookupAll: {gvr: apps.v1.deployments}}}\nblocks: [{text: \"${size(data.sets)}\"}]\n"})
	w.install("other", phaseTab)
	w.put(pod("web"), "u1", phase("Running"))
	win := w.open(tab("t", "web"))
	shows := func(win *window, want string) {
		t.Helper()
		for range 5000 {
			if describe(t, win.Current()) == want {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Errorf("want %s, got %s", want, describe(t, win.Current()))
	}
	shows(win, "live: 0")
	w.m.sources.mu.Lock()
	var list *source
	for _, src := range w.m.sources.held {
		if src.list {
			list = src
		}
	}
	w.m.sources.mu.Unlock()
	// Whoever decodes the list takes as long as this test holds it.
	list.mu.Lock()
	before := w.m.evaluations.Load()
	w.views.View("apps.v1.deployments").Set(realtimetest.Rec("d1", "one", 1, 1))
	for w.m.evaluations.Load() == before {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	req := tab("t", "web")
	req.Plugin = "other"
	shows(w.open(req), "live: Running | web")
	testza.AssertEqual(t, "live: 0", describe(t, win.Current()))
	list.mu.Unlock()
	shows(win, "live: 1")
}
