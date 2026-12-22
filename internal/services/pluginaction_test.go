package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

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
	writes  []string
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
	if r.Method != http.MethodGet && !strings.Contains(r.URL.Path, "authorization.k8s.io/v1/self") {
		a.writes = append(a.writes, r.Method+" "+r.URL.Path)
	}
	obj, ok := a.objects[r.URL.Path]
	switch {
	case r.URL.Path == "/version":
		reply(200, map[string]any{"gitVersion": "v1.35.0"})
	case ok && a.forbid:
		reply(403, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "Forbidden", "code": 403})
	case ok:
		reply(200, obj)
	default:
		reply(404, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "NotFound", "code": 404})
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
	d := &door{t: t, svc: svc, cfg: cfg, clock: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC), panels: &fakePanels{shown: map[uint64]*fakePanel{}, rows: map[string]ui.Row{}}}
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
	old := actionEffects[kind]
	d.t.Cleanup(func() { actionEffects[kind] = old })
	e := old
	e.run = func(_ context.Context, _ *PluginService, c *actionCall) (ActionOutcome, error) {
		d.did = append(d.did, c)
		return ActionOutcome{}, nil
	}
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
		f.req.Target = &realtime.PanelTarget{GVR: podsGVR, Namespace: meta(obj, "namespace"), Name: meta(obj, "name")}
		d.api.put(podPath(meta(obj, "name")), obj)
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
	return d.svc.RunAction(context.Background(), req)
}

// confirm answers the question a request led to.
func (d *door) confirm(req ActionRequest) ActionResult {
	d.t.Helper()
	req.Confirmed = true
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
		testza.AssertLen(t, d.did, 0)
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
	testza.AssertLen(t, d.did, 0, "nothing runs before the user confirmed")
	res = d.confirm(bad)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertLen(t, d.did, 1)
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
		"row, none":     func(r *ActionRequest) { r.Row = &ActionRow{Name: "x", UID: "y"} },
		"row path":      func(r *ActionRequest) { r.Row = &ActionRow{Name: "../x", UID: "y"} },
		"other panel":   func(r *ActionRequest) { r.Context = "k0000000000" },
	} {
		req := good
		req.Invocation = d.invocation()
		change(&req)
		assertRefused(t, RefusedInvalid, d.run(req), name)
	}
	testza.AssertLen(t, d.did, 0)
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
			testza.AssertLen(t, d.did, 0)
			testza.AssertLen(t, d.api.writes, 0)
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
	testza.AssertLen(t, d.did, 0)
}

// An action on another object than the panel's always asks, with the
// host's words for the object, and the object asked about is the one changed.
func TestRunAction_AnotherObjectIsConfirmed(t *testing.T) {
	d := newDoor(t, tabWith(`- label: Refresh
  target: "{'gvr': 'core.v1.pods', 'namespace': 'default', 'name': spec.other, 'text': 'web'}"
  patch: {body: "{'spec': {}}"}`))
	d.api.put(podPath("db"), pod("db", "u-db", nil))
	req := d.open("detailTab", "tab", "0:refresh", pod("web", "u1", map[string]any{"other": "db"}))
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertEqual(t, "Pod tools", res.Confirmation.Plugin)
	testza.AssertEqual(t, "prod", res.Confirmation.Cluster)
	testza.AssertEqual(t, ui.Ref{GVR: podsGVR, Namespace: "default", Name: "db"}, *res.Confirmation.Target)

	d.api.put(podPath("db"), pod("db", "u-db2", nil))
	assertRefused(t, RefusedChanged, d.confirm(req), "another db by then")
	testza.AssertLen(t, d.did, 0)

	req.Invocation = d.invocation()
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	testza.AssertEqual(t, ActionDone, d.confirm(req).Status)
	testza.AssertEqual(t, "u-db2", d.did[0].targetUID)
}

