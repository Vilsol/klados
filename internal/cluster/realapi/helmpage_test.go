//go:build realapi && linux

package realapi_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/chart/common"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/kube"
	helmrelease "helm.sh/helm/v4/pkg/release/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/cli-runtime/pkg/genericclioptions"

	"github.com/Vilsol/klados/internal/cluster/realapi"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/panel"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
)

// helmCommand is the helm command of version 4 on one release, beside klados.
type helmCommand struct {
	t        *testing.T
	cfg      *action.Configuration
	ns, name string
}

func (a *app) helmCommand(ns, name string) *helmCommand {
	a.t.Helper()
	flags := genericclioptions.NewConfigFlags(false)
	kubeconfig, context := a.api.Kubeconfig(), realapi.Admin
	flags.KubeConfig, flags.Context, flags.Namespace = &kubeconfig, &context, &ns
	cfg := action.NewConfiguration()
	must(a.t, cfg.Init(flags, ns, "secret"))
	return &helmCommand{a.t, cfg, ns, name}
}

func shop(version string, templates ...string) *chart.Chart {
	c := &chart.Chart{Metadata: &chart.Metadata{APIVersion: "v2", Name: "shop", Version: version}}
	for i, text := range templates {
		c.Templates = append(c.Templates, &common.File{Name: fmt.Sprintf("templates/%d.yaml", i), Data: []byte(text)})
	}
	return c
}

// asHelm has fn change objects under the name that the helm command has there.
func asHelm(fn func() error) error {
	defer func(was string) { kube.ManagedFieldsManager = was }(kube.ManagedFieldsManager)
	kube.ManagedFieldsManager = "helm"
	return fn()
}

func (h *helmCommand) install(c *chart.Chart, values map[string]any) error {
	do := action.NewInstall(h.cfg)
	do.ReleaseName, do.Namespace, do.WaitStrategy = h.name, h.ns, kube.HookOnlyStrategy
	return asHelm(func() error { _, err := do.Run(c, values); return err })
}

func (h *helmCommand) upgrade(c *chart.Chart, values map[string]any) error {
	do := action.NewUpgrade(h.cfg)
	do.Namespace, do.WaitStrategy = h.ns, kube.HookOnlyStrategy
	return asHelm(func() error { _, err := do.Run(h.name, c, values); return err })
}

// tab is one of the page of a release, or a dialog of it.
type tab struct {
	*app
	req   realtime.PanelRequest
	state realtime.PanelState
	loop  chan func()
	close func()
}

func (a *app) tab(ns, name, template string, params map[string]any) *tab {
	a.t.Helper()
	p := &tab{app: a, loop: make(chan func(), 100), req: realtime.PanelRequest{
		Plugin: ui.App, Slot: "detailTab", TemplateID: template, Context: a.id, Caps: realtime.RendererCaps{Model: "model/1.0"},
		Target: &realtime.PanelTarget{GVR: helm.VirtualGVR, Namespace: ns, Name: name},
	}}
	if params != nil {
		p.req.Params, _ = json.Marshal(params)
	}
	if template == "helm-hooks" {
		p.req.Host.Tables = map[string]realtime.PanelTable{"0": {Expanded: []string{"Secret/hooked"}}}
	}
	local := panel.NewLocal(a.ctx, a.Panels, func(fn func()) { p.loop <- fn })
	p.close = local.Close
	a.t.Cleanup(local.Close)
	local.Open(a.ctx, p.req, func(st realtime.PanelState) { p.state = st })
	return p
}

// text is all that the tab says, in its order.
func (p *tab) text() string {
	for {
		select {
		case fn := <-p.loop:
			fn()
			continue
		default:
		}
		break
	}
	out := []string{p.state.Message}
	dec := json.NewDecoder(bytes.NewReader(p.state.Model))
	for {
		token, err := dec.Token()
		if err != nil {
			return strings.Join(out, "\n")
		}
		if s, ok := token.(string); ok {
			out = append(out, s)
		}
	}
}

func (p *tab) says(texts ...string) *tab {
	p.t.Helper()
	text := ""
	defer func() {
		if p.t.Failed() {
			p.t.Logf("the tab says:\n%s", text)
		}
	}()
	p.eventually(strings.Join(texts, ", "), func() bool {
		text = p.text()
		return !slices.ContainsFunc(texts, func(s string) bool { return !strings.Contains(text, s) })
	})
	return p
}

