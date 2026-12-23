package ui

import (
	"math"
	"strconv"
	"strings"
	"sync"
)

// The paths, numbers and names of an SVG (svg.go).

// svgSeg is a step of a path, in absolute coordinates: M, L, C or Z.
type svgSeg struct {
	op byte
	p  [6]float64
}

func (s *svgSeg) points() int {
	switch s.op {
	case 'Z':
		return 0
	case 'C':
		return 3
	}
	return 1
}

type svgPath struct {
	segs []svgSeg
	// bad: it ends where something was not understood.
	bad bool
}

// write is the d of the path.
func (p *svgPath) write() string {
	var d []byte
	for i := range p.segs {
		s := &p.segs[i]
		d = append(d, s.op)
		for j, v := range s.p[:2*s.points()] {
			if j > 0 {
				d = append(d, ' ')
			}
			d = strconv.AppendFloat(d, v, 'f', -1, 64)
		}
	}
	return string(d)
}

func (p *svgPath) add(op byte, n ...float64) {
	s := svgSeg{op: op}
	copy(s.p[:], n)
	p.segs = append(p.segs, s)
}

// svgShape is the path of an element; one of nothing for a shape without size.
func svgShape(name string, attrs map[string]string) *svgPath {
	p := &svgPath{}
	num := func(key string) float64 {
		n, _ := svgLength(attrs[key], 0)
		return n
	}
	switch name {
	case "path":
		p.parse(attrs["d"])
	case "line":
		p.add('M', num("x1"), num("y1"))
		p.add('L', num("x2"), num("y2"))
	case "polyline", "polygon":
		n, ok := svgNumbers(attrs["points"], len(attrs["points"]))
		p.bad = !ok || len(n)%2 == 1
		for i := 0; i+1 < len(n); i += 2 {
			op := byte('L')
			if i == 0 {
				op = 'M'
			}
			p.add(op, n[i], n[i+1])
		}
		if name == "polygon" && len(n) > 1 {
			p.add('Z')
		}
	case "circle":
		p.oval(num("cx"), num("cy"), num("r"), num("r"))
	case "ellipse":
		p.oval(num("cx"), num("cy"), num("rx"), num("ry"))
	case "rect":
		x, y, w, h := num("x"), num("y"), num("width"), num("height")
		if !(w > 0 && h > 0) {
			break
		}
		rx, okX := svgLength(attrs["rx"], 0)
		ry, okY := svgLength(attrs["ry"], 0)
		if !okX {
			rx = ry
		}
		if !okY {
			ry = rx
		}
		p.rect(x, y, w, h, min(rx, w/2), min(ry, h/2))
	}
	return p
}

func (p *svgPath) rect(x, y, w, h, rx, ry float64) {
	r, b := x+w, y+h
	if !(rx > 0 && ry > 0) {
		p.add('M', x, y)
		p.add('L', r, y)
		p.add('L', r, b)
		p.add('L', x, b)
		p.add('Z')
		return
	}
	cx, cy := rx*(1-svgCircleArm), ry*(1-svgCircleArm)
	p.add('M', x+rx, y)
	p.add('L', r-rx, y)
	p.add('C', r-cx, y, r, y+cy, r, y+ry)
	p.add('L', r, b-ry)
	p.add('C', r, b-cy, r-cx, b, r-rx, b)
	p.add('L', x+rx, b)
	p.add('C', x+cx, b, x, b-cy, x, b-ry)
	p.add('L', x, y+ry)
	p.add('C', x, y+cy, x+cx, y, x+rx, y)
	p.add('Z')
}

func (p *svgPath) oval(x, y, rx, ry float64) {
	if !(rx > 0 && ry > 0) {
		return
	}
	ax, ay := rx*svgCircleArm, ry*svgCircleArm
	p.add('M', x+rx, y)
	p.add('C', x+rx, y+ay, x+ax, y+ry, x, y+ry)
	p.add('C', x-ax, y+ry, x-rx, y+ay, x-rx, y)
	p.add('C', x-rx, y-ay, x-ax, y-ry, x, y-ry)
	p.add('C', x+ax, y-ry, x+rx, y-ay, x+rx, y)
	p.add('Z')
}

