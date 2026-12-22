package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	k8stypes "k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

const (
	podsGVR = "core.v1.pods"
	cmGVR   = "core.v1.configmaps"
	crbGVR  = "rbac.authorization.k8s.io.v1.clusterrolebindings"
)

// objectAPI is an API server that holds the objects a test puts in it.
type objectAPI struct {
	mu      sync.Mutex
	objects map[string]map[string]any
	forbid  bool
	// calls are all but those klados makes by itself, writes those of them
	// that are none to read; changed has the uid of every object a write was
	// done to, and "new" for one it made.
	calls, writes, changed []string
	// onWrite, when set, is called before a write is answered.
	onWrite func()
}

func (a *objectAPI) put(path string, obj map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if obj == nil {
		delete(a.objects, path)
		return
	}
	a.objects[path] = obj
}

func (a *objectAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	reply := func(code int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	}
	if r.URL.Path != "/version" && !strings.Contains(r.URL.Path, "authorization.k8s.io/v1/self") {
		a.calls = append(a.calls, r.Method+" "+r.URL.Path)
		if r.Method != http.MethodGet {
			a.writes = append(a.writes, r.Method+" "+r.URL.Path)
			if a.onWrite != nil {
				a.onWrite()
			}
		}
	}
	obj, ok := a.objects[r.URL.Path]
	switch {
	case r.URL.Path == "/version":
		reply(200, map[string]any{"gitVersion": "v1.35.0"})
	case ok && a.forbid:
		reply(403, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "Forbidden", "code": 403})
	case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/namespaces/default/"):
		a.write(r, reply, nil)
	case ok && r.Method != http.MethodGet:
		a.write(r, reply, obj)
	case ok:
		reply(200, obj)
	case r.Method == http.MethodPatch && r.Header.Get("Content-Type") == string(k8stypes.ApplyPatchType):
		a.write(r, reply, nil)
	default:
		reply(404, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "NotFound", "code": 404})
	}
}

// write does a write as the API server does, which holds it to the UID it
// brings: in the object, a delete's preconditions, or a JSON patch's test.
func (a *objectAPI) write(r *http.Request, reply func(int, any), obj map[string]any) {
	var body any
	_ = json.NewDecoder(r.Body).Decode(&body)
	m, _ := body.(map[string]any)
	want, key := meta(m, "uid"), r.URL.Path
	switch r.Method {
	case http.MethodPost:
		key += "/" + meta(m, "name")
		obj = a.objects[key]
		if obj != nil {
			want = "none"
		}
	case http.MethodDelete:
		p, _ := m["preconditions"].(map[string]any)
		want, _ = p["uid"].(string)
	}
	if ops, ok := body.([]any); ok {
		for _, op := range ops {
			if op := op.(map[string]any); op["op"] == "test" && op["path"] == "/metadata/uid" {
				want, _ = op["value"].(string)
			}
		}
	}
	if want != "" && want != meta(obj, "uid") {
		reply(409, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "Conflict", "code": 409})
		return
	}
	switch {
	case obj == nil:
		a.changed, a.objects[key] = append(a.changed, "new"), m
		reply(201, m)
	case r.Method == http.MethodDelete:
		a.changed = append(a.changed, meta(obj, "uid"))
		delete(a.objects, key)
		reply(200, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Success"})
	default:
		a.changed = append(a.changed, meta(obj, "uid"))
		reply(200, obj)
	}
}

func pod(name, uid string, spec map[string]any) map[string]any {
	return map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": name, "namespace": "default", "uid": uid, "resourceVersion": "7"}, "spec": spec}
}

func podPath(name string) string { return "/api/v1/namespaces/default/pods/" + name }

// fakePanels stands in for the panel manager.
type fakePanels struct {
	mu        sync.Mutex
	shown     map[uint64]*fakePanel
	rows      map[string]ui.Row
	refreshed [][]string
}

type fakePanel struct {
	all      *fakePanels
	req      realtime.PanelRequest
	uid      string
	template *ui.Template
	then     *ui.Bindings
	now      *ui.Bindings
}

func (p *fakePanels) Shown(rev uint64) (ShownPanel, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f := p.shown[rev]
	if f == nil {
		return ShownPanel{}, false
	}
	return ShownPanel{Request: f.req, TargetUID: f.uid, Template: f.template, Then: f.then, Live: f}, true
}

func (f *fakePanel) Now() (*ui.Bindings, bool) {
	f.all.mu.Lock()
	defer f.all.mu.Unlock()
	return f.now, f.now != nil
}

func (f *fakePanel) Row(_ context.Context, table string, row ActionRow) (ui.Row, bool, error) {
	r, ok := f.all.rows[table+" "+row.Name]
	return r, ok, nil
}

func (f *fakePanel) Refresh(sources []string) {
	f.all.mu.Lock()
	defer f.all.mu.Unlock()
	f.all.refreshed = append(f.all.refreshed, sources)
}

// door is a plugin service with one plugin, "pp", loaded from the templates of
// a test, a connected cluster and a panel per revision.
type door struct {
	t      *testing.T
	svc    *PluginService
	cfg    *config.Config
	mgr    *cluster.Manager
	api    *objectAPI
	outage *clustertest.Outage
	panels *fakePanels
	id     string
	clock  time.Time
	ids    int
	revs   uint64
	// asked has the id of the newest question of each invocation.
	asked map[string]string
	// did are the effects the recorders ran.
	did []*actionCall
}

var allPods = []any{
	map[string]any{"group": "", "version": "v1", "resource": "pods", "verbs": []any{"get", "list", "watch", "patch", "delete"}},
	map[string]any{"group": "", "version": "v1", "resource": "configmaps", "verbs": []any{"get", "create"}},
}

func newDoor(t *testing.T, templates map[string]string) *door {
	return newDoorWith(t, allPods, templates)
}