// click runs an action of the state on screen, whatever it asks first.
func (p *tab) click(key string, input map[string]any) services.ActionResult {
	p.t.Helper()
	req := services.ActionRequest{
		Invocation: rand.Text(), Plugin: ui.App, Slot: p.req.Slot, Template: p.req.TemplateID, Context: p.id,
		Revision: p.state.Revision, TargetUID: p.state.TargetUID, Action: key, Client: "test",
	}
	if input != nil {
		req.Input, _ = json.Marshal(input)
	}
	res := p.Plugin.RunAction(p.ctx, req)
	p.eventually("the next click to be another one", func() bool {
		if res.Refusal == services.RefusedBusy {
			req.Invocation = rand.Text()
			res = p.Plugin.RunAction(p.ctx, req)
		}
		return res.Refusal != services.RefusedBusy
	})
	if res.Status == services.ActionConfirm {
		req.Confirms, req.Invocation = req.Invocation, rand.Text()
		res = p.Plugin.RunAction(p.ctx, req)
	}
	return res
}

const (
	rollBack  = "dialog:rollback:submit:rollback"
	uninstall = "dialog:uninstall:submit:uninstall"
)

func (a *app) rollbackDialog(ns, name string, to int) *tab {
	return a.tab(ns, name, "helm-history#rollback", map[string]any{"revision": fmt.Sprint(to), "status": "Superseded"}).says("Makes revision ")
}

func (a *app) uninstallDialog(ns, name string) *tab {
	return a.tab(ns, name, "helm-overview#uninstall", map[string]any{"uninstall": true}).says("What happens to its objects")
}

// ended is how the action that a click began ended.
func (a *app) ended(res services.ActionResult) services.Operation {
	a.t.Helper()
	if res.Status != services.ActionRunning {
		a.t.Fatalf("%s: %s %v", res.Status, res.Message, res.FieldErrors)
	}
	a.eventually("the operation to end", func() bool { return a.Plugin.Operations()[0].Status != services.ActionRunning })
	return a.Plugin.Operations()[0]
}

// objects are those of some kinds in the namespace, and those of the cluster with a
// name that begins with it, by "Kind/name".
func (a *app) objects(ns string) map[string]*unstructured.Unstructured {
	a.t.Helper()
	out := map[string]*unstructured.Unstructured{}
	for _, gvr := range []string{"core.v1.configmaps", "core.v1.secrets", "core.v1.services", "apps.v1.deployments", "rbac.authorization.k8s.io.v1.clusterroles"} {
		space := ns
		if strings.HasSuffix(gvr, "clusterroles") {
			space = ""
		}
		list, err := a.dyn.Resource(parse(a.t, gvr)).Namespace(space).List(a.ctx, listOptions)
		must(a.t, err)
		for _, o := range list.Items {
			if o.GetNamespace() == "" && !strings.HasPrefix(o.GetName(), ns) || strings.HasPrefix(o.GetName(), "sh.helm.") || o.GetName() == "kube-root-ca.crt" || o.GetDeletionTimestamp() != nil {
				continue
			}
			out[o.GetKind()+"/"+o.GetName()] = &o
		}
	}
	return out
}

// foretold are the objects that a dialog says something about, with what it says.
func (p *tab) foretold() map[string]string {
	out := map[string]string{}
	lines := strings.Split(p.text(), "\n")
	what := ""
	for _, l := range lines {
		if slices.Contains([]string{"Create", "Change", "Delete", "Keep", "Missing"}, l) {
			what = l
		} else if kind, name, ok := strings.Cut(l, "/"); ok && what != "" && kind != "" && name != "" && kind[0] >= 'A' && kind[0] <= 'Z' && !strings.ContainsAny(l, " :") {
			out[l], what = what, ""
		}
	}
	return out
}

// happened is what became of the objects, in the words of the dialogs. An object
// that a dialog says it changes may have been like that already.
func happened(before, after map[string]*unstructured.Unstructured, foretold map[string]string) map[string]string {
	out := map[string]string{}
	for key, was := range before {
		now := after[key]
		switch {
		case now == nil:
			out[key] = "Delete"
		case now.GetUID() != was.GetUID():
			out[key] = "Create"
		case now.GetResourceVersion() != was.GetResourceVersion() || foretold[key] == "Change":
			out[key] = "Change"
		case foretold[key] == "Keep":
			out[key] = "Keep"
		}
	}
	for key := range after {
		if before[key] == nil {
			out[key] = "Create"
		}
	}
	for key, what := range foretold {
		if what == "Missing" && before[key] == nil && after[key] == nil {
			out[key] = "Missing"
		}
	}
	return out
}

func configMap(name, more string) string {
	return "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: " + name + "\n" + more
}

const kept = "  annotations: {helm.sh/resource-policy: keep}\n"

