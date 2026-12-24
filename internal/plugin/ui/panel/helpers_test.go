package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// subs are the callbacks of one fake publisher.
type subs struct {
	mu   sync.Mutex
	next int
	fns  map[int]func()
}

func (s *subs) add(fn func()) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fns == nil {
		s.fns = map[int]func(){}
	}
	id := s.next
	s.next++
	s.fns[id] = fn
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.fns, id)
	}
}

func (s *subs) tell() {
	s.mu.Lock()
	fns := make([]func(), 0, len(s.fns))
	for _, fn := range s.fns {
		fns = append(fns, fn)
	}
	s.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

func (s *subs) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.fns)
}

// world is everything a manager reads, scripted, with every hold on it counted.
type world struct {
	t testing.TB
	m *Manager

	mu       sync.Mutex
	plugins  map[string]Plugin
	settings map[string]any
	warnings []string
	facts    Facts
	kinds    ui.Kinds
	panicOn  string // Facts of this context panics
	objects  map[realtime.ObjectRef]*fakeObject
	watched  int // object watches opened, ever
	outputs  map[plugin.OutputRef]plugin.Output

	settingsSubs, factsSubs subs
	outputSubs              map[plugin.OutputRef]*subs
	views                   *realtimetest.Views
	fields                  []resource.OverviewField // of pods
	columnSubs              subs
}

func (w *world) overview() []resource.OverviewField {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.fields
}

func (w *world) Descriptor(string) *resource.Descriptor {
	return &resource.Descriptor{OverviewFields: w.overview()}
}

func (w *world) Require(string, []string) (func(), error) { return func() {}, nil }

func (w *world) OnColumnsChanged(fn func(string)) func() {
	return w.columnSubs.add(func() { fn("core.v1.pods") })
}

type fakeObject struct {
	subs
	holds int
	rec   *realtime.Record
	st    realtime.Status
}

func newWorld(t testing.TB) *world {
	w := &world{
		t: t, plugins: map[string]Plugin{}, facts: Facts{Name: "prod", Version: "v1.31.2"},
		objects: map[realtime.ObjectRef]*fakeObject{}, outputs: map[plugin.OutputRef]plugin.Output{},
		outputSubs: map[plugin.OutputRef]*subs{}, views: realtimetest.NewViews(),
	}
	w.m = New(context.Background(), Config{Plugins: w, Clusters: w, Outputs: w, Objects: fakeObjects{w}, Views: w.views, Descriptors: w})
	return w
}

func (w *world) locked(fn func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	fn()
}

func (w *world) Plugin(name string) (Plugin, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, ok := w.plugins[name]
	return p, ok
}

func (w *world) Settings(string) (map[string]any, []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.settings, nil
}

func (w *world) WatchSettings(_ string, fn func()) func() { return w.settingsSubs.add(fn) }

func (w *world) Warn(name, text string) {
	w.locked(func() { w.warnings = append(w.warnings, name+": "+text) })
}

func (w *world) Facts(id string) Facts {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.panicOn != "" && id == w.panicOn {
		panic("secret-value")
	}
	return w.facts
}

func (w *world) Kinds(string) ui.Kinds {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.kinds
}

func (w *world) Watch(_ string, fn func()) func() { return w.factsSubs.add(fn) }

func (w *world) setFacts(fn func(f *Facts)) {
	w.locked(func() { fn(&w.facts) })
	w.factsSubs.tell()
}

func (w *world) Output(ref plugin.OutputRef) plugin.Output {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.outputs[ref]
}

func (w *world) outputSub(ref plugin.OutputRef) *subs {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.outputSubs[ref] == nil {
		w.outputSubs[ref] = &subs{}
	}
	return w.outputSubs[ref]
}

func (w *world) WatchOutput(ref plugin.OutputRef, fn func()) func() { return w.outputSub(ref).add(fn) }

