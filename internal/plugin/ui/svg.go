package ui

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The SVG of a picture (docs/PLUGIN_UI.md, 4.4.9) is a stranger's, and is drawn
// by a browser and by go-gui. None of it is passed on: it is read into shapes
// and lines of text, and these are written with the little of SVG that both draw
// the same, which is one svg with a path or a text for each of them. What is not
// understood is left out and named.

const (
	// MaxPicture bounds the SVG of a picture in bytes, as it comes and as it is
	// written.
	MaxPicture = 256 << 10
	// maxPictureSide is how wide and how high a drawing may be, in pixels.
	maxPictureSide = 4096
	maxSVGShapes   = 5_000
	maxSVGDepth    = 32
	// maxSVGDashes bounds the pieces of all dashed lines.
	maxSVGDashes  = 20_000
	maxDashParts  = 16
	maxSVGCoord   = 100_000
	maxSVGText    = 500
	maxSVGFont    = 256
	svgNamespace  = "http://www.w3.org/2000/svg"
	svgOwnColor   = "currentColor"
	svgCircleArm  = 0.5522847498307936
	svgMiddleLine = 0.35
	svgHanging    = 0.75
)

// picture is an SVG as klados writes it.
type picture struct {
	svg           string
	width, height float64
	// at leads from the coordinates of the source to pixels of the drawing.
	at matrix
	// left names what was left out.
	left []string
}

// matrix is a b c d e f of SVG: x' = ax+cy+e, y' = bx+dy+f.
type matrix [6]float64

var identity = matrix{1, 0, 0, 1, 0, 0}

func (m matrix) mul(n matrix) matrix {
	return matrix{
		m[0]*n[0] + m[2]*n[1], m[1]*n[0] + m[3]*n[1],
		m[0]*n[2] + m[2]*n[3], m[1]*n[2] + m[3]*n[3],
		m[0]*n[4] + m[2]*n[5] + m[4], m[1]*n[4] + m[3]*n[5] + m[5],
	}
}