// What the dialogs say that will happen to the objects of a release is what Helm does.
func TestHelmPage_ForetellsWhatHelmDoes(t *testing.T) {
	a := connected(t, realapi.Admin)
	const colour, last = "data: {colour: '{{ .Values.colour }}'}\n", "data: {is: here}\n"
	first := []string{configMap("web", colour), configMap("same", last), configMap("old", last), "apiVersion: v1\nkind: List\nitems:\n- " + strings.ReplaceAll(strings.TrimSpace(configMap("listed", last)), "\n", "\n  ")}
	second := []string{configMap("web", colour), configMap("same", last), configMap("stays", kept+last), "apiVersion: v1\nkind: Secret\nmetadata: {name: web}\nstringData: {password: hunter2}\n", "apiVersion: rbac.authorization.k8s.io/v1\nkind: ClusterRole\nmetadata: {name: '{{ .Release.Namespace }}-role'}\n"}
	red, blue := map[string]any{"colour": "red"}, map[string]any{"colour": "blue"}
	upgraded := func(h *helmCommand) {
		h.t.Helper()
		must(t, h.install(shop("1.0.0", first...), red))
		must(t, h.upgrade(shop("2.0.0", second...), blue))
	}
	patch := func(h *helmCommand, name, body string) { a.patch(h.ns, name, body, "kubectl-edit") }
	remove := func(h *helmCommand, name string) {
		must(t, a.kube.CoreV1().ConfigMaps(h.ns).Delete(a.ctx, name, deleteNow))
	}
	for _, c := range []struct {
		name string
		made func(h *helmCommand)
		// to is the revision to roll back to, 0 for an uninstall.
		to    int
		input map[string]any
	}{
		{"rollback", upgraded, 1, nil},
		{"rollback to what it was, once more", func(h *helmCommand) { upgraded(h); must(t, h.upgrade(shop("1.0.0", first...), red)) }, 2, nil},
		{"rollback after somebody deleted and annotated objects", func(h *helmCommand) {
			upgraded(h)
			remove(h, "same")
			patch(h, "stays", `{"metadata":{"annotations":{"helm.sh/resource-policy":null}}}`)
		}, 1, nil},
		{"rollback after somebody changed an object", func(h *helmCommand) { upgraded(h); patch(h, "same", `{"data":{"mine":"too"}}`) }, 1, nil},
		{"rollback of a failed upgrade", func(h *helmCommand) {
			upgraded(h)
			testza.AssertNotNil(t, h.upgrade(shop("3.0.0", append(second, configMap("new", last), configMap("Not.A_Name", last))...), blue))
		}, 1, nil},
		{"rollback of an uninstalled release", func(h *helmCommand) {
			upgraded(h)
			do := action.NewUninstall(h.cfg)
			do.KeepHistory, do.WaitStrategy = true, kube.HookOnlyStrategy
			_, err := do.Run(h.name)
			must(t, err)
		}, 2, nil},
		{"uninstall", func(h *helmCommand) { upgraded(h); remove(h, "same") }, 0, map[string]any{"keepHistory": true}},
		{"uninstall of the first", func(h *helmCommand) { must(t, h.install(shop("1.0.0", first...), red)) }, 0, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := a.in(t)
			h := a.helmCommand(a.namespace(), "web")
			c.made(h)
			var dialog *tab
			key := rollBack
			if c.to > 0 {
				dialog = a.rollbackDialog(h.ns, h.name, c.to)
			} else {
				dialog, key = a.uninstallDialog(h.ns, h.name), uninstall
			}
			foretold, before := dialog.foretold(), a.objects(h.ns)
			op := a.ended(dialog.click(key, c.input))
			testza.AssertEqual(t, services.ActionDone, op.Status, op.Result)
			testza.AssertEqual(t, sorted(happened(before, a.objects(h.ns), foretold)), sorted(foretold))
		})
	}
}

func (a *app) in(t *testing.T) *app {
	b := *a
	b.t = t
	return &b
}

func sorted(m map[string]string) []string {
	var out []string
	for _, key := range slices.Sorted(maps.Keys(m)) {
		out = append(out, m[key]+" "+key)
	}
	return out
}

func (h *helmCommand) history() (out []string) {
	h.t.Helper()
	revisions, err := h.cfg.Releases.History(h.name)
	must(h.t, err)
	for _, r := range revisions {
		r := r.(*helmrelease.Release)
		out = append(out, fmt.Sprintf("%02d %s", r.Version, r.Info.Status))
	}
	slices.Sort(out)
	return out
}

