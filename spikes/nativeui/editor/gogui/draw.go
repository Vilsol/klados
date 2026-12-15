package gogui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/editor"
	"github.com/Vilsol/klados/spikes/nativeui/editor/text"
	"github.com/Vilsol/klados/spikes/nativeui/editor/yamlsyn"
)

// highlightBudget is the tokenising time a frame may spend; lines past the
// highlighter's frontier are drawn from a guessed state and the next frame
// continues.
const highlightBudget = 3 * time.Millisecond

func (e *Editor) tokenColor(k yamlsyn.Kind) gui.Color {
	c := e.c
	switch k {
	case yamlsyn.Key:
		return c.Key
	case yamlsyn.String:
		return c.String
	case yamlsyn.Number:
		return c.Number
	case yamlsyn.Bool, yamlsyn.Null:
		return c.Atom
	case yamlsyn.Comment:
		return c.Comment
	case yamlsyn.Punct:
		return c.Punct
	case yamlsyn.Anchor, yamlsyn.Alias, yamlsyn.Tag, yamlsyn.DocMarker, yamlsyn.Directive:
		return c.Meta
	case yamlsyn.BlockText:
		return c.Block
	}
	return c.Fg
}

// draw paints the canvas: only the visible lines are touched.
func (e *Editor) draw(dc *gui.DrawContext) {
	start := time.Now()
	defer func() { e.LastDraw = time.Since(start) }()
	s := e.S
	v := &s.View
	if !v.Ready() {
		return
	}
	r := s.Doc.Text()
	lines := r.Lines()
	c := e.c
	dc.FilledRect(0, 0, dc.Width, dc.Height, c.Bg)
	first, last := v.VisibleLines(lines)
	if !s.HL.Ensure(last, highlightBudget) {
		// Not tokenised that far yet: draw what we have, come back.
		e.again()
	}
	left := e.textLeft()
	tab := s.Doc.Tab
	p := s.Doc.Primary()
	caretLine := r.LineOf(p.Head)
	sels := s.Doc.Selections()
	matches := e.visibleMatches(r, first, last)

	var toks []yamlsyn.Token
	maxW := v.ContentWidth
	for line := first; line <= last; line++ {
		y := v.LineY(line)
		ls := r.LineStart(line)
		lt := r.Line(line)
		if line == caretLine && p.Empty() && len(sels) == 1 {
			dc.FilledRect(0, y, dc.Width, v.LineHeight, c.ActiveLine)
		}

		// Search matches and selections behind the text.
		for _, m := range matches {
			if m.From > ls+len(lt) || m.To < ls {
				continue
			}
			col := c.Match
			if m.From == p.From() && m.To == p.To() {
				col = c.MatchCurrent
			}
			e.rangeRect(dc, lt, ls, m.From, m.To, y, left, col)
		}
		for _, sel := range sels {
			if sel.Empty() || sel.From() > ls+len(lt) || sel.To() < ls {
				continue
			}
			e.rangeRect(dc, lt, ls, sel.From(), sel.To(), y, left, c.Selection)
		}

		// Text, one run per token, clipped to what is on screen.
		toks = s.HL.TokensOf(line, lt, toks[:0])
		ty := y + e.ascentPad
		e.drawClipped(dc, v, lt, toks, left, ty)
		if w := v.LineWidth(lt, tab); w > maxW {
			maxW = w
		}

		// Diagnostics: a wavy underline.
		for _, d := range s.DiagsOnLine(line) {
			a, b := max(d.From, ls)-ls, min(d.To, ls+len(lt))-ls
			if b <= a {
				b = min(len(lt), a+1)
				if b <= a { // an empty line: mark a cell
					x := left + v.X(lt, a, tab)
					squiggle(dc, x, x+v.CharWidth, y+v.LineHeight-2, e.sevColor(d.Severity))
					continue
				}
			}
			squiggle(dc, left+v.X(lt, a, tab), left+v.X(lt, b, tab), y+v.LineHeight-2, e.sevColor(d.Severity))
		}
	}
	if maxW > v.ContentWidth {
		v.ContentWidth = maxW
	}

	// Carets and the IME preedit.
	if e.focused || !e.opt.ReadOnly {
		for _, sel := range sels {
			line := r.LineOf(sel.Head)
			if line < first || line > last {
				continue
			}
			ls := r.LineStart(line)
			x := left + v.X(r.Line(line), sel.Head-ls, tab)
			col := c.Accent
			if !e.focused {
				col = c.Muted
			}
			dc.FilledRect(x-1, v.LineY(line)+1, 2, v.LineHeight-2, col)
		}
	}
	e.drawScrollbars(dc, lines)
}

