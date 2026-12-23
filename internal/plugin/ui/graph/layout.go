// Package graph lays out the graphs of plugin templates (docs/PLUGIN_UI.md,
// 4.7.5): layers along the direction of the edges, as few crossings as a few
// sweeps find, and curves for the edges. Equal input gives an equal layout, and
// input of any shape is laid out in time and memory that its size bounds.
package graph

import (
	"cmp"
	"math"
	"slices"
)

// The size of a node's box and the room around it.
const (
	BoxWidth  = 184
	BoxHeight = 48

	layerGap = 56
	// labelGap is that of a graph whose edges have labels.
	labelGap = 136
	boxGap   = 20
	// bendGap is the room of an edge that passes a layer.
	bendGap = 12
	// backGap is between an edge that goes back and one the other way.
	backGap = 8
	partGap = 32
	margin  = 16
	// labelHeight is that of a line of words at an edge.
	labelHeight = 14
	// rowWidth is how wide a row of parts that are not connected gets at least.
	rowWidth = 4 * (BoxWidth + partGap)

	sweeps = 8
	// maxBends bounds the places where edges pass a layer. The longest edges
	// beyond it go straight to where they end.
	maxBends = 4_000
)

// Edge leads from one node to another, by their numbers.
type Edge struct {
	From, To int
	// Label is how wide its words are, 0 without any.
	Label float64
}

type Point struct{ X, Y float64 }

// Layout is where everything is, from (0, 0) to (Width, Height).
type Layout struct {
	Width, Height float64
	// Nodes are the upper left corners of the boxes.
	Nodes []Point
	// Order has the numbers of the nodes as one reads them: a part of the graph
	// after the other, layer by layer.
	Order []int
	// Paths are the edges as cubic Bézier curves: where one starts, and for each
	// curve its two control points and its end.
	Paths [][]Point
	// Labels are the middles of the words of the edges.
	Labels []Point
}

// vertex is a node, or a bend: the place where a long edge passes a layer.
type vertex struct {
	layer, pos int
	// at is the middle across the layers.
	at       float64
	ins, out []int
	bend     bool
}

type layout struct {
	across   func(alongAt, acrossAt float64) Point
	long     float64 // a box along the layers' direction
	wide     float64 // and across it
	gap      float64
	vertices []vertex
	layers   [][]int
	// chains are the vertices that each edge goes through, in the direction of the
	// layers; nil for one that leads to its own node.
	chains   [][]int
	reversed []bool
	means    []float64 // by vertex, for order
}

// Layered lays out n nodes; the layers go from left to right, or down. Every
// edge is between two of the nodes.
func Layered(n int, edges []Edge, down bool) Layout {
	labels := slices.ContainsFunc(edges, func(e Edge) bool { return e.Label > 0 })
	l := &layout{long: BoxWidth, wide: BoxHeight, gap: layerGap, vertices: make([]vertex, n),
		across: func(along, across float64) Point { return Point{along, across} }}
	if labels {
		l.gap = labelGap
	}
	if down {
		l.long, l.wide = BoxHeight, BoxWidth
		l.across = func(along, across float64) Point { return Point{across, along} }
		if labels {
			l.gap = layerGap
		}
	}
	l.rank(edges)
	l.bends(edges)
	out := Layout{Nodes: make([]Point, n), Order: make([]int, 0, n), Paths: make([][]Point, len(edges)), Labels: make([]Point, len(edges))}
	// The parts stand beside each other as long as a row has room.
	type box struct{ x, y, w, h float64 }
	parts, partOf := l.parts()
	boxes := make([]box, len(parts))
	widest := float64(rowWidth)
	for i, part := range parts {
		l.order(part)
		l.place()
		low, high, last := math.Inf(1), math.Inf(-1), 0
		for _, v := range part {
			half := l.half(v)
			low, high, last = min(low, l.vertices[v].at-half), max(high, l.vertices[v].at+half), max(last, l.vertices[v].layer)
		}
		for _, v := range part {
			l.vertices[v].at -= low
		}
		size := l.across(float64(last)*(l.long+l.gap)+l.long, high-low)
		boxes[i] = box{w: size.X, h: size.Y}
		widest = max(widest, size.X)
		for _, layer := range l.layers {
			for _, v := range layer {
				if v < n {
					out.Order = append(out.Order, v)
				}
			}
		}
	}
	x, y, high := float64(margin), float64(margin), 0.0
	for i := range boxes {
		b := &boxes[i]
		if x > margin && x+b.w > margin+widest {
			x, y, high = margin, y+high+partGap, 0
		}
		b.x, b.y = x, y
		x, high = x+b.w+partGap, max(high, b.h)
		out.Width, out.Height = max(out.Width, b.x+b.w+margin), max(out.Height, b.y+b.h+margin)
	}
	at := func(v int, side float64) Point {
		w := &l.vertices[v]
		p, b := l.across(float64(w.layer)*(l.long+l.gap)+side*l.long, w.at), boxes[partOf[v]]
		return Point{math.Round(b.x + p.X), math.Round(b.y + p.Y)}
	}
	for v := range n {
		p := at(v, 0.5)
		out.Nodes[v] = Point{p.X - BoxWidth/2, p.Y - BoxHeight/2}
	}
	for i, e := range edges {
		if l.chains[i] == nil {
			out.Paths[i] = loop(out.Nodes[e.From])
		} else {
			out.Paths[i] = l.path(l.chains[i], l.reversed[i], at)
		}
	}
	out.words(edges)
	return out
}