func (a *app) patch(ns, name, body, manager string) {
	a.t.Helper()
	_, err := a.kube.CoreV1().ConfigMaps(ns).Patch(a.ctx, name, types.MergePatchType, []byte(body), metav1.PatchOptions{FieldManager: manager})
	must(a.t, err)
}

func (a *app) colour(ns string) any {
	a.t.Helper()
	data, _, _ := nested(a.get("core.v1.configmaps", ns, "web").Object, "data", "colour")
	return data
}

var webMap = configMap("web", "data: {colour: '{{ .Values.colour }}'}\n")

func colour(c string) map[string]any { return map[string]any{"colour": c} }

// klados goes on where the helm command was, and the other way round. An edit by hand
// stops both, until the user says that it may go.
func TestHelmPage_ChangedByHand(t *testing.T) {
	a := connected(t, realapi.Admin)
	h := a.helmCommand(a.namespace(), "web")
	must(t, h.install(shop("1.0.0", webMap), colour("red")))
	must(t, h.upgrade(shop("1.0.0", webMap), colour("blue")))
	a.patch(h.ns, "web", `{"data":{"colour":"green"}}`, "kubectl-edit")

	op := a.ended(a.rollbackDialog(h.ns, h.name, 1).click(rollBack, nil))
	testza.AssertEqual(t, services.ActionFailed, op.Status)
	testza.AssertContains(t, op.Result, `thers changed what revision 1 has another value for`)
	testza.AssertContains(t, op.Result, `conflict with "kubectl-edit"`)
	testza.AssertEqual(t, "green", a.colour(h.ns))
	a.tab(h.ns, h.name, "helm-overview", nil).says("Revision 3 failed", "Revision 2 is the last that was deployed", "conflict with")

	op = a.ended(a.rollbackDialog(h.ns, h.name, 1).says("Makes revision 4").click(rollBack, map[string]any{"wait": false, "force": true}))
	testza.AssertEqual(t, services.ActionDone, op.Status, op.Result)
	testza.AssertEqual(t, "red", a.colour(h.ns))
	must(t, h.upgrade(shop("1.0.0", webMap), colour("black")))
	testza.AssertEqual(t, "black", a.colour(h.ns))
}

// The page follows what the helm command does meanwhile, and what the user agreed to
// is not done to another revision.
func TestHelmPage_ChangedMeanwhile(t *testing.T) {
	a := connected(t, realapi.Admin)
	h := a.helmCommand(a.namespace(), "web")
	must(t, h.install(shop("1.0.0", webMap), colour("red")))
	must(t, h.upgrade(shop("2.0.0", webMap), colour("blue")))
	overview, history := a.tab(h.ns, h.name, "helm-overview", nil).says("shop 2.0.0"), a.tab(h.ns, h.name, "helm-history", nil).says("Compare 2 with")
	asked := a.rollbackDialog(h.ns, h.name, 1)
	shown := asked.state
	must(t, h.upgrade(shop("3.0.0", webMap), colour("green")))
	overview.says("shop 3.0.0")
	history.says("Compare 3 with")
	asked.state = shown
	res := asked.click(rollBack, nil)
	testza.AssertEqual(t, services.ActionRefused, res.Status, res.Message)
	testza.AssertEqual(t, "green", a.colour(h.ns))
	err := a.Helm.Rollback(a.ctx, a.id, h.ns, h.name, 1, helm.RollbackOpts{From: 2})
	testza.AssertContains(t, fmt.Sprint(err), "the release is at revision 3 by now")
	err = a.Helm.Uninstall(a.ctx, a.id, h.ns, h.name, helm.UninstallOpts{From: 2})
	testza.AssertContains(t, fmt.Sprint(err), "the release is at revision 3 by now")
	testza.AssertLen(t, h.history(), 3)
	a.rollbackDialog(h.ns, h.name, 1).says("Makes revision 4 of")
}

// Of two klados that roll back at once, one does.
func TestHelmPage_TwoAtOnce(t *testing.T) {
	a, b := connected(t, realapi.Admin), connected(t, realapi.Admin)
	h := a.helmCommand(a.namespace(), "web")
	must(t, h.install(shop("1.0.0", webMap), colour("red")))
	must(t, h.upgrade(shop("2.0.0", webMap), colour("blue")))
	one, two := a.rollbackDialog(h.ns, h.name, 1), b.rollbackDialog(h.ns, h.name, 1)
	first, second := one.click(rollBack, nil), two.click(rollBack, nil)
	ended := map[services.ActionStatus]string{}
	for _, res := range []services.ActionResult{first, second} {
		ended[res.Status] = res.Message
	}
	if second.Status == services.ActionRunning {
		ended = map[services.ActionStatus]string{}
		for _, op := range []services.Operation{a.ended(first), b.ended(second)} {
			ended[op.Status] = op.Result
		}
	}
	a.ended(first)
	testza.AssertLen(t, ended, 2)
	testza.AssertContains(t, fmt.Sprint(ended[services.ActionFailed], ended[services.ActionRefused]), "Nothing was done; look at")
	testza.AssertEqual(t, []string{"01 superseded", "02 superseded", "03 deployed"}, h.history())
	b.tab(h.ns, h.name, "helm-history", nil).says("Rollback to 1")
}

