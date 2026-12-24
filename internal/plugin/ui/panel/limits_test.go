package panel

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/testenv"
)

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
		w.locked(func() { w.kinds = holdUp(&late) })
		w.put(pod("web"), "u1", bigObject(0, 300))
		win := w.open(tab("t", "web"))
		win.expect("loading: (none)")
		change := func(d time.Duration) {
			for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Second / 4) {
				w.put(pod("web"), "u1", bigObject(int(time.Now().UnixMilli()), 300))
			}
		}
		// After 0.1, 0.2, 0.4 s and so on, then every minute.
		testza.AssertEqual(t, 9, w.evaluations(func() { change(64 * time.Second) }))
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
		w.put(pod("web"), "u1", bigObject(2, 300))
		b, ok := shown.Live.Now()
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, int64(2), b.Object["spec"].(map[string]any)["n"])
		late.Store(false)
		time.Sleep(time.Second)
		synctest.Wait()
		testza.AssertEqual(t, realtime.PanelLive, win.Current().Status)
		testza.AssertEqual(t, 0, len(w.warnings))
	})
}

// A view that needs more time than there is at first gets it, and is drawn less
// often for that: what it costs stays a small part of a core.
func TestSlowViewIsDrawnLessOften(t *testing.T) {
	scene(t, map[string]string{"t": bigTab}, func(t *testing.T, w *world) {
		var late atomic.Bool
		late.Store(true)
		busy := holdUp(&late)
		busy.by = 5 * Deadline
		w.locked(func() { w.kinds = busy })
		w.put(pod("web"), "u1", bigObject(0, 300))
		win := w.open(tab("t", "web"))
		time.Sleep(2 * time.Second)
		changes := func() int {
			return w.evaluations(func() {
				for n := range 100 {
					w.put(pod("web"), "u1", bigObject(n, 300))
					time.Sleep(time.Second / 10)
					testza.AssertEqual(t, realtime.PanelLive, win.Current().Status)
				}
			})
		}
		slow := changes()
		testza.AssertTrue(t, 5 < slow && slow <= 10, "%d evaluations of 0.1 s in 10 s", slow)
		// The machine is quiet again.
		late.Store(false)
		time.Sleep(2 * time.Second)
		testza.AssertEqual(t, 100, changes())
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

// A template that costs less than half of its budget and takes 7 ms is late
// because the machine is busy. That is neither a strike nor the last word.
func TestBusyMachineIsNoStrike(t *testing.T) {
	for _, changes := range []int{1, 2 * maxStrikes} {
		t.Run(fmt.Sprint(changes), func(t *testing.T) {
			scene(t, map[string]string{"t": bigTab}, func(t *testing.T, w *world) {
				var late atomic.Bool
				w.locked(func() { w.kinds = holdUp(&late) })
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
	testenv.Eventually(t, "the panel to be computed again", func() bool { return w.m.evaluations.Load() != before })
	time.Sleep(20 * time.Millisecond)
	req := tab("t", "web")
	req.Plugin = "other"
	shows(w.open(req), "live: Running | web")
	testza.AssertEqual(t, "live: 0", describe(t, win.Current()))
	list.mu.Unlock()
	shows(win, "live: 1")
}