func (m matrix) apply(x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

// scale is how much longer things get, in the mean of all directions.
func (m matrix) scale() float64 { return math.Sqrt(math.Abs(m[0]*m[3] - m[1]*m[2])) }

// svgPaint is a colour as #rrggbb or currentColor, "" for none.
type svgPaint struct {
	color string
	alpha float64
}

// svgLook is what an element hands down to those in it, and where it is.
type svgLook struct {
	at                                  matrix
	fill, stroke                        svgPaint
	color                               svgPaint // what currentColor means
	opacity, fillOpacity, strokeOpacity float64
	strokeWidth, dashOffset             float64
	dashes                              []float64
	evenOdd, hidden, gone               bool
	lineCap, lineJoin                   string
	fontSize, baseline                  float64
	bold, italic, mono                  bool
	anchor                              string
}

type svgElement struct {
	name string
	look svgLook
}

type svgReader struct {
	shapes, texts bytes.Buffer
	svgCost
	dashes         float64
	left           map[string]bool
	run            *svgRun
	lineY          float64
	width, height  float64
	stack          []svgElement
	skipped, depth int
}

// svgRun is a line of text that is being read.
type svgRun struct {
	look svgLook
	x, y float64
	text strings.Builder
}

var errSVGSize = errors.New("its svg has no width and height and no viewBox")

// Drawing is an SVG file of a plugin, written anew as that of a picture is, "" if
// klados would draw nothing of it.
func Drawing(src string) string {
	p, err := readPicture(src)
	if err != nil || strings.HasSuffix(p.svg, `font-family="sans-serif"></svg>`) {
		return ""
	}
	return p.svg
}

// readPicture reads an SVG and writes it anew.
func readPicture(src string) (*picture, error) {
	if len(src) > MaxPicture {
		return nil, fmt.Errorf("its svg has %d KiB; at most %d", len(src)>>10, MaxPicture>>10)
	}
	if !utf8.ValidString(src) {
		return nil, errors.New("its svg is not UTF-8")
	}
	r := &svgReader{left: map[string]bool{}}
	d := xml.NewDecoder(strings.NewReader(src))
	at := identity
	for done := false; ; {
		t, err := d.Token()
		if errors.Is(err, io.EOF) {
			if !done {
				return nil, errors.New("its svg is empty")
			}
			break
		}
		if err != nil {
			return nil, fmt.Errorf("its svg cannot be read: %s", cutString(err.Error(), 200))
		}
		switch t := t.(type) {
		case xml.Directive:
			if bytes.ContainsAny(t, "[") {
				return nil, errors.New("its svg has a DOCTYPE with declarations")
			}
		case xml.StartElement:
			if done {
				return nil, errors.New("its svg has more than one element at the top")
			}
			if r.depth++; r.depth > maxSVGDepth {
				return nil, fmt.Errorf("its svg is nested deeper than %d elements", maxSVGDepth)
			}
			if r.depth == 1 {
				if at, err = r.root(t); err != nil {
					return nil, err
				}
				continue
			}
			r.start(t)
			if err := r.tooMuch(); err != nil {
				return nil, err
			}
		case xml.EndElement:
			r.end()
			if err := r.tooMuch(); err != nil {
				return nil, err
			}
			r.depth--
			done = r.depth == 0
		case xml.CharData:
			if r.run != nil && r.skipped == 0 {
				r.run.text.Write(t)
			}
		}
	}
	p := &picture{width: r.width, height: r.height, at: at, left: slices.Sorted(maps.Keys(r.left))}
	size := `width="` + svgNum(r.width) + `" height="` + svgNum(r.height) + `" viewBox="0 0 ` + svgNum(r.width) + " " + svgNum(r.height) + `"`
	p.svg = `<svg xmlns="` + svgNamespace + `" ` + size + ` font-family="sans-serif">` + r.shapes.String() + r.texts.String() + "</svg>"
	if len(p.svg) > MaxPicture {
		return nil, fmt.Errorf("its svg has more than %d KiB of shapes and texts", MaxPicture>>10)
	}
	return p, nil
}

// root reads the outermost element: the size of the drawing, and how the
// coordinates of its viewBox become pixels.
func (r *svgReader) root(t xml.StartElement) (matrix, error) {
	if t.Name.Local != "svg" || t.Name.Space != svgNamespace && t.Name.Space != "" {
		return identity, fmt.Errorf("its svg begins with <%s>", svgName(t.Name.Local))
	}
	attrs := svgAttrs(t.Attr)
	width, _ := svgLength(attrs["width"], 0)
	height, _ := svgLength(attrs["height"], 0)
	box, ok := svgNumbers(attrs["viewBox"], 5)
	boxed := ok && len(box) == 4 && box[2] > 0 && box[3] > 0
	switch {
	case !boxed && (width <= 0 || height <= 0):
		return identity, errSVGSize
	case !boxed:
		box = []float64{0, 0, width, height}
	case width > 0 && height <= 0:
		height = width * box[3] / box[2]
	case height > 0 && width <= 0:
		width = height * box[2] / box[3]
	case width <= 0:
		// Of a drawing in degrees or metres nobody knows how large it is meant.
		width, height = box[2], box[3]
		if side := max(width, height); side < 100 || side > maxPictureSide {
			by := min(max(side, 100), maxPictureSide) / side
			width, height = width*by, height*by
		}
	}
	width, height = svgRound(width), svgRound(height)
	if !(min(width, height) >= 1 && max(width, height) <= maxPictureSide) {
		return identity, fmt.Errorf("its svg is %.4g by %.4g pixels; a side has 1 to %d", width, height, maxPictureSide)
	}
	r.width, r.height = width, height
	by := min(width/box[2], height/box[3])
	at := matrix{by, 0, 0, by, (width-box[2]*by)/2 - box[0]*by, (height-box[3]*by)/2 - box[1]*by}
	own := svgPaint{svgOwnColor, 1}
	look := r.look(svgLook{
		at: at, fill: own, color: own, opacity: 1, fillOpacity: 1, strokeOpacity: 1, strokeWidth: 1, lineCap: "butt", lineJoin: "miter", fontSize: 16, anchor: "start",
	}, attrs)
	look.at = at
	r.stack = append(r.stack, svgElement{"svg", look})
	return at, nil
}

// svgSilent are elements nobody sees.
var svgSilent = map[string]bool{"title": true, "desc": true, "metadata": true, "defs": true}

func (r *svgReader) start(t xml.StartElement) {
	if r.skipped > 0 {
		r.skipped++
		return
	}
	name, in := t.Name.Local, r.stack[len(r.stack)-1]
	ours := t.Name.Space == svgNamespace || t.Name.Space == ""
	known := false
	switch name {
	case "g", "path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "text":
		known = in.name == "svg" || in.name == "g"
	case "tspan":
		known = in.name == "text" || in.name == "tspan"
	}
	if !known || !ours {
		if r.skipped = 1; !ours || !svgSilent[name] {
			r.leave("<" + svgName(name) + ">")
		}
		return
	}
	attrs := svgAttrs(t.Attr)
	look := r.look(in.look, attrs)
	r.stack = append(r.stack, svgElement{name, look})
	switch {
	case look.gone, name == "g":
	case name == "text", name == "tspan":
		r.text(name, look, attrs)
	default:
		r.draw(svgShape(name, attrs), &look)
	}
}

func (r *svgReader) end() {
	if r.skipped > 0 {
		r.skipped--
		return
	}
	if r.stack[len(r.stack)-1].name == "text" {
		r.write()
	}
	r.stack = r.stack[:len(r.stack)-1]
}

func (r *svgReader) leave(what string) { r.left[what] = true }

// svgName is a name as it may be told.
func svgName(s string) string {
	return cutString(strings.Map(func(c rune) rune {
		if unicode.IsLetter(c) || unicode.IsDigit(c) || strings.ContainsRune("-_.:", c) {
			return c
		}
		return -1
	}, s), 40)
}

// svgProperties are the attributes that can be in a style as well.
var svgProperties = map[string]bool{
	"fill": true, "fill-opacity": true, "fill-rule": true, "stroke": true, "stroke-opacity": true, "stroke-width": true, "stroke-linecap": true,
	"stroke-linejoin": true, "stroke-dasharray": true, "stroke-dashoffset": true, "opacity": true, "color": true, "display": true, "visibility": true,
	"font-size": true, "font-weight": true, "font-style": true, "font-family": true, "text-anchor": true, "dominant-baseline": true,
	"clip-path": true, "mask": true, "filter": true, "marker-start": true, "marker-mid": true, "marker-end": true, "transform": true,
}

func svgAttrs(list []xml.Attr) map[string]string {
	out := make(map[string]string, len(list))
	for _, a := range list {
		if a.Name.Space == "" {
			out[a.Name.Local] = strings.TrimSpace(a.Value)
		}
	}
	for decl := range strings.SplitSeq(out["style"], ";") {
		name, value, _ := strings.Cut(decl, ":")
		if name = strings.ToLower(strings.TrimSpace(name)); svgProperties[name] && name != "transform" {
			out[name] = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(value), "!important"))
		}
	}
	return out
}