func outputRef(uid string) plugin.OutputRef {
	return plugin.OutputRef{ObjectID: plugin.ObjectID{Context: "k1", GVR: "core.v1.pods", UID: uid}, Plugin: "test-plugin"}
}

func (w *world) setOutput(uid string, o plugin.Output) {
	w.locked(func() { w.outputs[outputRef(uid)] = o })
	w.outputSub(outputRef(uid)).tell()
}

func (w *world) object(ref realtime.ObjectRef) *fakeObject {
	w.mu.Lock()
	defer w.mu.Unlock()
	o := w.objects[ref]
	if o == nil {
		o = &fakeObject{st: realtime.Status{State: realtime.StateSyncing}}
		w.objects[ref] = o
	}
	return o
}

// fakeObjects is the world's realtime.Objects (its own Watch is that of
// Clusters).
type fakeObjects struct{ *world }

type fakeWatch struct {
	w *world
	o *fakeObject
}

func (f fakeWatch) Current() (*realtime.Record, realtime.Status) {
	f.w.mu.Lock()
	defer f.w.mu.Unlock()
	return f.o.rec, f.o.st
}

func (f fakeWatch) Subscribe(fn func()) func() { return f.o.add(fn) }

func (f fakeObjects) Watch(_ context.Context, ref realtime.ObjectRef, _ realtime.Fidelity, cells []string) (realtime.ObjectWatch, func(), error) {
	testza.AssertEqual(f.t, fieldCells(f.overview()), cells, "a panel requires no cells but those that it shows")
	o := f.object(ref)
	f.locked(func() { o.holds++; f.watched++ })
	return fakeWatch{f.world, o}, sync.OnceFunc(func() { f.locked(func() { o.holds-- }) }), nil
}

func pod(name string) realtime.ObjectRef {
	return realtime.ObjectRef{Context: "k1", GVR: "core.v1.pods", Namespace: "shop", Name: name}
}

// put stores an object; fields are its top-level fields beside metadata.
func (w *world) put(ref realtime.ObjectRef, uid string, fields map[string]any) {
	obj := map[string]any{"metadata": map[string]any{"name": ref.Name, "namespace": ref.Namespace, "uid": uid}}
	maps.Copy(obj, fields)
	raw, err := json.Marshal(obj)
	testza.AssertNoError(w.t, err)
	w.set(ref, &realtime.Record{UID: uid, Namespace: ref.Namespace, Name: ref.Name, Version: realtime.NextVersion(), Object: realtime.Plain(raw)}, realtime.StateLive, "")
}

func (w *world) set(ref realtime.ObjectRef, rec *realtime.Record, state realtime.SourceState, msg string) {
	o := w.object(ref)
	w.locked(func() { o.rec, o.st = rec, realtime.Status{State: state, Message: msg} })
	o.tell()
}

func phase(p string) map[string]any { return map[string]any{"status": map[string]any{"phase": p}} }

const manifestJSON = `{"schemaVersion": 1, "name": "test-plugin", "version": "1.2.3", "displayName": "Test", "minHostVersion": "0.1.0",
	"permissions": {"resources": [
		{"group": "", "version": "v1", "resource": "secrets", "verbs": ["get"]},
		{"group": "apps", "version": "v1", "resource": "deployments", "verbs": ["get", "list", "watch"]}], "metrics": true},
	"extensions": {"ui": ["ui/"], "enrichers": {"wasm": "plugin.wasm", "gvrs": ["core.v1.pods"]}, "data": [{"name": "stats"}, {"name": "about", "dependsOn": "object"}], "commands": [{"id": "stats", "label": "Stats"}]}}`