// svgArgs is how many numbers the commands of a path take.
var svgArgs = map[byte]int{'M': 2, 'L': 2, 'H': 1, 'V': 1, 'C': 6, 'S': 4, 'Q': 4, 'T': 2, 'A': 7, 'Z': 0}

// parse reads the d of a path, up to the first error as browsers do.
func (p *svgPath) parse(d string) {
	in := svgScanner{s: d}
	var x, y, sx, sy float64 // where the pen is, and where this part began
	var cx, cy float64       // the last control point, for S and T
	var last byte
	defer func() {
		// A move that nothing follows draws nothing.
		for len(p.segs) > 0 && p.segs[len(p.segs)-1].op == 'M' {
			p.segs = p.segs[:len(p.segs)-1]
		}
	}()
	for in.skip(); in.s != ""; in.skip() {
		op := in.s[0]
		upper := op &^ 0x20
		args, known := svgArgs[upper]
		if !known || len(p.segs) == 0 && upper != 'M' {
			p.bad = true
			return
		}
		in.s = in.s[1:]
		if upper == 'Z' {
			if last != 'Z' {
				p.add('Z')
			}
			x, y, last = sx, sy, 'Z'
			continue
		}
		for first := true; ; first = false {
			if in.skip(); !first && !in.more() {
				break
			}
			var n [7]float64
			for i := range args {
				ok := false
				if upper == 'A' && (i == 3 || i == 4) {
					n[i], ok = in.flag()
				} else {
					n[i], ok = in.number()
				}
				if !ok {
					p.bad = true
					return
				}
			}
			if op != upper { // relative
				switch upper {
				case 'H':
					n[0] += x
				case 'V':
					n[0] += y
				case 'A':
					n[5], n[6] = n[5]+x, n[6]+y
				default:
					for i := 0; i < args; i += 2 {
						n[i], n[i+1] = n[i]+x, n[i+1]+y
					}
				}
			}
			if last == 'Z' && upper != 'M' {
				p.add('M', sx, sy)
			}
			fx, fy := x, y
			switch upper {
			case 'M':
				if x, y = n[0], n[1]; first {
					sx, sy = x, y
					p.add('M', x, y)
				} else {
					p.add('L', x, y)
				}
			case 'L':
				x, y = n[0], n[1]
				p.add('L', x, y)
			case 'H':
				x = n[0]
				p.add('L', x, y)
			case 'V':
				y = n[0]
				p.add('L', x, y)
			case 'C':
				cx, cy, x, y = n[2], n[3], n[4], n[5]
				p.add('C', n[:6]...)
			case 'S':
				ax, ay := x, y
				if last == 'C' || last == 'S' {
					ax, ay = 2*x-cx, 2*y-cy
				}
				cx, cy, x, y = n[0], n[1], n[2], n[3]
				p.add('C', ax, ay, cx, cy, x, y)
			case 'Q', 'T':
				switch {
				case upper == 'Q':
					cx, cy, x, y = n[0], n[1], n[2], n[3]
				case last == 'Q' || last == 'T':
					cx, cy, x, y = 2*x-cx, 2*y-cy, n[0], n[1]
				default:
					cx, cy, x, y = x, y, n[0], n[1]
				}
				p.add('C', fx+(cx-fx)*2/3, fy+(cy-fy)*2/3, x+(cx-x)*2/3, y+(cy-y)*2/3, x, y)
			case 'A':
				x, y = n[5], n[6]
				p.arc(fx, fy, n[0], n[1], n[2], n[3] == 1, n[4] == 1, x, y)
			}
			last = upper
		}
	}
}

