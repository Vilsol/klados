package detail_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/detail/detailtest"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

func ids(tabs []detail.Tab) (out []string) {
	for _, t := range tabs {
		out = append(out, t.ID)
	}
	return out
}

func TestTabs(t *testing.T) {
	of := func(panels ...string) []string { return ids(detail.Tabs(&resource.Descriptor{DetailPanels: panels})) }
	testza.AssertEqual(t, []string{"overview", "logs", "terminal", "events", "metrics", "yaml", "drift"}, of("overview", "containers", "logs", "terminal", "labels", "events", "metrics", "yaml"), "in the order of the kind, without what is a part of the overview or not there yet")
	testza.AssertEqual(t, []string{"overview", "yaml", "events", "conditions", "related", "drift"}, of("overview", "yaml", "events", "conditions", "metadata", "related", "drift", "status"))
	testza.AssertEqual(t, []string{"yaml"}, of(), "a kind without a page in the web app")
	testza.AssertEqual(t, []string{"overview", "yaml"}, ids(detail.Tabs(&resource.Descriptor{Version: "v1", Resource: "events"})))
	tabs := detail.Tabs(&resource.Descriptor{DetailPanels: []string{"overview", "hpa"}})
	testza.AssertEqual(t, detail.Tab{ID: "hpa", Label: "Scaling", Plugin: ui.App}, tabs[1])
	testza.AssertEqual(t, detail.Tab{ID: "overview", Label: "Overview"}, tabs[0])
}

func TestFollowed(t *testing.T) {
	var f detail.Followed
	is := func(want detail.Phase, message string, down bool) {
		t.Helper()
		got, said := f.State(down)
		testza.AssertEqual(t, want, got)
		testza.AssertContains(t, said, message)
	}
	rec := func(uid string) *realtime.Record { return &realtime.Record{UID: uid} }
	in := func(s realtime.SourceState) realtime.Status { return realtime.Status{State: s} }
	is(detail.Loading, "", false)
	f.See(backend.Object{Status: in(realtime.StateLive)})
	is(detail.Missing, "Not found", false)
	f.See(backend.Object{Status: in(realtime.StateForbidden)})
	is(detail.Refused, "not allowed", false)
	f.See(backend.Object{Record: rec("1"), Status: in(realtime.StateSyncing)})
	is(detail.Live, "", false)
	is(detail.Behind, "last known", true)
	f.See(backend.Object{Status: in(realtime.StateDisconnected)})
	is(detail.Behind, "last known", false)
	f.See(backend.Object{Status: in(realtime.StateRelisting)})
	is(detail.Behind, "", false)
	f.See(backend.Object{Status: in(realtime.StateLive)})
	is(detail.Gone, "no longer exists", false)
	testza.AssertEqual(t, "1", f.Record.UID, "what there was of it stays")
	testza.AssertFalse(t, f.Replaced)
	f.See(backend.Object{Record: rec("2"), Status: in(realtime.StateLive)})
	is(detail.Live, "", false)
	testza.AssertTrue(t, f.Replaced)
}

// settle runs what was posted, and what that posted.
func settle(loop *uitest.Loop) {
	for range 8 {
		loop.Drain()
	}
}

// world is a cluster and its UI goroutine.
func world() (*detailtest.Cluster, *uitest.Loop) {
	loop := uitest.NewLoop()
	c := &detailtest.Cluster{Post: loop.Post}
	c.Place.Context, c.Place.Access = "a", json.RawMessage(`"app"`)
	return c, loop
}

const web = `{"metadata":{"uid":"u1","name":"web","namespace":"shop","ownerReferences":[{"apiVersion":"apps/v1","kind":"ReplicaSet","name":"rs","controller":true}]}}`

func at(c *detailtest.Cluster, gvr, name string) realtime.ObjectRef {
	c.Place.Object.GVR, c.Place.Object.Namespace, c.Place.Object.Name = gvr, "shop", name
	return realtime.ObjectRef{Context: "a", GVR: gvr, Namespace: "shop", Name: name}
}

