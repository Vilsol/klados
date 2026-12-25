package panel

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// scene runs fn over a world with one plugin, in a bubble, which fails when a
// goroutine outlives it, and checks that nothing is held once the manager is
// closed.
func scene(t *testing.T, templates map[string]string, fn func(t *testing.T, w *world)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.install("test-plugin", templates)
		fn(t, w)
		w.m.Close()
		for part := range strings.SplitSeq(w.held(), ", ") {
			testza.AssertTrue(t, part == "" || strings.HasSuffix(part, " evaluations") || strings.HasSuffix(part, " panels"), part)
		}
	})
}

var phaseTab = map[string]string{"t": "blocks: [{text: \"${status.phase}\"}, {text: \"${metadata.name}\"}]\n"}

func TestPanelFollowsItsObject(t *testing.T) {
	scene(t, phaseTab, func(t *testing.T, w *world) {
		win := w.open(tab("t", "web"))
		win.expect("loading: (none)")

		w.put(pod("web"), "u1", phase("Pending"))
		win.expect("live: Pending | web")
		first := win.Current()
		testza.AssertEqual(t, "u1", first.TargetUID)

		w.put(pod("web"), "u1", phase("Running"))
		time.Sleep(Interval)
		win.expect("live: Running | web")
		testza.AssertTrue(t, win.Current().Revision > first.Revision)
		testza.AssertEqual(t, 2, len(win.take()))

		// Nothing that the template shows changed: nothing is sent.
		was := win.Current()
		moved := map[string]any{"status": map[string]any{"phase": "Running", "podIP": "10.0.0.1"}}
		testza.AssertEqual(t, 1, w.evaluations(func() {
			w.put(pod("web"), "u1", moved)
			time.Sleep(Interval)
		}))
		testza.AssertEqual(t, was, win.Current())
		testza.AssertEqual(t, 0, len(win.take()))

		// The engine published the same object again, with other cells.
		testza.AssertEqual(t, 0, w.evaluations(func() {
			w.put(pod("web"), "u1", moved)
			time.Sleep(Interval)
		}))
		win.Close()
		testza.AssertEqual(t, "", w.held())
	})
}

// What did not change is byte for byte what it was, under the same key.
func TestUnchangedPartsAreTheSame(t *testing.T) {
	scene(t, phaseTab, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("Pending"))
		win := w.open(tab("t", "web"))
		synctest.Wait()
		before := win.Current().Model
		w.put(pod("web"), "u1", phase("Running"))
		time.Sleep(Interval)
		synctest.Wait()
		testza.AssertEqual(t, strings.Replace(string(before), "Pending", "Running", 1), string(win.Current().Model))
	})
}

func TestEqualPanelsShareAnEvaluation(t *testing.T) {
	scene(t, map[string]string{"t": phaseTab["t"], "u": "blocks: [{text: \"${status.phase}!\"}]\n"}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("Running"))
		a, b := w.open(tab("t", "web")), w.open(tab("t", "web"))
		a.expect("live: Running | web")
		testza.AssertEqual(t, a.Current(), b.Current())
		testza.AssertEqual(t, uint64(1), w.m.evaluations.Load())

		// Another locale is another evaluation, and another template too, but
		// all of one object.
		german := tab("t", "web")
		german.Host.Locale = "de"
		c, d := w.open(german), w.open(tab("u", "web"))
		d.expect("live: Running!")
		testza.AssertEqual(t, uint64(3), w.m.evaluations.Load())
		testza.AssertEqual(t, 1, w.watched)

		// b moves to c's.
		b.Update(german.Host)
		testza.AssertEqual(t, c.Current(), b.Current())
		testza.AssertEqual(t, 0, w.evaluations(func() {}))

		// The last window of an evaluation ends it, and no other does.
		a.Close()
		b.Close()
		b.Close()
		d.Close()
		testza.AssertEqual(t, "1 fact watches, 1 holds of web, 1 subscriptions of web, 1 sources, 1 panels, 1 evaluations", w.held())
		w.put(pod("web"), "u1", phase("Failed"))
		time.Sleep(Interval)
		c.expect("live: Failed | web")
		c.Close()
		testza.AssertEqual(t, "", w.held())
	})
}

type fakeKinds map[string]string // "group/kind" to GVR

func (k fakeKinds) Resolve(group, kind string) (string, bool) {
	gvr, ok := k[group+"/"+kind]
	return gvr, ok
}

func (k fakeKinds) Served(gvr string) bool {
	for _, g := range k {
		if g == gvr {
			return true
		}
	}
	return false
}

func (k fakeKinds) Kind(gvr string) string {
	for name, g := range k {
		if g == gvr {
			return name[strings.LastIndexByte(name, '/')+1:]
		}
	}
	return ""
}

func (k fakeKinds) ClusterScoped(string) bool { return false }