// words puts the words of each edge onto its middle curve, where those before
// them left room, or into the middle.
func (l *Layout) words(edges []Edge) {
	type words struct {
		at   Point
		half float64
	}
	var placed []words
	free := func(w words) bool {
		return !slices.ContainsFunc(placed, func(o words) bool {
			return math.Abs(o.at.Y-w.at.Y) < labelHeight && math.Abs(o.at.X-w.at.X) < o.half+w.half
		})
	}
	for i, e := range edges {
		if e.Label == 0 {
			continue
		}
		path, w := l.Paths[i], words{half: e.Label / 2}
		// Between two layers, where no box is.
		from := (len(path) + 2) / 12 * 6
		curve := path[from : from+4]
		if e.From == e.To {
			w.at = Point{path[0].X - w.half - 2, path[1].Y + labelHeight/2}
		} else {
			w.at = along(curve, 0.5)
			for _, t := range []float64{0.5, 0.35, 0.65, 0.2, 0.8} {
				if try := (words{along(curve, t), w.half}); free(try) {
					w = try
					break
				}
			}
		}
		placed = append(placed, w)
		l.Labels[i] = Point{math.Round(w.at.X), math.Round(w.at.Y)}
	}
}

// along is the point of a cubic Bézier curve at t.
func along(c []Point, t float64) Point {
	u := 1 - t
	a, b, d, e := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
	return Point{a*c[0].X + b*c[1].X + d*c[2].X + e*c[3].X, a*c[0].Y + b*c[1].Y + d*c[2].Y + e*c[3].Y}
}

// half is how much room a vertex takes on each side.
func (l *layout) half(v int) float64 {
	if l.vertices[v].bend {
		return bendGap / 2
	}
	return l.wide / 2
}

// rank turns the edges that close a circle around, and puts each node into the
// layer after the last of those that lead to it.
func (l *layout) rank(edges []Edge) {
	n := len(l.vertices)
	next := make([][]int, n) // edges
	for i, e := range edges {
		if e.From != e.To {
			next[e.From] = append(next[e.From], i)
		}
	}
	l.reversed = make([]bool, len(edges))
	const open, done = 1, 2
	state, seen := make([]uint8, n), make([]int, n)
	after := make([]int, 0, n) // each node after all that it leads to
	starts := make([]bool, n)
	for i := range starts {
		starts[i] = true
	}
	for _, e := range edges {
		if e.From != e.To {
			starts[e.To] = false
		}
	}
	visit := func(root int) {
		if state[root] != 0 {
			return
		}
		state[root] = open
		for stack := []int{root}; len(stack) > 0; {
			v := stack[len(stack)-1]
			if seen[v] == len(next[v]) {
				state[v] = done
				after = append(after, v)
				stack = stack[:len(stack)-1]
				continue
			}
			i := next[v][seen[v]]
			seen[v]++
			switch to := edges[i].To; state[to] {
			case open:
				l.reversed[i] = true
			case 0:
				state[to] = open
				stack = append(stack, to)
			}
		}
	}
	for v, start := range starts {
		if start {
			visit(v)
		}
	}
	for v := range n {
		visit(v)
	}
	back := make([][]int, n) // of the edges that were turned around
	for i, e := range edges {
		if l.reversed[i] {
			back[e.To] = append(back[e.To], e.From)
		}
	}
	for _, v := range slices.Backward(after) {
		down := func(to int) { l.vertices[to].layer = max(l.vertices[to].layer, l.vertices[v].layer+1) }
		for _, i := range next[v] {
			if !l.reversed[i] {
				down(edges[i].To)
			}
		}
		for _, to := range back[v] {
			down(to)
		}
	}
}