func names(h *detail.Host) (out []string) {
	for _, o := range h.Owners {
		out = append(out, o.Ref.Name)
	}
	return out
}

func TestOwners(t *testing.T) {
	c, loop := world()
	c.Set("core.v1.pods", web)
	c.Set("apps.v1.replicasets", `{"metadata":{"uid":"u2","name":"rs","namespace":"shop","ownerReferences":[{"apiVersion":"v1","kind":"Other","name":"x"},{"apiVersion":"apps/v1","kind":"Deployment","name":"dep","controller":true}]}}`)
	changes := 0
	h := c.Site("").Open(context.Background(), "metadata", at(c, "core.v1.pods", "web"), func() { changes++ })
	settle(loop)
	testza.AssertEqual(t, []string{"rs", "dep"}, names(h), "one after the other, by the one that controls it")
	testza.AssertEqual(t, 3, c.Watched())
	c.Changed()
	settle(loop)
	testza.AssertEqual(t, 3, c.Watched(), "the same owners are not looked up again")

	h.Stop()
	testza.AssertEqual(t, 0, c.Watched())
	testza.AssertEqual(t, []string{"rs", "dep"}, names(h))
	c.Set("core.v1.pods", `{"metadata":{"uid":"u1","name":"web","namespace":"shop"}}`)
	changes = 0
	c.Changed()
	settle(loop)
	testza.AssertEqual(t, 0, changes, "stopped")
	h.Start(context.Background())
	settle(loop)
	testza.AssertLen(t, h.Owners, 0)
	testza.AssertEqual(t, 1, c.Watched())
}

func event(n int, uid, kind, message, at string) string {
	return fmt.Sprintf(`{"metadata":{"uid":"e%d","name":"e%d","namespace":"shop"},"involvedObject":{"uid":%q},"type":%q,"message":%q,"lastTimestamp":%q}`, n, n, uid, kind, message, at)
}

func TestEvents(t *testing.T) {
	c, loop := world()
	c.Set("core.v1.pods", web)
	c.Set("core.v1.events", event(1, "u1", "Normal", "Successfully assigned shop/web to node-1.", "2026-12-20T10:00:00Z"))
	c.Set("core.v1.events", event(2, "u1", "Warning", "Back-off", "2026-12-20T11:00:00Z"))
	c.Set("core.v1.events", event(3, "u9", "Warning", "of another", "2026-12-20T12:00:00Z"))
	h := c.Site("").Open(context.Background(), detail.Events, at(c, "core.v1.pods", "web"), func() {})
	testza.AssertFalse(t, h.EventsRest.Known)
	settle(loop)
	testza.AssertEqual(t, 2, h.Total)
	testza.AssertEqual(t, "Back-off", h.Events[0].Message, "the newest first")
	testza.AssertLen(t, h.Chosen("Warning"), 1)
	testza.AssertEqual(t, 1, h.Events[0].Count)
	testza.AssertEqual(t, h.Events[0].Last, h.Events[0].First)
	n := h.Events[1].Names[0]
	testza.AssertEqual(t, "node-1", h.Events[1].Message[n.From:n.To])
	testza.AssertEqual(t, realtime.ObjectRef{Context: "a", GVR: "core.v1.nodes", Name: "node-1"}, n.Ref)

	h.Stop()
	testza.AssertEqual(t, 0, c.Watched())
	c.State = "syncing"
	h.Start(context.Background())
	settle(loop)
	testza.AssertLen(t, h.Events, 2, "what there was stays until there is an answer")

	// Another object of the name has events of its own.
	c.State = ""
	c.Set("core.v1.pods", `{"metadata":{"uid":"u9","name":"web","namespace":"shop"}}`)
	c.Changed()
	settle(loop)
	testza.AssertLen(t, h.Events, 1)
	testza.AssertEqual(t, "of another", h.Events[0].Message)
	testza.AssertTrue(t, h.Object.Replaced)
	testza.AssertEqual(t, 2, c.Watched())
}