// look is what an element with attrs looks like in one that looks like l.
func (r *svgReader) look(l svgLook, attrs map[string]string) svgLook {
	for name, value := range attrs {
		if !svgProperties[name] || value == "" || strings.EqualFold(value, "inherit") {
			continue
		}
		word := strings.ToLower(value)
		switch name {
		case "fill-rule":
			l.evenOdd = word == "evenodd"
		case "fill-opacity":
			l.fillOpacity = svgShare(word, l.fillOpacity)
		case "stroke-opacity":
			l.strokeOpacity = svgShare(word, l.strokeOpacity)
		case "opacity":
			l.opacity *= svgShare(word, 1)
		case "stroke-width":
			if n, ok := svgLength(word, l.fontSize); ok && n >= 0 {
				l.strokeWidth = n
			}
		case "stroke-linecap":
			l.lineCap = svgWord(word, l.lineCap, "butt", "round", "square")
		case "stroke-linejoin":
			l.lineJoin = svgWord(word, l.lineJoin, "miter", "round", "bevel")
		case "stroke-dasharray":
			l.dashes = r.dashArray(word)
		case "stroke-dashoffset":
			l.dashOffset, _ = svgLength(word, l.fontSize)
		case "display":
			l.gone = l.gone || word == "none"
		case "visibility":
			l.hidden = word != "visible"
		case "font-weight":
			n, err := strconv.Atoi(word)
			l.bold = err == nil && n >= 600 || word == "bold" || word == "bolder"
		case "font-style":
			l.italic = word == "italic" || word == "oblique"
		case "font-family":
			l.mono = strings.Contains(word, "mono") || strings.Contains(word, "courier") || strings.Contains(word, "consolas") || strings.Contains(word, "menlo")
		case "text-anchor":
			l.anchor = svgWord(word, l.anchor, "start", "middle", "end")
		case "dominant-baseline":
			l.baseline = map[string]float64{"middle": svgMiddleLine, "central": svgMiddleLine, "hanging": svgHanging, "text-before-edge": svgHanging}[word]
		case "clip-path", "mask", "filter", "marker-start", "marker-mid", "marker-end":
			if word != "none" {
				r.leave(name)
			}
		}
	}
	// Those that others are made of.
	if n, ok := svgLength(attrs["font-size"], l.fontSize); ok && n >= 0 {
		l.fontSize = n
	}
	if v, ok := attrs["color"]; ok {
		l.color = r.paint(v, l.color, l.color)
	}
	if v, ok := attrs["fill"]; ok {
		l.fill = r.paint(v, l.fill, l.color)
	}
	if v, ok := attrs["stroke"]; ok {
		l.stroke = r.paint(v, l.stroke, l.color)
	}
	if v, ok := attrs["transform"]; ok {
		if m, ok := svgTransform(v); ok {
			l.at = l.at.mul(m)
		} else {
			r.leave("transform")
		}
	}
	return l
}