// bends gives the edges a vertex in every layer that they pass, the short ones
// first.
func (l *layout) bends(edges []Edge) {
	l.chains = make([][]int, len(edges))
	order := make([]int, 0, len(edges))
	span := func(i int) int { return abs(l.vertices[edges[i].To].layer - l.vertices[edges[i].From].layer) }
	for i, e := range edges {
		if e.From != e.To {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(span(a), span(b)) })
	left := maxBends
	for _, i := range order {
		from, to := edges[i].From, edges[i].To
		if l.reversed[i] {
			from, to = to, from
		}
		chain := []int{from}
		if need := span(i) - 1; need <= left {
			left -= need
			for at := l.vertices[from].layer + 1; at < l.vertices[to].layer; at++ {
				l.vertices = append(l.vertices, vertex{layer: at, bend: true})
				chain = append(chain, len(l.vertices)-1)
			}
		}
		chain = append(chain, to)
		l.chains[i] = chain
	}
	for _, chain := range l.chains {
		for j := 1; j < len(chain); j++ {
			a, b := chain[j-1], chain[j]
			l.vertices[a].out = append(l.vertices[a].out, b)
			l.vertices[b].ins = append(l.vertices[b].ins, a)
		}
	}
}

// parts are the vertices that edges connect, by the first node of each.
func (l *layout) parts() (parts [][]int, of []int) {
	of = make([]int, len(l.vertices))
	for i := range of {
		of[i] = -1
	}
	for root := range l.vertices {
		if of[root] >= 0 {
			continue
		}
		part := []int{root}
		of[root] = len(parts)
		for i := 0; i < len(part); i++ {
			for _, side := range [][]int{l.vertices[part[i]].out, l.vertices[part[i]].ins} {
				for _, v := range side {
					if of[v] < 0 {
						of[v] = len(parts)
						part = append(part, v)
					}
				}
			}
		}
		parts = append(parts, part)
	}
	return parts, of
}

// order puts the vertices of a part into their layers, and each layer into the
// order with the fewest crossings that the sweeps find.
func (l *layout) order(part []int) {
	depth := 0
	for _, v := range part {
		depth = max(depth, l.vertices[v].layer)
	}
	l.layers = make([][]int, depth+1)
	for _, v := range slices.Sorted(slices.Values(part)) {
		layer := l.vertices[v].layer
		l.layers[layer] = append(l.layers[layer], v)
	}
	l.number()
	best, least := l.copied(), l.crossings()
	if len(l.means) < len(l.vertices) {
		l.means = make([]float64, len(l.vertices))
	}
	mean := l.means
	for sweep := 0; sweep < sweeps && least > 0; sweep++ {
		down := sweep%2 == 0
		for i := 1; i < len(l.layers); i++ {
			at := i
			if !down {
				at = len(l.layers) - 1 - i
			}
			for _, v := range l.layers[at] {
				near := l.vertices[v].ins
				if !down {
					near = l.vertices[v].out
				}
				sum := 0
				for _, u := range near {
					sum += l.vertices[u].pos
				}
				mean[v] = float64(l.vertices[v].pos)
				if len(near) > 0 {
					mean[v] = float64(sum) / float64(len(near))
				}
			}
			slices.SortStableFunc(l.layers[at], func(a, b int) int { return cmp.Compare(mean[a], mean[b]) })
			for i, v := range l.layers[at] {
				l.vertices[v].pos = i
			}
		}
		if c := l.crossings(); c < least {
			best, least = l.copied(), c
		}
	}
	l.layers = best
	l.number()
}

func (l *layout) number() {
	for _, layer := range l.layers {
		for i, v := range layer {
			l.vertices[v].pos = i
		}
	}
}

func (l *layout) copied() [][]int {
	out := make([][]int, len(l.layers))
	for i, layer := range l.layers {
		out[i] = slices.Clone(layer)
	}
	return out
}