// Old revisions go as the helm command has them go. Who may not delete Secrets can
// roll back nevertheless.
func TestHelmPage_History(t *testing.T) {
	a := connected(t, realapi.Limited)
	h := a.helmCommand(a.namespace(), "web")
	must(t, h.install(shop("1.0.0", webMap), colour("red")))
	for range 9 {
		must(t, h.upgrade(shop("1.0.0", webMap), colour("blue")))
	}
	a.allow(h.ns, []string{"secrets", "configmaps"}, "get", "list", "watch", "create", "update", "patch")
	a.eventually("the right to roll back", func() bool { return a.Helm.GetReleasePermissions(a.ctx, a.id, h.ns).CanRollback })
	testza.AssertEqual(t, services.ActionDone, a.ended(a.rollbackDialog(h.ns, h.name, 1).click(rollBack, nil)).Status)
	testza.AssertLen(t, h.history(), 11)

	admin := connected(t, realapi.Admin)
	testza.AssertEqual(t, services.ActionDone, admin.ended(admin.rollbackDialog(h.ns, h.name, 9).click(rollBack, nil)).Status)
	testza.AssertLen(t, h.history(), 12, "nothing was ever deleted, so somebody wants all of them")
	_, err := h.cfg.Releases.Delete(h.name, 1)
	must(t, err)
	testza.AssertEqual(t, services.ActionDone, admin.ended(admin.rollbackDialog(h.ns, h.name, 8).click(rollBack, nil)).Status)
	testza.AssertLen(t, h.history(), 11, "the oldest went")
}

// What the page offers goes by what the user may do, and says why it does not.
func TestHelmPage_WhoMayNot(t *testing.T) {
	a := connected(t, realapi.Limited)
	h := a.helmCommand(a.namespace(), "web")
	must(t, h.install(shop("1.0.0", webMap), colour("red")))
	must(t, h.upgrade(shop("2.0.0", webMap), colour("blue")))

	nothing := a.tab(h.ns, h.name, "helm-overview", nil)
	nothing.eventually("a refusal", func() bool { _ = nothing.text(); return nothing.state.Status == realtime.PanelError })
	testza.AssertContains(t, nothing.state.Message, "Not permitted")
	nothing.close()

	a.allow(h.ns, []string{"secrets", "configmaps"}, "get", "list", "watch")
	a.eventually("the release to be readable", func() bool {
		_, err := a.Resource.Engine().Get(a.ctx, a.id, helm.VirtualGVR, h.ns, h.name)
		return err == nil
	})
	a.tab(h.ns, h.name, "helm-history", nil).says("The cluster does not let you write Secrets here")
	a.tab(h.ns, h.name, "helm-overview", nil).says("The cluster does not let you delete Secrets here", "shop 2.0.0")
	res := a.rollbackDialog(h.ns, h.name, 1).click(rollBack, nil)
	testza.AssertEqual(t, services.RefusedPermission, res.Refusal, res.Message)

	a.allow(h.ns, []string{"secrets"}, "delete")
	a.eventually("the right to uninstall", func() bool { return a.Helm.GetReleasePermissions(a.ctx, a.id, h.ns).CanUninstall })
	res = a.uninstallDialog(h.ns, h.name).click(uninstall, map[string]any{"keepHistory": true})
	testza.AssertContains(t, res.Message, "does not let you update secrets", "it could not say that the release is gone")
	op := a.ended(a.uninstallDialog(h.ns, h.name).click(uninstall, nil))
	testza.AssertEqual(t, services.ActionFailed, op.Status)
	testza.AssertContains(t, op.Result, `cannot delete resource "configmaps"`)
	testza.AssertEqual(t, "blue", a.colour(h.ns))
}