func TestRelated(t *testing.T) {
	c, loop := world()
	c.Set("apps.v1.deployments", `{"metadata":{"uid":"d","name":"web","namespace":"shop"}}`)
	for i := range 3 {
		c.Set("apps.v1.replicasets", fmt.Sprintf(`{"metadata":{"uid":"r%d","name":"web-%d","namespace":"shop","ownerReferences":[{"uid":"d"}]}}`, i, i))
	}
	h := c.Site("").Open(context.Background(), detail.Related, at(c, "apps.v1.deployments", "web"), func() {})
	settle(loop)
	testza.AssertLen(t, h.Related, 1)
	testza.AssertEqual(t, 3, h.Related[0].Total)
	testza.AssertEqual(t, "web-0", h.Related[0].Rows[0].Name)
	testza.AssertEqual(t, "Cluster disconnected", h.Related[0].Rest.Now(true).Label)
	c.State = "forbidden"
	c.Changed()
	settle(loop)
	testza.AssertTrue(t, h.Related[0].Rest.Blocked)
}

func TestAllowed(t *testing.T) {
	c, _ := world()
	at(c, "core.v1.pods", "web")
	ref := func(gvr, name string) *model.Ref {
		ns := "shop"
		return &model.Ref{Gvr: &gvr, Namespace: &ns, Name: name}
	}
	allowed := func(block string, r *model.Ref) (bool, string) {
		_, own, refused := c.Site("example").Allowed(block, r)
		return own, refused
	}
	own, refused := allowed("metadata", ref("core.v1.pods", "web"))
	testza.AssertTrue(t, own)
	testza.AssertEqual(t, "", refused)
	own, refused = allowed(detail.Events, ref("core.v1.pods", "db"))
	testza.AssertFalse(t, own)
	testza.AssertEqual(t, "", refused, "klados' own panels show the events of any object")
	_, refused = allowed("metadata", ref("core.v1.pods", "db"))
	testza.AssertContains(t, refused, "only the panel's own object")
	c.Place.Access = json.RawMessage(`{}`)
	_, refused = allowed(detail.Events, ref("core.v1.pods", "db"))
	testza.AssertContains(t, refused, "is not permitted to list core.v1.events")
	_, refused = allowed(detail.Events, nil)
	testza.AssertEqual(t, "it names no object", refused)
	for _, block := range []string{detail.Logs, detail.Terminal} {
		_, refused = allowed(block, ref("core.v1.pods", "web"))
		testza.AssertContains(t, refused, "is not permitted to ", "also of the panel's own pod")
	}
	testza.AssertContains(t, c.Site("example").Edits("core.v1.pods"), "is not permitted to update core.v1.pods")

	c.Place.Access = json.RawMessage(`{"logs":true,"exec":true,"resources":[{"group":"","version":"v1","resource":"configmaps","verbs":["get","update"]}]}`)
	for _, block := range []string{detail.Logs, detail.Terminal} {
		_, refused = allowed(block, ref("core.v1.pods", "db"))
		testza.AssertEqual(t, "", refused)
		_, refused = allowed(block, ref("apps.v1.deployments", "web"))
		testza.AssertEqual(t, "apps.v1.deployments is not a pod", refused)
	}
	_, refused = allowed(detail.YAML, ref("core.v1.configmaps", "app"))
	testza.AssertEqual(t, "", refused)
	testza.AssertEqual(t, "", c.Site("example").Edits("core.v1.configmaps"))
	_, refused = allowed(detail.YAML, ref("core.v1.secrets", "db"))
	testza.AssertContains(t, refused, "is not permitted to get core.v1.secrets")
}

