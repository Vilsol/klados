package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	authv1 "k8s.io/api/authorization/v1"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/services"
)

func mayDo(verbs, resources string) authv1.ResourceRule {
	return authv1.ResourceRule{Verbs: strings.Fields(verbs), APIGroups: []string{"*"}, Resources: strings.Fields(resources)}
}

// What a browser is told of the rights of the user, and what of one that the
// cluster says nothing about.
func TestRefusals(t *testing.T) {
	ctx, api, deps, id := builtinWorldOf(t, synthetic.Config{Count: map[string]int{synthetic.GVRPods: 40}, Namespaces: 40, History: 1024}, Capabilities{Mode: "server", NoPlugins: true})
	h := &AppHandler{svc: deps.App}
	ask := func(gvr string, objects []*kladosv1.ObjectName, actions ...string) map[string]string {
		t.Helper()
		r, err := h.GetRefusals(ctx, &kladosv1.GetRefusalsRequest{Context: id, Gvr: gvr, Objects: objects, Actions: actions})
		testza.AssertNoError(t, err)
		return r.GetRefusals()
	}
	in := func(name string, namespaces ...string) (out []*kladosv1.ObjectName) {
		for _, ns := range namespaces {
			out = append(out, &kladosv1.ObjectName{Namespace: ns, Name: name})
		}
		return out
	}
	_, err := deps.App.ClusterManager().DiscoverResources(id)
	testza.AssertNoError(t, err)
	all := []string{"delete", "force-delete", "edit", "label", "exec", "logs", "forward-port", "create", "browse-volume", "unheard-of"}
	testza.AssertLen(t, ask(synthetic.GVRPods, in("p", "ns-000"), all...), 0, "anyone may do anything")

	api.Restrict(&synthetic.Rules{
		Everywhere: []authv1.ResourceRule{mayDo("get list watch", "*")},
		In:         map[string][]authv1.ResourceRule{"ns-003": {mayDo("*", "*")}},
	})
	const no = "The cluster does not let you "
	testza.AssertEqual(t, map[string]string{
		"delete": no + "delete pods in namespace ns-001", "force-delete": no + "delete pods in namespace ns-001",
		"edit": no + "change pods in namespace ns-001", "label": no + "change pods in namespace ns-001",
		"exec": no + "open a shell in pods in namespace ns-001", "forward-port": no + "forward ports of pods in namespace ns-001",
		"create": no + "create pods in namespace ns-001", "browse-volume": no + "create pods, which this needs, in namespace ns-001",
	}, ask(synthetic.GVRPods, in("p", "ns-001"), all...))
	testza.AssertLen(t, ask(synthetic.GVRPods, in("p", "ns-003"), all...), 0)
	testza.AssertEqual(t, map[string]string{"cordon": no + "change nodes", "drain": no + "change nodes", "delete": no + "delete nodes"}, ask(synthetic.GVRNodes, in("n", ""), "cordon", "drain", "delete"))
	testza.AssertEqual(t, map[string]string{"scale": no + "scale deployments in namespace ns-001", "restart": no + "change deployments in namespace ns-001"}, ask(synthetic.GVRDeployments, in("d", "ns-001"), "scale", "restart", "logs"))
	testza.AssertEqual(t, map[string]string{"helmRollback": no + "create secrets, which this needs, in namespace ns-001", "helmTest": no + "create pods, which this needs, in namespace ns-001"},
		ask(helm.VirtualGVR, in("r", "ns-001"), "helmRollback", "helmTest", "delete"), "no API server knows a release")

	// Of many objects: off only if the user may do it to none of them.
	testza.AssertEqual(t, map[string]string{"delete": no + "delete pods in these namespaces"}, ask(synthetic.GVRPods, in("p", "ns-001", "ns-002"), "delete"))
	testza.AssertLen(t, ask(synthetic.GVRPods, in("p", "ns-001", "ns-002", "ns-003"), "delete"), 0)
	many := []*kladosv1.ObjectName{}
	for range 500 {
		many = append(many, in("p"+strings.Repeat("x", len(many)), "ns-001")...)
	}
	testza.AssertLen(t, ask(synthetic.GVRPods, many, "delete"), 1, "hundreds in one namespace")
	spread := []*kladosv1.ObjectName{}
	for i := range 40 {
		spread = append(spread, in("p", "ns-1"+string(rune('a'+i%26))+string(rune('a'+i/26)))...)
	}
	testza.AssertLen(t, ask(synthetic.GVRPods, spread, "delete"), 0, "not known of so many namespaces")
	testza.AssertLen(t, ask(synthetic.GVRPods, in("", ""), "delete", "create"), 0, "some namespace may allow it")
	testza.AssertLen(t, ask(synthetic.GVRPods, nil, "delete"), 0)

	// Before something is done to all of them it is said of which they are refused.
	some := func(gvr string, objects []*kladosv1.ObjectName) string {
		t.Helper()
		r, err := h.GetRefusals(ctx, &kladosv1.GetRefusalsRequest{Context: id, Gvr: gvr, Objects: objects, Actions: []string{"delete"}, Some: true})
		testza.AssertNoError(t, err)
		return r.GetRefusals()["delete"]
	}
	testza.AssertEqual(t, no+"delete pods in the namespaces ns-001 and ns-002: 3 of these 4 objects will be refused",
		some(synthetic.GVRPods, append(in("p", "ns-001", "ns-002", "ns-003"), in("q", "ns-001")...)))
	testza.AssertEqual(t, no+"delete pods in namespace ns-001: 500 of these 501 objects will be refused", some(synthetic.GVRPods, append(in("p", "ns-003"), many...)))
	testza.AssertEqual(t, no+"delete pods in namespace ns-001", some(synthetic.GVRPods, in("p", "ns-001")), "all of them")
	testza.AssertEqual(t, "", some(synthetic.GVRPods, in("p", "ns-003")))
	testza.AssertEqual(t, "", some(synthetic.GVRPods, spread), "not known of so many namespaces")
	api.Restrict(&synthetic.Rules{Everywhere: []authv1.ResourceRule{mayDo("get list watch", "*"), {Verbs: []string{"delete"}, APIGroups: []string{""}, Resources: []string{"pods"}, ResourceNames: []string{"mine"}}}})
	testza.AssertNoError(t, deps.App.ClusterManager().Disconnect(id))
	testza.AssertNoError(t, deps.App.ClusterManager().Connect(ctx, id))
	testza.AssertEqual(t, no+"delete pods ns-001/a and ns-001/b: 2 of these 3 objects will be refused",
		some(synthetic.GVRPods, append(in("a", "ns-001"), append(in("mine", "ns-001"), in("b", "ns-001")...)...)), "a role may name objects")

	api.Restrict(&synthetic.Rules{NoReviews: true})
	mgr := deps.App.ClusterManager()
	testza.AssertNoError(t, mgr.Disconnect(id))
	testza.AssertNoError(t, mgr.Connect(ctx, id))
	testza.AssertLen(t, ask(synthetic.GVRPods, in("p", "ns-001"), all...), 0, "a cluster that does not say")
	testza.AssertNoError(t, mgr.Disconnect(id))
	testza.AssertLen(t, ask(synthetic.GVRPods, in("p", "ns-001"), all...), 0)
}