// A release that nobody can read any more is still in the list, with its Secrets.
func TestHelmPage_Damaged(t *testing.T) {
	a := connected(t, realapi.Admin)
	h := a.helmCommand(a.namespace(), "web")
	must(t, h.install(shop("1.0.0", webMap), colour("red")))
	must(t, h.upgrade(shop("2.0.0", webMap), colour("blue")))
	damage := func(revision int) {
		_, err := a.kube.CoreV1().Secrets(h.ns).Patch(a.ctx, fmt.Sprintf("sh.helm.release.v1.web.v%d", revision), types.MergePatchType, []byte(`{"data":{"release":"H4sI"}}`), metav1.PatchOptions{})
		must(t, err)
	}
	v := a.view(realtime.Query{Scope: realtime.Scope{GVR: helm.VirtualGVR, Namespaces: []string{h.ns}}})
	overview := a.tab(h.ns, h.name, "helm-overview", nil).says("shop 2.0.0")
	damage(2)
	overview.says("Revision 2 cannot be read", "shop 1.0.0")
	res := a.tab(h.ns, h.name, "helm-history#rollback", map[string]any{"revision": "1", "status": "Superseded"}).says("sh.helm.release.v1.web.v2 holds no release").click(rollBack, nil)
	testza.AssertEqual(t, services.ActionRefused, res.Status, res.Message)
	damage(1)
	overview.says("This release cannot be read", "Unreadable", "sh.helm.release.v1.web.v2")
	testza.AssertNotContains(t, overview.text(), "Uninstall")
	a.tab(h.ns, h.name, "helm-history", nil).says("Revisions that cannot be read", "sh.helm.release.v1.web.v1")
	a.eventually("the release in the list", func() bool { return rows(v)["web"] != nil })
}

// A release may fill its Secret nearly.
func TestHelmPage_Large(t *testing.T) {
	a := connected(t, realapi.Admin)
	h := a.helmCommand(a.namespace(), "web")
	noise := func() string {
		raw := make([]byte, 280<<10)
		_, _ = rand.Read(raw)
		return "data: {noise: " + base64.StdEncoding.EncodeToString(raw) + "}\n"
	}
	must(t, h.install(shop("1.0.0", webMap, configMap("big", noise())), colour("red")))
	must(t, h.upgrade(shop("2.0.0", webMap, configMap("big", noise())), colour("blue")))
	secret, err := a.kube.CoreV1().Secrets(h.ns).Get(a.ctx, "sh.helm.release.v1.web.v2", getOptions)
	must(t, err)
	testza.AssertTrue(t, len(secret.Data["release"]) > 800<<10, "%d bytes", len(secret.Data["release"]))
	a.tab(h.ns, h.name, "helm-manifest", nil).says("name: web")
	d := a.rollbackDialog(h.ns, h.name, 1).says("ConfigMap/big")
	testza.AssertEqual(t, services.ActionDone, a.ended(d.click(rollBack, nil)).Status)
	testza.AssertEqual(t, "red", a.colour(h.ns))
}

func hook(version, kind, name, annotations, more string) string {
	return "apiVersion: " + version + "\nkind: " + kind + "\nmetadata:\n  name: " + name + "\n  annotations: {" + annotations + "}\n" + more
}

// Hooks run as the dialogs say, their policies hold, and what the folder crds of a
// chart brought stays.
func TestHelmPage_HooksAndCRDs(t *testing.T) {
	a := connected(t, realapi.Admin)
	h := a.helmCommand(a.namespace(), "web")
	group := h.ns + ".example.com"
	c := shop("1.0.0", webMap,
		hook("v1", "ConfigMap", "before", "helm.sh/hook: pre-rollback", ""), hook("v1", "ConfigMap", "after", "helm.sh/hook: post-delete", ""),
		hook("v1", "ConfigMap", "passing", "helm.sh/hook: pre-delete, helm.sh/hook-delete-policy: hook-succeeded", ""),
		"apiVersion: "+group+"/v1\nkind: Widget\nmetadata: {name: mine}\n")
	c.Files = append(c.Files, &common.File{Name: "crds/w.yaml", Data: []byte("apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {name: widgets." + group + "}\nspec: {group: " + group + ", scope: Cluster, names: {kind: Widget, plural: widgets}, versions: [{name: v1, served: true, storage: true, schema: {openAPIV3Schema: {type: object}}}]}\n")})
	must(t, h.install(c, colour("red")))
	must(t, h.upgrade(shop("2.0.0", webMap), colour("blue")))
	a.awaitKind(group + ".v1.widgets")

	d := a.rollbackDialog(h.ns, h.name, 1).says("Runs its hooks: ConfigMap before.")
	testza.AssertEqual(t, "Create", d.foretold()["Widget/mine"])
	op := a.ended(d.click(rollBack, nil))
	testza.AssertEqual(t, services.ActionDone, op.Status, op.Result)
	testza.AssertNotNil(t, a.objects(h.ns)["ConfigMap/before"])
	a.tab(h.ns, h.name, "helm-hooks", nil).says("pre-rollback", "Succeeded", "hook-succeeded")

	d = a.uninstallDialog(h.ns, h.name).says("Runs its hooks: ConfigMap passing, ConfigMap after.")
	op = a.ended(d.click(uninstall, map[string]any{"keepHistory": false, "noHooks": false}))
	testza.AssertEqual(t, services.ActionDone, op.Status, op.Result)
	left := a.objects(h.ns)
	testza.AssertEqual(t, []any{true, true, false}, []any{left["ConfigMap/after"] != nil, left["ConfigMap/before"] != nil, left["ConfigMap/passing"] != nil})
	_, err := a.dyn.Resource(parse(t, "apiextensions.k8s.io.v1.customresourcedefinitions")).Get(a.ctx, "widgets."+group, getOptions)
	must(t, err)
	widgets, err := a.dyn.Resource(parse(t, group+".v1.widgets")).List(a.ctx, listOptions)
	must(t, err)
	testza.AssertLen(t, widgets.Items, 0)
}