// Each input causes an evaluation of the panels that can see it, and of no
// other.
func TestEvaluatesForWhatTheTemplateReads(t *testing.T) {
	templates := map[string]string{
		"plain":    "blocks: [{text: \"${metadata.name}\"}]\n",
		"version":  "blocks: [{text: \"${host.cluster.version}\"}]\n",
		"health":   "blocks: [{text: \"${host.cluster.health.livez}\"}]\n",
		"caps":     "blocks: [{text: \"${size(host.cluster.capabilities)}\"}]\n",
		"name":     "blocks: [{text: \"${host.cluster.name}\"}]\n",
		"cluster":  "let: {c: host.cluster}\nblocks: [{text: \"${let.c.version}\"}]\n",
		"settings": "blocks: [{text: \"${host.settings.?unit.orValue('none')}\"}]\n",
		"output":   "blocks: [{text: \"${plugins.testPlugin.n}\"}]\n",
		"ref":      "blocks: [{fields: {items: [{label: Owner, value: {ref: \"{'group': 'apps', 'kind': 'Deployment', 'namespace': 'shop', 'name': 'web'}\"}}]}}]\n",
		"tick":     "tick: 5s\nblocks: [{text: \"${host.now}\"}]\n",
	}
	everyone := []string{"plain", "version", "health", "caps", "name", "cluster", "settings", "output", "ref", "tick"}
	changes := []struct {
		name   string
		change func(w *world)
		sees   []string
	}{
		{"version", func(w *world) { w.setFacts(func(f *Facts) { f.Version = "v1.32.0" }) }, []string{"version", "cluster"}},
		{"health", func(w *world) { w.setFacts(func(f *Facts) { f.Health = map[string]any{"livez": "ok"} }) }, []string{"health", "cluster"}},
		{"capabilities", func(w *world) { w.setFacts(func(f *Facts) { f.Capabilities = []string{"exec"} }) }, []string{"caps", "cluster"}},
		{"display name", func(w *world) { w.setFacts(func(f *Facts) { f.Name = "prod · work.yaml" }) }, []string{"name", "cluster"}},
		{"nothing", func(w *world) { w.setFacts(func(*Facts) {}) }, nil},
		{"read-only", func(w *world) { w.setFacts(func(f *Facts) { f.ReadOnly = true }) }, everyone},
		{"settings", func(w *world) {
			w.locked(func() { w.settings = map[string]any{"unit": "GiB"} })
			w.settingsSubs.tell()
		}, []string{"settings"}},
		{"output", func(w *world) {
			w.setOutput("u1", plugin.Output{State: plugin.OutputFresh, Value: map[string]any{"n": int64(2)}, ResourceVersion: "1"})
		}, []string{"output"}},
		{"another kind", func(w *world) {
			w.locked(func() { w.kinds = fakeKinds{"apps/Deployment": "apps.v1.deployments", "x/Y": "x.v1.ys"} })
			w.factsSubs.tell()
		}, nil},
		{"its kind", func(w *world) {
			w.locked(func() { w.kinds = fakeKinds{"x/Y": "x.v1.ys"} })
			w.factsSubs.tell()
		}, []string{"ref"}},
		{"time", func(*world) { time.Sleep(5 * time.Second) }, []string{"tick"}},
		{"object", func(w *world) { w.put(pod("web"), "u1", phase("Running")) }, everyone},
	}
	for _, id := range everyone {
		t.Run(id, func(t *testing.T) {
			scene(t, templates, func(t *testing.T, w *world) {
				w.kinds = fakeKinds{"apps/Deployment": "apps.v1.deployments"}
				w.put(pod("web"), "u1", nil)
				w.setOutput("u1", plugin.Output{State: plugin.OutputFresh, Value: map[string]any{"n": int64(1)}, ResourceVersion: "1"})
				w.open(tab(id, "web"))
				synctest.Wait()
				for _, c := range changes {
					// After a quiet time, so that a change is evaluated at once.
					time.Sleep(Interval)
					want := 0
					if strings.Contains(" "+strings.Join(c.sees, " ")+" ", " "+id+" ") {
						want = 1
					}
					testza.AssertEqual(t, want, w.evaluations(func() { c.change(w) }), c.name)
				}
			})
		})
	}
}

// The first change after a quiet time is evaluated at once, those of the 50 ms
// after it together.
func TestChangesAreCoalesced(t *testing.T) {
	scene(t, phaseTab, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("0"))
		win := w.open(tab("t", "web"))
		win.expect("live: 0 | web")
		time.Sleep(time.Second)
		win.take()
		testza.AssertEqual(t, 1, w.evaluations(func() { w.put(pod("web"), "u1", phase("1")) }))
		win.expect("live: 1 | web")
		testza.AssertEqual(t, 0, w.evaluations(func() {
			for i := range 40 {
				time.Sleep(time.Millisecond)
				w.put(pod("web"), "u1", phase(fmt.Sprint("burst", i)))
			}
		}))
		testza.AssertEqual(t, 1, w.evaluations(func() { time.Sleep(Interval) }))
		win.expect("live: burst39 | web")
		testza.AssertEqual(t, 2, len(win.take()))
	})
}

