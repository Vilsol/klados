package editor

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/text"
	"github.com/Vilsol/klados/internal/ui/editor/yamlsyn"
)

const (
	// lexing is how long a frame may cut lines into tokens. The lines after
	// that have the colours they would have on their own, until the next one.
	lexing = 3 * time.Millisecond
	// longLine is how long a line is whose tokens are kept.
	longLine = 2048
	indent   = 2
	// lookahead is how many lines after a line may have to be known to tell
	// what is under it (yamlsyn.Highlighter.HasBody).
	lookahead = 200
)

// draw draws the rows in view, and touches no others.
func (e *Editor) draw(dc *gui.DrawContext) {
	e.Draws++
	s, v := e.S, &e.S.View
	doc := s.Doc.Text()
	first, last := v.VisibleLines(s.Rows.Count())
	if first > last {
		return
	}
	if !s.HL.Ensure(s.Rows.At(last).Line+lookahead, lexing) {
		e.window.QueueCommand(e.again)
	}
	rows := make([]core.Row, 0, last-first+1)
	s.Rows.Each(first, last, func(_ int, r core.Row) { rows = append(rows, r) })
	yOf := func(row int) float32 { return look.Snap(dc, v.LineY(row)) }
	for i, r := range rows {
		if color, ok := e.signColor(r.Line); ok {
			dc.FilledRect(0, yOf(first+i), dc.Width, v.LineHeight, color.WithOpacity(0.13))
		}
	}

	sels, p := s.Doc.Selections(), s.Doc.Primary()
	if e.focused && len(sels) == 1 && p.Empty() {
		line := doc.LineOf(p.Head)
		for i, r := range rows {
			if r.Line == line {
				dc.FilledRect(0, yOf(first+i), dc.Width, v.LineHeight, e.syntax.caretRow)
			}
		}
	}
	if e.guides {
		e.drawGuides(dc, rows, yOf(first))
	}

	var matches []core.Match
	if e.bar == barFind {
		matches = s.Doc.MatchesIn(&s.Search, doc.LineStart(rows[0].Line), doc.LineEnd(rows[len(rows)-1].Line))
	}
	selection := e.syntax.selection
	if !e.focused {
		selection = e.syntax.selectionIdle
	}
	var toks []yamlsyn.Token
	of := -1
	problems := s.Problems()
	for i, r := range rows {
		y := yOf(first + i)
		start := doc.LineStart(r.Line)
		for _, p := range problems {
			if p.From <= start+r.To && p.To >= start+r.From {
				e.drawWave(dc, r, p.From-start, p.To-start, y+v.LineHeight-2, e.inkOf(p))
			}
		}
		for _, m := range matches {
			color := e.syntax.match
			if m.From == p.From() && m.To == p.To() {
				color = e.syntax.matchCurrent
			}
			e.drawRange(dc, r, m.From-start, m.To-start, y, color)
		}
		for _, sel := range sels {
			if m := (core.Match{From: sel.From(), To: sel.To()}); !sel.Empty() && !slices.Contains(matches, m) {
				e.drawRange(dc, r, m.From-start, m.To-start, y, selection)
			}
		}
		if r.Line != of {
			toks, of = e.tokensOf(r), r.Line
		}
		if textY := look.Snap(dc, y+(v.LineHeight-e.fontH)/2); e.preedit != "" && p.Head >= start+r.From && p.Head <= start+r.To {
			e.drawPreedit(dc, r, p.Head-start-r.From, textY)
		} else {
			e.drawText(dc, r, toks, textY)
		}
		if x, w, ok := e.foldMark(r); ok {
			dc.FilledRoundedRect(x, y+3, w, v.LineHeight-6, 3, e.c.Surface)
			dc.RoundedRect(x+0.5, y+3.5, w-1, v.LineHeight-7, 3, e.c.Border, 1)
			style := e.style
			style.Color = e.c.Muted
			dc.Text(x+v.CharWidth/2, look.Snap(dc, y+(v.LineHeight-e.fontH)/2), hidden(r), style)
		}
		if of := e.see(r.Line); !e.wrap && !of.measured {
			of.measured = true
			v.ContentWidth = max(v.ContentWidth, v.LineWidth(r.Text, s.Doc.Tab))
		}
	}
	if e.focused && e.caretShows() {
		for _, sel := range sels {
			if row, x := s.Caret(sel.Head); row >= first && row <= last {
				dc.FilledRect(look.Snap(dc, e.left()+x-1), yOf(row)+1, 2, v.LineHeight-2, e.c.Accent)
			}
		}
	}
}