func svgWord(word, was string, of ...string) string {
	if slices.Contains(of, word) {
		return word
	}
	return was
}

// svgShare is an opacity, from 0 to 1.
func svgShare(s string, was float64) float64 {
	n, percent := strings.CutSuffix(s, "%")
	v, ok := svgLength(n, 0)
	if !ok {
		return was
	}
	if percent {
		v /= 100
	}
	return min(max(v, 0), 1)
}

func (r *svgReader) dashArray(s string) []float64 {
	if s == "none" {
		return nil
	}
	var out []float64
	sum := 0.0
	for _, part := range strings.FieldsFunc(s, svgSeparator) {
		n, ok := svgLength(part, 0)
		if !ok || n < 0 || len(out) == maxDashParts {
			r.leave("stroke-dasharray")
			return nil
		}
		out, sum = append(out, n), sum+n
	}
	if sum == 0 {
		return nil
	}
	if len(out)%2 == 1 {
		if len(out)*2 > maxDashParts {
			r.leave("stroke-dasharray")
			return nil
		}
		out = append(out, out...)
	}
	return out
}

// paint reads a colour; what it does not know changes nothing.
func (r *svgReader) paint(s string, was, own svgPaint) svgPaint {
	s = strings.ToLower(s)
	switch {
	case s == "none", s == "transparent":
		return svgPaint{}
	case s == "currentcolor":
		return own
	case s == "", s == "inherit":
		return was
	case strings.HasPrefix(s, "url("):
		r.leave("url()")
		return svgPaint{}
	}
	if p, ok := svgColor(s); ok {
		return p
	}
	r.leave("the colour " + svgName(s))
	return was
}

func svgColor(s string) (svgPaint, bool) {
	if hex, ok := svgColors()[s]; ok {
		return svgPaint{"#" + hex, 1}, true
	}
	if hex, ok := strings.CutPrefix(s, "#"); ok {
		if len(hex) == 3 || len(hex) == 4 {
			long := make([]byte, 0, 8)
			for i := range len(hex) {
				long = append(long, hex[i], hex[i])
			}
			hex = string(long)
		}
		if len(hex) != 6 && len(hex) != 8 {
			return svgPaint{}, false
		}
		n, err := strconv.ParseUint(hex, 16, 32)
		if err != nil {
			return svgPaint{}, false
		}
		if len(hex) == 6 {
			return svgPaint{"#" + hex, 1}, true
		}
		return svgPaint{"#" + hex[:6], float64(n&0xff) / 255}, true
	}
	list, ok := strings.CutPrefix(strings.TrimPrefix(s, "rgba"), "rgb")
	if !ok && !strings.HasPrefix(s, "rgba") {
		return svgPaint{}, false
	}
	parts := strings.FieldsFunc(strings.Trim(list, "()"), func(c rune) bool { return svgSeparator(c) || c == '/' })
	if len(parts) != 3 && len(parts) != 4 {
		return svgPaint{}, false
	}
	out := svgPaint{"#", 1}
	for i, part := range parts {
		if i == 3 {
			out.alpha = svgShare(part, 1)
			continue
		}
		n, percent := strings.CutSuffix(part, "%")
		v, ok := svgLength(n, 0)
		if !ok {
			return svgPaint{}, false
		}
		if percent {
			v *= 2.55
		}
		out.color += fmt.Sprintf("%02x", int(math.Round(min(max(v, 0), 255))))
	}
	return out, true
}