// What the panel shows while its object cannot be shown, and that it comes
// back by itself.
func TestStatesOfTheObject(t *testing.T) {
	scene(t, phaseTab, func(t *testing.T, w *world) {
		web := pod("web")
		win := w.open(tab("t", "web"))
		next := func(want string) {
			t.Helper()
			time.Sleep(Interval)
			win.expect(want)
		}
		w.set(web, nil, realtime.StateLive, "")
		next("error: (none) [core.v1.pods shop/web does not exist]")
		w.set(web, nil, realtime.StateForbidden, "pods is forbidden")
		next("error: (none) [Not permitted: get on core.v1.pods]")
		w.set(web, nil, realtime.StateUnsupported, "")
		next("error: (none) [the cluster does not serve this kind]")
		w.set(web, nil, realtime.StateError, "connection reset")
		next("error: (none) [connection reset]")
		w.set(web, &realtime.Record{UID: "u1", Name: "web", Namespace: "shop", MetadataOnly: true, Object: realtime.Plain([]byte(`{"metadata":{"name":"web"}}`))}, realtime.StateLive, "")
		next("loading: (none)")
		w.put(web, "u1", phase("Running"))
		next("live: Running | web")

		// The cluster is lost, then the watch notices, then both recover.
		w.setFacts(func(f *Facts) { f.Trouble = `cluster "prod" is unreachable: no route to host` })
		next(`stale: Running | web [cluster "prod" is unreachable: no route to host]`)
		w.setFacts(func(f *Facts) { f.Trouble = "" })
		next("live: Running | web")
		rec := w.object(web).rec
		w.set(web, rec, realtime.StateError, "watch failed")
		next("stale: Running | web [The cluster does not tell about changes of the object: watch failed]")
		w.set(web, rec, realtime.StateLive, "")
		next("live: Running | web")

		// Deleted: the last model stays, but the state is about no object. The
		// next object of that name is another one.
		w.set(web, nil, realtime.StateLive, "")
		next("error: Running | web [core.v1.pods shop/web does not exist]")
		testza.AssertEqual(t, "", win.Current().TargetUID)
		w.put(web, "u2", phase("Pending"))
		next("live: Pending | web")
		testza.AssertEqual(t, "u2", win.Current().TargetUID)

		// The user may not read it any more: nor what was read before.
		w.set(web, nil, realtime.StateForbidden, "")
		next("error: (none) [Not permitted: get on core.v1.pods]")

		// Down before it was ever read.
		w.setFacts(func(f *Facts) { f.Trouble = "the login to cluster prod expired" })
		other := w.open(tab("t", "other"))
		other.expect("error: (none) [the login to cluster prod expired]")
		w.setFacts(func(f *Facts) { f.Trouble = "" })
		time.Sleep(Interval)
		other.expect("loading: (none)")
	})
}

func TestTemplateThatDoesNotApply(t *testing.T) {
	scene(t, map[string]string{"t": "when: \"status.phase == 'Running'\"\nblocks: [{text: shown}]\n"}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("Pending"))
		win := w.open(tab("t", "web"))
		win.expect("live: (none)")
		time.Sleep(Interval)
		w.put(pod("web"), "u1", phase("Running"))
		win.expect("live: shown")
	})
}

// A template that fails as a whole keeps the last model it drew, but not the
// one of an object that had the name before.
func TestFailedTemplateKeepsItsModel(t *testing.T) {
	scene(t, map[string]string{"t": "when: \"int(status.phase) > 0\"\nblocks: [{text: \"${status.phase}\"}]\n"}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("1"))
		win := w.open(tab("t", "web"))
		win.expect("live: 1")
		for _, step := range []struct{ uid, phase, want string }{{"u1", "x", "1"}, {"u2", "x", "(none)"}, {"u2", "2", "2"}} {
			time.Sleep(Interval)
			w.put(pod("web"), step.uid, phase(step.phase))
			synctest.Wait()
			testza.AssertEqual(t, step.want, texts(t, win.Current().Model))
			testza.AssertEqual(t, step.uid, win.Current().TargetUID)
		}
	})
}

func TestPluginOutput(t *testing.T) {
	scene(t, map[string]string{"t": "blocks: [{text: \"${plugins.testPlugin.n}\"}, {text: \"${metadata.name}\"}]\n"}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", nil)
		// The module is still starting.
		w.setOutput("u1", plugin.Output{State: plugin.OutputUnavailable})
		win := w.open(tab("t", "web"))
		win.expect("live: (pending) | web")
		time.Sleep(Interval)
		fresh := plugin.Output{State: plugin.OutputFresh, Value: map[string]any{"n": int64(1)}, ResourceVersion: "1"}
		w.setOutput("u1", fresh)
		win.expect("live: 1 | web")

		// The object changed: the old value is shown as old only after 2 s.
		time.Sleep(Interval)
		stale := fresh
		stale.State, stale.StaleSince = plugin.OutputStale, time.Now()
		w.setOutput("u1", stale)
		time.Sleep(2*time.Second - time.Nanosecond)
		win.expect("live: 1 | web")
		time.Sleep(time.Nanosecond)
		win.expect("stale: 1 (stale) | web [The plugin is still computing its values for this object]")
		testza.AssertEqual(t, 0, w.evaluations(func() { time.Sleep(time.Minute) }), "once is enough")
		w.setOutput("u1", plugin.Output{State: plugin.OutputError, Reason: "the enricher timed out"})
		win.expect("live: (error) | web")

		// Another object of the name has other output.
		w.setOutput("u2", plugin.Output{State: plugin.OutputFresh, Value: map[string]any{"n": int64(7)}})
		time.Sleep(Interval)
		w.put(pod("web"), "u2", nil)
		win.expect("live: 7 | web")
		testza.AssertEqual(t, 0, w.outputSub(outputRef("u1")).count())
	})
}