// What needs one right or another is off only without both.
func TestRefusals_EitherRightWillDo(t *testing.T) {
	ctx, api, deps, id := builtinWorldOf(t, synthetic.Config{Count: map[string]int{synthetic.GVRPods: 1}, Namespaces: 1, History: 64}, Capabilities{Mode: "server", NoPlugins: true})
	mgr := deps.App.ClusterManager()
	scalable := cluster.ResourceSubresources{Scale: true, Status: true}
	kinds := []cluster.APIResource{
		{GVR: "argoproj.io.v1alpha1.applications", Namespaced: true}, {GVR: "example.com.v1.widgets", Namespaced: true, Subresources: scalable},
		{GVR: synthetic.GVRDeployments, Namespaced: true, Subresources: scalable}, {GVR: synthetic.GVRNodes},
	}
	in, node := services.ObjectName{Namespace: "ns-000", Name: "x"}, services.ObjectName{Name: "n"}
	for _, c := range []struct {
		action, gvr string
		of          services.ObjectName
		rights      []authv1.ResourceRule
		off         bool
	}{
		// The status is in the object of a kind that has no subresource for it.
		{"patch:status", "argoproj.io.v1alpha1.applications", in, []authv1.ResourceRule{mayDo("patch", "applications")}, false},
		{"patch:status", "argoproj.io.v1alpha1.applications", in, nil, true},
		{"patch:status", "example.com.v1.widgets", in, []authv1.ResourceRule{mayDo("patch", "widgets")}, true},
		{"patch:status", "example.com.v1.widgets", in, []authv1.ResourceRule{mayDo("patch", "widgets/status")}, false},
		{"scale", synthetic.GVRDeployments, in, []authv1.ResourceRule{mayDo("patch", "deployments")}, false},
		{"scale", synthetic.GVRDeployments, in, []authv1.ResourceRule{mayDo("patch", "deployments/scale")}, false},
		{"scale", synthetic.GVRDeployments, in, nil, true},
		{"bulk-scale", synthetic.GVRDeployments, in, []authv1.ResourceRule{mayDo("patch", "deployments")}, false},
		{"bulk-scale", synthetic.GVRDeployments, in, []authv1.ResourceRule{mayDo("patch", "deployments/scale")}, false},
		{"bulk-scale", synthetic.GVRDeployments, in, nil, true},
		{"scale", "example.com.v1.widgets", in, []authv1.ResourceRule{mayDo("patch", "widgets")}, true},
		{"scale", "example.com.v1.widgets", in, []authv1.ResourceRule{mayDo("patch", "widgets/scale")}, false},
		// A node that is cordoned already is not patched.
		{"drain", synthetic.GVRNodes, node, []authv1.ResourceRule{mayDo("create", "pods/eviction")}, false},
		{"drain", synthetic.GVRNodes, node, []authv1.ResourceRule{mayDo("patch", "nodes")}, false},
		{"drain", synthetic.GVRNodes, node, nil, true},
		{"cordon", synthetic.GVRNodes, node, []authv1.ResourceRule{mayDo("create", "pods/eviction")}, true},
		// The hooks of a chart may be Jobs.
		{"helmTest", helm.VirtualGVR, in, []authv1.ResourceRule{mayDo("create", "jobs")}, false},
		{"helmTest", helm.VirtualGVR, in, nil, true},
	} {
		for _, webhook := range []bool{false, true} {
			api.Restrict(&synthetic.Rules{Everywhere: append(c.rights, mayDo("get list watch", "*")), Webhook: webhook})
			testza.AssertNoError(t, mgr.Disconnect(id))
			testza.AssertNoError(t, mgr.Connect(ctx, id))
			mgr.SetDiscoveredResourcesForTest(id, kinds)
			why := deps.App.Refusal(ctx, id, c.action, c.gvr, c.of)
			testza.AssertEqual(t, c.off, why != "", "%s with %v, webhook %v: %q", c.action, c.rights, webhook, why)
		}
	}
}

