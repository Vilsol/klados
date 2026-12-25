package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/builtin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// drainTab is the Drain tab of node1, whose pods are a and b.
type drainTab struct {
	*door
	api *drainAPI
}

func newDrainTab(t *testing.T) *drainTab {
	t.Helper()
	svc, cfg := newTestPluginService(t)
	d := &door{t: t, svc: svc, cfg: cfg, asked: map[string]string{}, panels: &fakePanels{shown: map[uint64]*fakePanel{}}}
	tab := &drainTab{door: d, api: &drainAPI{evictions: map[string]int{}}}
	d.outage = clustertest.Serve(t, tab.api)
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": d.outage.URL()}))
	d.mgr = cluster.NewManager(func(string, any) {}, cfg, context.Background())
	d.mgr.QuickMonitorForTest()
	testza.AssertNoError(t, d.mgr.LoadKubeconfigs(nil))
	svc.appService.clusterMgr = d.mgr
	d.id = string(d.mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, d.mgr.Connect(context.Background(), d.id))
	t.Cleanup(func() { _ = d.mgr.DisconnectAll() })
	svc.resourceSvc.engine = resource.NewResourceEngine(d.mgr, resource.NewEnricherRegistry())
	svc.SetActionPanels(d.panels)
	drains := NewDrainService(svc.appService)
	testza.AssertNoError(t, drains.Startup(context.Background()))
	t.Cleanup(func() { _ = drains.Shutdown() })
	svc.SetDrain(drains)
	return tab
}

func (d *drainTab) data() map[string]any {
	d.t.Helper()
	out, err := appFunctions{d.svc}.Data(context.Background(), plugin.DataCall{Context: d.id, Fn: builtin.Functions["drain"], Target: &plugin.Target{GVR: gvrNodes, Name: "node1", UID: "uid-node1"}}, "")
	testza.AssertNoError(d.t, err)
	var v map[string]any
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	testza.AssertNoError(d.t, dec.Decode(&v))
	return plainNumbers(v).(map[string]any)
}

// click is one on the action that the tab offers now.
func (d *drainTab) click(keep bool) ActionRequest {
	d.t.Helper()
	d.revs++
	node := map[string]any{"apiVersion": "v1", "kind": "Node", "metadata": map[string]any{"name": "node1", "uid": "uid-node1"}}
	data := d.data()
	b := &ui.Bindings{
		Object: node, Host: ui.Host{ClusterID: d.id, ClusterName: "prod", Plugin: ui.App}, Data: map[string]ui.DataResult{"drain": {State: ui.DataReady, Value: data}},
		Forms: map[string]ui.FormValues{"options": {Rev: 1, Values: map[string]any{"keepEmptyDir": keep}}},
	}
	f := &fakePanel{all: d.panels, uid: "uid-node1", template: d.svc.app.ui.Template("detailTab", "drain"), then: b, now: b, req: realtime.PanelRequest{
		Plugin: ui.App, Slot: "detailTab", TemplateID: "drain", Context: d.id, Target: &realtime.PanelTarget{GVR: gvrNodes, Name: "node1"},
	}}
	d.panels.shown[d.revs] = f
	key := "3.6:submit:drain"
	if data["active"] == true {
		key = "0.1:cancel"
	}
	req := ActionRequest{Invocation: d.invocation(), Plugin: ui.App, Slot: "detailTab", Template: "drain", Context: d.id, Revision: d.revs, TargetUID: "uid-node1", Action: key, Client: "test"}
	if data["active"] != true {
		req.Input, _ = json.Marshal(map[string]any{"keepEmptyDir": keep})
	}
	return req
}

func (d *drainTab) evictions() map[string]int {
	out := map[string]int{}
	d.api.read(func() bool {
		for k, v := range d.api.evictions {
			out[k] = v
		}
		return true
	})
	return out
}

func (d *drainTab) operation() Operation { return d.svc.Operations()[0] }