func TestTicksWhileSomeWindowShowsThePanel(t *testing.T) {
	scene(t, map[string]string{"t": "tick: 10s\nblocks: [{text: \"${host.now}\"}]\n"}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", nil)
		req := tab("t", "web")
		req.Host.Hidden = true
		a, b := w.open(req), w.open(req)
		testza.AssertEqual(t, 0, w.evaluations(func() { time.Sleep(time.Minute) }))
		shown := req.Host
		shown.Hidden = false
		testza.AssertEqual(t, 1, w.evaluations(func() { a.Update(shown) }))
		testza.AssertEqual(t, 0, w.evaluations(func() { b.Update(shown) }))
		testza.AssertEqual(t, 6, w.evaluations(func() { time.Sleep(time.Minute) }))
		a.Close()
		testza.AssertEqual(t, 1, w.evaluations(func() { time.Sleep(10 * time.Second) }))
		b.Update(req.Host)
		testza.AssertEqual(t, 0, w.evaluations(func() { time.Sleep(time.Minute) }))
	})
}

// expensive costs more than a panel may once the object says so.
var expensive = "blocks:\n  - text: \"${metadata.name}\"\n" +
	strings.Repeat("  - when: spec.hostile\n    repeat: \"lists.range(10000).filter(i, i < 0)\"\n    blocks: [{text: never}]\n", 60)

func TestExpensiveTemplateIsSwitchedOff(t *testing.T) {
	scene(t, map[string]string{"bad": expensive, "t": phaseTab["t"]}, func(t *testing.T, w *world) {
		hostile := func(yes bool, n int) map[string]any {
			return map[string]any{"spec": map[string]any{"hostile": yes, "n": n}, "status": map[string]any{"phase": "ok"}}
		}
		w.put(pod("web"), "u1", hostile(false, 0))
		w.put(pod("small"), "u2", hostile(false, 0))
		win, other, good := w.open(tab("bad", "web")), w.open(tab("bad", "small")), w.open(tab("t", "web"))
		win.expect("live: web")
		step := func(yes bool, n int) {
			time.Sleep(Interval)
			w.put(pod("web"), "u1", hostile(yes, n))
			synctest.Wait()
		}
		tooExpensive := func() {
			t.Helper()
			st := win.Current()
			testza.AssertEqual(t, realtime.PanelError, st.Status)
			testza.AssertContains(t, st.Message, "too expensive to draw")
			testza.AssertContains(t, st.Message, "test-plugin")
			testza.AssertEqual(t, "web", texts(t, st.Model), "the last good model stays")
		}
		// Two in a row, then a good one: nothing happens.
		step(true, 1)
		tooExpensive()
		step(true, 2)
		tooExpensive()
		step(false, 3)
		win.expect("live: web")
		testza.AssertEqual(t, 0, len(w.warnings))
		for n := range maxStrikes {
			testza.AssertEqual(t, 0, len(w.warnings), "only three in a row count")
			step(true, 10+n)
		}
		off := "error: (none) [This view is switched off: it was too expensive to draw three times in a row (plugin test-plugin). Reload the plugin to try again.]"
		time.Sleep(Interval)
		win.expect(off)
		// Every panel of the template, and what is opened later; no other.
		other.expect(off)
		w.open(tab("bad", "third")).expect(off)
		good.expect("live: ok | web")
		testza.AssertEqual(t, []string{"test-plugin: ui/bad.yaml: switched off until the plugin is reloaded, because it was too expensive to draw three times in a row"}, w.warnings)
		testza.AssertEqual(t, 0, w.object(pod("small")).holds, "a panel that is switched off follows nothing")

		// Another load of the plugin starts anew.
		again := tab("bad", "small")
		again.PluginLoad = 2
		w.open(again).expect("live: small")
	})
}

