package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/builtin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
)

// helmTab is the page of the release web in ns-000 of a fake cluster.
type helmTab struct {
	*door
	cluster *synthetic.Cluster
	uid     string
}

const (
	helmPath  = "/api/v1/namespaces/ns-000/"
	helmFirst = `---
apiVersion: v1
kind: ConfigMap
metadata: {name: web}
data: {tier: back}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: old}
`
	helmSecond = `---
apiVersion: v1
kind: ConfigMap
metadata: {name: web}
data: {tier: front}
---
apiVersion: v1
kind: Secret
metadata: {name: web}
stringData: {password: hunter2}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: data, annotations: {helm.sh/resource-policy: keep}}
`
)

func newHelmTab(t *testing.T) *helmTab {
	t.Helper()
	svc, cfg := newTestPluginService(t)
	d := &door{t: t, svc: svc, cfg: cfg, asked: map[string]string{}, panels: &fakePanels{shown: map[uint64]*fakePanel{}}}
	tab := &helmTab{door: d, cluster: synthetic.New(synthetic.Config{Namespaces: 1, Count: map[string]int{synthetic.GVRConfigMaps: 1, synthetic.GVRSecrets: 1, synthetic.GVRPods: 1}})}
	d.outage = clustertest.Serve(t, tab.cluster.Handler())
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": d.outage.URL()}))
	d.mgr = cluster.NewManager(func(string, any) {}, cfg, context.Background())
	testza.AssertNoError(t, d.mgr.LoadKubeconfigs(nil))
	svc.appService.clusterMgr = d.mgr
	d.id = string(d.mgr.ListContexts()[0].ID)

	tab.release(1, common.StatusSuperseded, helmFirst, map[string]any{"tier": "back"})
	tab.release(2, common.StatusDeployed, helmSecond, map[string]any{"tier": "front", "password": "hunter2"})
	tab.post("configmaps", map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "web", "namespace": "ns-000"}, "data": map[string]any{"tier": "front"}})
	tab.post("configmaps", map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "data", "namespace": "ns-000", "annotations": map[string]any{"helm.sh/resource-policy": "keep"}}})

	testza.AssertNoError(t, d.mgr.Connect(context.Background(), d.id))
	t.Cleanup(func() { _ = d.mgr.DisconnectAll() })
	svc.resourceSvc.engine = resource.NewResourceEngine(d.mgr, resource.NewEnricherRegistry())
	svc.SetActionPanels(d.panels)
	h := NewHelmService(svc.appService, svc.resourceSvc)
	testza.AssertNoError(t, h.Startup(context.Background()))
	svc.SetHelm(h)
	svc.functions.SetPlugin(ui.App, appFunctions{svc}, func() string { return "" })
	obj, err := svc.resourceSvc.engine.Get(context.Background(), d.id, helm.VirtualGVR, "ns-000", "web")
	testza.AssertNoError(t, err)
	tab.uid = meta(obj, "uid")
	return tab
}

func (h *helmTab) post(kind string, obj map[string]any) {
	h.t.Helper()
	b, _ := json.Marshal(obj)
	res := httptest.NewRecorder()
	h.cluster.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodPost, helmPath+kind, bytes.NewReader(b)))
	testza.AssertEqual(h.t, http.StatusCreated, res.Code, kind)
}

func (h *helmTab) get(path string) map[string]any {
	h.t.Helper()
	res := httptest.NewRecorder()
	h.cluster.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, helmPath+path, nil))
	if res.Code == http.StatusNotFound {
		return nil
	}
	var obj map[string]any
	testza.AssertNoError(h.t, json.NewDecoder(res.Body).Decode(&obj))
	return obj
}

func (h *helmTab) release(revision int, status common.Status, manifest string, values map[string]any) {
	h.t.Helper()
	data, err := helm.EncodeRelease(&release.Release{
		Name: "web", Namespace: "ns-000", Version: revision, Manifest: manifest, Config: values,
		Chart: &chart.Chart{Metadata: &chart.Metadata{Name: "web", Version: fmt.Sprintf("1.%d.0", revision), APIVersion: "v2"}, Values: map[string]any{"replicas": 1}},
		Info:  &release.Info{Status: status, LastDeployed: time.Date(2026, 1, revision, 0, 0, 0, 0, time.UTC), Description: "Upgrade complete", Notes: "Welcome\n"},
		Hooks: []*release.Hook{{Name: "web-test", Kind: "Pod", Events: []release.HookEvent{release.HookTest}, Manifest: "apiVersion: v1\nkind: Pod\nmetadata: {name: web-test, annotations: {helm.sh/hook: test}}\nspec: {containers: [{name: a, image: a}]}\n"}},
	})
	testza.AssertNoError(h.t, err)
	h.secret(revision, string(status), data)
}

