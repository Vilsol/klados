package graph

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// check asserts what holds for every layout: boxes apart from each other and
// inside of the drawing, and every edge from the side of its node to that of the
// other.
func check(t *testing.T, n int, edges []Edge, down bool) Layout {
	t.Helper()
	l := Layered(n, edges, down)
	if len(l.Nodes) != n || len(l.Paths) != len(edges) || len(l.Labels) != len(edges) {
		t.Fatalf("%d nodes, %d paths, %d labels", len(l.Nodes), len(l.Paths), len(l.Labels))
	}
	order := slices.Sorted(slices.Values(l.Order))
	for i, v := range order {
		if i != v {
			t.Fatalf("the order has not every node once: %v", l.Order)
		}
	}
	for i, a := range l.Nodes {
		if a.X < 0 || a.Y < 0 || a.X+BoxWidth > l.Width || a.Y+BoxHeight > l.Height {
			t.Fatalf("node %d at %v is outside of %v x %v", i, a, l.Width, l.Height)
		}
		for j, b := range l.Nodes[:i] {
			if a.X < b.X+BoxWidth+4 && b.X < a.X+BoxWidth+4 && a.Y < b.Y+BoxHeight+4 && b.Y < a.Y+BoxHeight+4 {
				t.Fatalf("nodes %d and %d overlap: %v %v", j, i, b, a)
			}
		}
	}
	touches := func(p, box Point) bool {
		return p.X >= box.X-1 && p.X <= box.X+BoxWidth+1 && p.Y >= box.Y-1 && p.Y <= box.Y+BoxHeight+1
	}
	for i, path := range l.Paths {
		if len(path)%3 != 1 || !touches(path[0], l.Nodes[edges[i].From]) || !touches(path[len(path)-1], l.Nodes[edges[i].To]) {
			t.Fatalf("edge %v of %v and %v: %v", edges[i], l.Nodes[edges[i].From], l.Nodes[edges[i].To], path)
		}
		for _, p := range append(path, l.Labels[i]) {
			if p.X < 0 || p.Y < 0 || p.X > l.Width || p.Y > l.Height {
				t.Fatalf("edge %d leaves the drawing: %v", i, p)
			}
		}
	}
	return l
}

func both(t *testing.T, n int, edges []Edge) (lr, tb Layout) {
	t.Helper()
	return check(t, n, edges, false), check(t, n, edges, true)
}

func TestLayered_LayersFollowTheEdges(t *testing.T) {
	edges := []Edge{{From: 0, To: 1}, {From: 1, To: 2}, {From: 0, To: 2}, {From: 2, To: 3}}
	lr, tb := both(t, 4, edges)
	for _, e := range edges {
		testza.AssertTrue(t, lr.Nodes[e.From].X+BoxWidth < lr.Nodes[e.To].X)
		testza.AssertTrue(t, tb.Nodes[e.From].Y+BoxHeight < tb.Nodes[e.To].Y)
	}
	testza.AssertEqual(t, []int{0, 1, 2, 3}, lr.Order)
	// 0 to 2 passes the layer of 1, beside it.
	testza.AssertLen(t, lr.Paths[2], 10)
	testza.AssertLen(t, lr.Paths[0], 4)
}

func TestLayered_AParentIsInTheMiddle(t *testing.T) {
	lr, tb := both(t, 4, []Edge{{From: 0, To: 1}, {From: 0, To: 2}, {From: 0, To: 3}})
	testza.AssertEqual(t, lr.Nodes[2].Y, lr.Nodes[0].Y)
	testza.AssertEqual(t, tb.Nodes[2].X, tb.Nodes[0].X)
}

func TestLayered_Crossings(t *testing.T) {
	// 0 and 1 lead to the nodes in the other order than they stand.
	lr, _ := both(t, 4, []Edge{{From: 0, To: 3}, {From: 1, To: 2}})
	testza.AssertEqual(t, lr.Nodes[0].Y, lr.Nodes[3].Y)
	lr, _ = both(t, 5, []Edge{{From: 0, To: 1}, {From: 0, To: 2}, {From: 1, To: 4}, {From: 2, To: 3}})
	testza.AssertEqual(t, lr.Nodes[1].Y < lr.Nodes[2].Y, lr.Nodes[4].Y < lr.Nodes[3].Y)
}

