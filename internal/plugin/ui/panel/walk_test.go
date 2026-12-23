package panel

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

const ownedTab = `blocks:
  - when: "!self.?spec.hidden.orValue(false)"
    tree: {source: {ownership: {root: self, kinds: [apps.v1.deployments], depth: 3}}}
`

func ownedOf(w *world, uid string) *realtimetest.View {
	return w.views.ViewFor(realtime.Query{Scope: realtime.Scope{Context: "k1", GVR: "apps.v1.deployments", Namespaces: []string{"shop"}}, Filter: realtime.Filter{Terms: []realtime.FilterTerm{{Field: realtime.FilterOwnerUID, Value: uid}}}})
}

func deployment(name string, version uint64) *realtime.Record {
	r := realtimetest.Rec("uid-"+name, name, 1, version)
	r.Object, _ = json.Marshal(map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": name, "namespace": "shop", "uid": "uid-" + name}})
	return r
}

// trees are the trees that a window shows, and what its view says below.
func (win *window) trees() string {
	time.Sleep(Interval)
	synctest.Wait()
	var m ui.Model
	if err := json.Unmarshal(win.Current().Model, &m); err != nil {
		return err.Error()
	}
	var out []string
	var add func(nodes []*ui.TreeNode, by string)
	add = func(nodes []*ui.TreeNode, by string) {
		for _, n := range nodes {
			out = append(out, by+n.K[strings.LastIndexByte(n.K, '|')+1:])
			add(n.Children, by+"-")
		}
	}
	for _, b := range m.Blocks {
		add(b.Nodes, "")
	}
	return strings.Join(append(out, m.Notices...), " ")
}

// What an object owns is followed as deep as it goes, and only for as long as
// something shows it.
func TestOwnershipIsLive(t *testing.T) {
	scene(t, map[string]string{"t": ownedTab}, func(t *testing.T, w *world) {
		live := realtime.Status{State: realtime.StateLive}
		of := map[string]*realtimetest.View{}
		for _, uid := range []string{"u1", "uid-a", "uid-b", "uid-c"} {
			of[uid] = ownedOf(w, uid)
			of[uid].SetStatus(live)
		}
		of["u1"].Set(deployment("a", 1))
		of["uid-a"].Set(deployment("b", 1))
		w.put(pod("web"), "u1", phase("Running"))
		win := w.open(tab("t", "web"))
		testza.AssertEqual(t, "web -a --b", win.trees())
		testza.AssertEqual(t, 3, w.views.Acquired("apps.v1.deployments"))
		// What is there already is no reason for more than one evaluation.
		testza.AssertEqual(t, 1, w.evaluations(func() {
			of["uid-b"].Set(deployment("c", 1))
			time.Sleep(Interval)
			synctest.Wait()
		}))
		testza.AssertEqual(t, "web -a --b ---c", win.trees())

		of["uid-a"].Set()
		testza.AssertEqual(t, "web -a", win.trees())
		testza.AssertEqual(t, 2, w.views.Acquired("apps.v1.deployments"))

		of["u1"].SetStatus(realtime.Status{State: realtime.StateForbidden})
		of["u1"].Set()
		testza.AssertEqual(t, "web Not permitted: list on apps.v1.deployments", win.trees())
		of["u1"].SetStatus(realtime.Status{State: realtime.StateSyncing})
		testza.AssertEqual(t, "web Not everything was read yet.", win.trees())

		w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"hidden": true}})
		testza.AssertEqual(t, "", win.trees())
		testza.AssertEqual(t, 0, w.views.Acquired("apps.v1.deployments"))
	})
}

const namedTab = `data: {first: {lookup: {gvr: apps.v1.deployments, namespace: "'shop'", name: "'a'"}}}
blocks:
  - text: "${data.first.metadata.name}"
  - tree: {source: {references: {root: self, follow: "item.?spec.names.orValue([]).map(n, {'gvr': 'apps.v1.deployments', 'namespace': 'shop', 'name': n})"}}}
`

func TestReferencesAreLive(t *testing.T) {
	scene(t, map[string]string{"t": namedTab}, func(t *testing.T, w *world) {
		names := func(names ...string) map[string]any {
			return map[string]any{"spec": map[string]any{"names": append([]string{}, names...)}}
		}
		at := func(name string) realtime.ObjectRef {
			return realtime.ObjectRef{Context: "k1", GVR: "apps.v1.deployments", Namespace: "shop", Name: name}
		}
		w.put(at("a"), "ua", names("b"))
		w.put(at("b"), "ub", names("a"))
		w.put(pod("web"), "u1", names("a"))
		win := w.open(tab("t", "web"))
		testza.AssertEqual(t, "web -a --b", win.trees())
		w.put(at("b"), "ub", names("c"))
		testza.AssertEqual(t, "web -a --b ---c Not everything was read yet.", win.trees())
		w.put(at("c"), "uc", names())
		testza.AssertEqual(t, "web -a --b ---c", win.trees())
		// The data source reads a, whoever names it.
		w.put(pod("web"), "u1", names())
		testza.AssertEqual(t, "web", win.trees())
		testza.AssertContains(t, w.held(), "1 holds of a")
		testza.AssertNotContains(t, w.held(), "holds of b")
	})
}
