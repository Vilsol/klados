package ui

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// What drawing an SVG costs (svg.go). go-gui cuts shapes into triangles, along
// every height at which one of their lines begins, ends or crosses another, so a
// few kilobytes can take it minutes, and it leaves out what is over its limits
// without a word. A browser paints every shape over the others. So klados counts
// what both have to do, and refuses a drawing that is too much for one of them.
const (
	// maxSVGPoints bounds the corners of all shapes, with curves as so many lines.
	maxSVGPoints = 50_000
	// maxSVGLetters bounds those of all texts.
	maxSVGLetters = 20_000
	// maxSVGWork bounds how often two lines of a shape are compared, and a line
	// with a height, which is svgCut times as much work; maxSVGPieces the pieces
	// that shapes are cut into, and maxSVGLayers how often all of the drawing is
	// painted over.
	maxSVGWork   = 16_000_000
	svgCut       = 4
	maxSVGPieces = 100_000
	maxSVGLayers = 64
	// maxSVGHeights is what go-gui takes of a shape, all but a few.
	maxSVGHeights = 16_000
	// svgFlat is how far a line may be from its curve, in pixels.
	svgFlat = 0.15
	// maxSVGEars: go-gui cuts a single outline of up to so many corners in a way
	// that is right only when it does not cross itself.
	maxSVGEars = 64
)

var errSVGComplex = errors.New("its shapes are too complex to draw: they cross themselves too often, or have too many corners")

// svgCost is what was counted.
type svgCost struct {
	drawn, points, letters, work, pieces int
	// painted is in pixels, with those that are painted again.
	painted float64
}

type svgPoint struct{ x, y float64 }

type svgLine struct{ a, b svgPoint }

// outlines are the shape as straight lines, each part of it in one.
func (p *svgPath) outlines(most int) [][]svgPoint {
	var out [][]svgPoint
	n := 0
	add := func(x, y float64) {
		last := &out[len(out)-1]
		if at := (*last)[len(*last)-1]; at.x != x || at.y != y {
			*last = append(*last, svgPoint{x, y})
			n++
		}
	}
	for _, s := range p.segs {
		if n > most {
			return out
		}
		switch s.op {
		case 'M':
			out = append(out, []svgPoint{{s.p[0], s.p[1]}})
			n++
		case 'L':
			add(s.p[0], s.p[1])
		case 'C':
			from := out[len(out)-1]
			at := from[len(from)-1]
			svgCurve(at, s.p, 0, func(x, y float64) bool {
				add(x, y)
				return n <= most
			})
		}
	}
	return out
}

// svgCurve gives the corners of a curve, until add returns false.
func svgCurve(from svgPoint, p [6]float64, depth int, add func(x, y float64) bool) bool {
	dx, dy := p[4]-from.x, p[5]-from.y
	long := math.Hypot(dx, dy)
	far := math.Hypot(p[0]-from.x, p[1]-from.y) + math.Hypot(p[2]-from.x, p[3]-from.y)
	if long > 0 {
		far = (math.Abs((p[0]-from.x)*dy-(p[1]-from.y)*dx) + math.Abs((p[2]-from.x)*dy-(p[3]-from.y)*dx)) / long
	}
	if far <= svgFlat || depth == 16 {
		return add(p[4], p[5])
	}
	mid := func(a, b svgPoint) svgPoint { return svgPoint{(a.x + b.x) / 2, (a.y + b.y) / 2} }
	c1, c2, to := svgPoint{p[0], p[1]}, svgPoint{p[2], p[3]}, svgPoint{p[4], p[5]}
	a, b, c := mid(from, c1), mid(c1, c2), mid(c2, to)
	ab, bc := mid(a, b), mid(b, c)
	m := mid(ab, bc)
	return svgCurve(from, [6]float64{a.x, a.y, ab.x, ab.y, m.x, m.y}, depth+1, add) && svgCurve(m, [6]float64{bc.x, bc.y, c.x, c.y, to.x, to.y}, depth+1, add)
}