// arc is the A of a path as curves (SVG 1.1, F.6).
func (p *svgPath) arc(x1, y1, rx, ry, turn float64, large, sweep bool, x2, y2 float64) {
	rx, ry = math.Abs(rx), math.Abs(ry)
	if x1 == x2 && y1 == y2 {
		return
	}
	if rx == 0 || ry == 0 {
		p.add('L', x2, y2)
		return
	}
	sin, cos := math.Sincos(turn * math.Pi / 180)
	dx, dy := (x1-x2)/2, (y1-y2)/2
	x, y := cos*dx+sin*dy, cos*dy-sin*dx
	if big := x*x/(rx*rx) + y*y/(ry*ry); big > 1 {
		rx, ry = rx*math.Sqrt(big), ry*math.Sqrt(big)
	}
	under := rx*rx*y*y + ry*ry*x*x
	f := math.Sqrt(max(0, (rx*rx*ry*ry-under)/under))
	if large == sweep {
		f = -f
	}
	cx, cy := f*rx*y/ry, -f*ry*x/rx
	from := math.Atan2((y-cy)/ry, (x-cx)/rx)
	by := math.Atan2((-y-cy)/ry, (-x-cx)/rx) - from
	if sweep && by < 0 {
		by += 2 * math.Pi
	} else if !sweep && by > 0 {
		by -= 2 * math.Pi
	}
	n := max(1, math.Ceil(math.Abs(by)/(math.Pi/2)-1e-9))
	if !(n <= 4) {
		p.add('L', x2, y2)
		return
	}
	at := matrix{cos * rx, sin * rx, -sin * ry, cos * ry, cos*cx - sin*cy + (x1+x2)/2, sin*cx + cos*cy + (y1+y2)/2}
	step := by / n
	arm := 4.0 / 3 * math.Tan(step/4)
	for i := range int(n) {
		s0, c0 := math.Sincos(from + step*float64(i))
		s1, c1 := math.Sincos(from + step*float64(i+1))
		ax, ay := at.apply(c0-arm*s0, s0+arm*c0)
		bx, by := at.apply(c1+arm*s1, s1-arm*c1)
		ex, ey := at.apply(c1, s1)
		if i == int(n)-1 {
			ex, ey = x2, y2
		}
		p.add('C', ax, ay, bx, by, ex, ey)
	}
}

// svgScanner reads the numbers of a path or a list.
type svgScanner struct{ s string }

