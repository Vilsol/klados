package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const gvrBudgets, gvrWidgets = "policy.v1.poddisruptionbudgets", "example.com.v1.widgets"

// all is a cluster with every kind that has a panel, and some nodes.
func all() map[string]synthetic.Config {
	cfg := uitest.Pods(30)
	cfg.BareKinds, cfg.Count[synthetic.GVRConfigMaps], cfg.Count[synthetic.GVRSecrets], cfg.Count[synthetic.GVRNodes] = 2, 1, 1, 1
	return map[string]synthetic.Config{"prod": cfg}
}

func (r *rig) nth(gvr string, i int) shell.ObjectID {
	api := r.m.Clusters["prod"].API
	return shell.ObjectID{GVR: gvr, Namespace: api.Namespace(gvr, i), Name: api.Name(gvr, i)}
}

// openOn is a client that shows an object.
func openOn(t *testing.T, gvr string, i int) *rig {
	t.Helper()
	r := open(t, uitest.New(t, all()), 1280, 800)
	r.sh.OpenCluster(r.id("prod"))
	r.rows(30)
	r.until("the kinds", func() bool { return r.sh.Snapshot().KindsKnown })
	r.sh.OpenObject(r.nth(gvr, i))
	r.until("the page", func() bool { return r.page != nil && r.held.page == nil && settled(r.tab()) })
	return r
}

func (r *rig) labels() (out []string) {
	for _, t := range r.page.tabs {
		out = append(out, t.Label)
	}
	return out
}

// The bars are those of the web app, without what is not there yet.
func TestTabsOfKinds(t *testing.T) {
	r := openOn(t, synthetic.GVRPods, 0)
	testza.AssertEqual(t, []string{"Overview", "Logs", "Terminal", "Related", "Events", "Metrics", "YAML", "Drift"}, r.labels())
	for gvr, want := range map[string]string{
		"core.v1.resourcequotas":                  "Overview Usage Events YAML Drift",
		"core.v1.limitranges":                     "Overview Limits Events YAML Drift",
		"autoscaling.v2.horizontalpodautoscalers": "Overview Scaling Related Events Metrics YAML Drift",
		gvrBudgets:                         "Overview Budget Related Events YAML Drift",
		"storage.k8s.io.v1.storageclasses": "Overview Parameters Events YAML Drift",
		gvrWidgets:                         "Overview YAML Events Conditions Related Drift",
		synthetic.GVRDeployments:           "Overview Pods Details Related Logs Events Metrics YAML Drift",
	} {
		r.sh.OpenObject(r.nth(gvr, 0))
		r.until(gvr, func() bool { return r.page.o.ID.GVR == gvr && len(r.page.tabs) > 0 && settled(r.tab()) })
		testza.AssertEqual(t, want, strings.Join(r.labels(), " "), gvr)
		testza.AssertLen(t, r.w.TestDuplicateIDs(), 0, gvr)
	}
}

// Somebody without a mouse goes through all there is of a pod.
func TestAPodByKeyboard(t *testing.T) {
	u := start(t, uitest.New(t, all()))
	u.press("Enter")
	u.isAt("grid", "Pods")
	u.click("button", "Name")
	u.seesRows(0, pod)
	u.press("Home", "Enter")
	u.sees("tab", "Events")
	u.isAt("grid", "Pods")
	u.press("Enter")
	u.isAt("group", "Overview of Pod "+pod(0))
	u.sees("button", "ReplicaSet…")
	u.press("Ctrl+PageDown", "Ctrl+PageDown", "Ctrl+PageDown", "Ctrl+PageDown")
	u.isAt("group", "Events of Pod "+pod(0))
	u.sees("text", "No events found.")
	u.press("Shift+Tab")
	u.isAt("tab", "Drift")
	u.press("Left", "Left", "Left", "Left", "Left", "Left", "Left")
	u.isAt("tab", "Overview")
	u.press("End", "Left")
	u.isAt("tab", "YAML")
	u.sees("textarea", "YAML of Pod "+pod(0))
	u.press("Home", "Enter")
	u.isAt("group", "Overview of Pod "+pod(0))
	u.press("Escape")
	u.misses("group", "Pod "+pod(0))
	u.isAt("grid", "Pods")
}

