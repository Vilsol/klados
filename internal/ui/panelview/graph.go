package panelview

import (
	"slices"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
)

// GraphState is how the user looks at a graph, until its panel closes.
type GraphState struct {
	// List shows it as a list of its nodes.
	List bool
	// Node is the name of the one where the keyboard is or was, Index its place.
	Node  string
	Index int
}

// Along is the node that a line leads to from node i, or comes from: that of the
// first such line, i without one.
func Along(g *model.Graph, i int, onward bool) int {
	ends := func(e model.GraphEdge) (from, to int) {
		if onward {
			return e.From, e.To
		}
		return e.To, e.From
	}
	at := slices.IndexFunc(g.Edges, func(e model.GraphEdge) bool { from, to := ends(e); return from == i && to != i })
	if at < 0 {
		return i
	}
	_, to := ends(g.Edges[at])
	return to
}

// Arrow is the triangle at the end of a path: its point, and the two others, in the
// same turn whatever its direction.
func Arrow(path []int) [6]float32 {
	const long, half = 7, 3.5
	n := len(path)
	cx, cy, x, y := path[n-4], path[n-3], float32(path[n-2]), float32(path[n-1])
	dx, dy := float32(path[n-2]-cx), float32(path[n-1]-cy)
	if max(dx, -dx) >= max(dy, -dy) {
		dx, dy = sign(dx), 0
	} else {
		dx, dy = 0, sign(dy)
	}
	bx, by := x-dx*long, y-dy*long
	return [6]float32{x, y, bx - dy*half, by + dx*half, bx + dy*half, by - dx*half}
}

func sign(x float32) float32 {
	switch {
	case x < 0:
		return -1
	case x > 0:
		return 1
	}
	return 0
}
