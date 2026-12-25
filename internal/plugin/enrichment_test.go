package plugin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
	"github.com/Vilsol/klados/internal/resource"
)

// rig is the realtime engine of the app in miniature: real Stores and the
// real cel-go Projector, wrapped by Enrichment, fed by a scripted Source.
type rig struct {
	e       *plugin.Enrichment
	stores  realtime.Stores
	sources *realtimetest.Sources
	k8s     *fakeK8s
}

func newRig(t testing.TB, columns map[string][]resource.Column) *rig {
	t.Helper()
	ctx := t.Context()
	e := plugin.NewEnrichment(ctx)
	t.Cleanup(e.Close)
	inner := projection.New(ctx, projection.Options{Descriptor: func(gvr string) *resource.Descriptor {
		cols, ok := columns[gvr]
		if !ok {
			return nil
		}
		return &resource.Descriptor{Columns: cols}
	}})
	sources := realtimetest.NewSources()
	st := store.New(ctx, store.Config{Info: realtimetest.NewClusterInfo(), Projector: e.WrapProjector(inner), Sources: sources.Factory, Grace: time.Second})
	t.Cleanup(st.Close)
	return &rig{e: e, stores: e.WrapStores(st), sources: sources, k8s: &fakeK8s{}}
}

var podsKey = realtime.SourceKey{Context: "kind-a", GVR: "core.v1.pods"}

// newPlanRig is newRig over the reference Stores, which build metadata
// Records: pods load by realtimetest.MetadataFirstPlan.
func newPlanRig(t testing.TB, columns map[string][]resource.Column) *rig {
	t.Helper()
	ctx := t.Context()
	e := plugin.NewEnrichment(ctx)
	t.Cleanup(e.Close)
	inner := projection.New(ctx, projection.Options{Descriptor: func(gvr string) *resource.Descriptor {
		return &resource.Descriptor{Columns: columns[gvr]}
	}})
	plans := realtimetest.NewPlans()
	plans.Set(podsKey.Context, podsKey.GVR, realtimetest.MetadataFirstPlan(realtime.FullSweepAlways))
	sources := realtimetest.NewSources()
	st := realtimetest.NewRefStores(realtimetest.StoresDeps{Info: realtimetest.NewClusterInfo(), Projector: e.WrapProjector(inner),
		Sources: sources.Factory, Grace: time.Second, Plans: plans})
	t.Cleanup(st.Close)
	return &rig{e: e, stores: e.WrapStores(st), sources: sources, k8s: &fakeK8s{}}
}

// sweep runs one step of the pods Store's plan over n pods.
func (r *rig) sweep(t testing.TB, step realtimetest.StepRef, n int, obj func(int) *unstructured.Unstructured) {
	t.Helper()
	var src *realtimetest.Source
	waitFor(t, 30*time.Second, "step started", func() bool {
		s, err := r.sources.LatestStep(podsKey, step)
		src = s
		return err == nil
	})
	testza.AssertNoError(t, src.Do(func(sink realtime.Sink) {
		sink.BeginReplace()
		for i := range n {
			sink.Upsert(obj(i))
		}
		sink.EndReplace("10")
		sink.SetStatus(realtime.Status{State: realtime.StateLive})
	}))
}

func metaPod(i int) *unstructured.Unstructured {
	return realtimetest.MetaObj(uid(i), "default", name(i), "5")
}
func fullPod(i int) *unstructured.Unstructured {
	return realtimetest.Obj(uid(i), "default", name(i), "5", int64(i))
}