// crossings counts how many pairs of edges between neighbouring layers cross.
func (l *layout) crossings() (count int) {
	var ends []int
	for i := 1; i < len(l.layers); i++ {
		ends = ends[:0]
		for _, v := range l.layers[i-1] {
			from := len(ends)
			for _, to := range l.vertices[v].out {
				if l.vertices[to].layer == i {
					ends = append(ends, l.vertices[to].pos)
				}
			}
			slices.Sort(ends[from:])
		}
		// Those before it that end after it, by a Fenwick tree.
		size := len(l.layers[i])
		tree := make([]int, size+1)
		for seen, end := range ends {
			before := 0
			for j := end + 1; j > 0; j -= j & -j {
				before += tree[j]
			}
			count += seen - before
			for j := end + 1; j <= size; j += j & -j {
				tree[j]++
			}
		}
	}
	return count
}

// place moves the vertices of each layer, in their order, as near as the others
// allow to the middle of those they are connected with.
func (l *layout) place() {
	for _, layer := range l.layers {
		at := 0.0
		for i, v := range layer {
			if i > 0 {
				at += l.apart(layer[i-1], v)
			}
			l.vertices[v].at = at
		}
	}
	for sweep := range 2*sweeps + 1 {
		down := sweep%2 == 1
		for i := range l.layers {
			layer := l.layers[i]
			if !down {
				layer = l.layers[len(l.layers)-1-i]
			}
			l.settle(layer, func(v *vertex) []int {
				if down {
					return v.ins
				}
				return v.out
			})
		}
	}
}

func (l *layout) apart(a, b int) float64 {
	gap := float64(boxGap)
	if l.vertices[a].bend || l.vertices[b].bend {
		gap = bendGap
	}
	return l.half(a) + gap + l.half(b)
}

// settle gives the vertices of a layer the places with the least sum of squared
// distances from where they want to be: neighbours that would come too near to
// each other move as one block.
func (l *layout) settle(layer []int, near func(*vertex) []int) {
	type block struct {
		sum, weight float64
		size        int
	}
	mean := func(b block) float64 { return b.sum / b.weight }
	blocks, offsets, offset := make([]block, 0, len(layer)), make([]float64, len(layer)), 0.0
	for i, v := range layer {
		w := &l.vertices[v]
		if i > 0 {
			offset += l.apart(layer[i-1], v)
		}
		offsets[i] = offset
		wants, weight := w.at, 1.0
		if others := near(w); len(others) > 0 {
			wants, weight = 0, 4
			for _, u := range others {
				wants += l.vertices[u].at
			}
			wants /= float64(len(others))
		}
		blocks = append(blocks, block{(wants - offset) * weight, weight, 1})
		for n := len(blocks); n > 1 && mean(blocks[n-2]) >= mean(blocks[n-1]); n-- {
			a, b := blocks[n-2], blocks[n-1]
			blocks = append(blocks[:n-2], block{a.sum + b.sum, a.weight + b.weight, a.size + b.size})
		}
	}
	i := 0
	for _, b := range blocks {
		for range b.size {
			l.vertices[layer[i]].at = mean(b) + offsets[i]
			i++
		}
	}
}

// path is the curve through a chain, from the side of a box to that of the
// other. One that goes back begins and ends beside those that go the way of the
// layers.
func (l *layout) path(chain []int, back bool, at func(v int, side float64) Point) []Point {
	points := []Point{at(chain[0], 1)}
	for _, v := range chain[1 : len(chain)-1] {
		points = append(points, at(v, 0), at(v, 1))
	}
	points = append(points, at(chain[len(chain)-1], 0))
	if back {
		slices.Reverse(points)
		aside := l.across(0, backGap)
		for _, i := range []int{0, len(points) - 1} {
			points[i].X, points[i].Y = points[i].X+aside.X, points[i].Y+aside.Y
		}
	}
	out := points[:1:1]
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		mid := Point{math.Round((a.X + b.X) / 2), math.Round((a.Y + b.Y) / 2)}
		if l.across(1, 0).X == 1 {
			out = append(out, Point{mid.X, a.Y}, Point{mid.X, b.Y}, b)
		} else {
			out = append(out, Point{a.X, mid.Y}, Point{b.X, mid.Y}, b)
		}
	}
	return out
}

// loop is an edge from a box to itself, over its upper right corner.
func loop(box Point) []Point {
	x, y := box.X+BoxWidth, box.Y
	return []Point{{x - 40, y}, {x - 40, y - 16}, {x - 16, y - 16}, {x - 16, y}}
}

func abs(x int) int { return max(x, -x) }