// The links of an overview lead to the objects they name, and back.
func TestLinksOfAnOverview(t *testing.T) {
	u := start(t, uitest.New(t, all()))
	u.click("item", "prod")
	u.click("button", "Name")
	u.click("item", pod(0))
	r := u.client
	r.until("the node", func() bool { return settled(r.tab()) })
	rec := r.page.o.Detail.Record
	cell, _ := rec.Cell("overview:Node")
	node := cell.Str()
	testza.AssertNotEqual(t, "", node)
	u.click("link", node)
	u.sees("group", "Overview of Node "+node)
	u.press("Alt+Left")
	u.sees("group", "Overview of Pod "+pod(0))
	u.click("link", rec.Namespace)
	u.sees("group", "Overview of Namespace "+rec.Namespace)
}

// A template is evaluated for as long as somebody looks at its tab.
// While its object is on its way a tab says that it loads, and is no empty page.
func TestATabThatLoads(t *testing.T) {
	m := uitest.New(t, all())
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	_, release := m.Clusters["prod"].Hold(func(r *http.Request) bool { return strings.Contains(r.URL.Path, "/poddisruptionbudgets") })
	budget := u.client.nth(gvrBudgets, 0)
	u.client.sh.OpenObject(budget)
	u.sees("group", "Overview of PodDisruptionBudget "+budget.Name)
	u.sees("image", "Loading")
	release()
	u.misses("image", "Loading")
	u.sees("button", "Add label")
}

func TestATemplateTab(t *testing.T) {
	r := openOn(t, gvrBudgets, 0)
	testza.AssertLen(t, r.page.open, 1, "a tab is opened when it is first shown")
	r.click("object:tab-pdb")
	r.reads("pdb")
	budget := r.tab().(*panelTab)
	testza.AssertFalse(t, budget.req.Host.Hidden)
	testza.AssertNil(t, budget.state.Ended)
	testza.AssertTrue(t, len(budget.state.Model) > 0)

	r.click("object:tab-events")
	r.reads(detail.Events)
	testza.AssertTrue(t, budget.req.Host.Hidden)
	r.click("object:tab-pdb")
	testza.AssertFalse(t, budget.req.Host.Hidden)
	testza.AssertEqual(t, budget, r.tab(), "it stays open")

	// The next object of the kind has the same tab, with a panel of its own.
	r.sh.OpenObject(r.nth(gvrBudgets, 1))
	r.until("the next", func() bool { return r.page.o.ID == r.nth(gvrBudgets, 1) && r.page.on == "pdb" && settled(r.tab()) })
	testza.AssertNotEqual(t, budget.id, r.tab().(*panelTab).id)
	_, ok := budget.shown()
	testza.AssertFalse(t, ok, "nothing can be done in what is closed")

	// Another kind has its own, and a page that was closed does not matter.
	r.sh.OpenObject(r.nth(synthetic.GVRPods, 0))
	r.reads(detail.Overview)
	r.sh.CloseObject()
	r.sh.OpenObject(r.nth(gvrBudgets, 0))
	r.reads("pdb")
}

// The place in a tab is there again after another tab, and the next object
// begins at its top.
func TestScrollPlaceOfTabs(t *testing.T) {
	r := openOn(t, synthetic.GVRPods, 0)
	r.resize(1280, 400)
	id := r.tab().FocusID()
	r.w.ScrollVerticalBy(id, -120)
	r.settle()
	at := r.w.ScrollVerticalOffset(id)
	testza.AssertNotEqual(t, float32(0), at)
	r.toYAML()
	r.click("object:tab-overview")
	r.reads(detail.Overview)
	testza.AssertEqual(t, at, r.w.ScrollVerticalOffset(id))
	r.sh.OpenObject(r.nth(synthetic.GVRPods, 1))
	r.until("the next", func() bool { return r.page.o.ID.Name == pod(1) && settled(r.tab()) })
	testza.AssertEqual(t, float32(0), r.w.ScrollVerticalOffset(r.tab().FocusID()))
}