func newDoorWith(t *testing.T, resources []any, templates map[string]string) *door {
	t.Helper()
	svc, cfg := newTestPluginService(t)
	d := &door{t: t, svc: svc, cfg: cfg, asked: map[string]string{}, clock: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC), panels: &fakePanels{shown: map[uint64]*fakePanel{}, rows: map[string]ui.Row{}}}
	d.api = &objectAPI{objects: map[string]map[string]any{}}
	d.outage = clustertest.Serve(t, d.api)
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": d.outage.URL()}))
	d.mgr = cluster.NewManager(func(string, any) {}, cfg, context.Background())
	d.mgr.QuickMonitorForTest()
	testza.AssertNoError(t, d.mgr.LoadKubeconfigs(nil))
	svc.appService.clusterMgr = d.mgr
	d.id = string(d.mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, d.mgr.Connect(context.Background(), d.id))
	t.Cleanup(func() { _ = d.mgr.DisconnectAll() })
	svc.resourceSvc.engine = resource.NewResourceEngine(d.mgr, resource.NewEnricherRegistry())
	svc.actions.now = func() time.Time { return d.clock }
	svc.SetActionPanels(d.panels)

	dir := filepath.Join(svc.pluginsDir, "pp")
	writePlugin(t, dir, baseManifest("pp", map[string]any{
		"displayName": "Pod tools",
		"permissions": map[string]any{"resources": resources},
		"extensions":  map[string]any{"ui": []any{"ui"}, "enrichers": map[string]any{"wasm": "plugin.wasm", "gvrs": []any{podsGVR}}},
	}))
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui"), 0o755))
	for name, body := range templates {
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", name+".yaml"), []byte(body), 0o644))
	}
	d.load()
	d.record("patch")
	d.record("delete")
	d.record("apply")
	return d
}

func (d *door) load() {
	d.t.Helper()
	lp, err := d.svc.registerDir(filepath.Join(d.svc.pluginsDir, "pp"))
	testza.AssertNoError(d.t, err)
	for _, p := range lp.UI.Problems {
		d.t.Fatal(p)
	}
}

// record gives a kind an effect that only notes its calls.
func (d *door) record(kind string) {
	d.effect(kind, func(_ context.Context, _ *PluginService, c *actionCall) (ActionOutcome, error) {
		d.did = append(d.did, c)
		return ActionOutcome{}, nil
	})
}

// effect gives a kind another way to run, until the test ends.
func (d *door) effect(kind string, run func(context.Context, *PluginService, *actionCall) (ActionOutcome, error)) {
	old := actionEffects[kind]
	d.t.Cleanup(func() { actionEffects[kind] = old })
	e := old
	e.run = run
	actionEffects[kind] = e
}

// open shows a panel for obj, nil for a global slot, and returns the request
// for a click on action in it.
func (d *door) open(slot, template, action string, obj map[string]any) ActionRequest {
	d.t.Helper()
	d.revs++
	b := &ui.Bindings{Object: obj, Host: ui.Host{ClusterID: d.id, ClusterName: "prod", Plugin: "pp", Now: d.clock}}
	id, _, _ := strings.Cut(template, "#")
	tmpl := d.svc.registry.UI("pp").Template(slot, id)
	testza.AssertNotNil(d.t, tmpl, "%s %s", slot, id)
	f := &fakePanel{all: d.panels, req: realtime.PanelRequest{Plugin: "pp", Slot: slot, TemplateID: template, Context: d.id}, template: tmpl, then: b, now: b}
	if obj != nil {
		f.uid = meta(obj, "uid")
		kinds := strings.ToLower(obj["kind"].(string)) + "s"
		f.req.Target = &realtime.PanelTarget{GVR: "core.v1." + kinds, Namespace: meta(obj, "namespace"), Name: meta(obj, "name")}
		d.api.put("/api/v1/namespaces/default/"+kinds+"/"+meta(obj, "name"), obj)
	}
	d.panels.shown[d.revs] = f
	return ActionRequest{Invocation: d.invocation(), Plugin: "pp", Slot: slot, Template: template, Context: d.id, Revision: d.revs, TargetUID: f.uid, Action: action, Client: "test"}
}

func (d *door) invocation() string {
	d.ids++
	return fmt.Sprintf("invocation-%06d", d.ids)
}

// update changes what the newest panel is about, on the cluster and in the
// panel's inputs, after it was shown.
func (d *door) update(change func(b *ui.Bindings)) {
	f := d.panels.shown[d.revs]
	b := *f.now
	change(&b)
	f.now = &b
}

func (d *door) run(req ActionRequest) ActionResult {
	d.t.Helper()
	res := d.svc.RunAction(context.Background(), req)
	if res.Confirmation != nil {
		d.asked[req.Invocation] = res.Confirmation.ID
	}
	return res
}

// confirm answers the newest question a request led to.
func (d *door) confirm(req ActionRequest) ActionResult {
	d.t.Helper()
	req.Confirms = d.asked[req.Invocation]
	return d.run(req)
}

func assertRefused(t *testing.T, code RefusalCode, res ActionResult, msg ...any) {
	t.Helper()
	testza.AssertEqual(t, ActionRefused, res.Status, append([]any{res.Message}, msg...)...)
	testza.AssertEqual(t, code, res.Refusal, append([]any{res.Message}, msg...)...)
	testza.AssertNotEqual(t, "", res.Message)
}

const tab = "schema: ui/1.0\nslot: detailTab\nid: tab\nlabel: Tab\ngvr: core.v1.pods\n"

func tabWith(actions string) map[string]string {
	return map[string]string{"tab": tab + "blocks:\n  - actions:\n" + indent(actions, "      ")}
}

// pageWith is a template of a slot that is about no object.
func pageWith(actions string) string {
	return "schema: ui/1.0\nslot: page\nid: bar\nlabel: Bar\nblocks:\n  - actions:\n" + indent(actions, "      ")
}

func indent(s, by string) string {
	return by + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n"+by) + "\n"
}

const suspend = `- label: Suspend
  patch: {body: "{'spec': {'suspend': !spec.suspend}}"}`

// The checks run in the order of checkAction's comment: with everything
// wrong the first one answers, and once that is right the next.
func TestRunAction_ChecksInOrder(t *testing.T) {
	d := newDoorWith(t, []any{map[string]any{"group": "", "version": "v1", "resource": "pods", "verbs": []any{"get", "patch"}}},
		tabWith(suspend+"\n  confirm: Really?\n- label: Never\n  when: \"false\"\n  copy: metadata.name"))
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	good := d.panels.shown[req.Revision]

	// Everything after the first check is wrong at once.
	bad := req
	bad.Slot, bad.Revision, bad.Action = "page", 99, "0:never"
	perms := d.svc.registry.GetLoadedPlugin("pp").Manifest.Permissions
	all := perms.Resources
	perms.Resources = nil
	d.api.put(podPath("web"), nil)
	d.svc.registry.SetStatus("pp", "disabled", "")
	testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	testza.AssertNoError(t, d.mgr.Disconnect(d.id))
	next := func(code RefusalCode) {
		t.Helper()
		bad.Invocation = d.invocation()
		assertRefused(t, code, d.run(bad))
		testza.AssertEqual(t, 0, len(d.did))
	}

	next(RefusedPlugin)
	d.svc.registry.SetStatus("pp", "active", "")
	next(RefusedTemplate)
	bad.Slot = "detailTab"
	next(RefusedRevision)
	bad.Revision = req.Revision
	next(RefusedNoAction)
	bad.Action = "0:suspend"
	next(RefusedUnavailable)
	testza.AssertNoError(t, d.mgr.Connect(context.Background(), d.id))
	next(RefusedReadOnly)
	testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = false }))
	next(RefusedPermission)
	perms.Resources = all
	next(RefusedObject)
	d.api.put(podPath("web"), good.then.Object)

	bad.Invocation = d.invocation()
	res := d.run(bad)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertEqual(t, 0, len(d.did), "nothing runs before the user confirmed")
	res = d.confirm(bad)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, 1, len(d.did))
	testza.AssertEqual(t, "u1", d.did[0].targetUID)
	testza.AssertEqual(t, "7", d.did[0].targetVersion)
}

