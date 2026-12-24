package panel

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

const filterTab = `data:
  sets: {lookupAll: {gvr: apps.v1.deployments, filter: "item.spec.owners.exists(o, o == args.name)"}, args: {name: metadata.name}, max: 2}
blocks:
  - text: "${data.sets.map(s, s.metadata.name).join(',')}"
  - text: "${sources.sets.complete ? 'all' : sources.sets.problem}"
`

func ownedBy(name string, version uint64, owners ...string) *realtime.Record {
	r := realtimetest.Rec("uid-"+name, name, 1, version)
	raw, _ := json.Marshal(map[string]any{"metadata": map[string]any{"name": name}, "spec": map[string]any{"owners": owners}})
	r.Object = realtime.Plain(raw)
	return r
}

// None and not known are two things: a filter answers for the whole kind, or says
// that it cannot.
func TestFilteredLookup(t *testing.T) {
	scene(t, map[string]string{"t": filterTab, "u": filterTab}, func(t *testing.T, w *world) {
		sets := w.views.View("apps.v1.deployments")
		sets.SetStatus(realtime.Status{State: realtime.StateSyncing})
		sets.Set(ownedBy("early", 1, "web"))
		w.put(pod("web"), "u1", phase("Running"))
		win := w.open(tab("t", "web"))
		next := func(want string) {
			t.Helper()
			time.Sleep(Interval)
			win.expect(want)
		}
		next("live: (pending) | ")

		sets.Set(ownedBy("a", 2, "db"), ownedBy("b", 3, "web"), realtimetest.Rec("odd", "odd", 1, 4))
		sets.SetStatus(realtime.Status{State: realtime.StateLive})
		next("live: b | all")
		sets.Set(ownedBy("a", 5, "db", "web"), ownedBy("b", 3, "web"))
		next("live: a,b | all")
		sets.Set(ownedBy("a", 6, "db"))
		next("live:  | all")
		// What else changes is no news.
		testza.AssertEqual(t, 0, w.evaluations(func() {
			sets.Set(ownedBy("a", 6, "db"), ownedBy("c", 7, "db"))
			time.Sleep(Interval)
			synctest.Wait()
		}))

		sets.Set(ownedBy("a", 8, "web"), ownedBy("b", 9, "web"), ownedBy("c", 10, "web"))
		next("live: a,b | Only 2 of the 3 deployments that match are here.")
		sets.Set(&realtime.Record{UID: "rows", Name: "rows only"})
		next("live: (error) | data source sets failed: there are too many objects of apps.v1.deployments to read them whole")

		// It was all there; that it may be old by now, the panel says.
		sets.Set(ownedBy("a", 11, "db"))
		next("live:  | all")
		sets.SetStatus(realtime.Status{State: realtime.StateRelisting, Since: time.Now()})
		next("live:  | all")
		sets.SetStatus(realtime.Status{State: realtime.StatePartial, Message: "forbidden in 2 namespaces"})
		next("live:  | Not everything can be read: forbidden in 2 namespaces")

		// Another panel shares the View, and has a filter of its own.
		w.put(pod("db"), "u2", phase("Running"))
		sets.SetStatus(realtime.Status{State: realtime.StateLive})
		other := w.open(tab("u", "db"))
		time.Sleep(Interval)
		other.expect("live: a | all")
		win.expect("live:  | all")
	})
}

func TestFilteredLookupIsBounded(t *testing.T) {
	defer func(n int) { maxSifted = n }(maxSifted)
	maxSifted = 200
	scene(t, map[string]string{"t": filterTab}, func(t *testing.T, w *world) {
		sets := w.views.View("apps.v1.deployments")
		many := make([]*realtime.Record, maxSifted+5)
		for i := range many {
			many[i] = ownedBy(fmt.Sprintf("d%05d", i), 1, "db")
		}
		many[maxSifted-1] = ownedBy("last", 1, "web")
		sets.Set(many...)
		w.put(pod("web"), "u1", phase("Running"))
		win := w.open(tab("t", "web"))
		time.Sleep(time.Minute)
		win.expect("live: last | Only 200 of the 205 deployments were searched.")
	})
}