func TestRunAction_Confirmation(t *testing.T) {
	d := newDoor(t, tabWith(`- label: Scale
  patch: {body: "{'spec': {'at': string(host.now), 'n': spec.n}}"}
  confirm: {title: "Scale to ${spec.n}?", typeToConfirm: metadata.name}
- label: Kill
  delete: {}`))
	req := d.open("detailTab", "tab", "0:scale", pod("web", "u1", map[string]any{"n": int64(1)}))

	early := req
	early.Confirmed, early.Typed = true, "web"
	res := d.run(early)
	testza.AssertEqual(t, ActionConfirm, res.Status, "a confirmation nobody asked for only asks")
	testza.AssertEqual(t, "Scale to 1?", res.Confirmation.Title)
	testza.AssertEqual(t, "web", res.Confirmation.TypeToConfirm)
	testza.AssertEqual(t, res, d.run(req), "asking twice gives the same question")

	wrong := req
	wrong.Confirmed, wrong.Typed = true, "wbe"
	res = d.run(wrong)
	assertRefused(t, RefusedTyped, res)
	testza.AssertNotNil(t, res.Confirmation, "the question stands")
	testza.AssertLen(t, d.did, 0)

	// The user took a while, and the panel has forgotten what it showed. What
	// happens is what the question was about, at
	// the time it was asked.
	d.clock = d.clock.Add(5 * time.Minute)
	right := req
	right.Confirmed, right.Typed = true, "web"
	f := d.panels.shown[req.Revision]
	delete(d.panels.shown, req.Revision)
	testza.AssertEqual(t, ActionDone, d.run(right).Status)
	d.panels.shown[req.Revision] = f
	testza.AssertEqual(t, map[string]any{"spec": map[string]any{"at": "2026-12-22T10:00:00Z", "n": int64(1)}}, d.did[0].act.Effect.Patch.Body)

	// Too long: the question is asked again.
	req.Invocation = d.invocation()
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	d.clock = d.clock.Add(time.Hour)
	right.Invocation = req.Invocation
	testza.AssertEqual(t, ActionConfirm, d.run(right).Status)

	// The object changed while the question stood.
	d.panels.shown[req.Revision].now = &ui.Bindings{Object: pod("web", "u1", map[string]any{"n": int64(5)}), Host: ui.Host{ClusterID: d.id}}
	d.api.put(podPath("web"), pod("web", "u1", map[string]any{"n": int64(5)}))
	assertRefused(t, RefusedChanged, d.run(right))

	// delete asks without being told to.
	req = d.open("detailTab", "tab", "0:kill", pod("web", "u1", nil))
	res = d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status)
	testza.AssertTrue(t, res.Confirmation.Danger)
	testza.AssertLen(t, d.did, 1)
}

// What the model said asks first does so, also when the text is gone by now.
func TestRunAction_AsksWhatItSaid(t *testing.T) {
	d := newDoor(t, tabWith(`- label: Touch
  patch: {body: "{'spec': {}}"}
  confirm: "${spec.critical ? 'This is critical' : ''}"`))
	req := d.open("detailTab", "tab", "0:touch", pod("web", "u1", map[string]any{"critical": true}))
	d.api.put(podPath("web"), pod("web", "u1", map[string]any{"critical": false}))
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertEqual(t, "Touch?", res.Confirmation.Title)
	testza.AssertEqual(t, ActionDone, d.confirm(req).Status)
}

// An object named after the time is the one the question names.
func TestRunAction_ApplyNamedAfterTheTime(t *testing.T) {
	d := newDoor(t, tabWith(`- label: Snapshot
  apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'snap-' + string(int(host.now)), 'namespace': 'default'}}"}`))
	req := d.open("detailTab", "tab", "0:snapshot", pod("web", "u1", nil))
	d.clock = d.clock.Add(time.Minute)
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	name := res.Confirmation.Target.Name
	d.clock = d.clock.Add(time.Minute)
	testza.AssertEqual(t, ActionDone, d.confirm(req).Status)
	testza.AssertEqual(t, name, d.did[0].act.Target.Name)
	testza.AssertEqual(t, fmt.Sprintf("snap-%d", d.clock.Add(-time.Minute).Unix()), name)
}

// The caller leaving in the middle of a write tells nothing about it.
func TestRunAction_CallerLeaves(t *testing.T) {
	d := newDoor(t, tabWith(suspend))
	ctx, cancel := context.WithCancel(context.Background())
	e := actionEffects["patch"]
	e.run = func(ctx context.Context, _ *PluginService, _ *actionCall) (ActionOutcome, error) {
		cancel()
		<-ctx.Done()
		return ActionOutcome{}, ctx.Err()
	}
	actionEffects["patch"] = e
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	testza.AssertEqual(t, ActionUncertain, d.svc.RunAction(ctx, req).Status)
	testza.AssertEqual(t, ActionUncertain, d.run(req).Status, "and it is not run again")

	left, leave := context.WithCancel(context.Background())
	leave()
	req.Invocation = d.invocation()
	testza.AssertEqual(t, ActionRefused, d.svc.RunAction(left, req).Status, "before anything was sent")
}