func (h *helmTab) secret(revision int, status string, data []byte) {
	h.t.Helper()
	h.post("secrets", map[string]any{
		"apiVersion": "v1", "kind": "Secret", "type": helm.ReleaseSecretType, "data": map[string]any{"release": data},
		"metadata": map[string]any{"name": fmt.Sprintf("sh.helm.release.v1.web.v%d", revision), "namespace": "ns-000", "labels": map[string]any{"owner": "helm", "name": "web", "status": status, "version": fmt.Sprint(revision)}},
	})
}

func (h *helmTab) data(fn string, args map[string]any) (map[string]any, error) {
	h.t.Helper()
	b, _ := json.Marshal(args)
	out, err := appFunctions{h.svc}.Data(context.Background(), plugin.DataCall{
		Context: h.id, Fn: builtin.Functions[fn], Args: b, Target: &plugin.Target{GVR: helm.VirtualGVR, Namespace: "ns-000", Name: "web", UID: h.uid},
	}, "")
	if err != nil {
		return nil, err
	}
	var v map[string]any
	testza.AssertNoError(h.t, json.Unmarshal(out, &v))
	return v, nil
}

// click is one on an action of a tab, or of its dialog.
func (h *helmTab) click(template, key string, params, input map[string]any) ActionRequest {
	h.t.Helper()
	h.revs++
	obj, err := h.svc.resourceSvc.engine.Get(context.Background(), h.id, helm.VirtualGVR, "ns-000", "web")
	testza.AssertNoError(h.t, err)
	id, _, _ := strings.Cut(template, "#")
	tmpl := h.svc.app.ui.Template("detailTab", id)
	b := &ui.Bindings{Object: obj, Params: params, Host: ui.Host{ClusterID: h.id, ClusterName: "prod", Plugin: ui.App}, Data: map[string]ui.DataResult{}}
	for _, src := range ui.Sources(context.Background(), tmpl, b) {
		b.Data[src.Name] = ui.DataResult{State: ui.DataReady}
		if !src.Skip {
			v, err := h.data(src.Fn, decoded(src.Args))
			testza.AssertNoError(h.t, err)
			b.Data[src.Name] = ui.DataResult{State: ui.DataReady, Value: plainNumbers(redecoded(v))}
		}
	}
	h.panels.shown[h.revs] = &fakePanel{all: h.panels, uid: h.uid, template: tmpl, then: b, now: b, req: realtime.PanelRequest{
		Plugin: ui.App, Slot: "detailTab", TemplateID: template, Context: h.id, Target: &realtime.PanelTarget{GVR: helm.VirtualGVR, Namespace: "ns-000", Name: "web"},
	}}
	req := ActionRequest{Invocation: h.invocation(), Plugin: ui.App, Slot: "detailTab", Template: template, Context: h.id, Revision: h.revs, TargetUID: h.uid, Action: key, Client: "test"}
	if input != nil {
		req.Input, _ = json.Marshal(input)
	}
	return req
}

func decoded(b []byte) (v map[string]any) {
	_ = json.Unmarshal(b, &v)
	return v
}

// redecoded has whole numbers as such, as the engine gives them.
func redecoded(v any) (out any) {
	b, _ := json.Marshal(v)
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	_ = dec.Decode(&out)
	return out
}

func (h *helmTab) ends() Operation {
	h.t.Helper()
	drainEventually(h.t, "the operation to end", func() bool { return h.svc.Operations()[0].Status != ActionRunning })
	return h.svc.Operations()[0]
}