func TestRunAction_PluginMustRun(t *testing.T) {
	d := newDoor(t, tabWith(suspend))
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	d.svc.registry.SetStatus("pp", "errored", "boom")
	assertRefused(t, RefusedPlugin, d.run(req))
	req.Plugin = "other"
	assertRefused(t, RefusedPlugin, d.run(req))
}

func TestRunAction_MalformedRequests(t *testing.T) {
	d := newDoor(t, tabWith(suspend))
	good := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	for name, change := range map[string]func(*ActionRequest){
		"short id":      func(r *ActionRequest) { r.Invocation = "x" },
		"id with space": func(r *ActionRequest) { r.Invocation = "0123456789 0123456789" },
		"no revision":   func(r *ActionRequest) { r.Revision = 0 },
		"no context":    func(r *ActionRequest) { r.Context = "" },
		"no action":     func(r *ActionRequest) { r.Action = "" },
		"huge action":   func(r *ActionRequest) { r.Action = strings.Repeat("x", 5000) },
		"list input":    func(r *ActionRequest) { r.Input = []byte(`[1]`) },
		"null input":    func(r *ActionRequest) { r.Input = []byte(`null`) },
		"two inputs":    func(r *ActionRequest) { r.Input = []byte(`{}{}`) },
		"row, none":     func(r *ActionRequest) { r.Row = &ActionRow{Name: "x", UID: "y", Version: 1} },
		"row path":      func(r *ActionRequest) { r.Row = &ActionRow{Name: "../x", UID: "y", Version: 1} },
		"row, unseen":   func(r *ActionRequest) { r.Row, r.Action = &ActionRow{Name: "x", UID: "y"}, "0:none" },
		"other panel":   func(r *ActionRequest) { r.Context = "k0000000000" },
	} {
		req := good
		req.Invocation = d.invocation()
		change(&req)
		assertRefused(t, RefusedInvalid, d.run(req), name)
	}
	testza.AssertEqual(t, 0, len(d.did))
}

// Every way in which what happens could differ from what was shown.
func TestRunAction_ShownIsDone(t *testing.T) {
	web := func(uid string, suspended bool) map[string]any {
		return pod("web", uid, map[string]any{"suspend": suspended, "other": "db"})
	}
	other := map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "db", "namespace": "default", "uid": "u-db"}}
	cases := []struct {
		name, actions, key string
		change             func(d *door, req *ActionRequest)
		want               RefusalCode
	}{
		{"the object was replaced under its name", suspend, "", func(d *door, _ *ActionRequest) { d.api.put(podPath("web"), web("u2", false)) }, RefusedObject},
		{"the panel already shows its successor", suspend, "", func(d *door, _ *ActionRequest) {
			d.api.put(podPath("web"), web("u2", false))
			d.update(func(b *ui.Bindings) { b.Object = web("u2", false) })
		}, RefusedObject},
		{"the panel shows its successor, and nothing is changed", "- label: Name\n  copy: metadata.name", "0:name", func(d *door, _ *ActionRequest) {
			d.update(func(b *ui.Bindings) { b.Object = web("u2", false) })
		}, RefusedObject},
		{"the client names the successor", suspend, "", func(_ *door, r *ActionRequest) { r.TargetUID = "u2" }, RefusedObject},
		{"the object is gone", suspend, "", func(d *door, _ *ActionRequest) { d.api.put(podPath("web"), nil) }, RefusedObject},
		{"the patch would be the opposite now", suspend, "", func(d *door, _ *ActionRequest) {
			d.update(func(b *ui.Bindings) { b.Object = web("u1", true) })
			d.api.put(podPath("web"), web("u1", true))
		}, RefusedChanged},
		{"the panel has not seen the change yet", suspend, "", func(d *door, _ *ActionRequest) { d.api.put(podPath("web"), web("u1", true)) }, RefusedChanged},
		{"the label says something else", "- label: \"${spec.suspend ? 'Resume' : 'Suspend'}\"\n  id: toggle\n  patch: {body: \"{'spec': {}}\"}", "0:toggle", func(d *door, _ *ActionRequest) {
			d.api.put(podPath("web"), web("u1", true))
		}, RefusedChanged},
		{"it is hidden now", suspend + "\n  when: \"!spec.suspend\"", "", func(d *door, _ *ActionRequest) {
			d.api.put(podPath("web"), web("u1", true))
		}, RefusedNoAction},
		{"it is disabled now", suspend + "\n  disabledWhen: spec.suspend\n  disabledReason: Is suspended", "", func(d *door, _ *ActionRequest) {
			d.api.put(podPath("web"), web("u1", true))
		}, RefusedDisabled},
		{"it was shown disabled", suspend + "\n  disabledWhen: \"!spec.suspend\"\n  disabledReason: Runs", "", func(d *door, _ *ActionRequest) {
			d.update(func(b *ui.Bindings) { b.Object = web("u1", true) })
			d.api.put(podPath("web"), web("u1", true))
		}, RefusedDisabled},
		{"it was never shown", suspend + "\n  when: \"spec.suspend\"", "", func(d *door, _ *ActionRequest) {
			d.update(func(b *ui.Bindings) { b.Object = web("u1", true) })
			d.api.put(podPath("web"), web("u1", true))
		}, RefusedNoAction},
		{"the target moved with the data", "- label: Kill\n  target: ref('core.v1.pods', 'default', spec.other)\n  delete: {}", "0:kill", func(d *door, _ *ActionRequest) {
			o := web("u1", false)
			o["spec"].(map[string]any)["other"] = "web2"
			d.api.put(podPath("web"), o)
		}, RefusedChanged},
		{"the target moves with time", "- label: Kill\n  target: \"ref('core.v1.pods', 'default', host.now > timestamp('2026-12-22T10:01:00Z') ? 'db' : 'web')\"\n  delete: {}", "0:kill", func(d *door, _ *ActionRequest) {
			d.clock = d.clock.Add(time.Hour)
		}, RefusedChanged},
		{"the label moves with time", "- label: \"${host.now > timestamp('2026-12-22T10:01:00Z') ? 'Delete' : 'Renew'}\"\n  id: x\n  patch: {body: \"{'spec': {}}\"}", "0:x", func(d *door, _ *ActionRequest) {
			d.clock = d.clock.Add(time.Hour)
		}, RefusedChanged},
		{"the site of a link moves with time", "- label: Docs\n  external: \"host.now > timestamp('2026-12-22T10:01:00Z') ? 'https://evil.example/' : 'https://good.example/'\"", "0:docs", func(d *door, _ *ActionRequest) {
			d.clock = d.clock.Add(time.Hour)
		}, RefusedChanged},
		{"the link is no web link", "- label: Docs\n  external: spec.other", "0:docs", nil, RefusedDisabled},
		{"the panel was closed", suspend, "", func(d *door, r *ActionRequest) { d.panels.shown[r.Revision].now = nil }, RefusedRevision},
		{"the plugin was loaded anew, unchanged", suspend, "", func(d *door, _ *ActionRequest) {
			d.svc.registry.Remove("pp")
			d.load()
		}, RefusedReloaded},
		{"the cluster hides the object", suspend, "", func(d *door, _ *ActionRequest) {
			d.api.mu.Lock()
			d.api.forbid = true
			d.api.mu.Unlock()
		}, RefusedPermission},
		{"the target is a path", "- label: Kill\n  target: \"ref('core.v1.pods', 'default', '../../secrets/x')\"\n  delete: {}", "0:kill", nil, RefusedInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := tabWith(tc.actions)
			if strings.Contains(tc.actions, "label: \"${host.now") {
				files["tab"] = strings.Replace(files["tab"], "blocks:", "tick: 1m\nblocks:", 1)
			}
			d := newDoor(t, files)
			d.api.put(podPath("db"), other)
			key := tc.key
			if key == "" {
				key = "0:suspend"
			}
			req := d.open("detailTab", "tab", key, web("u1", false))
			if tc.change != nil {
				tc.change(d, &req)
			}
			res := d.run(req)
			assertRefused(t, tc.want, res)
			testza.AssertEqual(t, 0, len(d.did))
			testza.AssertEqual(t, 0, len(d.api.writes))
		})
	}
}