// drawGutter paints line numbers and diagnostics markers.
func (e *Editor) drawGutter(dc *gui.DrawContext) {
	s := e.S
	v := &s.View
	c := e.c
	dc.FilledRect(0, 0, dc.Width, dc.Height, c.Surface)
	dc.FilledRect(dc.Width-1, 0, 1, dc.Height, c.Border)
	if !v.Ready() {
		return
	}
	r := s.Doc.Text()
	first, last := v.VisibleLines(r.Lines())
	caretLine := r.LineOf(s.Doc.Primary().Head)
	num := e.style
	for line := first; line <= last; line++ {
		y := v.LineY(line)
		num.Color = c.Muted
		if line == caretLine {
			num.Color = c.Fg
		}
		n := strconv.Itoa(line + 1)
		dc.Text(dc.Width-v.CharWidth*float32(len(n)+1), y+e.ascentPad, n, num)
		if ds := s.DiagsOnLine(line); len(ds) > 0 {
			dc.FilledCircle(v.CharWidth*0.9, y+v.LineHeight/2, v.CharWidth*0.4, e.sevColor(worst(ds)))
		}
	}
}

// drawOverlay paints what must cover the text: the IME preedit, the
// completion popup and the hover tooltip.
func (e *Editor) drawOverlay(dc *gui.DrawContext) {
	e.drawPreedit(dc)
	e.drawPopup(dc)
	e.drawHover(dc)
}

// drawClipped draws a line's tokens with v's metrics and scroll, merging
// neighbours of one colour into one call and cutting text that would
// start left of left (go-gui draws canvas text over everything, so
// scrolled text must be clipped by hand) or run past the right edge.
func (e *Editor) drawClipped(dc *gui.DrawContext, v *editor.Viewport, lt string, toks []yamlsyn.Token, left, y float32) {
	tab := e.S.Doc.Tab
	st := e.style
	right := left + v.Width + v.CharWidth
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		end := t.End
		col := e.tokenColor(t.Kind)
		for i+1 < len(toks) && e.tokenColor(toks[i+1].Kind) == col {
			i++
			end = toks[i].End
		}
		from := t.Start
		x0 := left + v.X(lt, from, tab)
		if x0 > right {
			break
		}
		if left+v.X(lt, end, tab) <= left {
			continue
		}
		// Drop clusters left of the edge.
		for x0 < left-0.5 && from < end {
			from = text.NextGrapheme(lt, from)
			x0 = left + v.X(lt, from, tab)
		}
		to := end
		// Keep the run within the visible columns (very long lines).
		if textASCII(lt[from:end]) && !hasTab(lt[from:end]) {
			if limit := from + int((right-x0)/v.CharWidth) + 1; limit < to {
				to = limit
			}
		}
		seg := lt[from:to]
		if hasTab(seg) {
			seg = expandTabsAt(seg, text.DisplayCol(lt, from, tab), tab)
		}
		st.Color = col
		dc.Text(x0, y, seg, st)
	}
}

func hasTab(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\t' {
			return true
		}
	}
	return false
}

func textASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// expandTabsAt replaces tabs in s, which starts at display column col.
func expandTabsAt(s string, col, tab int) string {
	var b strings.Builder
	for j := 0; j < len(s); {
		n := text.NextGrapheme(s, j)
		if s[j] == '\t' {
			w := tab - col%tab
			b.WriteString(strings.Repeat(" ", w))
			col += w
		} else {
			b.WriteString(s[j:n])
			col += text.Width(s[j:n], tab)
		}
		j = n
	}
	return b.String()
}

// rangeRect fills the part of [from, to) on one line; a range continuing
// past the line end shows a half-cell for the newline.
func (e *Editor) rangeRect(dc *gui.DrawContext, lt string, ls, from, to int, y, left float32, col gui.Color) {
	v := &e.S.View
	tab := e.S.Doc.Tab
	a := max(from, ls) - ls
	b := min(to, ls+len(lt)) - ls
	x0 := left + v.X(lt, a, tab)
	x1 := left + v.X(lt, b, tab)
	if to > ls+len(lt) {
		x1 += v.CharWidth / 2
	}
	x0 = max(x0, left)
	if x1 > x0 {
		dc.FilledRect(x0, y, x1-x0, v.LineHeight, col)
	}
}