// A plugin never runs on a metadata Record; it runs once the full Record
// commits.
func TestMetadataRecordsAreEnrichedOnceFull(t *testing.T) {
	const n = 20
	r := newPlanRig(t, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-echo", "uid")}})
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st, release, err := r.stores.Acquire(t.Context(), podsKey)
	testza.AssertNoError(t, err)
	t.Cleanup(release)

	r.sweep(t, realtimetest.FirstStep, n, metaPod)
	waitFor(t, 30*time.Second, "metadata rows", func() bool { return count(st, n, "Name", isName) == n })
	time.Sleep(4 * plugin.FlushInterval)
	testza.AssertEqual(t, int64(0), r.e.Calls("guest-echo", "core.v1.pods"))
	testza.AssertEqual(t, n, count(st, n, "guest-echo/out", isState(realtime.CellPending)))

	r.sweep(t, realtimetest.FullStep, n, fullPod)
	waitFor(t, 30*time.Second, "plugin cells", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
	testza.AssertEqual(t, int64(n), r.e.Calls("guest-echo", "core.v1.pods"))
}

// Wasm k8s.watch marks metadata objects partial on the envelope; the full
// object follows as MODIFIED without it.
func TestWasmWatchMarksMetadataObjectsPartial(t *testing.T) {
	r := newPlanRig(t, map[string][]resource.Column{"core.v1.pods": {nameColumn()}})
	st, release, err := r.stores.Acquire(t.Context(), podsKey)
	testza.AssertNoError(t, err)
	t.Cleanup(release)
	r.sweep(t, realtimetest.FirstStep, 2, metaPod)
	waitFor(t, 30*time.Second, "metadata rows", func() bool { return count(st, 2, "Name", isName) == 2 })

	storage, err := plugin.NewPluginStorage("guest-echo")
	testza.AssertNoError(t, err)
	grants := map[string][]string{"core.v1.pods": {"watch"}}
	ps := perms(grants, func(p *types.Permissions) { p.Storage = boolPtr(true) })
	rt := newGuest(t, "echo", ps, plugin.HostAPIDeps{Stores: r.stores}, plugin.Limits{}, storage)
	type event struct {
		Type    string `json:"type"`
		UID     string `json:"uid"`
		Partial bool   `json:"partial"`
	}
	events := func() []event {
		v, _ := storage.Get("watch")
		var out []event
		_ = json.Unmarshal([]byte(v), &out)
		return out
	}
	testza.AssertNoError(t, rt.Command("kind-a", "watch"))
	waitFor(t, 30*time.Second, "snapshot", func() bool { return len(events()) == 4 })
	for _, ev := range events() {
		testza.AssertEqual(t, ev.Type == "ADDED", ev.Partial, ev)
	}

	r.sweep(t, realtimetest.FullStep, 2, fullPod)
	waitFor(t, 30*time.Second, "upgrades", func() bool { return len(events()) == 6 })
	for _, ev := range events()[4:] {
		testza.AssertEqual(t, event{Type: "MODIFIED", UID: ev.UID}, ev)
	}
}

func nameColumn() resource.Column {
	return resource.Column{Name: "Name", Expr: "metadata.name", RenderType: resource.RenderText}
}

func pluginColumn(pluginName, field string) resource.Column {
	return resource.Column{ID: plugin.PluginColumnID(pluginName, "out"), Name: "Out", Expr: "plugins." + plugin.PluginKey(pluginName) + "." + field, RenderType: plugin.RenderPlugin}
}

// load acquires gvr's Store and fills it with n pods.
func (r *rig) load(t testing.TB, gvr string, n int) realtime.Store {
	t.Helper()
	key := realtime.SourceKey{Context: "kind-a", GVR: gvr}
	st, release, err := r.stores.Acquire(t.Context(), key)
	testza.AssertNoError(t, err)
	t.Cleanup(release)
	src, err := r.sources.Latest(key)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, src.Do(func(sink realtime.Sink) {
		sink.BeginReplace()
		for i := range n {
			obj := realtimetest.Obj(uid(i), "default", name(i), "1", int64(i))
			r.k8s.put(gvr, obj.Object)
			sink.Upsert(obj)
		}
		sink.EndReplace("1")
		sink.SetStatus(realtime.Status{State: realtime.StateLive})
	}))
	return st
}

func uid(i int) string  { return fmt.Sprintf("uid-%04d", i) }
func name(i int) string { return fmt.Sprintf("web-%04d", i) }

// count reports how many of the n pods have a cell for id satisfying ok.
func count(st realtime.Store, n int, id string, ok func(realtime.Cell, int) bool) int {
	c := 0
	for i := range n {
		rec := st.Get(uid(i))
		if rec == nil {
			continue
		}
		if cell, found := rec.Cell(id); found && ok(cell, i) {
			c++
		}
	}
	return c
}

func isName(c realtime.Cell, i int) bool {
	return c.Kind() == realtime.CellString && c.Str() == name(i)
}
func isUID(c realtime.Cell, i int) bool { return c.Kind() == realtime.CellString && c.Str() == uid(i) }
func isState(k realtime.CellKind) func(realtime.Cell, int) bool {
	return func(c realtime.Cell, _ int) bool { return c.Kind() == k }
}

func (r *rig) plugin(t testing.TB, mode string, grants map[string][]string, gvrs []string, limits plugin.Limits) *plugin.WasmRuntime {
	t.Helper()
	rt := newGuest(t, mode, perms(grants, nil), plugin.HostAPIDeps{K8s: r.k8s, Stores: r.stores}, limits, nil)
	r.e.SetPlugin(rt.Name(), rt, gvrs, perms(grants, nil))
	t.Cleanup(func() { r.e.RemovePlugin(rt.Name()) })
	return rt
}

// hold occupies the plugin's executor, as a guest call that does not return
// would, until release.
func hold(t testing.TB, rt *plugin.WasmRuntime) (release func()) {
	t.Helper()
	entered, held := make(chan struct{}), make(chan struct{})
	testza.AssertTrue(t, rt.Enqueue("hold", func() { close(entered); <-held }))
	<-entered
	release = sync.OnceFunc(func() { close(held) })
	t.Cleanup(release)
	return release
}

var podGet = map[string][]string{"core.v1.pods": {"get"}}

func TestPluginCellsFillInAfterBuiltInCells(t *testing.T) {
	const n = 200
	r := newRig(t, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-echo", "uid")}})
	release := hold(t, r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{}))
	st := r.load(t, "core.v1.pods", n)

	waitFor(t, 30*time.Second, "built-in cells", func() bool { return count(st, n, "Name", isName) == n })
	testza.AssertEqual(t, n, count(st, n, "guest-echo/out", isState(realtime.CellPending)), "built-in cells did not wait for the plugin")
	release()
	waitFor(t, 30*time.Second, "plugin cells", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
	// The sort cell aliases the column, so a plugin column sorts like any other.
	testza.AssertEqual(t, n, count(st, n, realtime.SortCellID("guest-echo/out"), isUID))
}

// Each hostile guest runs next to a well-behaved plugin on the same kind.
// The Store commits built-in cells without waiting for either, the
// well-behaved plugin fills every cell, and only the hostile plugin's cells
// suffer: unavailable once its breaker opens, or late when it is merely slow.
// The busy ones are held before their first call until the others are done, so
// they are the slower ones on any machine.
func TestHostilePluginAffectsOnlyItsOwnCells(t *testing.T) {
	cases := []struct {
		mode     string
		field    string
		limits   plugin.Limits
		degrades bool
		// The hostile plugin is busy until everything else has finished.
		busy bool
	}{
		{mode: "loop", field: "uid", limits: plugin.Limits{CallTimeout: 300 * time.Millisecond}, degrades: true, busy: true},
		{mode: "alloc", field: "uid", limits: plugin.Limits{MemoryPages: 1024}, degrades: true},
		{mode: "trap", field: "uid", degrades: true},
		{mode: "oversize", field: "blob", degrades: true},
		{mode: "reenter", field: "got"},
		{mode: "slow", field: "uid", busy: true},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			const n = 100
			hostile := "guest-" + tc.mode
			r := newRig(t, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-echo", "uid"), pluginColumn(hostile, tc.field)}})
			r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
			rt := r.plugin(t, tc.mode, podGet, []string{"core.v1.pods"}, tc.limits)

			release := func() {}
			if tc.busy {
				release = hold(t, rt)
			}

			start := time.Now()
			st := r.load(t, "core.v1.pods", n)
			waitFor(t, 30*time.Second, "built-in cells", func() bool { return count(st, n, "Name", isName) == n })
			t.Logf("built-in cells of %d objects visible after %s", n, time.Since(start))
			waitFor(t, 30*time.Second, "well-behaved plugin cells", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
			if tc.busy {
				testza.AssertEqual(t, n, count(st, n, hostile+"/out", isState(realtime.CellPending)), "nothing waited for the hostile plugin")
			}
			release()

			switch {
			case tc.degrades:
				waitFor(t, 30*time.Second, "breaker", func() bool { active, _ := rt.State(); return !active })
				waitFor(t, 30*time.Second, "unavailable cells", func() bool {
					return count(st, n, hostile+"/out", isState(realtime.CellUnavailable)) == n
				})
			case tc.mode == "reenter":
				waitFor(t, 30*time.Second, "re-entrant reads", func() bool { return count(st, n, hostile+"/out", isName) == n })
			case tc.mode == "slow":
				waitFor(t, 5*time.Minute, "slow plugin cells", func() bool { return count(st, n, hostile+"/out", isUID) == n })
			}
			testza.AssertEqual(t, n, count(st, n, "Name", isName))
			testza.AssertEqual(t, n, count(st, n, "guest-echo/out", isUID))
			active, _ := rt.State()
			testza.AssertEqual(t, !tc.degrades, active)
		})
	}
}

// Outputs for a Secret are not kept, by the name of its kind: a plugin gets it
// under no other one.
func TestPluginGetsAKindUnderOneSpelling(t *testing.T) {
	r := newRig(t, map[string][]resource.Column{"core.v1.secrets": {nameColumn()}})
	get := perms(map[string][]string{"core.v1.secrets": {"get"}}, nil)
	rt := newGuest(t, "echo", get, plugin.HostAPIDeps{}, plugin.Limits{}, nil)
	testza.AssertEqual(t, realtimetest.SecretSpellings[1:], r.e.SetPlugin(rt.Name(), rt, realtimetest.SecretSpellings, get))
}

func TestPluginWithoutGetNeverReceivesTheKind(t *testing.T) {
	const n = 20
	r := newRig(t, map[string][]resource.Column{
		"core.v1.pods":    {nameColumn(), pluginColumn("guest-echo", "uid")},
		"core.v1.secrets": {nameColumn(), pluginColumn("guest-echo", "uid")},
	})
	rt := newGuest(t, "echo", perms(podGet, nil), plugin.HostAPIDeps{}, plugin.Limits{}, nil)
	refused := r.e.SetPlugin(rt.Name(), rt, []string{"core.v1.pods", "core.v1.secrets"}, perms(podGet, nil))
	testza.AssertEqual(t, []string{"core.v1.secrets"}, refused)

	secrets := r.load(t, "core.v1.secrets", n)
	pods := r.load(t, "core.v1.pods", n)
	waitFor(t, 30*time.Second, "pod cells", func() bool { return count(pods, n, "guest-echo/out", isUID) == n })
	time.Sleep(2 * plugin.FlushInterval)

	testza.AssertEqual(t, int64(0), r.e.Calls(rt.Name(), "core.v1.secrets"))
	testza.AssertEqual(t, int64(n), r.e.Calls(rt.Name(), "core.v1.pods"))
	testza.AssertEqual(t, n, count(secrets, n, "guest-echo/out", isState(realtime.CellNull)))
}

func TestQueueOverflowRequeues(t *testing.T) {
	const n = 300
	r := newRig(t, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-echo", "uid")}})
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{MaxQueue: 8})
	st := r.load(t, "core.v1.pods", n)
	waitFor(t, 30*time.Second, "every cell despite an 8-key queue", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
}

func TestChangedObjectIsEnrichedAgain(t *testing.T) {
	r := newRig(t, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-echo", "name")}})
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st := r.load(t, "core.v1.pods", 1)
	waitFor(t, 30*time.Second, "first output", func() bool { return count(st, 1, "guest-echo/out", isName) == 1 })

	src, err := r.sources.Latest(realtime.SourceKey{Context: "kind-a", GVR: "core.v1.pods"})
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, src.Do(func(sink realtime.Sink) {
		obj := realtimetest.Obj(uid(0), "default", name(0), "2", 1)
		obj.SetLabels(map[string]string{"changed": "yes"})
		sink.Upsert(obj)
	}))
	waitFor(t, 30*time.Second, "second call", func() bool { return r.e.Calls("guest-echo", "core.v1.pods") == 2 })
}

// Plugin columns are ordinary columns: the same cost limit cuts off an
// expensive one, and nothing else on the row is affected.
func TestPluginExpressionsAreCostLimited(t *testing.T) {
	list := make([]string, 100)
	for i := range list {
		list[i] = fmt.Sprint(i)
	}
	lit := "[" + strings.Join(list, ",") + "]"
	expensive := resource.Column{ID: plugin.PluginColumnID("guest-echo", "costly"), Name: "Costly", Expr: lit + ".map(x, " + lit + ".map(y, x * y)).size()", RenderType: plugin.RenderPlugin}
	r := newRig(t, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-echo", "uid"), expensive}})
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st := r.load(t, "core.v1.pods", 3)
	waitFor(t, 30*time.Second, "plugin cells", func() bool { return count(st, 3, "guest-echo/out", isUID) == 3 })
	testza.AssertEqual(t, 3, count(st, 3, "guest-echo/costly", isState(realtime.CellError)))
	testza.AssertEqual(t, 3, count(st, 3, "Name", isName))
}

func TestRemovedPluginCellsAreRecomputed(t *testing.T) {
	r := newRig(t, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-echo", "uid")}})
	rt := r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})
	st := r.load(t, "core.v1.pods", 5)
	waitFor(t, 30*time.Second, "plugin cells", func() bool { return count(st, 5, "guest-echo/out", isUID) == 5 })
	r.e.RemovePlugin(rt.Name())
	waitFor(t, 30*time.Second, "cells without the plugin", func() bool { return count(st, 5, "guest-echo/out", isState(realtime.CellNull)) == 5 })
}

func TestWasmWatchDeliversSnapshotThenChanges(t *testing.T) {
	r := newRig(t, map[string][]resource.Column{"core.v1.pods": {nameColumn()}})
	st := r.load(t, "core.v1.pods", 3)
	_ = st
	storage, err := plugin.NewPluginStorage("guest-echo")
	testza.AssertNoError(t, err)
	grants := map[string][]string{"core.v1.pods": {"watch"}}
	ps := perms(grants, func(p *types.Permissions) { p.Storage = boolPtr(true) })
	rt := newGuest(t, "echo", ps, plugin.HostAPIDeps{Stores: r.stores}, plugin.Limits{}, storage)

	events := func() []string {
		v, _ := storage.Get("watch")
		var out []string
		for _, part := range strings.Split(v, "},{") {
			for _, typ := range []string{"SNAPSHOT_BEGIN", "SNAPSHOT_END", "ADDED", "MODIFIED", "DELETED"} {
				if strings.Contains(part, `"`+typ+`"`) {
					out = append(out, typ)
				}
			}
		}
		return out
	}
	testza.AssertNoError(t, rt.Command("kind-a", "watch"))
	want := []string{"SNAPSHOT_BEGIN", "ADDED", "ADDED", "ADDED", "SNAPSHOT_END"}
	waitFor(t, 30*time.Second, "snapshot", func() bool { return slices.Equal(events(), want) })

	src, err := r.sources.Latest(realtime.SourceKey{Context: "kind-a", GVR: "core.v1.pods"})
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, src.Do(func(sink realtime.Sink) {
		sink.Upsert(realtimetest.Obj(uid(1), "default", name(1), "2", 9))
		sink.Delete(uid(2), "")
	}))
	// Order holds per object, not across objects.
	changed := func() bool {
		got := events()
		return len(got) == len(want)+2 && slices.Equal(got[:len(want)], want) && slices.Contains(got, "MODIFIED") && slices.Contains(got, "DELETED")
	}
	waitFor(t, 30*time.Second, "changes", changed)

	storage.Delete("unwatched") // kept on disk from an earlier -count run
	testza.AssertNoError(t, rt.Command("kind-a", "unwatch"))
	waitFor(t, 30*time.Second, "unwatched", func() bool { _, ok := storage.Get("unwatched"); return ok })
	testza.AssertNoError(t, src.Do(func(sink realtime.Sink) { sink.Delete(uid(0), "") }))
	time.Sleep(200 * time.Millisecond)
	testza.AssertTrue(t, changed(), events())
}

// fakeK8s is an in-memory K8sAPI.
type fakeK8s struct {
	mu   sync.Mutex
	objs map[string]map[string]any
	gets atomic.Int64
}

func (f *fakeK8s) put(gvr string, obj map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.objs == nil {
		f.objs = map[string]map[string]any{}
	}
	u := unstructured.Unstructured{Object: obj}
	f.objs[gvr+"/"+u.GetNamespace()+"/"+u.GetName()] = obj
}

func (f *fakeK8s) ListRaw(_ context.Context, _, gvr, _ string) ([]map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for k, o := range f.objs {
		if len(k) > len(gvr) && k[:len(gvr)+1] == gvr+"/" {
			out = append(out, maps.Clone(o))
		}
	}
	return out, nil
}

func (f *fakeK8s) GetRaw(_ context.Context, _, gvr, ns, name string) (map[string]any, error) {
	f.gets.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.objs[gvr+"/"+ns+"/"+name]
	if !ok {
		return nil, fmt.Errorf("%s %s/%s not found", gvr, ns, name)
	}
	return maps.Clone(o), nil
}

func (f *fakeK8s) Create(context.Context, string, string, string, map[string]any) (map[string]any, error) {
	return nil, errors.New("not supported")
}

func (f *fakeK8s) Update(context.Context, string, string, string, map[string]any) (map[string]any, error) {
	return nil, errors.New("not supported")
}

func (f *fakeK8s) Patch(context.Context, string, plugin.PatchRequest) (map[string]any, error) {
	return nil, nil
}

func (f *fakeK8s) Delete(context.Context, string, string, string, string, string) error {
	return errors.New("not supported")
}