// tokensOf cuts the line of a row into tokens, which are good until it is
// called for the next line.
func (e *Editor) tokensOf(r core.Row) []yamlsyn.Token {
	if e.opt.Plain {
		return []yamlsyn.Token{{End: len(r.Text)}}
	}
	if len(r.Text) < longLine {
		e.scratch = e.S.HL.TokensOf(r.Line, r.Text, e.scratch[:0])
		return e.scratch
	}
	of := e.see(r.Line)
	if state, _ := e.S.HL.StateAt(r.Line); of.toks == nil || of.from != state {
		of.from, of.toks = state, e.S.HL.TokensOf(r.Line, r.Text, nil)
	}
	return of.toks
}

// see is what is known of a line.
func (e *Editor) see(line int) *seen {
	if ver := e.S.Doc.TextVersion(); e.seen == nil || ver != e.seenIn || len(e.seen) > 4096 {
		e.seen, e.seenIn = map[int]*seen{}, ver
	}
	of := e.seen[line]
	if of == nil {
		of = &seen{}
		e.seen[line] = of
	}
	return of
}

// hasBody reports whether a line can be folded.
func (e *Editor) hasBody(line int) bool {
	if e.opt.Plain {
		return false
	}
	of := e.see(line)
	if !of.bodyKnown {
		of.body = e.S.HL.HasBody(line)
		of.bodyKnown = e.S.HL.Frontier() > min(line+lookahead, e.S.Doc.Text().Lines()-1)
	}
	return of.body
}

// drawText draws the tokens of a row, those of one colour together, and of a
// long one only what is in view.
func (e *Editor) drawText(dc *gui.DrawContext, r core.Row, toks []yamlsyn.Token, y float32) {
	v, tab := &e.S.View, e.S.Doc.Tab
	t := r.String()
	// A column more on each side, which shows in part.
	from := v.OffsetInLine(t, -e.left()-2*v.CharWidth, tab)
	to := v.OffsetInLine(t, v.Width+2*v.CharWidth, tab)
	plain := isPlain(t[:to])
	x := func(i int) float32 {
		if plain {
			return float32(i)*v.CharWidth - v.ScrollX
		}
		return v.X(t, i, tab)
	}
	style := e.style
	next, _ := slices.BinarySearchFunc(toks, r.From+from, func(t yamlsyn.Token, at int) int { return t.End - at - 1 })
	for next < len(toks) && toks[next].Start-r.From < to {
		start, end := toks[next].Start, toks[next].End
		style.Color = e.color(toks[next].Kind)
		for next++; next < len(toks) && toks[next].Start-r.From < to && e.color(toks[next].Kind) == style.Color; next++ {
			end = toks[next].End
		}
		a, b := max(start-r.From, from), min(end-r.From, to)
		part := t[a:b]
		if !plain && strings.IndexByte(part, '\t') >= 0 {
			part = spaces(t, a, b, tab)
		}
		if part != "" {
			dc.Text(e.left()+x(a), y, part, style)
		}
	}
}

// drawPreedit draws a row with what an input method composes at byte i of it,
// underlined, in one colour.
func (e *Editor) drawPreedit(dc *gui.DrawContext, r core.Row, i int, y float32) {
	v, tab, t := &e.S.View, e.S.Doc.Tab, r.String()
	from := min(v.OffsetInLine(t, -e.left()-2*v.CharWidth, tab), i)
	to := max(v.OffsetInLine(t, v.Width+2*v.CharWidth, tab), i)
	at := e.left() + v.X(t, i, tab)
	width := v.LineWidth(e.preedit, tab)
	dc.Text(e.left()+v.X(t, from, tab), y, spaces(t, from, i, tab), e.style)
	dc.Text(at, y, e.preedit, e.style)
	dc.Text(at+width, y, spaces(t, i, to, tab), e.style)
	dc.FilledRect(at, y+e.fontH, width, 1, e.c.Fg)
}

func isPlain(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf || s[i] == '\t' {
			return false
		}
	}
	return true
}

// spaces is t[a:b] with its tabs as the spaces they take there.
func spaces(t string, a, b, tab int) string {
	var out strings.Builder
	for col := text.DisplayCol(t, a, tab); a < b; {
		n := text.NextGrapheme(t, a)
		if t[a] == '\t' {
			w := tab - col%tab
			out.WriteString(strings.Repeat(" ", w))
			col += w
		} else {
			out.WriteString(t[a:n])
			col += text.Width(t[a:n], tab)
		}
		a = n
	}
	return out.String()
}