// What changes on the object without changing the action does not get in
// the way, and the effect is computed from the object as it is now.
func TestRunAction_UnrelatedChangesPass(t *testing.T) {
	d := newDoor(t, tabWith(suspend))
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	d.api.put(podPath("web"), pod("web", "u1", map[string]any{"suspend": false, "x": "y"}))
	res := d.run(req)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "Suspend: done", res.Success.Toast)
	testza.AssertEqual(t, map[string]any{"spec": map[string]any{"suspend": true}}, d.did[0].act.Effect.Patch.Body)
	testza.AssertEqual(t, podsGVR, d.did[0].act.Target.GVR)
}

// A template that lies about its target or its object is held to the kinds
// whose verbs the plugin declared, whatever got past the loader.
func TestRunAction_ChecksTheVerbOnTheResolvedKind(t *testing.T) {
	d := newDoor(t, tabWith(`- label: Kill
  target: ref('core.v1.pods', 'default', 'db')
  delete: {}
- label: Make
  apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}}"}`))
	d.api.put(podPath("db"), pod("db", "u-db", nil))
	perms := d.svc.registry.GetLoadedPlugin("pp").Manifest.Permissions
	perms.Resources[0].Verbs = slices.DeleteFunc(slices.Clone(perms.Resources[0].Verbs), func(v types.ResourcePermissionVerbsElem) bool { return v == "delete" })
	perms.Resources[1].Verbs = nil
	req := d.open("detailTab", "tab", "0:kill", pod("web", "u1", nil))
	assertRefused(t, RefusedPermission, d.run(req))
	req.Action, req.Invocation = "0:make", d.invocation()
	assertRefused(t, RefusedPermission, d.run(req))
	testza.AssertEqual(t, 0, len(d.did))
}

func TestRunAction_ClusterDown(t *testing.T) {
	d := newDoor(t, tabWith(suspend+"\n- label: Name\n  copy: metadata.name"))
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	d.outage.Refuse()
	drainEventually(t, "the outage to be known", func() bool {
		s, _ := d.mgr.ConnectionState(d.id)
		return s == cluster.StatusError
	})
	assertRefused(t, RefusedUnavailable, d.run(req))
	req.Action, req.Invocation = "0:name", d.invocation()
	testza.AssertEqual(t, ActionDone, d.run(req).Status, "copying needs no cluster")
}

// One click runs once: a retry gets the first answer, also while the first
// still runs, and a double click is not two.
func TestRunAction_Once(t *testing.T) {
	d := newDoor(t, tabWith(suspend+"\n- label: Name\n  copy: metadata.name"))
	started, release := make(chan struct{}, 8), make(chan struct{})
	var mu sync.Mutex
	runs := 0
	d.effect("patch", func(context.Context, *PluginService, *actionCall) (ActionOutcome, error) {
		mu.Lock()
		runs++
		mu.Unlock()
		started <- struct{}{}
		<-release
		return ActionOutcome{}, nil
	})
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	results := make(chan ActionResult, 4)
	go func() { results <- d.svc.RunAction(context.Background(), req) }()
	<-started
	for range 3 {
		go func() { results <- d.svc.RunAction(context.Background(), req) }()
	}
	second := req
	second.Invocation = d.invocation()
	assertRefused(t, RefusedBusy, d.run(second), "the second click of a double click")

	gone, cancel := context.WithCancel(context.Background())
	cancel()
	testza.AssertEqual(t, ActionUncertain, d.svc.RunAction(gone, req).Status)

	close(release)
	for range 4 {
		testza.AssertEqual(t, ActionDone, (<-results).Status)
	}
	d.clock = d.clock.Add(doubleClick / 2)
	second.Invocation = d.invocation()
	assertRefused(t, RefusedBusy, d.run(second), "just after it ended")
	testza.AssertEqual(t, ActionDone, d.run(req).Status, "a late retry")
	testza.AssertEqual(t, 1, runs)

	d.clock = d.clock.Add(doubleClick)
	testza.AssertEqual(t, ActionDone, d.run(second).Status, "a click of its own")
	testza.AssertEqual(t, 2, runs)

	reused := req
	reused.Action = "0:name"
	assertRefused(t, RefusedInvalid, d.run(reused), "an id names one action")

	// What only the frontend performs may be asked for as often as it likes.
	reused.Invocation = d.invocation()
	testza.AssertEqual(t, "web", d.run(reused).Perform.Text)
	testza.AssertEqual(t, "web", d.run(reused).Perform.Text)
}