// The model of an overview is one that the renderer reads, with the fields as
// the engine computed them.
func TestOverviewModel(t *testing.T) {
	fields := []resource.OverviewField{
		{Label: "Node", Expr: "spec.nodeName"}, {Label: "Status", RenderType: resource.RenderBadge}, {Label: "Age", RenderType: resource.RenderAge},
		{Label: "IP"}, {Label: "Late"}, {Label: "Service Account", Expr: "spec.serviceAccountName"},
	}
	columns := make([]string, len(fields))
	for i, f := range fields {
		columns[i] = backend.OverviewCell(f)
	}
	rec := &realtime.Record{
		UID: "u", Namespace: "shop", Name: "web", Columns: realtime.NewColumnSet(1, columns),
		Cells: []realtime.Cell{realtime.StringCell("n1"), realtime.StringCell("Running"), realtime.StringCell("2026-12-20T10:00:00Z"), realtime.StateCell(realtime.CellNull), realtime.StateCell(realtime.CellPending), realtime.StringCell("bot")},
		Object: []byte(`{"metadata":{"ownerReferences":[{"apiVersion":"apps/v1","kind":"ReplicaSet","name":"rs","controller":true}]},
			"spec":{"tolerations":[{"key":"a","operator":"Exists","effect":"NoExecute","tolerationSeconds":300},{"value":"x"}],"containers":[{"name":"app","image":"nginx","ports":[{"containerPort":80,"protocol":"TCP"}]}]},
			"status":{"conditions":[{"type":"Ready","status":"True"}],"containerStatuses":[{"name":"app","ready":true,"restartCount":2,"state":{"running":{}}}]}}`),
	}
	d := backend.Detail{Object: backend.Object{Record: rec}, Descriptor: &resource.Descriptor{OverviewFields: fields, DetailPanels: []string{"overview", "containers", "labels"}}}
	testza.AssertFalse(t, detail.OverviewReady(d), "one value is on its way")
	ref := realtime.ObjectRef{Context: "a", GVR: "core.v1.pods", Namespace: "shop", Name: "web"}
	m, err := panelview.Decode(detail.OverviewModel(ref, d, detailtest.Served))
	testza.AssertNoError(t, err)

	titles := map[string]*model.BlockSection{}
	for _, b := range m.Blocks {
		s := b.(*panelview.Block).V.(*model.BlockSection)
		titles[*s.Title] = s
	}
	in := func(title string) any { return titles[title].Blocks[0].(*panelview.Block).V }
	items := in("Details").(*model.BlockFields).Items
	value := func(i int) *panelview.Value { return items[i].Value.(*panelview.Value) }
	testza.AssertEqual(t, "core.v1.nodes", *value(0).V.(*model.ValueRef).Ref.Gvr)
	testza.AssertNil(t, value(0).V.(*model.ValueRef).Ref.Namespace)
	testza.AssertEqual(t, "ok", value(1).Tone)
	testza.AssertEqual(t, "2026-12-20T10:00:00Z", value(2).V.(*model.ValueTime).At.Format("2006-01-02T15:04:05Z07:00"))
	testza.AssertEqual(t, "empty", value(3).State)
	testza.AssertEqual(t, "pending", value(4).State)
	testza.AssertEqual(t, "shop", *value(5).V.(*model.ValueRef).Ref.Namespace)
	testza.AssertEqual(t, "Controlled By", items[6].Label)
	testza.AssertEqual(t, "apps.v1.replicasets", *value(6).V.(*model.ValueRef).Ref.Gvr)
	rows := in("Tolerations (2)").(*model.BlockList).Items
	testza.AssertEqual(t, "a Exists — NoExecute (300s)", rows[0].Title)
	testza.AssertEqual(t, "* =x — All", rows[1].Title)
	testza.AssertEqual(t, "web", in("Labels & Annotations").(*model.BlockMetadata).For.Name)
	testza.AssertEqual(t, "Ready", in("Conditions").(*model.BlockConditions).Rows[0].Type)
	cells := in("Containers").(*model.BlockTable).Rows[0].Cells
	testza.AssertEqual(t, "Running", *cells[1].(*panelview.Value).V.(*model.ValueBadge).Text)
	testza.AssertEqual(t, "80/TCP", *cells[5].(*panelview.Value).V.(*model.ValueText).Text)
}