// A plugin whose evaluation takes long holds up no other plugin's panels, and
// a panel can be closed while it waits for its turn.
func TestSlowPluginHoldsUpOnlyItself(t *testing.T) {
	scene(t, phaseTab, func(t *testing.T, w *world) {
		w.m.turns = make(chan struct{}, 2)
		w.install("other", phaseTab)
		w.put(pod("web"), "u1", phase("Running"))
		done, ok := w.m.takeTurn(t.Context(), tab("t", "web"))
		testza.AssertTrue(t, ok)
		slow := w.open(tab("t", "web"))
		req := tab("t", "web")
		req.Plugin = "other"
		w.open(req).expect("live: Running | web")
		slow.expect("loading: (none)")
		w.put(pod("gone"), "u2", nil)
		waits := w.open(tab("t", "gone"))
		synctest.Wait()
		testza.AssertEqual(t, 1, w.object(pod("gone")).holds)
		waits.Close()
		synctest.Wait()
		testza.AssertEqual(t, 0, w.object(pod("gone")).holds)
		done()
		slow.expect("live: Running | web")
	})
}

// All plugins together compute in so many turns, and a panel that waits for one
// can be closed.
func TestTurnsBoundWhatComputesAtOnce(t *testing.T) {
	scene(t, map[string]string{"t": phaseTab["t"], "data": lookupTab}, func(t *testing.T, w *world) {
		w.m.turns = make(chan struct{}, 1)
		w.m.turns <- struct{}{}
		w.install("other", phaseTab)
		w.put(pod("web"), "u1", phase("Running"))
		req := tab("t", "web")
		req.Plugin = "other"
		waits, closed := w.open(tab("data", "web")), w.open(req)
		waits.expect("loading: (none)")
		closed.expect("loading: (none)")
		closed.Close()
		synctest.Wait()
		testza.AssertEqual(t, uint64(1), w.m.Stats().Panels)
		<-w.m.turns
		synctest.Wait()
		testza.AssertEqual(t, realtime.PanelLive, waits.Current().Status)
	})
}

func TestBugEndsOnlyItsPanel(t *testing.T) {
	var log bytes.Buffer
	scene(t, phaseTab, func(t *testing.T, w *world) {
		w.m.ctx = slox.Into(w.m.ctx, slog.New(slog.NewTextHandler(&log, nil)))
		w.panicOn = "k2"
		w.put(pod("web"), "u1", phase("Running"))
		req := tab("t", "web")
		req.Context = "k2"
		bad, good := w.open(req), w.open(tab("t", "web"))
		bad.expect("ended: " + errPanicked.Error())
		testza.AssertEqual(t, realtime.CodeInternal, realtime.CodeOf(bad.Current().Ended))
		good.expect("live: Running | web")
		// Opened again, it is evaluated anew.
		w.locked(func() { w.panicOn = "" })
		w.open(req).expect("loading: (none)")
	})
	testza.AssertContains(t, log.String(), "plugin panel panicked")
	testza.AssertNotContains(t, log.String(), "secret-value")
}

const lookupTab = `data:
  tls: {lookup: {gvr: core.v1.secrets, namespace: metadata.namespace, name: spec.secret}}
  sets: {lookupAll: {gvr: apps.v1.deployments, namespace: metadata.namespace, ownerUid: metadata.uid}, max: 2}
blocks:
  - text: "${data.tls == null ? 'no secret' : data.tls.metadata.name + ' ' + data.tls.?data.orValue({}).map(k, k + '=' + data.tls.data[k]).join(',')}"
  - text: "${size(data.sets)} sets"
`

func secretRef(name string) realtime.ObjectRef {
	return realtime.ObjectRef{Context: "k1", GVR: "core.v1.secrets", Namespace: "shop", Name: name}
}

func TestLookups(t *testing.T) {
	scene(t, map[string]string{"t": lookupTab, "u": lookupTab}, func(t *testing.T, w *world) {
		spec := func(secret string) map[string]any {
			return map[string]any{"spec": map[string]any{"secret": secret}}
		}
		sets := w.views.View("apps.v1.deployments")
		sets.SetStatus(realtime.Status{State: realtime.StateSyncing})
		w.put(pod("web"), "u1", spec("a"))
		win, other := w.open(tab("t", "web")), w.open(tab("u", "web"))
		next := func(want string) {
			t.Helper()
			time.Sleep(Interval)
			win.expect(want)
			testza.AssertEqual(t, want, describe(t, other.Current()))
		}
		next("live: (pending) | (pending)")
		// Followed once for both panels, and stripped of what it holds.
		testza.AssertEqual(t, 1, w.object(secretRef("a")).holds)
		testza.AssertEqual(t, 1, w.views.Acquired("apps.v1.deployments"))
		testza.AssertEqual(t, []realtime.Query{{
			Scope:  realtime.Scope{Context: "k1", GVR: "apps.v1.deployments", Namespaces: []string{"shop"}},
			Filter: realtime.Filter{Terms: []realtime.FilterTerm{{Field: realtime.FilterOwnerUID, Value: "u1"}}},
		}}, w.views.Queries())
		testza.AssertEqual(t, int64(1), sets.Upgrades(), "a Store of metadata only must load whole objects")
		w.put(secretRef("a"), "s1", map[string]any{"data": map[string]any{"tls.key": "aHVudGVyMg=="}})
		sets.Set(realtimetest.Rec("d1", "one", 1, 1), realtimetest.Rec("d2", "two", 1, 2), realtimetest.Rec("d3", "three", 1, 3))
		sets.SetStatus(realtime.Status{State: realtime.StateLive})
		next("live: a tls.key= | 2 sets")

		// The object names another secret, which does not exist, then none.
		w.set(secretRef("b"), nil, realtime.StateLive, "")
		w.put(pod("web"), "u1", spec("b"))
		next("live: no secret | 2 sets")
		testza.AssertEqual(t, 0, w.object(secretRef("a")).holds)
		w.put(pod("web"), "u1", spec(""))
		next("live: no secret | 2 sets")
		testza.AssertEqual(t, 0, w.object(secretRef("b")).holds)

		// The user may not read it; the rest of the panel goes on.
		w.set(secretRef("c"), nil, realtime.StateForbidden, "")
		w.put(pod("web"), "u1", spec("c"))
		next("live: (error) | 2 sets")
		testza.AssertContains(t, string(win.Current().Model), "Not permitted: get on core.v1.secrets")
		w.put(secretRef("c"), "s3", nil)
		next("live: c  | 2 sets")

		// Read again for longer than 2 s: the last result stays, marked.
		c := w.object(secretRef("c"))
		w.locked(func() { c.st = realtime.Status{State: realtime.StateRelisting, Since: time.Now()} })
		c.tell()
		next("live: c  | 2 sets")
		time.Sleep(2 * time.Second)
		win.expect("stale: c  (stale) | 2 sets [Some of the data is being read again]")
		sets.Set(&realtime.Record{UID: "d9", Name: "rows only"})
		next("stale: c  (stale) | (error) [Some of the data is being read again]")
		testza.AssertContains(t, string(win.Current().Model), "too many objects of apps.v1.deployments")
	})
}