// While the next object loads, what was there stays; if that takes long, it
// goes and the new page says what it waits for.
func TestNothingFlashes(t *testing.T) {
	r := openOn(t, synthetic.GVRPods, 0)
	clock := time.Now()
	r.now = func() time.Time { return clock }
	budget := r.nth(gvrBudgets, 0)
	held, release := r.m.Clusters["prod"].Hold(func(req *http.Request) bool { return strings.Contains(req.URL.Path, "poddisruptionbudgets") })
	r.sh.OpenObject(budget)
	<-held
	r.settle()
	testza.AssertTrue(t, r.shows(pod(0)), "a moment later nothing has changed")
	testza.AssertFalse(t, r.shows(budget.Name))
	clock = clock.Add(holding)
	r.settle()
	testza.AssertTrue(t, r.shows(budget.Name))
	testza.AssertFalse(t, r.shows("payments"))
	release()
	r.see("No annotations.")

	// The same for a tab: the bar follows the click, the content comes when it is
	// there.
	r.click("object:tab-yaml")
	testza.AssertEqual(t, detail.YAML, r.page.on)
	r.reads(detail.YAML)
	testza.AssertNil(t, r.held.page)
}

func TestAnObjectThatGoes(t *testing.T) {
	r := openOn(t, synthetic.GVRPods, 3)
	api := r.m.Clusters["prod"].API
	uid := r.page.o.Seen.Record.UID
	testza.AssertNoError(t, api.Delete(synthetic.GVRPods, 3))
	r.see(gone)
	testza.AssertTrue(t, r.shows("payments"), "what there was stays")
	testza.AssertEqual(t, gone, r.tab().(*panelTab).off())

	testza.AssertNoError(t, api.Create(synthetic.GVRPods, 3))
	r.see("deleted and created again")
	testza.AssertFalse(t, r.shows(gone))
	testza.AssertNotEqual(t, uid, r.page.o.Seen.Record.UID)

	r.sh.OpenObject(shell.ObjectID{GVR: synthetic.GVRPods, Namespace: api.Namespace(synthetic.GVRPods, 0), Name: "never"})
	r.see("Pod never was not found")
	testza.AssertEqual(t, []string{"Overview", "Logs", "Terminal", "Related", "Events", "Metrics", "YAML", "Drift"}, r.labels())
}

func TestAnObjectThatMayNotBeRead(t *testing.T) {
	m := uitest.New(t, all())
	forbid(m.Clusters["prod"], "/poddisruptionbudgets")
	r := open(t, m, 1280, 800)
	r.sh.OpenCluster(r.id("prod"))
	r.rows(30)
	r.sh.OpenObject(r.nth(gvrBudgets, 0))
	r.see("cannot be shown")
	r.click("object:tab-pdb")
	r.see("cannot be shown")
	r.click("object:tab-events")
	r.see("cannot be shown")
	r.sh.OpenObject(r.nth(synthetic.GVRPods, 0))
	r.see("payments")
}

// While the cluster cannot be reached the page keeps what it has, on every tab,
// and says so; then it goes on.
func TestAnObjectInAnOutage(t *testing.T) {
	r := openOn(t, synthetic.GVRPods, 0)
	prod := r.m.Clusters["prod"]
	is := func(want cluster.ConnectionStatus) {
		t.Helper()
		r.until(want.String(), func() bool { kc, _ := r.sh.Snapshot().Context(prod.ID); return kc.Status == want })
	}
	prod.Net.Refuse()
	is(cluster.StatusError)
	r.see("last known state")
	testza.AssertTrue(t, r.shows("payments"))
	r.click("object:tab-events")
	r.settle()
	testza.AssertTrue(t, r.shows("last known state"))
	prod.Net.Restore()
	is(cluster.StatusConnected)
	r.until("the note to go", func() bool { return !r.shows("last known state") })
	r.reads(detail.Events)
	testza.AssertNoError(t, prod.API.Update(synthetic.GVRPods, 0))
	r.click("object:tab-overview")
	r.reads(detail.Overview)
}