// logged is all that this process logs.
type logged struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *logged) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *logged) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// Nothing that a Secret of a release holds is on its page, in an answer or in the log.
func TestHelmPage_TellsNoSecret(t *testing.T) {
	log := &logged{}
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	a := connected(t, realapi.Admin)
	h := a.helmCommand(a.namespace(), "web")
	secret := func(name, more string) string {
		return "apiVersion: v1\nkind: Secret\nmetadata: {name: " + name + "}\n" + more
	}
	const holds = "stringData: {password: hunter2}\n"
	good := []string{webMap, "# hunter2\n" + secret("web", holds),
		"apiVersion: v1\nkind: List\nitems:\n- " + strings.ReplaceAll(strings.TrimSpace(secret("listed", holds)), "\n", "\n  "),
		hook("v1", "Secret", "hooked", "helm.sh/hook: 'pre-rollback,test'", holds),
		secret("binary", "data: {password: aHVudGVyMg==}\n") + "--- # another\n" + secret("second", holds)}
	must(t, h.install(shop("1.0.0", good...), colour("red")))
	// The API server says what it does not like.
	err := h.upgrade(shop("2.0.0", append(good, secret("bad", "stringData: {pin: 73519264}\n"))...), colour("blue"))
	testza.AssertContains(t, fmt.Sprint(err), "73519264", "or this shows nothing")
	beside := len(log.String())

	var texts []string
	look := func(revision string) {
		for tab, there := range map[string]string{
			"helm-overview": "Revision " + revision + " failed", "helm-history": "Compare " + revision, "helm-resources": "Objects of the release", "helm-hooks": "••••••••",
			"helm-manifest": "••••••••", "helm-values": "••••••••", "helm-notes": "The chart has no notes",
		} {
			texts = append(texts, a.tab(h.ns, h.name, tab, nil).says(there).text())
		}
	}
	a.tab(h.ns, h.name, "helm-overview", nil).says("Revision 2 failed", "expected string")
	look("2")
	texts = append(texts, a.tab(h.ns, h.name, "helm-history#compare", map[string]any{"newer": "2", "than": "1"}).says("••••••••").text())
	op := a.ended(a.rollbackDialog(h.ns, h.name, 2).click(rollBack, nil))
	testza.AssertEqual(t, services.ActionFailed, op.Status)
	testza.AssertContains(t, op.Result, "expected string")
	look("3")
	recent, _ := json.Marshal([]any{a.Plugin.Operations(), a.Plugin.RecentActions(ui.App)})
	own := log.String()[beside:]
	testza.AssertContains(t, own, `Rollback \"web\" failed`)
	for _, text := range append(texts, string(recent), own) {
		for _, value := range []string{"hunter2", "aHVudGVyMg", "73519264", "7.3519264e"} {
			if i := strings.Index(text, value); i >= 0 {
				t.Errorf("%s in …%s…", value, text[max(0, i-300):min(len(text), i+40)])
			}
		}
	}
}