func (d *drainTab) ends() Operation {
	d.t.Helper()
	drainEventually(d.t, "the operation to end", func() bool { return d.operation().Status != ActionRunning })
	return d.operation()
}

// The user is told what an eviction deletes before there is one, and the drain
// goes on as an operation that every window sees, and the tab.
func TestDrainTab(t *testing.T) {
	d := newDrainTab(t)
	d.api.emptyDir = "b"
	testza.AssertEqual(t, []any{map[string]any{"namespace": "default", "name": "b"}}, d.data()["plan"].(map[string]any)["emptyDir"])

	req := d.click(false)
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertEqual(t, "Lets no new pods onto node1, and evicts 2 pods from it. This deletes the emptyDir data of 1 pod: default/b.", res.Confirmation.Effect.Text)
	testza.AssertTrue(t, res.Confirmation.Danger)
	testza.AssertLen(t, d.evictions(), 0)

	res = d.confirm(req)
	testza.AssertEqual(t, ActionRunning, res.Status, res.Message)
	drainEventually(t, "both evictions", func() bool { return len(d.evictions()) == 2 })
	testza.AssertEqual(t, []any{true, int64(2), int64(0), nil}, []any{d.data()["active"], d.data()["pods"], d.data()["gone"], d.data()["plan"]})
	op := d.operation()
	testza.AssertEqual(t, []any{res.Operation, ui.App, "Drain node1", ActionRunning}, []any{op.ID, op.Plugin, op.Label, op.Status})

	// The same click, another one, and one that comes by the service.
	testza.AssertEqual(t, res, d.confirm(req))
	assertRefused(t, RefusedBusy, d.run(ActionRequest{Invocation: d.invocation(), Plugin: req.Plugin, Slot: req.Slot, Template: req.Template, Context: req.Context, Revision: req.Revision, TargetUID: req.TargetUID, Action: req.Action, Input: req.Input}))
	testza.AssertNotNil(t, d.svc.drain.StartDrain(d.id, "node1"))

	d.api.read(func() bool { d.api.gone = true; return true })
	op = d.ends()
	testza.AssertEqual(t, []any{ActionDone, 2}, []any{op.Status, op.Steps}, op.Result)
	testza.AssertContains(t, op.Result, "Every pod to evict left the node (2)")
	testza.AssertEqual(t, "succeeded", d.data()["outcome"])
	testza.AssertEqual(t, map[string]int{"a": 1, "b": 1}, d.evictions())
}

// Pods that leave at the same time report at the same time, and an older count may
// come last: an operation ends with the count of its drain.
func TestDrainTab_EndsWithTheLastCount(t *testing.T) {
	d := newDrainTab(t)
	d.svc.drain.OnReport(func(string, string) {
		d.svc.changeOperation(d.operation().ID, func(op *operation) {
			if op.Status == ActionRunning {
				op.Steps, op.Did = 1, "1 of 2 pods left the node"
			}
		})
	})
	d.api.read(func() bool { d.api.gone = true; return true })
	req := d.click(false)
	d.run(req)
	testza.AssertEqual(t, ActionRunning, d.confirm(req).Status)
	op := d.ends()
	testza.AssertEqual(t, []any{ActionDone, 2, "2 of 2 pods left the node"}, []any{op.Status, op.Steps, op.Did})
}

func TestDrainTab_LeavesEmptyDir(t *testing.T) {
	d := newDrainTab(t)
	d.api.emptyDir = "b"
	req := d.click(true)
	testza.AssertEqual(t, "Lets no new pods onto node1, and evicts 1 pod from it. 1 pod with emptyDir data stay there: default/b.", d.run(req).Confirmation.Effect.Text)
	d.api.read(func() bool { d.api.gone = true; return true })
	testza.AssertEqual(t, ActionRunning, d.confirm(req).Status)
	testza.AssertEqual(t, ActionDone, d.ends().Status)
	testza.AssertEqual(t, map[string]int{"a": 1}, d.evictions())
	testza.AssertEqual(t, true, d.data()["keepEmptyDir"])
}