// An object that is outdated already when the panel begins to read it is marked
// after 2 s as any other.
func TestLookupOfAnOutdatedObject(t *testing.T) {
	scene(t, map[string]string{"t": secretNameTab}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", nil)
		win := w.open(tab("t", "web"))
		win.expect("live: u1 true")
		time.Sleep(time.Second)
		w.put(secretRef("a"), "s1", nil)
		a := w.object(secretRef("a"))
		w.locked(func() { a.st = realtime.Status{State: realtime.StateRelisting, Since: time.Now()} })
		w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"secret": "a"}})
		win.expect("live: u1 false")
		time.Sleep(2 * time.Second)
		win.expect("stale: u1 false (stale) [Some of the data is being read again]")
	})
}

// What the manifest does not declare is not even followed.
func TestUndeclaredKindsAreNotFollowed(t *testing.T) {
	scene(t, map[string]string{"t": lookupTab}, func(t *testing.T, w *world) {
		p := w.plugins["test-plugin"]
		p.Allows = func(gvr, verb string) bool { return verb == "list" }
		w.plugins["test-plugin"] = p
		w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"secret": "a"}})
		w.open(tab("t", "web")).expect("live: (error) | (error)")
		testza.AssertEqual(t, 1, w.watched, "the pod's")
		testza.AssertEqual(t, 0, len(w.views.Queries()))
	})
}

func TestSizesOfViews(t *testing.T) {
	scene(t, map[string]string{"t": `views:
  own: {gvr: apps.v1.deployments, namespaces: "[metadata.namespace]"}
blocks:
  - text: "${views.own.count} ${views.own.state}"
  - table: {view: own, title: "Own (${total})", columns: [{label: Name, value: {text: metadata.name}}]}
`}, func(t *testing.T, w *world) {
		view := w.views.View("apps.v1.deployments")
		view.SetStatus(realtime.Status{State: realtime.StateSyncing})
		w.put(pod("web"), "u1", nil)
		win := w.open(tab("t", "web"))
		win.expect("live: (pending) | ")
		view.Set(realtimetest.Rec("d1", "one", 1, 1))
		time.Sleep(Interval)
		win.expect("live: 1 syncing | ")
		view.SetStatus(realtime.Status{State: realtime.StateLive})
		time.Sleep(Interval)
		win.expect("live: 1 live | Own (1)")

		testza.AssertEqual(t, []realtime.Query{{Scope: realtime.Scope{Context: "k1", GVR: "apps.v1.deployments", Namespaces: []string{"shop"}}}}, w.views.Queries())

		// A row changed, not their number.
		testza.AssertEqual(t, 0, w.evaluations(func() {
			view.Set(realtimetest.Rec("d1", "one", 2, 2))
			time.Sleep(Interval)
		}))
		// A view that is known already is in the first model.
		win.Close()
		testza.AssertEqual(t, "", w.held())
		again := w.open(tab("t", "web"))
		again.expect("live: 1 live | Own (1)")
		testza.AssertEqual(t, 1, len(again.take()))
	})
}