// Read-only mode turned on between the question and the answer.
func TestRunAction_ReadOnlyWhileAsking(t *testing.T) {
	d := newDoor(t, tabWith(suspend+"\n  confirm: Sure?"))
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	res := d.confirm(req)
	assertRefused(t, RefusedReadOnly, res)
	testza.AssertEqual(t, `patching an object refused: cluster "prod" is read-only`, res.Message)
	testza.AssertLen(t, d.did, 0)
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

// A write whose answer was lost is not a failure, and is not sent again.
func TestRunAction_LostAnswer(t *testing.T) {
	d := newDoor(t, tabWith(suspend))
	runs := 0
	e := actionEffects["patch"]
	e.run = func(context.Context, *PluginService, *actionCall) (ActionOutcome, error) {
		runs++
		return ActionOutcome{}, &cluster.UncertainWriteError{Action: e.what, Sent: true, Err: errors.New("connection lost")}
	}
	actionEffects["patch"] = e
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	res := d.run(req)
	testza.AssertEqual(t, ActionUncertain, res.Status)
	testza.AssertEqual(t, "connection lost; patching an object was already sent and may still take effect", res.Message)
	testza.AssertEqual(t, res, d.run(req))
	testza.AssertEqual(t, 1, runs)
}

// One click runs once: a retry gets the first answer, also while the first
// still runs, and a double click is not two.
func TestRunAction_Once(t *testing.T) {
	d := newDoor(t, tabWith(suspend+"\n- label: Name\n  copy: metadata.name"))
	started, release := make(chan struct{}, 8), make(chan struct{})
	var mu sync.Mutex
	runs := 0
	e := actionEffects["patch"]
	e.run = func(context.Context, *PluginService, *actionCall) (ActionOutcome, error) {
		mu.Lock()
		runs++
		mu.Unlock()
		started <- struct{}{}
		<-release
		return ActionOutcome{}, nil
	}
	actionEffects["patch"] = e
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
		inv, _ := v.begin(context.Background(), &ActionRequest{Invocation: fmt.Sprint(i)})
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
	testza.AssertLen(t, d.did, 0)
	testza.AssertEqual(t, "web", d.run(d.open("detailTab", "tab", key, state(true))).Perform.Text)
	testza.AssertEqual(t, ActionDone, d.run(d.open("detailTab", "tab", key, state(false))).Status)
	testza.AssertLen(t, d.did, 1)
}

// A verb is checked on the action that runs, also when it was disabled until
// the object was read.
func TestRunAction_ChecksTheVerbAgain(t *testing.T) {
	d := newDoor(t, tabWith(suspend+"\n  disabledWhen: spec.off\n  disabledReason: Switched off"))
	d.svc.registry.GetLoadedPlugin("pp").Manifest.Permissions.Resources = nil
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"off": false}))
	d.update(func(b *ui.Bindings) { b.Object = pod("web", "u1", map[string]any{"off": true}) })
	assertRefused(t, RefusedPermission, d.run(req))
}

// A panic in an effect does not leave the click to run again.
func TestRunAction_PanicIsUncertain(t *testing.T) {
	d := newDoor(t, tabWith(suspend+"\n  confirm: \"Sure?\""))
	e := actionEffects["patch"]
	e.run = func(context.Context, *PluginService, *actionCall) (ActionOutcome, error) { panic("boom") }
	actionEffects["patch"] = e
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	testza.AssertPanics(t, func() { d.confirm(req) })
	testza.AssertEqual(t, ActionUncertain, d.confirm(req).Status)
	testza.AssertEqual(t, ActionUncertain, d.run(req).Status)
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

// Every kind a template can offer has its place in the table, and those
// klados cannot do yet say so instead of doing something else.
func TestRunAction_EveryKindIsDecided(t *testing.T) {
	kinds := ui.ActionKinds()
	slices.Sort(kinds)
	testza.AssertEqual(t, kinds, slices.Sorted(maps.Keys(actionEffects)))

	d := newDoor(t, map[string]string{"tab": tab + `dialogs:
  d: {title: D, blocks: [{text: hi}]}
blocks:
  - actions:
      - {label: Dialog, dialog: d}
      - {label: Yaml, openPanel: yaml}
      - {label: Save, download: {content: metadata.name, filename: x.txt}}
      - {label: Args, command: c, mutates: false, args: {a: metadata.name}}
      - {label: Object, command: c, mutates: true, confirm: "Sure?"}
`})
	for _, id := range []string{"dialog", "yaml", "save", "args", "object"} {
		assertRefused(t, RefusedUnsupported, run2(d, id), id)
	}
	for _, kind := range []string{"patch", "delete", "apply"} {
		testza.AssertTrue(t, actionEffects[kind].changes(nil), kind)
	}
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
        - {label: Peer, target: "ref('core.v1.pods', 'default', row.spec.peer)", patch: {body: "{'spec': {}}"}}
      bulkActions:
        - {label: Kill, delete: {}}
`

// A row of a view table is not in the model: the row's UID says which one.
func TestRunAction_ViewRows(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": viewTab})
	db := pod("db", "u-db", map[string]any{"suspend": true, "peer": "web"})
	d.api.put(podPath("db"), db)
	d.panels.rows["0 db"] = ui.Row{Object: db}
	req := d.open("detailTab", "tab", "0:row:suspend", pod("web", "u1", nil))
	assertRefused(t, RefusedInvalid, d.run(req), "which row?")
	req.Row = &ActionRow{Namespace: "default", Name: "db", UID: "u-db"}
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

	d.panels.rows["0 db"] = ui.Row{Object: pod("db", "u-db", map[string]any{"kind": "x"})}
	assertRefused(t, RefusedNoAction, again(func(*ActionRequest) {}))
	testza.AssertLen(t, d.did, 1)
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
	testza.AssertLen(t, d.api.writes, 0)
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
	other.Confirmed, other.Input = true, []byte(`{"name": "kube-root-ca.crt", "count": 3}`)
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
	testza.AssertEqual(t, ActionConfirm, d.svc.RunAction(ctx, req).Status)
	req.Confirmed = true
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