// A panel that fails says so in its tab, and can be opened again; the others go
// on.
func TestAPanelThatFails(t *testing.T) {
	r := openOn(t, gvrBudgets, 0)
	of := r.tabsOf
	r.tabsOf = func(d *resource.Descriptor) []detail.Tab {
		return slices.Insert(of(d), 1, detail.Tab{ID: "none", Label: "None", Plugin: "@klados"})
	}
	r.changed(r.w)
	r.settle()
	r.click("object:tab-none")
	r.see(`has no detailTab template "none"`)
	r.see("Try again")
	r.click(r.tab().FocusID() + "-again")
	r.see(`has no detailTab template "none"`)
	r.click("object:tab-pdb")
	r.reads("pdb")
	testza.AssertFalse(t, r.shows("Try again"))
	r.key(gui.KeyEscape, 0)
	testza.AssertNil(t, r.page)
}

// fill gives the first object of a kind what a fixture of the conformance suite
// has in it.
func (r *rig) fill(gvr, fixture string) {
	r.Helper()
	data, err := os.ReadFile("../../../testdata/ui-conformance/fixtures/klados/" + fixture + ".json")
	testza.AssertNoError(r, err)
	var body map[string]any
	testza.AssertNoError(r, json.Unmarshal(data, &body))
	delete(body, "metadata")
	r.patch(gvr, body)
}