// svgTransform reads a list of functions; false for what is none.
func svgTransform(s string) (matrix, bool) {
	out := identity
	for s = strings.TrimLeftFunc(s, svgSeparator); s != ""; s = strings.TrimLeftFunc(s, svgSeparator) {
		name, rest, ok := strings.Cut(s, "(")
		args, after, closed := strings.Cut(rest, ")")
		n, numbers := svgNumbers(args, 6)
		if !ok || !closed || !numbers || len(n) == 0 {
			return identity, false
		}
		m, s2 := identity, after
		switch name = strings.TrimSpace(name); {
		case name == "matrix" && len(n) == 6:
			m = matrix(n)
		case name == "translate" && len(n) <= 2:
			m[4], m[5] = n[0], append(n, 0)[1]
		case name == "scale" && len(n) <= 2:
			m[0], m[3] = n[0], n[len(n)-1]
		case name == "rotate" && (len(n) == 1 || len(n) == 3):
			sin, cos := math.Sincos(n[0] * math.Pi / 180)
			m = matrix{cos, sin, -sin, cos, 0, 0}
			if len(n) == 3 {
				m = matrix{1, 0, 0, 1, n[1], n[2]}.mul(m).mul(matrix{1, 0, 0, 1, -n[1], -n[2]})
			}
		case name == "skewX" && len(n) == 1:
			m[2] = math.Tan(n[0] * math.Pi / 180)
		case name == "skewY" && len(n) == 1:
			m[1] = math.Tan(n[0] * math.Pi / 180)
		default:
			return identity, false
		}
		out, s = out.mul(m), s2
	}
	return out, true
}

// text begins a line: a text does, and a tspan that says where. Any other tspan
// goes on with the line, which looks as it began.
func (r *svgReader) text(name string, look svgLook, attrs map[string]string) {
	for _, key := range []string{"rotate", "textLength"} {
		if attrs[key] != "" {
			r.leave(key)
		}
	}
	num := func(key string) (float64, bool) {
		for _, first := range strings.FieldsFunc(attrs[key], svgSeparator) {
			return svgLength(first, look.fontSize)
		}
		return 0, false
	}
	x, placed := num("x")
	y, down := num("y")
	if name == "tspan" {
		if !placed {
			return
		}
		r.write()
		if !down {
			y = r.lineY
		}
	}
	dx, _ := num("dx")
	dy, _ := num("dy")
	r.lineY = y + dy
	r.run = &svgRun{look: look, x: x + dx, y: r.lineY}
}

// write ends the line that is being read.
func (r *svgReader) write() {
	run := r.run
	if r.run = nil; run == nil {
		return
	}
	l := &run.look
	text := strings.Join(strings.Fields(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) && !unicode.IsSpace(c) {
			return -1
		}
		return c
	}, run.text.String())), " ")
	fill := l.painted(l.fill, l.fillOpacity)
	if text == "" || l.hidden || l.gone || fill.color == "" {
		return
	}
	if len(text) > maxSVGText {
		text = cutString(text, maxSVGText-len("…"))
	}
	m := l.at
	const even = 1e-6
	if m[0] <= 0 || math.Abs(m[1]) > even*m[0] || math.Abs(m[2]) > even*m[0] || math.Abs(m[3]-m[0]) > even*m[0] {
		r.leave("a turned or stretched text")
		return
	}
	size := svgRound(l.fontSize * m[0])
	x, y := m.apply(run.x, run.y+l.baseline*l.fontSize)
	if x, y = svgRound(x), svgRound(y); !svgInRange(x, y) || size < 1 || size > maxSVGFont {
		r.leave("a text out of range")
		return
	}
	r.drawn++
	letters := utf8.RuneCountInString(text)
	r.letters += letters
	r.painted += float64(letters) * size * size * 0.6
	b := &r.texts
	b.WriteString(`<text x="` + svgNum(x) + `" y="` + svgNum(y) + `" font-size="` + svgNum(size) + `"`)
	if l.mono {
		b.WriteString(` font-family="monospace"`)
	}
	if l.bold {
		b.WriteString(` font-weight="bold"`)
	}
	if l.italic {
		b.WriteString(` font-style="italic"`)
	}
	if l.anchor != "start" {
		b.WriteString(` text-anchor="` + l.anchor + `"`)
	}
	fill.write(b, "fill")
	b.WriteByte('>')
	_ = xml.EscapeText(b, []byte(text))
	b.WriteString("</text>")
}

// painted is a paint with every opacity in it, none if it cannot be seen.
func (l *svgLook) painted(p svgPaint, share float64) svgPaint {
	p.alpha = math.Round(p.alpha*share*l.opacity*1000) / 1000
	if p.alpha == 0 {
		return svgPaint{}
	}
	return p
}

func (p svgPaint) write(b *bytes.Buffer, name string) {
	b.WriteString(" " + name + `="` + cmp.Or(p.color, "none") + `"`)
	if p.color != "" && p.alpha < 1 {
		b.WriteString(" " + name + `-opacity="` + svgNum(p.alpha) + `"`)
	}
}