// klados' own templates turn off what the cluster does not let the user do, once
// it said so. Read-only is what they say first, and what an action does is judged
// by the cluster, not by what a panel showed.
func TestRights_InPanels(t *testing.T) {
	ctx, api, deps, id := builtinWorld(t, Capabilities{Mode: "server", NoPlugins: true})
	patch(t, api.Handler(), "/api/v1/namespaces/ns-000/configmaps/config-0000000", `{"metadata":{"labels":{"mine":"yes"}}}`)
	api.Restrict(&synthetic.Rules{Everywhere: []authv1.ResourceRule{mayDo("get list watch", "*")}})
	req := realtime.PanelRequest{
		Plugin: ui.App, Slot: "detailTab", TemplateID: "overview", Context: id,
		Target: &realtime.PanelTarget{GVR: synthetic.GVRConfigMaps, Namespace: "ns-000", Name: "config-0000000"}, Caps: realtime.RendererCaps{Model: "model/1.0"},
	}
	view := localPanel(ctx, t, deps.Panels, req)
	const why = "The cluster does not let you change configmaps in namespace ns-000"
	st := view.until(realtime.PanelLive, why)
	testza.AssertEqual(t, map[string]string{"add-label": why, "add-annotation": why, "edit": why, "remove": why}, disabledActions(t, st.Model))

	// Read-only says so instead.
	testza.AssertNoError(t, deps.App.Config().Update(func(c *config.Config) { c.ReadOnly = true }))
	deps.App.Emit("config:updated", nil)
	st = view.until(realtime.PanelLive, "Read-only mode is on for prod")
	for action, says := range disabledActions(t, st.Model) {
		testza.AssertEqual(t, "Read-only mode is on for prod", says, action)
	}
	testza.AssertNoError(t, deps.App.Config().Update(func(c *config.Config) { c.ReadOnly = false }))
	deps.App.Emit("config:updated", nil)
	st = view.until(realtime.PanelLive, why)

	// The user was given the right a moment ago: nobody is locked out.
	api.Restrict(nil)
	click := services.ActionRequest{
		Invocation: "invocation-number-1", Plugin: ui.App, Slot: "detailTab", Template: "overview", Context: id, Revision: st.Revision, TargetUID: st.TargetUID, Action: actionKey(t, st.Model, "remove"),
	}
	res := deps.Plugin.RunAction(ctx, click)
	testza.AssertEqual(t, services.ActionConfirm, res.Status, res.Message)
	click.Confirms = res.Confirmation.ID
	res = deps.Plugin.RunAction(ctx, click)
	testza.AssertEqual(t, services.ActionDone, res.Status, res.Message)
}

// disabledActions are the actions of a model that are off, by ID, with why.
func disabledActions(t *testing.T, raw []byte) map[string]string {
	out := map[string]string{}
	eachAction(t, raw, func(a map[string]any) {
		if a["disabled"] == true {
			out[a["id"].(string)], _ = a["disabledReason"].(string)
		}
	})
	return out
}

func actionKey(t *testing.T, raw []byte, id string) (key string) {
	eachAction(t, raw, func(a map[string]any) {
		if a["id"] == id {
			key, _ = a["k"].(string)
		}
	})
	return key
}

func eachAction(t *testing.T, raw []byte, fn func(map[string]any)) {
	t.Helper()
	var model any
	testza.AssertNoError(t, json.Unmarshal(raw, &model))
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if v["t"] == "action" {
				fn(v)
			}
			for _, x := range v {
				walk(x)
			}
		case []any:
			for _, x := range v {
				walk(x)
			}
		}
	}
	walk(model)
}