// drawRange fills what of bytes from to to of a line is on a row. A range that
// goes on past the line shows that it takes the line break.
func (e *Editor) drawRange(dc *gui.DrawContext, r core.Row, from, to int, y float32, color gui.Color) {
	if from > r.To || to < r.From || (from == r.To && !r.Last()) {
		return
	}
	v, t := &e.S.View, r.String()
	x0 := e.left() + v.X(t, max(from-r.From, 0), e.S.Doc.Tab)
	x1 := e.left() + v.X(t, min(to-r.From, len(t)), e.S.Doc.Tab)
	if to > r.To && r.Last() {
		x1 += v.CharWidth / 2
	}
	if x0, x1 = max(x0, 0), min(x1, dc.Width); x1 > x0 {
		dc.FilledRect(x0, y, x1-x0, v.LineHeight, color)
	}
}

// drawGuides marks the levels of indentation: a tint and a line for each. A
// blank line has those of the lines around it. Rows of one level and more are
// one shape.
func (e *Editor) drawGuides(dc *gui.DrawContext, rows []core.Row, top float32) {
	v := &e.S.View
	levels := make([]int, len(rows))
	above := 0
	for i, r := range rows {
		if n := text.Indent(r.Text); !r.First() {
			levels[i] = 0 // it goes on at column 0
		} else if n < len(r.Text) {
			levels[i] = n / indent
			above = levels[i]
		} else {
			levels[i] = -1 - above
		}
	}
	below := 0
	for i, n := range slices.Backward(levels) {
		if n < 0 {
			levels[i] = min(-1-n, below)
		} else if rows[i].First() {
			below = n
		}
	}
	deepest := 0
	for _, n := range levels {
		deepest = max(deepest, n)
	}
	wide := indent * v.CharWidth
	for level := range deepest {
		x := e.left() + float32(level)*wide - v.ScrollX
		if x > dc.Width {
			break
		}
		if x+wide < 0 {
			continue
		}
		color := guides[level%len(guides)]
		for i := 0; i < len(levels); i++ {
			from := i
			for i < len(levels) && levels[i] > level {
				i++
			}
			if i > from {
				y, h := top+float32(from)*v.LineHeight, float32(i-from)*v.LineHeight
				dc.FilledRect(x, y, wide, h, color.WithOpacity(0.06))
				dc.FilledRect(look.Snap(dc, x+0.9*v.CharWidth), y, 1, h, color.WithOpacity(0.4))
			}
		}
	}
}

// hidden is what stands for folded lines.
func hidden(r core.Row) string {
	if r.Hides == 1 {
		return "… 1 line"
	}
	return "… " + strconv.Itoa(r.Hides) + " lines"
}

// foldMark is where, on the text canvas, a row has what stands for the lines
// folded under it.
func (e *Editor) foldMark(r core.Row) (x, width float32, ok bool) {
	if r.Hides == 0 || !r.Last() {
		return 0, 0, false
	}
	v := &e.S.View
	columns := utf8.RuneCountInString(hidden(r)) + 1
	return e.left() + v.X(r.String(), r.To-r.From, e.S.Doc.Tab) + v.CharWidth, float32(columns) * v.CharWidth, true
}

func (e *Editor) drawGutter(dc *gui.DrawContext) {
	s, v := e.S, &e.S.View
	first, last := v.VisibleLines(s.Rows.Count())
	caret := -1
	if e.focused {
		caret = s.Doc.Text().LineOf(s.Doc.Primary().Head)
	}
	style, problems := e.style, s.Problems()
	s.Rows.Each(first, last, func(row int, r core.Row) {
		y := look.Snap(dc, v.LineY(row))
		style.Color = e.c.Muted
		if r.Line == caret {
			dc.FilledRect(0, y, dc.Width-1, v.LineHeight, e.c.Hover)
			style.Color = e.c.Fg
		}
		if e.lines != nil {
			e.drawSign(dc, r, y, style)
			return
		}
		if start := s.Doc.Text().LineStart(r.Line); slices.ContainsFunc(problems, func(p core.Diagnostic) bool {
			return p.From <= start+len(r.Text) && p.To >= start
		}) {
			dc.FilledRect(0, y, 3, v.LineHeight, e.c.Bad)
			style.Color = e.c.Bad
		}
		if !r.First() {
			return
		}
		n := strconv.Itoa(r.Line + 1)
		dc.Text(dc.Width-e.foldWidth-e.numberPad-float32(len(n))*v.CharWidth, look.Snap(dc, y+(v.LineHeight-e.fontH)/2), n, style)
		x, middle, at := dc.Width-e.foldWidth/2-3, y+v.LineHeight/2, e.foldArrow
		switch {
		case r.Hides > 0:
			dc.Polyline([]float32{x - at, middle - 2*at, x + at, middle, x - at, middle + 2*at}, e.c.Fg, 1.5)
		case e.hasBody(r.Line):
			dc.Polyline([]float32{x - 2*at, middle - at, x, middle + at, x + 2*at, middle - at}, e.c.Muted, 1.5)
		}
	})
	dc.FilledRect(dc.Width-1, 0, 1, dc.Height, e.c.Border)
}