func TestHelmTab_Reads(t *testing.T) {
	h := newHelmTab(t)
	d, err := h.data("helmRelease", nil)
	testza.AssertNoError(t, err)
	revs := d["revisions"].([]any)
	testza.AssertLen(t, revs, 2)
	testza.AssertEqual(t, []any{2.0, "Deployed", "1.2.0", true}, []any{revs[0].(map[string]any)["revision"], revs[0].(map[string]any)["status"], revs[0].(map[string]any)["version"], revs[0].(map[string]any)["latest"]})
	testza.AssertEqual(t, []any{1.0, []any{"web-test"}, true, nil}, []any{d["worked"], d["tests"], d["canRollback"], d["action"]})

	d, err = h.data("helmTexts", map[string]any{"of": []string{"values", "computed", "manifest", "notes"}})
	testza.AssertNoError(t, err)
	texts := d["texts"].(map[string]any)
	all, _ := json.Marshal(texts)
	testza.AssertNotContains(t, string(all), "hunter2")
	testza.AssertEqual(t, "password: ••••••••\ntier: ••••••••\n", texts["values"].(map[string]any)["2"])
	testza.AssertEqual(t, "replicas: ••••••••\ntier: ••••••••\n", texts["computed"].(map[string]any)["1"])
	testza.AssertEqual(t, "Welcome", texts["notes"].(map[string]any)["2"])
	testza.AssertEqual(t, map[string]any{"1": false, "2": true}, d["secrets"])
	d, err = h.data("helmTexts", map[string]any{"of": []string{"values"}, "revision": "2", "show": true})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, map[string]any{"values": map[string]any{"2": "password: hunter2\ntier: front\n"}}, d["texts"])
	_, err = h.data("helmTexts", map[string]any{"of": []string{"values"}, "revision": "7"})
	testza.AssertEqual(t, "the release has no revision 7 any more", err.Error())

	d, err = h.data("helmResources", nil)
	testza.AssertNoError(t, err)
	var states []string
	for _, r := range d["resources"].([]any) {
		m := r.(map[string]any)
		states = append(states, fmt.Sprintf("%s/%s %s", m["kind"], m["name"], m["state"]))
	}
	testza.AssertEqual(t, []string{"ConfigMap/data ", "ConfigMap/web ", "Secret/web Missing"}, states)
	testza.AssertEqual(t, []any{1.0, 0.0}, []any{d["missing"], d["unknown"]})

	h.cluster.Forbid(synthetic.GVRSecrets, true)
	_, err = h.data("helmRelease", nil)
	testza.AssertContains(t, err.Error(), "the cluster does not let you read")
}

// The page of a cluster tells of releases of which nothing newer is better.
func TestHelmFailed(t *testing.T) {
	h := newHelmTab(t)
	failed := func() []helmName {
		out, err := h.svc.helm.failed(context.Background(), h.id)
		testza.AssertNoError(t, err)
		return out
	}
	testza.AssertEqual(t, []helmName{}, failed())
	h.release(3, common.StatusFailed, helmSecond, nil)
	testza.AssertEqual(t, []helmName{{"ns-000", "web"}}, failed())
	d, err := h.data("helmFailed", map[string]any{"namespaces": []string{"ns-000"}})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, map[string]any{"count": 1.0, "names": []any{"web"}}, d)
	d, err = h.data("helmFailed", map[string]any{"namespaces": []string{"other"}})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 0.0, d["count"])
	h.release(4, common.StatusDeployed, helmSecond, nil)
	testza.AssertEqual(t, []helmName{}, failed())
	h.cluster.Forbid(synthetic.GVRSecrets, true)
	d, err = h.data("helmFailed", nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 0.0, d["count"])
}

func TestHelmTab_DamagedSecret(t *testing.T) {
	h := newHelmTab(t)
	h.secret(3, "deployed", []byte("H4sI"))
	d, err := h.data("helmRelease", nil)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, d["revisions"], 2)
	damaged := d["damaged"].([]any)[0].(map[string]any)
	testza.AssertEqual(t, []any{3.0, "sh.helm.release.v1.web.v3"}, []any{damaged["revision"], damaged["secret"]})
}

const rollBack = "dialog:rollback:submit:rollback"

func TestHelmTab_RollsBack(t *testing.T) {
	h := newHelmTab(t)
	params := map[string]any{"revision": "1", "status": "Superseded"}
	plan, err := h.data("helmPlan", map[string]any{"revision": "1"})
	testza.AssertNoError(t, err)
	var says []string
	for _, c := range plan["changes"].([]any) {
		says = append(says, fmt.Sprint(c.(map[string]any)["what"], " ", c.(map[string]any)["kind"], "/", c.(map[string]any)["name"]))
	}
	testza.AssertEqual(t, []string{"Change ConfigMap/web", "Create ConfigMap/old", "Missing Secret/web", "Keep ConfigMap/data"}, says)

	res := h.run(h.click("helm-history#rollback", rollBack, params, map[string]any{"wait": false}))
	testza.AssertEqual(t, ActionRunning, res.Status, res.Message)
	op := h.ends()
	testza.AssertEqual(t, []any{ActionDone, "Roll back web to revision 1", true}, []any{op.Status, op.Label, op.Whole}, op.Result)
	testza.AssertEqual(t, "back", h.get("configmaps/web")["data"].(map[string]any)["tier"])
	testza.AssertNotNil(t, h.get("configmaps/old"))
	testza.AssertNotNil(t, h.get("configmaps/data"), "its policy keeps it")
	d, err := h.data("helmRelease", nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "Rollback to 1", d["revisions"].([]any)[0].(map[string]any)["description"])
	testza.AssertEqual(t, "ok", d["action"].(map[string]any)["status"])
}