// A pod that got such a volume after the question was asked is asked about again.
func TestDrainTab_AsksAgainAboutOtherData(t *testing.T) {
	d := newDrainTab(t)
	req := d.click(false)
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	d.api.read(func() bool { d.api.emptyDir = "a"; return true })
	assertRefused(t, RefusedChanged, d.confirm(req))
	testza.AssertLen(t, d.evictions(), 0)
}

// What stops a drain stops it, evicts nothing more, and says so everywhere.
func TestDrainTab_Stops(t *testing.T) {
	for name, c := range map[string]struct {
		stop    func(d *drainTab)
		status  ActionStatus
		outcome string
	}{
		"on the tab": {func(d *drainTab) {
			testza.AssertEqual(d.t, ActionDone, d.run(d.click(false)).Status)
		}, ActionCancelled, "cancelled"},
		"where operations are": {func(d *drainTab) {
			testza.AssertNoError(d.t, d.svc.CancelOperation(d.operation().ID))
		}, ActionCancelled, "cancelled"},
		"read-only": {func(d *drainTab) {
			testza.AssertNoError(d.t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
		}, ActionFailed, "read-only"},
		"disconnected": {func(d *drainTab) {
			testza.AssertNoError(d.t, d.mgr.Disconnect(d.id))
		}, ActionFailed, "disconnected"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDrainTab(t)
			req := d.click(false)
			d.run(req)
			testza.AssertEqual(t, ActionRunning, d.confirm(req).Status)
			drainEventually(t, "both evictions", func() bool { return len(d.evictions()) == 2 })
			c.stop(d)
			op := d.ends()
			testza.AssertEqual(t, c.status, op.Status, op.Result)
			testza.AssertEqual(t, c.outcome, d.data()["outcome"])
			testza.AssertLen(t, d.data()["left"], 2)
			testza.AssertEqual(t, map[string]int{"a": 1, "b": 1}, d.evictions())
		})
	}
}

func TestDrainTab_Refuses(t *testing.T) {
	d := newDrainTab(t)
	testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	assertRefused(t, RefusedReadOnly, d.run(d.click(false)))
	testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = false }))

	// Another node has the name by now.
	req := d.click(false)
	d.panels.shown[req.Revision].uid = "uid-other"
	d.panels.shown[req.Revision].then.Object["metadata"].(map[string]any)["uid"] = "uid-other"
	req.TargetUID = "uid-other"
	assertRefused(t, RefusedObject, d.run(req))

	// No plugin has klados' commands.
	req = d.click(false)
	req.Plugin = "pp"
	assertRefused(t, RefusedPlugin, d.run(req))
	testza.AssertLen(t, d.evictions(), 0)
	testza.AssertLen(t, d.svc.Operations(), 0)
}

// The tab says of each pod why the drain would not evict it.
func TestDrainTab_SaysWhichPodsStopIt(t *testing.T) {
	d := newDrainTab(t)
	d.api.bare = "b"
	plan := d.data()["plan"].(map[string]any)
	testza.AssertEqual(t, "Cannot delete Pods that declare no controller: default/b.", plan["refuses"])
	testza.AssertEqual(t, []any{map[string]any{"namespace": "default", "name": "b", "reason": "It has no controller: nothing would start it again on another node."}}, plan["refused"])

	testza.AssertEqual(t, []DrainPodLeft{{"a", "x", "Error getting: it: is gone."}, {"ns", "a", "Cannot delete Pods with a reason."}, {"ns", "b", "Cannot delete Pods with a reason."}},
		refusedPods([]error{errors.New("cannot delete Pods with a reason (use --force to override): ns/b, ns/a"), errors.New("error getting: it: is gone: a/x")}))
}