// Facets and sums come from the one view that is open anyway, wait until
// something is known of them, and say what they leave out.
func TestFacetsAndSumsOfViews(t *testing.T) {
	cols := realtime.NewColumnSet(1, []string{"cel:status.phase", "cel:spec.cpu"})
	rec := func(uid string, phase, cpu realtime.Cell) *realtime.Record {
		return &realtime.Record{UID: uid, Namespace: "shop", Name: uid, Columns: cols, Cells: []realtime.Cell{phase, cpu}}
	}
	pending := realtime.StateCell(realtime.CellPending)
	scene(t, map[string]string{"t": `views:
  own:
    gvr: apps.v1.deployments
    facets: {phase: status.phase, unread: spec.unread}
    sums: {cpu: spec.cpu}
blocks:
  - text: "${views.own.count}"
  - text: "${views.own.facets.phase[?'Up'].orValue(0)} up, ${views.own.missing.phase} unknown"
  - text: "${views.own.sums.cpu} without ${views.own.missing.cpu}"
`}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", nil)
		view := w.views.View("apps.v1.deployments")
		view.SetStatus(realtime.Status{State: realtime.StateLive})
		win := w.open(tab("t", "web"))
		win.expect("live: 0 | 0 up, 0 unknown | 0 without 0")

		view.Set(rec("a", pending, pending), rec("b", pending, pending))
		time.Sleep(Interval)
		win.expect("live: 2 | (pending) | (pending)")

		view.Set(rec("a", realtime.StringCell("Up"), realtime.StringCell("250m")), rec("b", pending, realtime.StringCell("?")))
		time.Sleep(Interval)
		win.expect("live: 2 | 1 up, 1 unknown | 250m without 1")

		view.Set(rec("a", realtime.StringCell("Up"), realtime.StringCell("250m")), rec("b", realtime.StringCell("Up"), realtime.IntCell(2)))
		time.Sleep(Interval)
		win.expect("live: 2 | 2 up, 0 unknown | 2250m without 0")
		testza.AssertEqual(t, 1, len(w.views.Queries()))
		testza.AssertEqual(t, []string{"cel:spec.cpu", "cel:status.phase"}, view.Asked(), "what no expression reads is not counted")
	})
}

func TestSumsByAValueAndFacetsOfLists(t *testing.T) {
	cols := realtime.NewColumnSet(1, []string{"cel:spec.fail", "cel:metadata.namespace", "cel:spec.policies"})
	rec := func(uid, ns string, fail int64, policies string) *realtime.Record {
		return &realtime.Record{UID: uid, Namespace: ns, Name: uid, Columns: cols, Cells: []realtime.Cell{realtime.IntCell(fail), realtime.StringCell(ns), realtime.JSONCell([]byte(policies))}}
	}
	scene(t, map[string]string{"t": `views:
  own:
    gvr: apps.v1.deployments
    facets: {policy: spec.policies}
    sums: {fail: {of: spec.fail, by: metadata.namespace}}
blocks:
  - text: "${views.own.sums.fail.map(n, n + ' ' + string(views.own.sums.fail[n])).sort()}, ${views.own.missing.fail}"
  - text: "${views.own.facets.policy.map(p, p + ' ' + string(views.own.facets.policy[p])).sort()}, ${views.own.missing.policy}"
`}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", nil)
		view := w.views.View("apps.v1.deployments")
		view.SetStatus(realtime.Status{State: realtime.StateLive})
		win := w.open(tab("t", "web"))
		view.Set(rec("a", "shop", 2, `["tags","root","tags"]`), rec("b", "web", 1, `["root"]`), rec("c", "shop", 3, `[]`))
		time.Sleep(Interval)
		win.expect("live: shop 5, web 1, 0 | root 2, tags 2, 0")
		testza.AssertEqual(t, []string{"cel:metadata.namespace", "cel:spec.fail", "cel:spec.policies"}, view.Asked())
	})
}

// Closed while it loads, while it is evaluated, and by the manager's end.
func TestNothingIsLeft(t *testing.T) {
	all := map[string]string{"t": "tick: 5s\n" + strings.Replace(lookupTab, "blocks:\n",
		"views:\n  own: {gvr: apps.v1.deployments}\nblocks:\n  - text: \"${views.own.count} ${plugins.testPlugin.n} ${host.settings.x} ${host.now}\"\n", 1)}
	scene(t, all, func(t *testing.T, w *world) {
		loading := w.open(tab("t", "loading"))
		loading.Close()
		testza.AssertEqual(t, "", w.held())

		w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"secret": "a"}})
		win := w.open(tab("t", "web"))
		held := w.held()
		for _, want := range []string{"1 fact watches", "1 settings watches", "1 output watches of u1", "1 holds of web", "1 holds of a", "2 views", "3 sources", "1 evaluations"} {
			testza.AssertContains(t, held, want)
		}
		for range 20 {
			// In the middle of whatever it does.
			w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"secret": "b"}})
			next := w.open(tab("t", "web"))
			win.Close()
			win = next
		}
		win.Close()
		testza.AssertEqual(t, "", w.held())
		w.open(tab("t", "web"))
		w.m.Close()
		_, err := w.m.Open(t.Context(), tab("t", "other"), func() {})
		testza.AssertEqual(t, realtime.CodeUnavailable, realtime.CodeOf(err))
	})
}

