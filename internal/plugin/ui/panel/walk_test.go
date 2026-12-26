package panel

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/engine"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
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
	raw, _ := json.Marshal(map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": name, "namespace": "shop", "uid": "uid-" + name}})
	r.Object = realtime.Plain(raw)
	return r
}

// trees are the trees that a window shows, and what its view says below.
func (win *window) trees() string {
	time.Sleep(Interval)
	synctest.Wait()
	return win.tree()
}

func (win *window) tree() string {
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

// kept is a kind of a cluster, whose objects a test adds.
type kept chan *unstructured.Unstructured

func (k kept) Run(ctx context.Context, sink realtime.Sink) {
	sink.BeginReplace()
	sink.EndReplace("1")
	sink.SetStatus(realtime.Status{State: realtime.StateLive})
	for {
		select {
		case <-ctx.Done():
			return
		case o := <-k:
			sink.Upsert(o)
		}
	}
}

// The Views of the engine tell what an object owns, in its namespace.
func TestOwnershipOverTheEngine(t *testing.T) {
	add, scope := make(chan *unstructured.Unstructured), make(chan string, 4)
	eng := engine.New(t.Context(), engine.Config{
		Info: realtimetest.NewClusterInfo(), Descriptor: func(string) *resource.Descriptor { return nil },
		Sources: func(key realtime.SourceKey, _ realtime.LoadStep) (realtime.Source, error) {
			scope <- key.GVR + " in " + key.Namespace
			return kept(add), nil
		},
	})
	defer eng.Close()
	w := newWorld(t)
	w.install("test-plugin", map[string]string{"t": ownedTab})
	w.m = New(t.Context(), Config{Plugins: w, Clusters: w, Outputs: w, Objects: fakeObjects{w}, Views: eng.Views})
	defer w.m.Close()
	w.put(pod("web"), "u1", phase("Running"))
	win := w.open(tab("t", "web"))
	testza.AssertEqual(t, "apps.v1.deployments in shop", <-scope)
	owned := func(name, owner string) {
		o := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "apps/v1", "kind": "Deployment"}}
		o.SetName(name)
		o.SetNamespace("shop")
		o.SetUID(types.UID("uid-" + name))
		o.SetResourceVersion(name)
		o.SetOwnerReferences([]metav1.OwnerReference{{UID: types.UID(owner), Kind: "Pod", Name: "x", APIVersion: "v1"}})
		add <- o
	}
	shows := func(want string) {
		t.Helper()
		realtimetest.Eventually(t, want, func() bool { return win.tree() == want })
	}
	shows("web")
	owned("b", "uid-a")
	owned("other", "u9")
	owned("a", "u1")
	shows("web -a --b")
	testza.AssertLen(t, scope, 0) // one Source for all of it
}

const dottedTab = `blocks:
  - fields:
      items:
        - label: Of
          value:
            chips: "spec.names"
            item: {text: item, ref: "ref('apps.v1.deployments', 'shop', item)", health: true}
        - {label: One, value: {ref: "ref('apps.v1.deployments', 'other', 'far')", health: true}}
`

// The dots of many objects of a kind come of one list, that of a few of a look at
// each. They follow the cluster, and end with the panel.
func TestHealthOverTheEngine(t *testing.T) {
	add, gone, scope := make(chan *unstructured.Unstructured), make(chan string, 8), make(chan string, 8)
	eng := engine.New(t.Context(), engine.Config{
		Info: realtimetest.NewClusterInfo(), Descriptor: func(string) *resource.Descriptor { return nil },
		Sources: func(key realtime.SourceKey, _ realtime.LoadStep) (realtime.Source, error) {
			at := key.GVR + " in " + key.Namespace + " " + key.FieldSelector
			scope <- at
			if key.Namespace == "shop" && strings.HasPrefix(key.GVR, "apps") {
				return endingWith(kept(add), func() { gone <- at }), nil
			}
			return kept(nil), nil
		},
	})
	defer eng.Close()
	w := newWorld(t)
	w.install("test-plugin", map[string]string{"t": dottedTab})
	w.m = New(t.Context(), Config{Plugins: w, Clusters: w, Outputs: w, Objects: anyCells{fakeObjects{w}, eng.Objects}, Views: eng.Views})
	defer w.m.Close()
	names := []string{"a", "b", "c", "d", "e"}
	w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"names": names}})
	win := w.open(tab("t", "web"))
	asked := []string{<-scope, <-scope}
	slices.Sort(asked)
	testza.AssertEqual(t, []string{"apps.v1.deployments in other metadata.name=far", "apps.v1.deployments in shop "}, asked)
	put := func(name, version, ready string) {
		o := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "status": map[string]any{"conditions": []any{map[string]any{"type": "Available", "status": ready}}}}}
		o.SetName(name)
		o.SetNamespace("shop")
		o.SetUID(types.UID("uid-" + name))
		o.SetResourceVersion(version)
		add <- o
	}
	dots := func() string {
		var out []string
		var add func(v any)
		add = func(v any) {
			switch v := v.(type) {
			case []any:
				for _, x := range v {
					add(x)
				}
			case map[string]any:
				if h, ok := v["health"].(map[string]any); ok {
					out = append(out, v["name"].(string)+" "+h["level"].(string))
				}
				for _, k := range []string{"blocks", "items", "value", "ref"} {
					add(v[k])
				}
			}
		}
		var raw map[string]any
		_ = json.Unmarshal(win.Current().Model, &raw)
		add(raw)
		return strings.Join(out, ", ")
	}
	shows := func(want string) {
		t.Helper()
		realtimetest.Eventually(t, want, func() bool { return dots() == want })
	}
	shows("a missing, b missing, c missing, d missing, e missing, far missing")
	put("a", "2", "True")
	put("b", "3", "False")
	shows("a healthy, b unhealthy, c missing, d missing, e missing, far missing")
	put("b", "4", "True")
	shows("a healthy, b healthy, c missing, d missing, e missing, far missing")
	if len(scope) > 0 {
		t.Errorf("one Source for all of the namespace, and not one for %s, too", <-scope)
	}
	win.Close()
	testza.AssertEqual(t, "apps.v1.deployments in shop ", <-gone)
}

// anyCells are the engine's objects, but for the pod of the panel.
type anyCells struct {
	fakeObjects
	engine realtime.Objects
}

func (a anyCells) Watch(ctx context.Context, ref realtime.ObjectRef, need realtime.Fidelity, cells []string) (realtime.ObjectWatch, func(), error) {
	if strings.HasSuffix(ref.GVR, ".pods") {
		return a.fakeObjects.Watch(ctx, ref, need, cells)
	}
	return a.engine.Watch(ctx, ref, need, cells)
}

type endingSource struct {
	realtime.Source
	end func()
}

func endingWith(s realtime.Source, end func()) realtime.Source { return endingSource{s, end} }

func (s endingSource) Run(ctx context.Context, sink realtime.Sink) {
	defer s.end()
	s.Source.Run(ctx, sink)
}