func svgSeparator(c rune) bool {
	return c == ' ' || c == ',' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func (in *svgScanner) skip() { in.s = strings.TrimLeftFunc(in.s, svgSeparator) }

// more reports that a number follows.
func (in *svgScanner) more() bool {
	return in.s != "" && (in.s[0] >= '0' && in.s[0] <= '9' || in.s[0] == '.' || in.s[0] == '-' || in.s[0] == '+')
}

func (in *svgScanner) flag() (float64, bool) {
	in.skip()
	if in.s == "" || in.s[0] != '0' && in.s[0] != '1' {
		return 0, false
	}
	v := float64(in.s[0] - '0')
	in.s = in.s[1:]
	return v, true
}

func (in *svgScanner) number() (float64, bool) {
	in.skip()
	i, digits := 0, 0
	run := func() {
		for ; i < len(in.s) && in.s[i] >= '0' && in.s[i] <= '9'; i++ {
			digits++
		}
	}
	if i < len(in.s) && (in.s[i] == '-' || in.s[i] == '+') {
		i++
	}
	if run(); i < len(in.s) && in.s[i] == '.' {
		i++
		run()
	}
	if digits == 0 {
		return 0, false
	}
	if i < len(in.s) && in.s[i]|0x20 == 'e' {
		mantissa := i
		if i++; i < len(in.s) && (in.s[i] == '-' || in.s[i] == '+') {
			i++
		}
		digits = 0
		if run(); digits == 0 { // the em of a length
			i = mantissa
		}
	}
	v, err := strconv.ParseFloat(in.s[:i], 64)
	in.s = in.s[i:]
	return v, err == nil
}

// svgNumbers reads at most n numbers, and nothing else.
func svgNumbers(s string, n int) ([]float64, bool) {
	var out []float64
	in := svgScanner{s: s}
	for in.skip(); in.s != ""; in.skip() {
		v, ok := in.number()
		if !ok || len(out) == n {
			return out, false
		}
		out = append(out, v)
	}
	return out, true
}

var svgUnits = map[string]float64{"": 1, "px": 1, "pt": 4.0 / 3, "pc": 16, "in": 96, "cm": 96 / 2.54, "mm": 9.6 / 2.54}

// svgLength is a length in pixels; em is the size of the font around it.
func svgLength(s string, em float64) (float64, bool) {
	in := svgScanner{s: s}
	v, ok := in.number()
	if !ok {
		return 0, false
	}
	unit := strings.TrimSpace(in.s)
	if by, ok := svgUnits[unit]; ok {
		return v * by, true
	}
	switch {
	case em > 0 && unit == "em":
		return v * em, true
	case em > 0 && unit == "%":
		return v * em / 100, true
	}
	return 0, false
}

// svgColors are the names of CSS.
var svgColors = sync.OnceValue(func() map[string]string {
	list := strings.Fields(svgColorNames)
	out := make(map[string]string, len(list)/2)
	for i := 0; i < len(list); i += 2 {
		out[list[i]] = list[i+1]
	}
	return out
})

const svgColorNames = `blue 0000ff red ff0000 green 008000 yellow ffff00 orange ffa500 purple 800080 black 000000 gray 808080 grey 808080 indigo 4b0082 pink ffc0cb
	violet ee82ee white ffffff cyan 00ffff magenta ff00ff aliceblue f0f8ff antiquewhite faebd7 aqua 00ffff aquamarine 7fffd4 azure f0ffff beige f5f5dc
	bisque ffe4c4 blanchedalmond ffebcd blueviolet 8a2be2 brown a52a2a burlywood deb887 cadetblue 5f9ea0 chartreuse 7fff00 chocolate d2691e coral ff7f50
	cornflowerblue 6495ed cornsilk fff8dc crimson dc143c darkblue 00008b darkcyan 008b8b darkgoldenrod b8860b darkgray a9a9a9 darkgreen 006400
	darkgrey a9a9a9 darkkhaki bdb76b darkmagenta 8b008b darkolivegreen 556b2f darkorange ff8c00 darkorchid 9932cc darkred 8b0000 darksalmon e9967a
	darkseagreen 8fbc8f darkslateblue 483d8b darkslategray 2f4f4f darkslategrey 2f4f4f darkturquoise 00ced1 darkviolet 9400d3 deeppink ff1493
	deepskyblue 00bfff dimgray 696969 dimgrey 696969 dodgerblue 1e90ff firebrick b22222 floralwhite fffaf0 forestgreen 228b22 fuchsia ff00ff
	gainsboro dcdcdc ghostwhite f8f8ff gold ffd700 goldenrod daa520 greenyellow adff2f honeydew f0fff0 hotpink ff69b4 indianred cd5c5c ivory fffff0
	khaki f0e68c lavender e6e6fa lavenderblush fff0f5 lawngreen 7cfc00 lemonchiffon fffacd lightblue add8e6 lightcoral f08080 lightcyan e0ffff
	lightgoldenrodyellow fafad2 lightgray d3d3d3 lightgreen 90ee90 lightgrey d3d3d3 lightpink ffb6c1 lightsalmon ffa07a lightseagreen 20b2aa
	lightskyblue 87cefa lightslategray 778899 lightslategrey 778899 lightsteelblue b0c4de lightyellow ffffe0 lime 00ff00 limegreen 32cd32 linen faf0e6
	maroon 800000 mediumaquamarine 66cdaa mediumblue 0000cd mediumorchid ba55d3 mediumpurple 9370db mediumseagreen 3cb371 mediumslateblue 7b68ee
	mediumspringgreen 00fa9a mediumturquoise 48d1cc mediumvioletred c71585 midnightblue 191970 mintcream f5fffa mistyrose ffe4e1 moccasin ffe4b5
	navajowhite ffdead navy 000080 oldlace fdf5e6 olive 808000 olivedrab 6b8e23 orangered ff4500 orchid da70d6 palegoldenrod eee8aa palegreen 98fb98
	paleturquoise afeeee palevioletred db7093 papayawhip ffefd5 peachpuff ffdab9 peru cd853f plum dda0dd powderblue b0e0e6 rebeccapurple 663399
	rosybrown bc8f8f royalblue 4169e1 saddlebrown 8b4513 salmon fa8072 sandybrown f4a460 seagreen 2e8b57 seashell fff5ee sienna a0522d silver c0c0c0
	skyblue 87ceeb slateblue 6a5acd slategray 708090 slategrey 708090 snow fffafa springgreen 00ff7f steelblue 4682b4 tan d2b48c teal 008080
	thistle d8bfd8 tomato ff6347 turquoise 40e0d0 wheat f5deb3 whitesmoke f5f5f5 yellowgreen 9acd32`