// The words of lines that lead to one node stand beside or under each other.
func TestLayered_WordsApart(t *testing.T) {
	for _, down := range []bool{false, true} {
		edges := []Edge{{0, 3, 100}, {1, 3, 100}, {2, 3, 100}, {0, 4, 100}, {4, 3, 60}}
		l := check(t, 5, edges, down)
		for i, a := range l.Labels {
			for j, b := range l.Labels[:i] {
				if abs(int(a.Y-b.Y)) < 13 && abs(int(a.X-b.X)) < 79 {
					t.Errorf("down %t: the words %d and %d overlap: %v %v", down, i, j, a, b)
				}
			}
		}
	}
}

func TestLayered_CirclesAndLoops(t *testing.T) {
	lr, _ := both(t, 3, []Edge{{From: 0, To: 1}, {From: 1, To: 2}, {From: 2, To: 0}, {From: 1, To: 1}, {From: 1, To: 0}})
	testza.AssertTrue(t, lr.Nodes[0].X < lr.Nodes[1].X && lr.Nodes[1].X < lr.Nodes[2].X)
	// There and back are two lines.
	testza.AssertNotEqual(t, lr.Paths[0][0].Y, lr.Paths[4][3].Y)
	both(t, 1, []Edge{{From: 0, To: 0}})
	both(t, 2, []Edge{{From: 0, To: 1}, {From: 0, To: 1}, {From: 1, To: 0}, {From: 1, To: 0}})
}

func TestLayered_Parts(t *testing.T) {
	both(t, 0, nil)
	lr, _ := both(t, 9, []Edge{{From: 0, To: 1}, {From: 2, To: 3}})
	testza.AssertEqual(t, []int{0, 1, 2, 3, 4, 5, 6, 7, 8}, lr.Order)
	// Single nodes fill rows.
	testza.AssertEqual(t, lr.Nodes[4].Y, lr.Nodes[5].Y)
	testza.AssertTrue(t, lr.Width < 1000 && lr.Height < 300)
}

func TestLayered_IsDeterministic(t *testing.T) {
	n, edges := dense(120, 600, 7)
	testza.AssertEqual(t, Layered(n, edges, false), Layered(n, edges, false))
}

func dense(n, m int, seed uint64) (int, []Edge) {
	r := rand.New(rand.NewPCG(seed, 0))
	edges := make([]Edge, m)
	for i := range edges {
		edges[i] = Edge{r.IntN(n), r.IntN(n), float64(r.IntN(120))}
	}
	return n, edges
}

func chain(n, m int) (int, []Edge) {
	var edges []Edge
	for i := 1; i < n; i++ {
		edges = append(edges, Edge{From: i - 1, To: i})
	}
	for i := 0; len(edges) < m; i++ {
		edges = append(edges, Edge{From: i % (n / 3), To: n - 1 - i%(n/4)})
	}
	return n, edges
}

func star(n, _ int) (int, []Edge) {
	var edges []Edge
	for i := 1; i < n; i++ {
		edges = append(edges, Edge{From: 0, To: i})
	}
	return n, edges
}

func TestLayered_AnyShape(t *testing.T) {
	for seed := range uint64(60) {
		both(t, 1+int(seed)%23, func() []Edge { _, e := dense(1+int(seed)%23, int(seed), seed); return e }())
	}
	n, edges := dense(300, 1000, 1)
	both(t, n, edges)
	n, edges = chain(300, 1000)
	both(t, n, edges)
	n, edges = star(300, 0)
	both(t, n, edges)
}

func FuzzLayered(f *testing.F) {
	f.Add(uint8(5), []byte{0, 1, 1, 2, 2, 0, 3, 3})
	f.Fuzz(func(t *testing.T, nodes uint8, ends []byte) {
		n := 1 + int(nodes)
		var edges []Edge
		for i := 1; i < len(ends) && len(edges) < 1000; i += 2 {
			edges = append(edges, Edge{From: int(ends[i-1]) % n, To: int(ends[i]) % n})
		}
		both(t, n, edges)
	})
}

func BenchmarkLayered(b *testing.B) {
	for name, shape := range map[string]func() (int, []Edge){
		"dense300x1000": func() (int, []Edge) { return dense(300, 1000, 1) },
		"chain300x1000": func() (int, []Edge) { return chain(300, 1000) },
		"star300":       func() (int, []Edge) { return star(300, 0) },
		"small20":       func() (int, []Edge) { return dense(20, 24, 1) },
	} {
		n, edges := shape()
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				Layered(n, edges, false)
			}
		})
	}
}
