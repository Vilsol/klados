package tmpl

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/graph"
)

// graphOf is a graph with n nodes and these lines, laid out as the host does it.
func graphOf(layout string, n int, edges []graph.Edge, first string) string {
	l := graph.Layered(n, edges, layout == "layered-tb")
	place := make([]int, n)
	nodes, lines := []map[string]any{}, []map[string]any{}
	for i, v := range l.Order {
		place[v] = i
		node := map[string]any{"k": fmt.Sprint("n", v), "label": fmt.Sprint("node-", v), "group": "Node", "x": int(l.Nodes[v].X), "y": int(l.Nodes[v].Y),
			"badge": map[string]any{"t": "badge", "text": "Ready", "tone": "ok"}, "ref": map[string]any{"gvr": "core.v1.nodes", "name": fmt.Sprint("node-", v)}}
		if v == 0 {
			node["label"] = first
		}
		nodes = append(nodes, node)
	}
	for i, e := range edges {
		path := []int{}
		for _, p := range l.Paths[i] {
			path = append(path, int(p.X), int(p.Y))
		}
		lines = append(lines, map[string]any{"from": place[e.From], "to": place[e.To], "path": path, "label": "to", "at": []int{int(l.Labels[i].X), int(l.Labels[i].Y)}})
	}
	b, _ := json.Marshal(map[string]any{"t": "graph", "k": "0", "graph": map[string]any{
		"layout": layout, "width": int(l.Width), "height": int(l.Height), "boxWidth": graph.BoxWidth, "boxHeight": graph.BoxHeight, "nodes": nodes, "edges": lines}})
	return page(string(b))
}

func manyNodes(first string) string {
	edges := make([]graph.Edge, 1000)
	for i := range edges {
		edges[i] = graph.Edge{From: (i * 31) % 300, To: (i*17 + i/7 + 1) % 300, Label: 12}
	}
	return graphOf("layered-lr", 300, edges, first)
}

func TestGraph_Keys(t *testing.T) {
	edges := []graph.Edge{{From: 0, To: 1}, {From: 0, To: 2}, {From: 2, To: 3}, {From: 2, To: 4}}
	r := newRig(t, 500, 400, graphOf("layered-lr", 5, edges, "node-0"))
	testza.AssertNotNil(t, r.hears(gui.AccessRoleLink, "Node node-0 Ready"))
	testza.AssertFalse(t, r.reads("Ready")) // the box says it
	at := func(k gui.KeyCode, id string) {
		t.Helper()
		r.key(r.w.FocusID(), k)
		testza.AssertEqual(t, "panel:0:n:"+id, r.w.FocusID())
	}
	r.w.SetFocus("panel:0:n:n0")
	r.frames(1)
	at(gui.KeyRight, "n1")
	at(gui.KeyDown, "n2")
	at(gui.KeyRight, "n3")
	// The last layer is out of a window of this width: it scrolls.
	r.frames(3)
	x, _ := r.w.ScrollX().Get("panel:0:graph")
	testza.AssertTrue(t, x < 0, x)
	at(gui.KeyLeft, "n2")
	at(gui.KeyEnter, "n2")
	testza.AssertEqual(t, []string{"open node-2"}, r.done)
	at(gui.KeyEnd, "n4")
	at(gui.KeyDown, "n4")
	at(gui.KeyHome, "n0")
	at(gui.KeyUp, "n0")

	at(gui.KeyEnd, "n4")
	r.set(graphOf("layered-tb", 4, edges[:3], "node-0"))
	r.frames(3)
	testza.AssertEqual(t, "panel:0:n:n3", r.w.FocusID())
	at(gui.KeyUp, "n2")
	at(gui.KeyLeft, "n1")
}

func TestGraph_AsAList(t *testing.T) {
	data, err := os.ReadFile(suite + "/models/gateway-ui/gateway/routes/model.json")
	testza.AssertNoError(t, err)
	r := newRig(t, 700, 1200, string(data))
	const list = "panel:1.0:list"
	r.click(list)
	testza.AssertNotNil(t, r.hears(gui.AccessRoleLink, "api-canary"))
	testza.AssertTrue(t, r.reads("Does not exist"))
	testza.AssertTrue(t, r.reads("→ Service api"))
	r.set(string(data))
	r.frames(2)
	testza.AssertNil(t, r.hears(gui.AccessRoleLink, "HTTPRoute api Accepted"))
	r.click(list)
	testza.AssertNotNil(t, r.hears(gui.AccessRoleLink, "HTTPRoute api Accepted"))
}

// Pictures of what the suite has no case for: the list, a node with the keyboard,
// and the largest graph there is.
func TestGraph_Pictures(t *testing.T) {
	defer gui.SetTheme(gui.CurrentTheme())
	data, err := os.ReadFile(suite + "/models/spec/4.7.5-1/default/model.json")
	testza.AssertNoError(t, err)
	for _, theme := range []gui.Theme{look.ThemeDark, look.ThemeLight} {
		gui.SetTheme(theme)
		r := newRig(t, 640, 480, string(data))
		r.w.SetFocus("panel:0:n:staging")
		r.frames(2)
		r.shoot("graph-focus-" + theme.Name)
		r.click("panel:0:list")
		r.shoot("graph-list-" + theme.Name)
		testza.AssertTrue(t, r.reads("Development"))
		r = newRig(t, 1600, 900, manyNodes("node-0"))
		r.shoot("graph-300-" + theme.Name)
		curves := 0
		for _, c := range r.w.Renderers() {
			curves += len(c.Triangles)
		}
		testza.AssertTrue(t, curves > 1_000_000, curves) // none was too many for the toolkit
	}
}