// The user agreed to what a revision comes to that is the latest no more.
func TestHelmTab_AsksAgainAfterAnotherRevision(t *testing.T) {
	h := newHelmTab(t)
	req := h.click("helm-history#rollback", rollBack, map[string]any{"revision": "1", "status": "Superseded"}, map[string]any{"wait": false})
	h.release(3, common.StatusDeployed, helmSecond, nil)
	res := h.run(req)
	assertRefused(t, RefusedChanged, res)
	testza.AssertContains(t, res.Message, "revision 3")
	testza.AssertEqual(t, "front", h.get("configmaps/web")["data"].(map[string]any)["tier"])
}

func TestHelmTab_Uninstalls(t *testing.T) {
	h := newHelmTab(t)
	res := h.run(h.click("helm-overview#uninstall", "dialog:uninstall:submit:uninstall", map[string]any{"uninstall": true}, map[string]any{"keepHistory": true}))
	testza.AssertEqual(t, ActionRunning, res.Status, res.Message)
	op := h.ends()
	testza.AssertEqual(t, ActionDone, op.Status, op.Result)
	testza.AssertNil(t, h.get("configmaps/web"))
	testza.AssertNotNil(t, h.get("configmaps/data"))
	d, err := h.data("helmRelease", nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "Uninstalled", d["revisions"].([]any)[0].(map[string]any)["status"])

	// Its history goes with the second.
	drainEventually(t, "the next click to be another one", func() bool {
		return h.run(h.click("helm-overview#uninstall", "dialog:uninstall:submit:uninstall", map[string]any{"uninstall": true}, map[string]any{"keepHistory": false})).Status == ActionRunning
	})
	testza.AssertEqual(t, ActionDone, h.ends().Status)
	testza.AssertNil(t, h.get("secrets/sh.helm.release.v1.web.v1"))
}

func (h *helmTab) testKey() string {
	h.t.Helper()
	b := h.panels.shown[h.revs].then
	r := ui.Evaluate(context.Background(), h.svc.app.ui.Template("detailTab", "helm-overview"), b)
	k, _, ok := strings.Cut(string(r.JSON)[strings.Index(string(r.JSON), `:test","id":"test"`)-12:], `:test","id":"test"`)
	testza.AssertTrue(h.t, ok)
	return k[strings.LastIndex(k, `"`)+1:] + ":test"
}

func TestHelmTab_TestsAndCancel(t *testing.T) {
	h := newHelmTab(t)
	h.click("helm-overview", "", nil, nil)
	req := h.click("helm-overview", h.testKey(), nil, nil)
	res := h.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertEqual(t, "Has Helm run the tests of web, and waits at most 5 minutes for them: web-test. What they create stays, unless the chart says otherwise.", res.Confirmation.Effect.Text)
	testza.AssertNil(t, h.get("pods/web-test"))
	testza.AssertEqual(t, ActionRunning, h.confirm(req).Status)
	drainEventually(t, "the test pod", func() bool {
		if op := h.svc.Operations()[0]; op.Status != ActionRunning {
			t.Fatalf("it ended: %s", op.Result)
		}
		return h.get("pods/web-test") != nil
	})
	assertRefused(t, RefusedBusy, h.run(h.click("helm-history#rollback", rollBack, map[string]any{"revision": "1", "status": "Superseded"}, map[string]any{"wait": false})))

	testza.AssertNoError(t, h.svc.CancelOperation(h.svc.Operations()[0].ID))
	op := h.ends()
	testza.AssertEqual(t, []any{ActionCancelled, "Cancelled, and its pods deleted"}, []any{op.Status, op.Result})
	testza.AssertNil(t, h.get("pods/web-test"))
}

func TestHelmTab_Refuses(t *testing.T) {
	h := newHelmTab(t)
	testza.AssertNoError(t, h.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	assertRefused(t, RefusedReadOnly, h.run(h.click("helm-history#rollback", rollBack, map[string]any{"revision": "1", "status": "Superseded"}, map[string]any{"wait": false})))
	assertRefused(t, RefusedReadOnly, h.run(h.click("helm-overview#uninstall", "dialog:uninstall:submit:uninstall", map[string]any{"uninstall": true}, map[string]any{"keepHistory": false})))
	testza.AssertLen(t, h.svc.Operations(), 0)
}