// Objects that take too much to read in one go are read in several.
func TestFilteredLookupReadsLargeObjectsInParts(t *testing.T) {
	defer func(n int) { maxSiftedBytes = n }(maxSiftedBytes)
	maxSiftedBytes = 1 << 20
	scene(t, map[string]string{"t": filterTab}, func(t *testing.T, w *world) {
		sets := w.views.View("apps.v1.deployments")
		large := make([]*realtime.Record, 3)
		for i := range large {
			large[i] = ownedBy(fmt.Sprintf("d%d", i), 1, "web", strings.Repeat("x", maxSiftedBytes/2-1000))
		}
		large[0], large[2] = ownedBy("first", 1, "db", strings.Repeat("x", maxSiftedBytes/2-1000)), ownedBy("last", 1, "web", strings.Repeat("x", maxSiftedBytes/2-1000))
		sets.Set(large...)
		w.put(pod("web"), "u1", phase("Running"))
		win := w.open(tab("t", "web"))
		time.Sleep(time.Minute)
		win.expect("live: d1,last | all")
	})
}

// One window sees more of a list; the other keeps what it has, and the evaluation
// it shares. A long text is there for as long as its state may be shown.
func TestMoreAndTexts(t *testing.T) {
	body := "blocks:\n  - repeat: lists.range(300)\n    max: 2\n    blocks: [{text: x}]\n  - code: status.phase\n    maxLines: 1\n"
	scene(t, map[string]string{"t": body}, func(t *testing.T, w *world) {
		long := strings.Repeat("line\n", 10_000)
		w.put(pod("web"), "u1", phase(long))
		one, two := w.open(tab("t", "web")), w.open(tab("t", "web"))
		type list struct {
			More, Next int
			Items      []any
		}
		shown := func(win *window) list {
			synctest.Wait()
			var m struct{ Blocks []list }
			testza.AssertNoError(t, json.Unmarshal(win.Current().Model, &m))
			return m.Blocks[0]
		}
		testza.AssertEqual(t, []int{298, 202}, []int{shown(one).More, shown(one).Next})
		host := tab("t", "web").Host
		host.Tabs = map[string]string{"0": "202"}
		one.Update(host)
		time.Sleep(Interval)
		testza.AssertEqual(t, 202, len(shown(one).Items))
		testza.AssertEqual(t, 2, len(shown(two).Items))
		testza.AssertEqual(t, 2, int(w.m.Stats().Panels))

		p, ok := w.m.Shown(one.Current().Revision)
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, map[string]string{"1": long}, p.Texts)
	})
}

// BenchmarkSift is one pass over all bindings of a large cluster, and the next one
// after one of them changed.
func BenchmarkSift(b *testing.B) {
	w := newWorld(b)
	defer w.m.Close()
	w.install("test-plugin", map[string]string{"t": filterTab})
	p, _ := w.Plugin("test-plugin")
	reqs := ui.Sources(b.Context(), p.UI.Template("detailTab", "t"), &ui.Bindings{Object: map[string]any{"metadata": map[string]any{"name": "web"}}})
	sets := w.views.View("apps.v1.deployments")
	many := make([]*realtime.Record, maxSifted)
	for i := range many {
		many[i] = ownedBy(fmt.Sprintf("d%05d", i), 1, "db", "cache")
	}
	sets.Set(many...)
	fresh := func() *sift { return &sift{m: w.m, req: tab("t", "web"), view: sets, q: reqs[0].List} }
	b.Run("all", func(b *testing.B) {
		for b.Loop() {
			fresh().pass(b.Context())
		}
	})
	b.Run("one changed", func(b *testing.B) {
		s := fresh()
		s.pass(b.Context())
		for b.Loop() {
			s.known["uid-d00007"] = verdict{}
			s.pass(b.Context())
		}
	})
}