// install gives the world a plugin with templates, by id: detail tabs of pods
// unless the text says its slot.
func (w *world) install(name string, templates map[string]string) {
	w.t.Helper()
	var m types.ManifestV1Json
	testza.AssertNoError(w.t, json.Unmarshal([]byte(manifestJSON), &m))
	dir := w.t.TempDir()
	testza.AssertNoError(w.t, os.MkdirAll(filepath.Join(dir, "ui"), 0o750))
	for id, body := range templates {
		head := "schema: ui/1.1\nid: " + id + "\n"
		if !strings.Contains(body, "slot:") {
			head += "slot: detailTab\ngvr: core.v1.pods\n"
		}
		testza.AssertNoError(w.t, os.WriteFile(filepath.Join(dir, "ui", id+".yaml"), []byte(head+body), 0o600))
	}
	set := ui.Load(ui.Input{Dir: dir, Manifest: &m, OwnKey: plugin.PluginKey(m.Name)})
	if set.Errors() > 0 {
		w.t.Fatal(ui.Format(set.Problems))
	}
	w.locked(func() {
		w.plugins[name] = Plugin{Version: "1.2.3", UI: set, Allows: ui.ManifestPermissions(&m), Enriches: func(gvr string) bool { return gvr == "core.v1.pods" }}
	})
}

// tab is a request for template id over the pod name.
func tab(id, name string) realtime.PanelRequest {
	return realtime.PanelRequest{
		Plugin: "test-plugin", Slot: "detailTab", TemplateID: id, Context: "k1", PluginLoad: 1,
		Target: &realtime.PanelTarget{GVR: "core.v1.pods", Namespace: "shop", Name: name},
		Caps:   realtime.RendererCaps{Model: "model/1.0"}, Host: realtime.PanelHost{Locale: "en"},
	}
}

// window is one consumer's panel, and every state it read when it was told of
// a change.
type window struct {
	realtime.Panel
	t      testing.TB
	mu     sync.Mutex
	states []realtime.PanelState
}

func (w *world) open(req realtime.PanelRequest) *window {
	w.t.Helper()
	win := &window{t: w.t}
	ready := make(chan struct{})
	p, err := w.m.Open(context.Background(), req, func() {
		<-ready
		st := win.Current()
		win.mu.Lock()
		defer win.mu.Unlock()
		win.states = append(win.states, st)
	})
	testza.AssertNoError(w.t, err)
	win.Panel = p
	close(ready)
	return win
}

// take returns the states since the last call.
func (win *window) take() []realtime.PanelState {
	win.mu.Lock()
	defer win.mu.Unlock()
	s := win.states
	win.states = nil
	return s
}

// texts are the texts and titles of the blocks of a model.
func texts(t testing.TB, model []byte) string {
	t.Helper()
	if model == nil {
		return "(none)"
	}
	var m struct {
		Blocks []struct{ Text, State, Title string }
	}
	testza.AssertNoError(t, json.Unmarshal(model, &m))
	parts := make([]string, len(m.Blocks))
	for i, b := range m.Blocks {
		parts[i] = b.Text + b.Title
		if b.State != "" {
			parts[i] = strings.TrimSpace(parts[i] + " (" + b.State + ")")
		}
	}
	return strings.Join(parts, " | ")
}

var statusNames = map[realtime.PanelStatus]string{
	realtime.PanelLoading: "loading", realtime.PanelLive: "live", realtime.PanelStale: "stale", realtime.PanelError: "error",
}

func describe(t testing.TB, st realtime.PanelState) string {
	t.Helper()
	if st.Ended != nil {
		return "ended: " + st.Ended.Error()
	}
	s := statusNames[st.Status] + ": " + texts(t, st.Model)
	if st.Message != "" {
		s += fmt.Sprintf(" [%s]", st.Message)
	}
	return s
}

// expect waits until everything has come to rest, and compares what the window
// shows.
func (win *window) expect(want string) {
	win.t.Helper()
	synctest.Wait()
	testza.AssertEqual(win.t, want, describe(win.t, win.Current()))
}

// evaluations runs fn and returns how many evaluations came of it.
func (w *world) evaluations(fn func()) int {
	synctest.Wait()
	before := w.m.evaluations.Load()
	fn()
	synctest.Wait()
	return int(w.m.evaluations.Load() - before)
}