// charge counts what a shape costs; width is that of its line, 0 for none. Of a
// filled shape it tells the corners when it has a single outline, 0 when it has
// several, and whether that meets itself.
func (r *svgReader) charge(outlines [][]svgPoint, filled bool, width float64) (corners int, crossed bool) {
	var lines []svgLine
	low, high := svgPoint{r.width, r.height}, svgPoint{}
	parts := 0
	for _, o := range outlines {
		r.points += len(o)
		for i, p := range o {
			low, high = svgPoint{min(low.x, p.x), min(low.y, p.y)}, svgPoint{max(high.x, p.x), max(high.y, p.y)}
			if i > 0 && width > 0 {
				q := o[i-1]
				if max(p.x, q.x)+width > 0 && max(p.y, q.y)+width > 0 && min(p.x, q.x)-width < r.width && min(p.y, q.y)-width < r.height {
					r.painted += min((min(math.Hypot(p.x-q.x, p.y-q.y), r.width+r.height)+width)*width, r.width*r.height)
				}
			}
		}
		if len(o) < 3 {
			continue
		}
		parts++
		for i, p := range o {
			if q := o[(i+1)%len(o)]; p != q {
				lines = append(lines, svgLine{p, q})
			}
		}
	}
	if !filled {
		return 0, false
	}
	if parts == 1 {
		corners = len(lines)
	}
	low, high = svgPoint{max(low.x, 0), max(low.y, 0)}, svgPoint{min(high.x, r.width), min(high.y, r.height)}
	r.painted += max(0, high.x-low.x) * max(0, high.y-low.y)
	if r.work += len(lines) * len(lines); r.work > maxSVGWork || r.points > maxSVGPoints {
		return 0, false
	}
	heights := make([]float64, 0, 2*len(lines))
	for i, l := range lines {
		heights = append(heights, l.a.y, l.b.y)
		for j := i + 1; j < len(lines); j++ {
			y, meets := l.meets(lines[j], j == i+1 || i == 0 && j == len(lines)-1)
			if crossed = crossed || meets; !math.IsNaN(y) {
				heights = append(heights, y)
			}
		}
		if len(heights) > maxSVGHeights || r.work+svgCut*len(heights)*len(lines) > maxSVGWork {
			r.work = maxSVGWork + 1
			return 0, false
		}
	}
	slices.Sort(heights)
	heights = slices.CompactFunc(heights, func(a, b float64) bool { return b-a < 1e-3 })
	r.work += svgCut * len(heights) * len(lines)
	r.pieces += len(heights)
	for _, l := range lines {
		from, _ := slices.BinarySearch(heights, min(l.a.y, l.b.y))
		to, _ := slices.BinarySearch(heights, max(l.a.y, l.b.y))
		r.pieces += (to - from) / 2
	}
	return corners, crossed
}

// meets tells whether two lines of an outline have a point in common, but for the
// one between neighbours, and at which height they cross, NaN if they do not.
func (l svgLine) meets(m svgLine, neighbours bool) (float64, bool) {
	none := math.NaN()
	if max(l.a.x, l.b.x) < min(m.a.x, m.b.x) || max(m.a.x, m.b.x) < min(l.a.x, l.b.x) || max(l.a.y, l.b.y) < min(m.a.y, m.b.y) || max(m.a.y, m.b.y) < min(l.a.y, l.b.y) {
		return none, false
	}
	side := func(l svgLine, p svgPoint) float64 {
		return (l.b.x-l.a.x)*(p.y-l.a.y) - (l.b.y-l.a.y)*(p.x-l.a.x)
	}
	a, b, c, d := side(m, l.a), side(m, l.b), side(l, m.a), side(l, m.b)
	if a == 0 && b == 0 { // on one line, and their boxes meet
		dot := (l.b.x-l.a.x)*(m.b.x-m.a.x) + (l.b.y-l.a.y)*(m.b.y-m.a.y)
		return none, !neighbours || dot < 0
	}
	if a*b > 0 || c*d > 0 {
		return none, false
	}
	if a*b < 0 && c*d < 0 {
		return l.a.y + (l.b.y-l.a.y)*a/(a-b), true
	}
	return none, !neighbours
}

// tooMuch is why a drawing is refused, nil while it is not.
func (r *svgReader) tooMuch() error {
	switch {
	case r.drawn > maxSVGShapes, r.points > maxSVGPoints:
		return fmt.Errorf("its svg has more than %d shapes, or %d points in them", maxSVGShapes, maxSVGPoints)
	case r.letters > maxSVGLetters:
		return fmt.Errorf("its texts have more than %d letters", maxSVGLetters)
	case r.work > maxSVGWork, r.pieces > maxSVGPieces:
		return errSVGComplex
	case r.painted > maxSVGLayers*r.width*r.height:
		return fmt.Errorf("its shapes lie over one another more than %d times", maxSVGLayers)
	}
	return nil
}