// patch changes the first object of a kind.
func (r *rig) patch(gvr string, body map[string]any) {
	r.Helper()
	data, err := json.Marshal(body)
	testza.AssertNoError(r, err)
	id := r.nth(gvr, 0)
	g, err := resource.ParseGVR(gvr)
	testza.AssertNoError(r, err)
	path := "/apis/" + g.Group + "/" + g.Version
	if g.Group == "" {
		path = "/api/" + g.Version
	}
	if id.Namespace != "" {
		path += "/namespaces/" + id.Namespace
	}
	req := httptest.NewRequest(http.MethodPatch, path+"/"+g.Resource+"/"+id.Name, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/merge-patch+json")
	rec := httptest.NewRecorder()
	r.m.Clusters["prod"].API.Handler().ServeHTTP(rec, req)
	testza.AssertEqual(r, http.StatusOK, rec.Code, rec.Body.String())
}

// pages are objects with something in the tab of their kind.
var pages = []struct{ gvr, fixture, tab, says string }{
	{"core.v1.resourcequotas", "resourcequota", "resourcequota", "requests.cpu"},
	{"core.v1.limitranges", "limitrange", "limitrange", "Container"},
	{"autoscaling.v2.horizontalpodautoscalers", "hpa", "hpa", "requests_per_second"},
	{synthetic.GVRConfigMaps, "configmap", "configmap", "start.sh"},
	{gvrBudgets, "pdb", "pdb", "Disruptions Allowed"},
	{"storage.k8s.io.v1.storageclasses", "storageclass", "sc-parameters", "type"},
	{gvrWidgets, "widget", "conditions", "Ready"},
	{synthetic.GVRSecrets, "secret", "secret", "kubernetes.io/tls"},
	{"storage.k8s.io.v1.csidrivers", "csidriver", "csi-capabilities", "Persistent, Ephemeral"},
	{"apiextensions.k8s.io.v1.customresourcedefinitions", "crd-schema", "crd-schema", "What the widget is to be like."},
	{"core.v1.services", "service", "service", "9090"},
	{"networking.k8s.io.v1.ingresses", "ingress", "ingress", "shop.example.com"},
	{"networking.k8s.io.v1.networkpolicies", "networkpolicy", "netpol", "track"},
	{"discovery.k8s.io.v1.endpointslices", "endpointslice", "endpointslice", "10.0.1.12"},
	{"rbac.authorization.k8s.io.v1.clusterroles", "clusterrole", "rules", "pods/log"},
	{"rbac.authorization.k8s.io.v1.rolebindings", "rolebinding", "binding", "jane@example.com"},
	{"core.v1.serviceaccounts", "serviceaccount", "serviceaccount", "registry-login"},
	{"admissionregistration.k8s.io.v1.validatingwebhookconfigurations", "webhookconfiguration", "webhooks", "NoneOnDryRun"},
	{synthetic.GVRDeployments, "deployment", "deployment-detail", "25%"},
	{synthetic.GVRNodes, "node", "node", "dedicated"},
	{"apiextensions.k8s.io.v1.customresourcedefinitions", "crd", "crd", "v1alpha1"},
}

// klados' own templates are drawn with what the object has, as in the web app.
func TestTemplatesOfKinds(t *testing.T) {
	r := openOn(t, synthetic.GVRPods, 0)
	for _, p := range pages {
		r.fill(p.gvr, p.fixture)
		r.chosen[p.gvr] = p.tab
		r.sh.OpenObject(r.nth(p.gvr, 0))
		r.until(p.gvr, func() bool { return r.page.o.ID.GVR == p.gvr && r.held.page == nil && settled(r.tab()) })
		testza.AssertEqual(t, p.tab, r.page.on)
		r.see(p.says)
	}
}

// TestScreensOfPages keeps pictures for a person to look at, beside those of the
// web app for the same objects.
func TestScreensOfPages(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for theme, th := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
		for _, size := range []struct {
			name          string
			width, height int
			scale         float32
		}{{"1280", 1280, 800, 1}, {"4k", 1920, 1080, 2}} {
			r := open(t, uitest.New(t, all()), size.width, size.height)
			r.w.SetTheme(th)
			_, err := soft.NewRenderer(r.w, size.scale)
			testza.AssertNoError(t, err)
			r.sh.OpenCluster(r.id("prod"))
			r.rows(30)
			r.until("the kinds", func() bool { return r.sh.Snapshot().KindsKnown })
			shot := func(gvr, tab string) {
				r.sh.OpenKind(gvr)
				r.until("the rows", func() bool { return r.list != nil && r.sh.List().GVR == gvr && r.list.T.Total() > 0 })
				r.chosen[gvr] = tab
				r.sh.OpenObject(r.nth(gvr, 0))
				r.until(gvr, func() bool { return r.page != nil && r.page.on == tab && r.held.page == nil && settled(r.tab()) })
				name := gvr[strings.LastIndexByte(gvr, '.')+1:] + "-" + tab + "-" + theme + "-" + size.name
				r.shot(name+"-beside", size.scale)
				r.sh.SetFull(true)
				r.shot(name+"-full", size.scale)
				r.sh.SetFull(false)
			}
			shot(synthetic.GVRPods, detail.Overview)
			for _, p := range pages {
				r.fill(p.gvr, p.fixture)
				shot(p.gvr, p.tab)
			}
			shot(gvrBudgets, detail.Overview)
			testza.AssertNoError(t, r.m.Clusters["prod"].API.Delete(synthetic.GVRPods, 0))
			shotGone := "pods-gone-" + theme + "-" + size.name
			r.sh.OpenKind(synthetic.GVRPods)
			r.sh.OpenObject(r.nth(synthetic.GVRPods, 1))
			r.until("a pod", func() bool { return r.page != nil && r.held.page == nil && settled(r.tab()) })
			testza.AssertNoError(t, r.m.Clusters["prod"].API.Delete(synthetic.GVRPods, 1))
			r.see(gone)
			r.shot(shotGone, size.scale)
		}
	}
}

// One word for one state: the bar and the object say the same.
func TestAnOutageHasOneWord(t *testing.T) {
	u, prod, _ := workload(t, 1)
	prod.Net.Refuse()
	u.sees("button", "Connection: unreachable. What can be done")
	u.sees("text", "The cluster is unreachable; showing the last known state")
	prod.Net.Restore()
	u.misses("text", "The cluster is unreachable; showing the last known state")
}
