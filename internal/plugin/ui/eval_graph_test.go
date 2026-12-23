package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func graphModel(t testing.TB, body string, set func(*Bindings)) (*Block, *Result) {
	t.Helper()
	tm, b := tmpl(t, "detailTab", "core.v1.pods", body), baseBindings()
	if set != nil {
		set(b)
	}
	r := Evaluate(t.Context(), tm, b)
	if r.Model == nil {
		t.Fatalf("no model: %s", r.Message)
	}
	assertValidModel(t, r.JSON)
	return r.Model.Blocks[0], r
}

const routes = `blocks:
  - graph:
      nodes: "[{'id': 'gw', 'n': 'gateway'}, {'id': 'r1', 'n': 'route 1'}, {'id': 'r2', 'n': 'route 2'}, {'id': 'r1', 'n': 'again'}]"
      node: {id: item.id, label: "${item.n}", group: Kind, tone: "item.id == 'r2' ? 'warn' : ''", badge: {number: size(item.n)}, ref: "ref('core.v1.pods', 'shop', item.id)"}
      edges: "[{'from': 'gw', 'to': 'r2', 'label': 'https'}, {'from': 'gw', 'to': 'r1'}, {'from': 'gw', 'to': 'r1'}, {'from': 'r1', 'to': 'nowhere'}]"
`

func TestGraph(t *testing.T) {
	b, r := graphModel(t, routes, nil)
	g := b.Graph
	testza.AssertEqual(t, []string{"gw", "r1", "r2"}, []string{g.Nodes[0].K, g.Nodes[1].K, g.Nodes[2].K})
	testza.AssertEqual(t, `{"k":"r2","label":"route 2","group":"Kind","badge":{"t":"number","text":"7","value":7},"tone":"warn","ref":{"gvr":"core.v1.pods","namespace":"shop","name":"r2","text":"r2"}`,
		strings.Split(jsonOf(t, g.Nodes[2]), `,"x":`)[0])
	testza.AssertLen(t, g.Edges, 2)
	testza.AssertEqual(t, []any{0, 1, "", 0, 2, "https"}, []any{g.Edges[0].From, g.Edges[0].To, g.Edges[0].Label, g.Edges[1].From, g.Edges[1].To, g.Edges[1].Label})
	testza.AssertTrue(t, g.Nodes[0].X+g.BoxWidth < g.Nodes[1].X && g.Nodes[1].X+g.BoxWidth <= g.Width)
	testza.AssertEqual(t, []string{"Not here: 1 line of a graph to nodes that it does not have."}, r.Model.Notices)

	b, _ = graphModel(t, strings.Replace(routes, "graph:", "graph:\n      layout: layered-tb", 1), nil)
	testza.AssertTrue(t, b.Graph.Nodes[0].Y+b.Graph.BoxHeight < b.Graph.Nodes[1].Y)
}

func TestGraph_EmptyAndWrong(t *testing.T) {
	b, _ := graphModel(t, "blocks:\n  - graph: {nodes: spec.none, node: {id: item, label: x}, empty: No routes}\n", nil)
	testza.AssertEqual(t, []any{"No routes", 0}, []any{b.Empty, len(b.Graph.Nodes)})
	b, _ = graphModel(t, "blocks:\n  - graph: {nodes: spec.items, node: {id: item, label: \"${item}\"}, edges: spec.items}\n", nil)
	testza.AssertEqual(t, "error", b.State)
	testza.AssertContains(t, b.Error, "{from, to, label?}")
}

// Any graph of a plugin has an end: 10,000 nodes with lines between all of them
// and long labels.
func TestGraph_Hostile(t *testing.T) {
	var nodes, edges []any
	for i := range 10_000 {
		nodes = append(nodes, fmt.Sprint("n", i, strings.Repeat("x", 300)))
	}
	for i := range 60_000 {
		edges = append(edges, map[string]any{"from": nodes[i%250], "to": nodes[(i*7+i/250)%250], "label": strings.Repeat("y", 200)})
	}
	b, r := graphModel(t, "blocks:\n  - graph: {nodes: spec.items, node: {id: item, label: \"${item}\"}, edges: spec.edges, maxNodes: 300}\n", func(b *Bindings) {
		b.Object["spec"] = map[string]any{"items": nodes, "edges": edges}
	})
	testza.AssertLen(t, b.Graph.Nodes, MaxGraphNodes)
	testza.AssertTrue(t, len(b.Graph.Edges) > 100 && len(b.Graph.Edges) <= MaxGraphEdges)
	testza.AssertTrue(t, len(r.JSON) < MaxModelBytes)
	testza.AssertEqual(t, "Only 300 of the 10000 nodes of a graph are here.", r.Model.Notices[0])
	testza.AssertEqual(t, "Only 1000 of the 60000 lines of a graph are here.", r.Model.Notices[1])
}

func TestGraph_Ownership(t *testing.T) {
	r := walkOver(t, "blocks:\n  - graph: {source: {ownership: {root: self, kinds: [core.v1.secrets, core.v1.pods], depth: 3}}}\n", shop(t))
	g := r.Model.Blocks[0].Graph
	got := ""
	for _, e := range g.Edges {
		got += g.Nodes[e.From].Label + ">" + g.Nodes[e.To].Label + " "
	}
	eq(t, "web-1>tls web-1>b tls>a tls>b a>c ", got)
	testza.AssertEqual(t, []string{"Pod", "Secret"}, []string{g.Nodes[0].Group, g.Nodes[1].Group})
	testza.AssertEqual(t, "tls", g.Nodes[1].Ref.Name)
}

func BenchmarkGraph(b *testing.B) {
	for _, size := range []struct{ nodes, edges int }{{20, 24}, {300, 1000}} {
		b.Run(fmt.Sprint(size.nodes, "x", size.edges), func(b *testing.B) {
			tm, in := tmpl(b, "detailTab", "core.v1.pods", "blocks:\n  - graph: {nodes: spec.items, node: {id: item, label: \"${item}\", group: Node, badge: {number: size(item)}}, edges: spec.edges, maxNodes: 300}\n"), baseBindings()
			var nodes, edges []any
			for i := range size.nodes {
				nodes = append(nodes, fmt.Sprint("node-", i))
			}
			for i := range size.edges {
				edges = append(edges, map[string]any{"from": nodes[(i*31)%size.nodes], "to": nodes[(i*17+i/7+1)%size.nodes]})
			}
			in.Object["spec"] = map[string]any{"items": nodes, "edges": edges}
			b.ReportAllocs()
			for b.Loop() {
				r := Evaluate(b.Context(), tm, in)
				b.ReportMetric(float64(len(r.JSON)), "modelbytes")
			}
		})
	}
}
