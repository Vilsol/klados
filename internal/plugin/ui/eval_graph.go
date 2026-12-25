package ui

import (
	"cmp"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/Vilsol/klados/internal/plugin/ui/graph"
)

const (
	// MaxGraphNodes and MaxGraphEdges bound a graph (4.7.5).
	MaxGraphNodes = 300
	MaxGraphEdges = 1_000
	// layoutCost is what laying out a node or an edge costs at most.
	layoutCost = 40
	// labelRunes is how much renderers draw of the words of a line, labelRune how
	// wide a letter of them is, about.
	labelRunes = 20
	labelRune  = 6
	// coordBytes is a number of a path in the model.
	coordBytes = 5
)

// Graph is a graph as it was laid out, in pixels.
type Graph struct {
	Layout    string       `json:"layout"`
	Width     int          `json:"width"`
	Height    int          `json:"height"`
	BoxWidth  int          `json:"boxWidth"`
	BoxHeight int          `json:"boxHeight"`
	Nodes     []*GraphNode `json:"nodes"`
	Edges     []*GraphEdge `json:"edges"`
}

type GraphNode struct {
	K      string `json:"k"`
	Label  string `json:"label"`
	Group  string `json:"group,omitzero"`
	Badge  *Value `json:"badge,omitzero"`
	Tone   string `json:"tone,omitzero"`
	Ref    *Ref   `json:"ref,omitzero"`
	Detail string `json:"detail,omitzero"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
}

type GraphEdge struct {
	From  int    `json:"from"`
	To    int    `json:"to"`
	Label string `json:"label,omitzero"`
	At    []int  `json:"at,omitzero"`
	Path  []int  `json:"path"`
}

// graph resolves a graph: its nodes and lines, from expressions or a walk from
// object to object, and where they are drawn.
func (ev *ev) graph(g *pnode, s *bind, k string) *Block {
	b := &Block{T: "graph", K: k, Graph: &Graph{Layout: orText(g.litString("layout"), "layered-lr"), BoxWidth: graph.BoxWidth, BoxHeight: graph.BoxHeight, Nodes: []*GraphNode{}, Edges: []*GraphEdge{}}}
	var e el
	most := min(max(g.litInt("maxNodes", 150), 1), MaxGraphNodes)
	if g.has("source") {
		ev.walkGraph(b, g, s, most, &e)
	} else {
		ev.graphOf(b, g, s, most, &e)
	}
	if e.failed() {
		return ev.failed(b, &e)
	}
	ev.layOut(b.Graph)
	if len(b.Graph.Nodes) == 0 {
		b.Empty = ev.empty(g.get("empty"), s, k, "Nothing to show")
	}
	return b
}

func (ev *ev) graphNode(b *Block, n *pnode, s *bind, k string, e *el) *GraphNode {
	out := &GraphNode{K: k}
	out.Label, out.Tone, out.Ref = ev.nodeLook(n, s, e)
	if r := ev.text(n.get("group"), s); e.take(r) {
		out.Group = ev.out(r.str())
	}
	if !e.failed() {
		out.Badge = ev.beside(n.get("badge"), s, b.K+"["+k+"]")
	}
	return out
}

func (ev *ev) graphOf(b *Block, g *pnode, s *bind, most int, e *el) {
	list := func(name string) (*Expr, []any) {
		f := g.get(name)
		if f == nil {
			return nil, nil
		}
		r := ev.eval(f.expr, s)
		out, ok := r.v.([]any)
		if e.take(r) && !ok && r.v != nil {
			e.take(ev.fail(f.expr, stError, fmt.Sprintf("%s needs a list, not %s", name, describeValue(r.v)), "type"))
		}
		return f.expr, out
	}
	_, items := list("nodes")
	edgesExpr, edges := list("edges")
	nodeN, places, keys := g.child("node"), map[string]int{}, map[string]bool{}
	again, rest := 0, 0
	for i, x := range items {
		if e.failed() || ev.stopMsg != "" {
			return
		}
		if len(places) >= most || ev.cut {
			rest = len(items) - i
			break
		}
		is := s.withItem(nItem, x, i)
		r := ev.eval(nodeN.get("id").expr, is)
		if !e.take(r) {
			return
		}
		id := ev.textOf(r.v)
		if _, ok := places[id]; ok {
			again++
			continue
		}
		if !ev.node() {
			rest = len(items) - i
			break
		}
		places[id] = len(b.Graph.Nodes)
		b.Graph.Nodes = append(b.Graph.Nodes, ev.graphNode(b, nodeN, is, ev.out(uniqueKey(keys, id)), e))
	}
	if rest > 0 {
		ev.notice(fmt.Sprintf("Only %d of the %d nodes of a graph are here.", len(places), len(items)-again))
	}
	if len(edges) > MaxGraphEdges {
		ev.notice(fmt.Sprintf("Only %d of the %d lines of a graph are here.", MaxGraphEdges, len(edges)))
		edges = edges[:MaxGraphEdges]
	}
	type line struct {
		from, to int
		label    string
	}
	seen, lost := map[line]bool{}, 0
	for _, x := range edges {
		m, ok := x.(map[string]any)
		if !ok || m["from"] == nil || m["to"] == nil {
			e.take(ev.fail(edgesExpr, stError, fmt.Sprintf("a line of a graph is {from, to, label?}, not %s", describeValue(x)), "type"))
			return
		}
		from, okFrom := places[ev.textOf(m["from"])]
		to, okTo := places[ev.textOf(m["to"])]
		if !okFrom || !okTo {
			lost++
			continue
		}
		l := line{from, to, ""}
		if m["label"] != nil {
			l.label = ev.textOf(m["label"])
		}
		if seen[l] {
			continue
		}
		seen[l] = true
		b.Graph.Edges = append(b.Graph.Edges, &GraphEdge{From: from, To: to, Label: ev.out(l.label)})
	}
	if lost > 0 && rest == 0 {
		ev.notice(fmt.Sprintf("Not here: %d %s of a graph to nodes that it does not have.", lost, plural(lost, "line")))
	}
}

// walkGraph draws the walk of a graph's source, with a line for each way that
// leads to an object.
func (ev *ev) walkGraph(b *Block, g *pnode, s *bind, most int, e *el) {
	w, r := ev.walkFrom(g.child("source"), s, most)
	if !e.take(r) {
		return
	}
	nodeN := g.child("node")
	for i, n := range w.nodes {
		out := &GraphNode{K: n.key, Label: n.ref.Name, Group: ev.nodeKind(n)}
		if nodeN != nil && n.obj != nil {
			out = ev.graphNode(b, nodeN, s.withItem(nItem, n.obj, i), n.key, e)
		} else {
			ev.out(out.Label + out.Group)
		}
		if out.Ref == nil {
			out.Ref = n.ref
		}
		if n.why != "" {
			out.Detail, out.Tone = ev.out(n.why), "warn"
		}
		if e.failed() || ev.stopMsg != "" {
			return
		}
		b.Graph.Nodes = append(b.Graph.Nodes, out)
	}
	for _, l := range w.edges[:min(len(w.edges), MaxGraphEdges)] {
		b.Graph.Edges = append(b.Graph.Edges, &GraphEdge{From: l[0], To: l[1]})
	}
	if len(w.edges) > MaxGraphEdges {
		ev.notice(fmt.Sprintf("Only %d of the %d lines of a graph are here.", MaxGraphEdges, len(w.edges)))
	}
}

// layOut gives g its places, and its nodes and lines the order in which one
// reads them.
func (ev *ev) layOut(g *Graph) {
	edges := make([]graph.Edge, len(g.Edges))
	for i, e := range g.Edges {
		edges[i] = graph.Edge{From: e.From, To: e.To, Label: float64(min(utf8.RuneCountInString(e.Label), labelRunes) * labelRune)}
	}
	ev.spend(uint64(layoutCost * (len(g.Nodes) + len(edges))))
	if ev.stopMsg != "" {
		return
	}
	l := graph.Layered(len(g.Nodes), edges, g.Layout == "layered-tb")
	g.Width, g.Height = int(l.Width), int(l.Height)
	nodes, place := make([]*GraphNode, len(g.Nodes)), make([]int, len(g.Nodes))
	for i, v := range l.Order {
		nodes[i], place[v] = g.Nodes[v], i
		nodes[i].X, nodes[i].Y = int(l.Nodes[v].X), int(l.Nodes[v].Y)
	}
	g.Nodes = nodes
	lines := g.Edges[:0]
	for i, e := range g.Edges {
		if ev.points(len(l.Paths[i]), 2*coordBytes) < len(l.Paths[i]) {
			break
		}
		e.From, e.To, e.Path = place[e.From], place[e.To], make([]int, 0, 2*len(l.Paths[i]))
		for _, p := range l.Paths[i] {
			e.Path = append(e.Path, int(p.X), int(p.Y))
		}
		if e.Label != "" {
			e.At = []int{int(l.Labels[i].X), int(l.Labels[i].Y)}
		}
		lines = append(lines, e)
	}
	g.Edges = lines
	slices.SortStableFunc(g.Edges, func(a, b *GraphEdge) int { return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To)) })
}