// klados that is closed in the middle of a rollback lets Helm finish. What still waits
// after 10 seconds fails, and is no action in progress for ever after.
func TestHelmPage_Interrupted(t *testing.T) {
	a := connected(t, realapi.Admin)
	quick, slow := a.helmCommand(a.namespace(), "web"), a.helmCommand(a.namespace(), "web")
	// Nothing runs a Job here.
	never := hook("batch/v1", "Job", "never", "helm.sh/hook: pre-rollback", "spec: {template: {spec: {restartPolicy: Never, containers: [{name: a, image: a}]}}}\n")
	for h, c := range map[*helmCommand]*chart.Chart{quick: shop("1.0.0", webMap), slow: shop("1.0.0", webMap, never)} {
		must(t, h.install(c, colour("red")))
		must(t, h.upgrade(shop("2.0.0", webMap), colour("blue")))
	}
	testza.AssertEqual(t, services.ActionRunning, a.rollbackDialog(slow.ns, slow.name, 1).click(rollBack, nil).Status)
	a.tab(slow.ns, slow.name, "helm-overview", nil).says("Roll back web to revision 1…", "Pending Rollback", "When you quit klados")
	a.eventually("the hook", func() bool {
		_, err := a.kube.BatchV1().Jobs(slow.ns).Get(a.ctx, "never", getOptions)
		return err == nil
	})
	testza.AssertEqual(t, services.ActionRunning, a.rollbackDialog(quick.ns, quick.name, 1).click(rollBack, nil).Status)
	a.eventually("the rollback to begin", func() bool { return len(quick.history()) == 3 })
	began := time.Now()
	a.Shutdown()
	testza.AssertTrue(t, time.Since(began) < 16*time.Second, "%s", time.Since(began))
	testza.AssertEqual(t, []string{"01 superseded", "02 superseded", "03 deployed"}, quick.history())
	testza.AssertEqual(t, []string{"01 superseded", "02 deployed", "03 failed"}, slow.history())

	b := connected(t, realapi.Admin)
	b.tab(slow.ns, slow.name, "helm-overview", nil).says("Revision 3 failed", "Revision 2 is the last that was deployed", "klados was closed before Helm was done")
	testza.AssertEqual(t, "blue", b.colour(slow.ns))
	must(t, slow.upgrade(shop("3.0.0", webMap), colour("green")))
}

// A change of how the cluster is connected to ends what Helm waits for, and leaves no
// action in progress for ever either.
func TestHelmPage_ConnectionChanges(t *testing.T) {
	a := connected(t, realapi.Admin)
	h := a.helmCommand(a.namespace(), "web")
	// Nothing runs a Job here.
	never := hook("batch/v1", "Job", "never", "helm.sh/hook: pre-rollback", "spec: {template: {spec: {restartPolicy: Never, containers: [{name: a, image: a}]}}}\n")
	must(t, h.install(shop("1.0.0", webMap, never), colour("red")))
	must(t, h.upgrade(shop("2.0.0", webMap), colour("blue")))
	res := a.rollbackDialog(h.ns, h.name, 1).click(rollBack, nil)
	a.eventually("the hook", func() bool {
		_, err := a.kube.BatchV1().Jobs(h.ns).Get(a.ctx, "never", getOptions)
		return err == nil
	})
	must(t, a.Config.UpdateClusterSettings(a.id, config.ClusterSettingsPatch{InsecureSkipTLSVerify: config.Optional[bool]{Set: true, Value: new(true)}}))
	op := a.ended(res)
	testza.AssertEqual(t, services.ActionFailed, op.Status)
	testza.AssertContains(t, op.Result, "The connection to the cluster was closed before Helm was done")
	testza.AssertEqual(t, []string{"01 superseded", "02 deployed", "03 failed"}, h.history())
	must(t, h.upgrade(shop("3.0.0", webMap), colour("green")))
}

// Helm that was killed leaves the release pending. The page says so, and a rollback
// has it go on.
func TestHelmPage_Pending(t *testing.T) {
	a := connected(t, realapi.Admin)
	h := a.helmCommand(a.namespace(), "web")
	must(t, h.install(shop("1.0.0", webMap), colour("red")))
	last, err := h.cfg.Releases.Last(h.name)
	must(t, err)
	pending := *last.(*helmrelease.Release)
	pending.Version, pending.Info = 2, &helmrelease.Info{Status: "pending-upgrade", LastDeployed: time.Now()}
	must(t, h.cfg.Releases.Create(&pending))
	testza.AssertContains(t, fmt.Sprint(h.upgrade(shop("2.0.0", webMap), colour("blue"))), "another operation")
	a.tab(h.ns, h.name, "helm-overview", nil).says("Helm is in the middle of an action: Pending Upgrade", "such as 1")
	op := a.ended(a.rollbackDialog(h.ns, h.name, 1).click(rollBack, nil))
	testza.AssertEqual(t, services.ActionDone, op.Status, op.Result)
	must(t, h.upgrade(shop("2.0.0", webMap), colour("blue")))
	testza.AssertEqual(t, "blue", a.colour(h.ns))
}