// draw writes a shape.
func (r *svgReader) draw(p *svgPath, l *svgLook) {
	if p.bad {
		r.leave("the rest of a path with an error")
	}
	fill, stroke := l.painted(l.fill, l.fillOpacity), l.painted(l.stroke, l.strokeOpacity)
	by := l.at.scale()
	if math.IsNaN(by) || math.IsInf(by, 0) {
		r.leave("a shape out of range")
		return
	}
	width := svgRound(min(l.strokeWidth*by, maxPictureSide))
	if width == 0 || stroke.color == "" {
		stroke, width = svgPaint{}, 0
	}
	if l.hidden || len(p.segs) < 2 || fill.color == "" && stroke.color == "" {
		return
	}
	for i := range p.segs {
		s := &p.segs[i]
		for j := 0; j < 2*s.points(); j += 2 {
			x, y := l.at.apply(s.p[j], s.p[j+1])
			if x, y = svgRound(x), svgRound(y); !svgInRange(x, y) {
				r.leave("a shape out of range")
				return
			}
			s.p[j], s.p[j+1] = x, y
		}
	}
	outlines, before := p.outlines(maxSVGPoints-r.points), r.svgCost
	corners, crossed := r.charge(outlines, fill.color != "", width)
	twice := corners > 0 && crossed && !l.evenOdd
	if twice {
		r.svgCost = before
		r.charge(slices.Concat(outlines, outlines), true, 0)
		r.charge(outlines, false, width)
	}
	if r.tooMuch() != nil {
		return
	}
	r.drawn++
	b, d := &r.shapes, p.write()
	evenOdd := l.evenOdd
	if !crossed && corners > maxSVGEars {
		// Filled alike by both rules, and by go-gui faster by this one.
		evenOdd = true
	}
	if twice {
		// With its outline twice it is filled the same, and go-gui does not take it
		// for one that does not cross itself.
		b.WriteString(`<path d="` + d + d + `"`)
		fill.write(b, "fill")
		b.WriteString("/>")
		if fill = (svgPaint{}); stroke.color == "" {
			return
		}
		r.drawn++
	}
	b.WriteString(`<path d="` + d + `"`)
	fill.write(b, "fill")
	if evenOdd && fill.color != "" {
		b.WriteString(` fill-rule="evenodd"`)
	}
	if stroke.color != "" {
		stroke.write(b, "stroke")
		b.WriteString(` stroke-width="` + svgNum(width) + `"`)
		if l.lineCap != "butt" {
			b.WriteString(` stroke-linecap="` + l.lineCap + `"`)
		}
		if l.lineJoin != "miter" {
			b.WriteString(` stroke-linejoin="` + l.lineJoin + `"`)
		}
		r.dashed(b, l, by, outlines)
	}
	b.WriteString("/>")
}

// dashed writes how a line is dashed, if it is.
func (r *svgReader) dashed(b *bytes.Buffer, l *svgLook, by float64, outlines [][]svgPoint) {
	if len(l.dashes) == 0 {
		return
	}
	length := 0.0
	for _, o := range outlines {
		for i, p := range o {
			q := o[(i+1)%len(o)]
			length += math.Hypot(p.x-q.x, p.y-q.y)
		}
	}
	cycle, parts := 0.0, make([]string, len(l.dashes))
	for i, n := range l.dashes {
		n = svgRound(min(n*by, maxSVGCoord))
		cycle += n
		parts[i] = svgNum(n)
	}
	pieces := math.Ceil(length/cycle) * float64(len(parts))
	if cycle == 0 || r.dashes+pieces > maxSVGDashes {
		r.leave("stroke-dasharray")
		return
	}
	r.dashes += pieces
	b.WriteString(` stroke-dasharray="` + strings.Join(parts, " ") + `"`)
	offset := svgRound(math.Mod(l.dashOffset*by, cycle))
	if offset < 0 {
		offset = svgRound(offset + cycle)
	}
	if offset > 0 && offset < cycle {
		b.WriteString(` stroke-dashoffset="` + svgNum(offset) + `"`)
	}
}

// svgRound rounds to what is written, and makes -0 0.
func svgRound(v float64) float64 { return math.Round(v*100)/100 + 0 }

// svgInRange is false for what is no number as well.
func svgInRange(x, y float64) bool { return math.Abs(x) <= maxSVGCoord && math.Abs(y) <= maxSVGCoord }

func svgNum(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