// decodes says which version of what the panels read is decoded.
func (w *world) decodes() string {
	w.m.sources.mu.Lock()
	defer w.m.sources.mu.Unlock()
	var out []string
	for key, src := range w.m.sources.held {
		src.mu.Lock()
		for uid, d := range src.decoded {
			out = append(out, fmt.Sprintf("%s %s %p", key, uid, d.value))
		}
		src.mu.Unlock()
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

// held is every hold on the world and in the manager that is left.
func (w *world) held() string {
	synctest.Wait()
	var out []string
	add := func(what string, n int) {
		if n != 0 {
			out = append(out, fmt.Sprintf("%d %s", n, what))
		}
	}
	add("fact watches", w.factsSubs.count())
	add("settings watches", w.settingsSubs.count())
	for ref, s := range w.outputSubs {
		add("output watches of "+ref.UID, s.count())
	}
	w.mu.Lock()
	refs := slices.SortedFunc(maps.Keys(w.objects), func(a, b realtime.ObjectRef) int { return strings.Compare(a.Name, b.Name) })
	w.mu.Unlock()
	for _, ref := range refs {
		w.mu.Lock()
		o, holds := w.objects[ref], w.objects[ref].holds
		w.mu.Unlock()
		add("holds of "+ref.Name, holds)
		add("subscriptions of "+ref.Name, o.count())
	}
	add("views", w.views.Acquired("apps.v1.deployments"))
	add("view subscriptions", w.views.View("apps.v1.deployments").Subscribers())
	w.m.sources.mu.Lock()
	add("sources", len(w.m.sources.held))
	w.m.sources.mu.Unlock()
	w.m.mu.Lock()
	add("panels", len(w.m.inputs))
	add("evaluations", w.m.panels)
	w.m.mu.Unlock()
	return strings.Join(out, ", ")
}

// refTab asks discovery for a kind, and lateKinds makes that take too long for
// what follows.
const refTab = "  - fields: {items: [{label: Node, value: {ref: \"ref('core.v1.nodes', '', 'n')\"}}]}\n"

// lateKinds holds an evaluation up in its middle, as a busy machine does: for
// twice as long as it may take, each time, or for a time.
type lateKinds struct {
	late *atomic.Bool
	by   time.Duration
	held *atomic.Int32
}

func holdUp(late *atomic.Bool) lateKinds { return lateKinds{late: late, held: &atomic.Int32{}} }

func (k lateKinds) Resolve(string, string) (string, bool) { return "", false }

func (k lateKinds) Kind(string) string { return "" }

func (k lateKinds) ClusterScoped(string) bool { return false }

func (k lateKinds) Served(string) bool {
	switch {
	case !k.late.Load():
		k.held.Store(0)
	case k.by > 0:
		time.Sleep(k.by)
	default:
		time.Sleep(2 * min(Deadline<<min(k.held.Add(1)-1, 10), maxRoom))
	}
	return true
}

// bigTab shows sizes of parts of a large object.
var bigTab = "blocks:\n" + strings.Repeat("  - text: \"${size(toJson(spec))} bytes\"\n", 60) +
	refTab + "  - text: \"${size(toJson(spec))} bytes\"\n"

// bigObject holds ten texts of so many lines.
func bigObject(n, lines int) map[string]any {
	files := make(map[string]any, 10)
	for i := range 10 {
		files[fmt.Sprintf("file-%d", i)] = strings.Repeat("a line of text; ", lines)
	}
	return map[string]any{"metadata": map[string]any{"name": "web", "uid": "u1"}, "spec": map[string]any{"n": n, "files": files}}
}

const secretNameTab = `data:
  tls: {lookup: {gvr: core.v1.secrets, namespace: metadata.namespace, name: spec.secret}}
blocks:
  - text: "${metadata.uid} ${data.tls == null}"
`