func TestPanelsAreBounded(t *testing.T) {
	scene(t, phaseTab, func(t *testing.T, w *world) {
		var win *window
		for i := range MaxPanels {
			win = w.open(tab("t", fmt.Sprint("p", i)))
		}
		_, err := w.m.Open(t.Context(), tab("t", "more"), func() {})
		testza.AssertEqual(t, realtime.CodeResourceExhausted, realtime.CodeOf(err))
		_, err = w.m.Open(t.Context(), tab("t", "p0"), func() {})
		testza.AssertNoError(t, err, "one that is open already costs nothing")

		// A window that has its panel already keeps it, whatever it contributes.
		last := pod(fmt.Sprint("p", MaxPanels-1))
		shares := w.open(tab("t", last.Name))
		shares.Update(realtime.PanelHost{Locale: "de"})
		w.put(last, "u1", phase("Running"))
		win.expect("live: Running | " + last.Name)
		shares.expect("live: Running | " + last.Name)
		testza.AssertEqual(t, uint64(MaxPanels+1), w.m.Stats().Panels)
	})
}

// A failing expression is logged once and counted, without the values it met.
func TestFailuresAreLoggedOnce(t *testing.T) {
	var log bytes.Buffer
	scene(t, map[string]string{"t": "blocks: [{text: \"${int(status.phase)}\"}]\n"}, func(t *testing.T, w *world) {
		w.m.ctx = slox.Into(w.m.ctx, slog.New(slog.NewTextHandler(&log, nil)))
		w.put(pod("web"), "u1", phase("hunter2"))
		win := w.open(tab("t", "web"))
		win.expect("live: (error)")
		time.Sleep(Interval)
		w.put(pod("web"), "u1", phase("hunter3"))
		win.expect("live: (error)")
		testza.AssertEqual(t, []ui.Failure{{File: "ui/t.yaml", Line: 5, Column: 20, Expr: "int(status.phase)", Kind: "error", Count: 2}}, w.m.Failures("test-plugin", 1))
		testza.AssertNil(t, w.m.Failures("test-plugin", 2), "those of another load")
	})
	testza.AssertEqual(t, 1, strings.Count(log.String(), "plugin template expression failed"))
	testza.AssertContains(t, log.String(), "line=5")
	testza.AssertNotContains(t, log.String(), "hunter")
}

// An evaluation that a busy machine held up is no strike. Until it is tried
// again the panel may show its last model, but not as that of another object.
func TestHeldUpEvaluationShowsNoOtherObjectsModel(t *testing.T) {
	scene(t, map[string]string{"t": "blocks:\n" + refTab + "  - text: \"${metadata.uid} ${status.phase}\"\n"}, func(t *testing.T, w *world) {
		var late atomic.Bool
		w.locked(func() { w.kinds = holdUp(&late) })
		w.put(pod("web"), "u1", phase("a"))
		win := w.open(tab("t", "web"))
		win.expect("live:  | u1 a")
		change := func(uid, p string) realtime.PanelState {
			time.Sleep(time.Second)
			w.put(pod("web"), uid, phase(p))
			time.Sleep(3 * maxRoom)
			synctest.Wait()
			return win.Current()
		}
		late.Store(true)
		// The same object: its last model, which says what it is.
		st := change("u1", "b")
		testza.AssertEqual(t, "stale:  | u1 a [klados is busy: this view is not up to date]", describe(t, st))
		shown, ok := w.m.Shown(st.Revision)
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, "a", shown.Then.Object["status"].(map[string]any)["phase"])

		// Deleted and created anew.
		st = change("u2", "c")
		testza.AssertEqual(t, "loading: (none)", describe(t, st))
		testza.AssertEqual(t, "u2", st.TargetUID)
		_, ok = w.m.Shown(st.Revision)
		testza.AssertFalse(t, ok)
		late.Store(false)
		time.Sleep(time.Minute)
		win.expect("live:  | u2 c")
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

// What is counted is what the table lists, also for a selector that leaves something out.
func TestSizesOfViewsWithoutALabel(t *testing.T) {
	scene(t, map[string]string{"t": `views:
  own: {gvr: apps.v1.deployments, labelSelector: "'tier notin (db),!old,app in (a,b)'"}
blocks:
  - text: "${views.own.count}"
`}, func(t *testing.T, w *world) {
		w.views.View("apps.v1.deployments").SetStatus(realtime.Status{State: realtime.StateLive})
		w.put(pod("web"), "u1", nil)
		w.open(tab("t", "web")).expect("live: 0")
		queries := w.views.Queries()
		testza.AssertLen(t, queries, 1)
		testza.AssertEqual(t, []realtime.FilterTerm{
			{Field: realtime.FilterLabel, Key: "app", Values: []string{"a", "b"}},
			{Field: realtime.FilterLabel, Value: "old", Negated: true},
			{Field: realtime.FilterLabel, Value: "tier=db", Negated: true},
		}, queries[0].Filter.Terms)
	})
}