func squiggle(dc *gui.DrawContext, x0, x1, y float32, col gui.Color) {
	const step = 3
	pts := make([]float32, 0, int((x1-x0)/step+2)*2)
	up := false
	for x := x0; x <= x1+0.01; x += step {
		yy := y
		if up {
			yy -= 2
		}
		pts = append(pts, x, yy)
		up = !up
	}
	if len(pts) >= 4 {
		dc.Polyline(pts, col, 1)
	}
}

func (e *Editor) sevColor(s editor.Severity) gui.Color {
	if s == editor.SevError {
		return e.c.Error
	}
	return e.c.Warning
}

func worst(ds []editor.Diagnostic) editor.Severity {
	w := editor.SevInfo
	for _, d := range ds {
		w = min(w, d.Severity)
	}
	return w
}

// visibleMatches are the current search's matches overlapping the lines.
func (e *Editor) visibleMatches(r text.Rope, first, last int) []editor.Match {
	s := &e.S.Search
	if !s.Open || !s.Current(e.S.Doc.TextVersion()) || len(s.Matches) == 0 {
		return nil
	}
	a, b := r.LineStart(first), r.LineEnd(last)
	i, _ := slices.BinarySearchFunc(s.Matches, a, func(m editor.Match, off int) int { return m.To - off })
	j := i
	for j < len(s.Matches) && s.Matches[j].From <= b {
		j++
	}
	return s.Matches[i:j]
}

// drawScrollbars draws both bars; the thumbs are where onClick drags.
func (e *Editor) drawScrollbars(dc *gui.DrawContext, lines int) {
	c := e.c
	if y0, h, ok := e.vThumb(lines); ok {
		dc.FilledRect(dc.Width-e.sbW, 0, e.sbW, dc.Height, c.Surface)
		dc.FilledRoundedRect(dc.Width-e.sbW+2, y0, e.sbW-4, h, 3, c.Border)
	}
	if x0, w, ok := e.hThumb(); ok {
		dc.FilledRect(0, dc.Height-e.sbW, dc.Width-e.sbW, e.sbW, c.Surface)
		dc.FilledRoundedRect(x0, dc.Height-e.sbW+2, w, e.sbW-4, 3, c.Border)
	}
}

func (e *Editor) vThumb(lines int) (y0, h float32, ok bool) {
	v := &e.S.View
	total := float32(lines)*v.LineHeight + v.LineHeight
	if total <= v.Height {
		return 0, 0, false
	}
	track := e.height
	h = max(24, track*v.Height/total)
	y0 = (track - h) * v.ScrollY / max(1, total-v.Height)
	return y0, h, true
}

func (e *Editor) hThumb() (x0, w float32, ok bool) {
	v := &e.S.View
	total := v.ContentWidth + 4*v.CharWidth
	if total <= v.Width {
		return 0, 0, false
	}
	track := e.width - e.sbW
	w = max(24, track*v.Width/total)
	x0 = (track - w) * v.ScrollX / max(1, total-v.Width)
	return x0, w, true
}

// again asks for one more frame (highlighting not finished).
func (e *Editor) again() {
	if w := e.window; w != nil {
		w.QueueCommand(func(w *gui.Window) {
			e.ver++
			w.UpdateWindow()
		})
	}
}

// drawPreedit shows an IME composition at the caret, underlined.
func (e *Editor) drawPreedit(dc *gui.DrawContext) {
	w := e.window
	if w == nil || !e.focused || !w.IMEComposing() {
		return
	}
	pre := w.IMECompText()
	if pre == "" {
		return
	}
	x, y := e.caretPoint()
	st := e.style
	wd := dc.TextWidth(pre, st)
	dc.FilledRect(x, y, wd, e.S.View.LineHeight, e.c.Surface)
	dc.Text(x, y+e.ascentPad, pre, st)
	dc.FilledRect(x, y+e.S.View.LineHeight-2, wd, 1, e.c.Fg)
}