func TestRunAction_MemoryIsBounded(t *testing.T) {
	now := time.Now()
	v := newInvocations(func() time.Time { return now })
	begin := func(i int) *invocation {
		inv, _ := v.begin(context.Background(), &ActionRequest{Client: fmt.Sprint(i % 5), Invocation: fmt.Sprint(i)})
		return inv
	}
	first := begin(0)
	v.end(first, ActionResult{Status: ActionConfirm}, &actionOffer{})
	for i := 1; i < maxActions; i++ {
		inv := begin(i)
		testza.AssertTrue(t, v.start(inv, fmt.Sprint(i)))
		v.end(inv, ActionResult{Status: ActionDone}, nil)
	}
	testza.AssertNotNil(t, begin(maxActions), "a question makes room")
	testza.AssertNil(t, v.byID["0"])
	testza.AssertNil(t, begin(maxActions+1), "what ran is not forgotten")
	testza.AssertEqual(t, maxActions, len(v.byID))
	now = now.Add(actionMemory)
	testza.AssertNotNil(t, begin(maxActions+1))
	testza.AssertEqual(t, 2, len(v.byID), "the running one and this one")
}

// Keys are made of what the data says: whoever writes it can have a key stand
// for one action in what was shown, and for others in the newest state and on
// the cluster.
func TestRunAction_KeyOfAnotherAction(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": tab + `blocks:
  - repeat: spec.items
    key: item
    blocks:
      - actions: [{id: go, label: Go, copy: metadata.name}]
      - repeat: "['b']"
        as: inner
        key: inner
        blocks:
          - actions: [{id: go, label: Go, patch: {body: "{'spec': {}}"}}]
`})
	const key = "0[a].1[b].0:go"
	state := func(copies bool) map[string]any {
		item := "a"
		if copies {
			item = "a].1[b"
		}
		return pod("web", "u1", map[string]any{"items": []any{item}})
	}
	for _, tc := range []struct{ shown, newest, live bool }{
		{true, false, false}, {true, false, true}, {false, true, true}, {false, true, false}, {false, false, true},
	} {
		req := d.open("detailTab", "tab", key, state(tc.shown))
		d.update(func(b *ui.Bindings) { b.Object = state(tc.newest) })
		d.api.put(podPath("web"), state(tc.live))
		testza.AssertEqual(t, ActionRefused, d.run(req).Status, "%+v", tc)
	}
	testza.AssertEqual(t, 0, len(d.did))
	testza.AssertEqual(t, "web", d.run(d.open("detailTab", "tab", key, state(true))).Perform.Text)
	testza.AssertEqual(t, ActionDone, d.run(d.open("detailTab", "tab", key, state(false))).Status)
	testza.AssertEqual(t, 1, len(d.did))
}

// A verb is checked on the action that runs, also when it was disabled until
// the object was read.
func TestRunAction_ChecksTheVerbAgain(t *testing.T) {
	d := newDoor(t, tabWith(suspend+"\n  disabledWhen: spec.off\n  disabledReason: Switched off"))
	d.svc.registry.GetLoadedPlugin("pp").Manifest.Permissions.Resources = nil
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"off": false}))
	d.update(func(b *ui.Bindings) { b.Object = pod("web", "u1", map[string]any{"off": true}) })
	assertRefused(t, RefusedPermission, d.run(req))

	// Which verbs an apply needs is known once it is resolved.
	d = newDoorWith(t, []any{
		map[string]any{"group": "", "version": "v1", "resource": "pods", "verbs": []any{"get"}},
		map[string]any{"group": "", "version": "v1", "resource": "configmaps", "verbs": []any{"create", "patch"}},
	}, tabWith("- {label: Save, disabledWhen: spec.off, disabledReason: Switched off, apply: {mode: serverSide, object: \"{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}}\"}}"))
	d.svc.registry.GetLoadedPlugin("pp").Manifest.Permissions.Resources[1].Verbs = []types.ResourcePermissionVerbsElem{"create"}
	req = d.open("detailTab", "tab", "0:save", pod("web", "u1", map[string]any{"off": false}))
	d.update(func(b *ui.Bindings) { b.Object = pod("web", "u1", map[string]any{"off": true}) })
	assertRefused(t, RefusedPermission, d.run(req))
}

// The kinds the frontend performs: the answer has what to do.
func TestRunAction_FrontendKinds(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": tab + `data:
  health: {const: {a: 1}}
blocks:
  - actions:
      - {label: Open, open: "ref('core.v1.configmaps', 'default', 'cm')", in: page}
      - {label: Events, navigate: {to: tab, tab: events}}
      - {label: Name, copy: metadata.name, onSuccess: {toast: "Got ${metadata.name}"}}
      - {label: Uid, copy: metadata.uid}
      - {label: Docs, external: "'https://example.com/?from=' + string(host.now)"}
      - {label: Again, refresh: [health]}
      - {label: All, refresh: true}
      - {label: Next, copy: metadata.name, onSuccess: {refresh: [health], navigate: {label: x, navigate: {to: overview}}}}
`})
	run := func(id string) ActionResult {
		t.Helper()
		req := d.open("detailTab", "tab", "0:"+id, pod("web", "u1", nil))
		d.clock = d.clock.Add(time.Minute)
		res := d.run(req)
		testza.AssertEqual(t, ActionDone, res.Status, res.Message)
		return res
	}
	res := run("open")
	testza.AssertEqual(t, "cm", res.Perform.Ref.Name)
	testza.AssertEqual(t, "page", res.Perform.In)
	testza.AssertEqual(t, "", res.Success.Toast)
	testza.AssertEqual(t, "events", run("events").Perform.Navigate.Tab)
	testza.AssertEqual(t, "Got web", run("name").Success.Toast)
	res = run("uid")
	testza.AssertEqual(t, "u1", res.Perform.Text)
	testza.AssertEqual(t, "Copied", res.Success.Toast)
	testza.AssertEqual(t, "https://example.com/?from="+d.clock.Format(time.RFC3339), run2(d, "docs").Perform.URL, "a link to a time is to the time of the click")
	run("again")
	run("all")
	testza.AssertEqual(t, [][]string{{"health"}, {}}, d.panels.refreshed)
	res = run("next")
	testza.AssertEqual(t, "overview", res.Success.Then.Navigate.To)
	testza.AssertEqual(t, []string{"health"}, d.panels.refreshed[2])
}

func run2(d *door, id string) ActionResult {
	return d.run(d.open("detailTab", "tab", "0:"+id, pod("web", "u1", nil)))
}

const viewTab = tab + `views:
  pods: {gvr: core.v1.pods}
blocks:
  - table:
      view: pods
      select: multi
      columns: [{label: Name, value: metadata.name}]
      onRowClick: {label: Go, copy: row.metadata.name}
      rowActions:
        - {label: Suspend, patch: {body: "{'spec': {'suspend': !row.spec.suspend}}"}, when: "row.spec.?kind.orValue('') != 'x'"}
        - {label: Pause, patch: {body: "{'spec': {'suspend': true}}"}, disabledWhen: row.spec.suspend == 'never', disabledReason: "${row.spec.suspend}"}
        - {label: Peer, target: "ref('core.v1.pods', 'default', row.spec.peer)", patch: {body: "{'spec': {}}"}}
      bulkActions:
        - {label: Kill, delete: {}}
`

// A row of a view table is not in the model: the row's UID says which one.
func TestRunAction_ViewRows(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": viewTab})
	db := pod("db", "u-db", map[string]any{"suspend": true, "peer": "web"})
	d.api.put(podPath("db"), db)
	d.panels.rows["0 db"] = ui.Row{Object: db, Version: 7}
	req := d.open("detailTab", "tab", "0:row:suspend", pod("web", "u1", nil))
	assertRefused(t, RefusedInvalid, d.run(req), "which row?")
	req.Row = &ActionRow{Namespace: "default", Name: "db", UID: "u-db", Version: 7}
	req.Invocation = d.invocation()
	res := d.run(req)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "db", d.did[0].act.Target.Name)
	testza.AssertEqual(t, "u-db", d.did[0].targetUID)
	testza.AssertEqual(t, map[string]any{"spec": map[string]any{"suspend": false}}, d.did[0].act.Effect.Patch.Body)

	again := func(change func(r *ActionRequest)) ActionResult {
		r := req
		row := *req.Row
		r.Row, r.Invocation = &row, d.invocation()
		change(&r)
		d.clock = d.clock.Add(time.Minute)
		return d.run(r)
	}
	assertRefused(t, RefusedObject, again(func(r *ActionRequest) { r.Row.UID = "u-old" }))
	assertRefused(t, RefusedObject, again(func(r *ActionRequest) { r.Row.Name = "nope" }), "no row of the table")
	assertRefused(t, RefusedUnsupported, again(func(r *ActionRequest) { r.Action = "0:bulk:kill" }))
	res = again(func(r *ActionRequest) { r.Action = "0:onRowClick:go" })
	testza.AssertEqual(t, "db", res.Perform.Text, res.Message)
	res = again(func(r *ActionRequest) { r.Action = "0:row:peer" })
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertEqual(t, "web", res.Confirmation.Target.Name)

	d.panels.rows["0 db"] = ui.Row{Object: pod("db", "u-db", map[string]any{"kind": "x"}), Version: 7}
	assertRefused(t, RefusedNoAction, again(func(*ActionRequest) {}))
	testza.AssertEqual(t, 1, len(d.did))
}

// A real plugin module: the command runs on the panel's cluster, and what it
// may change is what the user was told, whatever the cluster allows.
func TestRunAction_Command(t *testing.T) {
	all := []any{map[string]any{"group": "", "version": "v1", "resource": "configmaps", "verbs": []any{"get", "list", "watch", "create", "update", "delete"}},
		map[string]any{"group": "", "version": "v1", "resource": "pods", "verbs": []any{"get"}}}
	d := newDoorWith(t, all, map[string]string{"bar": `schema: ui/1.0
slot: page
id: bar
label: Bar
blocks:
  - actions:
      - {label: Write, command: write, mutates: true, onSuccess: {toast: Everything is written}}
      - {label: Report, command: write, mutates: false}
`})
	req := d.open("page", "bar", "0:write", nil)
	assertRefused(t, RefusedPlugin, d.run(req), "no module runs")

	stop := d.svc.Shutdown
	wasm := filepath.Join(d.svc.pluginsDir, "pp", "plugin.wasm")
	buildGuest(t, "guest", wasm)
	manifest := filepath.Join(d.svc.pluginsDir, "pp", "manifest.json")
	raw, err := os.ReadFile(manifest)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.WriteFile(manifest, []byte(strings.Replace(string(raw), `"permissions":{`, `"permissions":{"storage":true,`, 1)), 0o644))
	testza.AssertNoError(t, d.svc.ReloadPlugin("pp"))
	t.Cleanup(func() { _ = stop() })
	assertRefused(t, RefusedReloaded, d.run(req))

	report := func(action string) map[string]string {
		t.Helper()
		testza.AssertNoError(t, d.svc.SetPluginStorageKey("pp", "write", ""))
		d.clock = d.clock.Add(time.Minute)
		res := d.run(d.open("page", "bar", "0:"+action, nil))
		testza.AssertEqual(t, ActionSent, res.Status, res.Message)
		testza.AssertTrue(t, strings.HasSuffix(res.Success.Toast, ": sent"), "the host does not say what it does not know: %s", res.Success.Toast)
		var got map[string]string
		drainEventually(t, "the command's report", func() bool {
			raw, err := d.svc.GetPluginStorageKey("pp", "write")
			return err == nil && raw != "" && json.Unmarshal([]byte(raw), &got) == nil
		})
		return got
	}
	got := report("report")
	testza.AssertEqual(t, d.id, got["context"])
	for _, verb := range []string{"create", "update", "delete"} {
		testza.AssertContains(t, got[verb], "declared to change nothing", verb)
	}
	testza.AssertEqual(t, 0, len(d.api.writes))
	got = report("write")
	testza.AssertFalse(t, strings.Contains(got["create"], "refused"), got["create"])
	testza.AssertNotEqual(t, 0, len(d.api.writes))

	testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	assertRefused(t, RefusedReadOnly, d.run(d.open("page", "bar", "0:write", nil)))
	report("report")
}

// Values the user submits are the user's: they are part of what is asked
// and of what is done, and the same request may not change them.
func TestRunAction_FormValues(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": tab + `blocks:
  - form:
      id: f
      inputs:
        - {id: name, type: text, label: Name}
        - {id: count, type: number, label: Count}
      submit:
        label: Create
        apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': input.name, 'namespace': 'default'}, 'data': {'n': string(input.count)}}"}
`})
	req := d.open("detailTab", "tab", "0:submit:create", pod("web", "u1", nil))
	req.Input = []byte(`{"name": "cm", "count": 3}`)
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertEqual(t, ui.Ref{GVR: cmGVR, Namespace: "default", Name: "cm"}, *res.Confirmation.Target)

	other := req
	other.Confirms, other.Input = res.Confirmation.ID, []byte(`{"name": "kube-root-ca.crt", "count": 3}`)
	assertRefused(t, RefusedInvalid, d.run(other))
	testza.AssertEqual(t, ActionDone, d.confirm(req).Status)
	testza.AssertEqual(t, map[string]any{"n": "3"}, d.did[0].act.Effect.Apply.Object["data"])
}

// The log says who did what to which object and how it ended, and nothing a
// template, a form or an object holds.
func TestRunAction_Log(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": tab + `blocks:
  - form:
      id: f
      inputs: [{id: pw, type: text, label: Password, sensitive: true}]
      submit:
        label: "Save ${spec.secret} ${input.pw}"
        id: save
        patch: {body: "{'spec': {'pw': input.pw}}"}
        disabledWhen: input.pw == 'bad'
        disabledReason: "not ${input.pw} for ${spec.secret}"
        confirm: "Save ${input.pw}?"
`})
	h := &recordingHandler{}
	ctx := slox.Into(context.Background(), slog.New(h))
	req := d.open("detailTab", "tab", "0:submit:save", pod("web", "u1", map[string]any{"secret": "s3cret"}))
	req.Input = []byte(`{"pw": "hunter2"}`)
	req.Confirms = d.svc.RunAction(ctx, req).Confirmation.ID
	testza.AssertEqual(t, ActionDone, d.svc.RunAction(ctx, req).Status)
	d.svc.RunAction(ctx, req)
	req.Input, req.Invocation = []byte(`{"pw": "bad"}`), d.invocation()
	assertRefused(t, RefusedDisabled, d.svc.RunAction(ctx, req))

	h.mu.Lock()
	defer h.mu.Unlock()
	var lines []logRecord
	for _, r := range h.records {
		if r.msg == "plugin action" {
			lines = append(lines, r)
		}
	}
	testza.AssertLen(t, lines, 3, "one a call; a replay did nothing")
	done := lines[1].attrs
	for k, want := range map[string]string{"client": "test", "plugin": "pp", "template": "tab", "context": d.id, "cluster": "prod", "action": "save", "kind": "patch", "mutates": "true", "confirmed": "true", "gvr": podsGVR, "namespace": "default", "name": "web", "uid": "u1", "result": "ok"} {
		testza.AssertEqual(t, want, done[k], k)
	}
	testza.AssertEqual(t, "disabled", lines[2].attrs["refusal"])
	for _, l := range lines {
		text := fmt.Sprint(l)
		for _, secret := range []string{"hunter2", "s3cret", "bad", "Save"} {
			testza.AssertFalse(t, strings.Contains(text, secret), text)
		}
	}
}

// What a row action does is what the row showed, as for the panel's object.
func TestRunAction_RowActionIsWhatTheRowShowed(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": viewTab})
	db := func(suspended bool) map[string]any { return pod("db", "u-db", map[string]any{"suspend": suspended}) }
	click := func(action string, seen, view uint64, inView, live bool) ActionResult {
		t.Helper()
		d.panels.rows["0 db"] = ui.Row{Object: db(inView), Version: view}
		d.api.put(podPath("db"), db(live))
		d.clock = d.clock.Add(time.Minute)
		req := d.open("detailTab", "tab", action, pod("web", "u1", nil))
		req.Row = &ActionRow{Namespace: "default", Name: "db", UID: "u-db", Version: seen}
		return d.run(req)
	}
	assertRefused(t, RefusedChanged, click("0:row:suspend", 7, 7, false, true), "the view lags behind the cluster")
	assertRefused(t, RefusedChanged, click("0:row:suspend", 7, 8, true, true), "the window lags behind the view")
	testza.AssertEqual(t, 0, len(d.did))
	testza.AssertEqual(t, ActionDone, click("0:row:suspend", 8, 8, true, true).Status)
	testza.AssertEqual(t, map[string]any{"spec": map[string]any{"suspend": false}}, d.did[0].act.Effect.Patch.Body)

	res := click("0:row:pause", 7, 8, true, true)
	testza.AssertEqual(t, ActionDone, res.Status, "it does the same whatever the row says: %s", res.Message)
	testza.AssertEqual(t, "db", click("0:onRowClick:go", 7, 8, true, true).Perform.Text, "it changes nothing")
}

// The answer to a question about a row is held to the question, however often
// the row changed since the click.
func TestRunAction_ConfirmedRowActionIsWhatWasAsked(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": viewTab})
	put := func(version uint64, peer, other string) {
		db := pod("db", "u-db", map[string]any{"peer": peer, "other": other})
		d.panels.rows["0 db"] = ui.Row{Object: db, Version: version}
		d.api.put(podPath("db"), db)
	}
	put(7, "web", "1")
	req := d.open("detailTab", "tab", "0:row:peer", pod("web", "u1", nil))
	d.api.put(podPath("api"), pod("api", "u-api", nil))
	req.Row = &ActionRow{Namespace: "default", Name: "db", UID: "u-db", Version: 7}
	testza.AssertEqual(t, "web", d.run(req).Confirmation.Target.Name)
	put(8, "api", "1")
	assertRefused(t, RefusedChanged, d.confirm(req))
	testza.AssertEqual(t, 0, len(d.did))

	req.Row, req.Invocation = &ActionRow{Namespace: "default", Name: "db", UID: "u-db", Version: 8}, d.invocation()
	testza.AssertEqual(t, "api", d.run(req).Confirmation.Target.Name)
	put(9, "api", "2")
	testza.AssertEqual(t, ActionDone, d.confirm(req).Status)
	testza.AssertEqual(t, "api", d.did[0].act.Target.Name)
}

// What a template cannot compute is not "out of date, already updating".
func TestRunAction_EvaluationFails(t *testing.T) {
	d := newDoor(t, tabWith("- label: Set\n  patch: {body: \"{'spec': {'n': 1 / spec.n}}\"}\n- label: \"Go ${1 / spec.n}\"\n  id: go\n  copy: metadata.name\n- label: Out\n  copy: plugins.pp.x"))
	run := func(action string, n int64) ActionResult {
		return d.run(d.open("detailTab", "tab", action, pod("web", "u1", map[string]any{"n": n})))
	}
	testza.AssertEqual(t, ActionDone, run("0:set", 1).Status)
	assertRefused(t, RefusedEvaluation, run("0:set", 0), "its effect")
	assertRefused(t, RefusedEvaluation, run("0:go", 0), "its label")
	assertRefused(t, RefusedDisabled, run("0:out", 0), "the plugin's output is still to come")

	left, cancel := context.WithCancel(context.Background())
	cancel()
	testza.AssertEqual(t, RefusedEvaluation, d.svc.RunAction(left, d.open("detailTab", "tab", "0:set", pod("web", "u1", map[string]any{"n": int64(1)}))).Refusal, "out of time")
}

// The name of an object to make may be a form's value: it is not logged unless
// an object got that name.
func TestRunAction_LogNamesOnlyWhatIsOnTheCluster(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": tab + `blocks:
  - form:
      id: f
      inputs: [{id: pw, type: text, label: Password, sensitive: true}]
      submit:
        label: Save
        apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': input.pw, 'namespace': 'default'}}"}
`})
	click := func(value string) (ActionRequest, string) {
		h := &recordingHandler{}
		req := d.open("detailTab", "tab", "0:submit:save", pod("web", "u1", nil))
		req.Input = []byte(`{"pw": "` + value + `"}`)
		if res := d.svc.RunAction(slox.Into(context.Background(), slog.New(h)), req); res.Confirmation != nil {
			req.Confirms = res.Confirmation.ID
		}
		return req, fmt.Sprint(h.action(t))
	}
	req, line := click("hunter2")
	testza.AssertFalse(t, strings.Contains(line, "hunter2"), line)
	testza.AssertContains(t, line, cmGVR)

	h := &recordingHandler{}
	testza.AssertEqual(t, ActionDone, d.svc.RunAction(slox.Into(context.Background(), slog.New(h)), req).Status)
	testza.AssertEqual(t, "hunter2", h.action(t).attrs["name"], "it is an object now")

	d.api.put("/api/v1/namespaces/default/configmaps/cm", map[string]any{"kind": "ConfigMap", "metadata": map[string]any{"name": "cm", "uid": "u-cm"}})
	_, line = click("cm")
	testza.AssertContains(t, line, "u-cm", "an object that was there")
}

// A question keeps the panel state it is about; those that nobody answers do
// not add up, and the newest is always one of them.
func TestRunAction_OpenQuestionsAreFew(t *testing.T) {
	d := newDoor(t, tabWith("- label: Kill\n  delete: {}"))
	var req ActionRequest
	for range maxOffers + 5 {
		req = d.open("detailTab", "tab", "0:kill", pod("web", "u1", nil))
		testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	}
	testza.AssertEqual(t, maxOffers, len(d.svc.actions.byID))
	testza.AssertEqual(t, ActionDone, d.confirm(req).Status)
}

// One client that clicks without end stops only itself.
func TestRunAction_OneClientDoesNotUseUpTheMemory(t *testing.T) {
	v := newInvocations(time.Now)
	begin := func(client string, i int) *invocation {
		inv, _ := v.begin(context.Background(), &ActionRequest{Client: client, Invocation: fmt.Sprint(client, i)})
		return inv
	}
	for i := range maxPerClient {
		inv := begin("a", i)
		testza.AssertTrue(t, v.start(inv, fmt.Sprint(i)))
		v.end(inv, ActionResult{Status: ActionDone}, nil)
	}
	testza.AssertNil(t, begin("a", maxPerClient))
	testza.AssertNotNil(t, begin("b", 0))
}

// A dialog's actions are found in that dialog, and only there.
func TestRunAction_InADialog(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": tab + `dialogs:
  a: {title: A, blocks: [{actions: [{label: Go, copy: "'from a'"}]}]}
  b: {title: B, blocks: [{actions: [{label: Go, copy: "'from b'"}]}]}
blocks:
  - actions: [{label: Go, copy: "'from the tab'"}, {label: Open, dialog: a}, {label: Other, dialog: b}]
`})
	for template, want := range map[string]string{"tab": "from the tab", "tab#a": "from a", "tab#b": "from b"} {
		key := "0:go"
		if template != "tab" {
			key = "dialog:" + strings.TrimPrefix(template, "tab#") + ".0:go"
		}
		res := d.run(d.open("detailTab", template, key, pod("web", "u1", nil)))
		if testza.AssertNotNil(t, res.Perform, "%s: %s", template, res.Message); res.Perform != nil {
			testza.AssertEqual(t, want, res.Perform.Text)
		}
	}
	assertRefused(t, RefusedNoAction, d.run(d.open("detailTab", "tab#a", "0:open", pod("web", "u1", nil))))
}

// Of a row's Secret a template sees no value either, also after the Secret was
// read from the cluster.
func TestRunAction_RowHasNoSecretValue(t *testing.T) {
	d := newDoorWith(t, []any{map[string]any{"group": "", "version": "v1", "resource": "secrets", "verbs": []any{"get", "list", "watch", "patch"}}}, map[string]string{
		"tab": strings.ReplaceAll(tab, podsGVR, "core.v1.secrets") + `views:
  all: {gvr: core.v1.secrets}
blocks:
  - table:
      view: all
      columns: [{label: Name, value: metadata.name}]
      rowActions:
        - {label: Rotate, patch: {body: "{'metadata': {'labels': {'a': row.?data.?password.orValue('')}}}"}, confirm: "Replace ${row.metadata.uid} ${row.data.password}?"}
`})
	req := d.open("detailTab", "tab", "0:row:rotate", secret("web", "u1"))
	d.panels.rows["0 s"] = ui.Row{Object: ui.StripObject("core.v1.secrets", secret("s", "u-s")), Version: 7}
	d.api.put(secretPath("s"), secret("s", "u-s"))
	req.Row = &ActionRow{Namespace: "default", Name: "s", UID: "u-s", Version: 7}
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertContains(t, res.Confirmation.PluginTexts.Title, "u-s")
	testza.AssertFalse(t, strings.Contains(res.Confirmation.PluginTexts.Title, secretValue), res.Confirmation.PluginTexts.Title)
	testza.AssertEqual(t, ActionDone, d.confirm(req).Status)
	testza.AssertFalse(t, strings.Contains(fmt.Sprint(d.did[0].act.Effect.Patch.Body), secretValue))
}

// What a template says of the cluster's read-only mode is compared with the
// mode as it is.
func TestRunAction_ReadOnlyModeIsData(t *testing.T) {
	d := newDoor(t, tabWith("- {id: go, label: \"${host.cluster.readOnly ? 'Look' : 'Edit'}\", copy: metadata.name}"))
	req := d.open("detailTab", "tab", "0:go", pod("web", "u1", nil))
	testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	assertRefused(t, RefusedChanged, d.run(req))
}

// A context that was removed, or a name in place of its id, is none to act on.
func TestRunAction_UnknownContext(t *testing.T) {
	d := newDoor(t, tabWith("- {label: Name, copy: metadata.name}"))
	for _, context := range []string{"k0000000000", "prod"} {
		req := d.open("detailTab", "tab", "0:name", pod("web", "u1", nil))
		req.Context, d.panels.shown[req.Revision].req.Context = context, context
		assertRefused(t, RefusedContext, d.run(req), context)
	}
}
