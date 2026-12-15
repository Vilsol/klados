package gogui

import (
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/editor"
)

// Completer is the editor core's interface; an alias so callers need not
// import the core for it.
type Completer = editor.Completer

const popupRows = 10

type popupState struct {
	p *editor.Popup
	// geometry from the last draw, for clicks
	x, y, w, rowH float32
}

type hoverState struct {
	off  int
	text string
	x, y float32
}

func (e *Editor) closePopup() {
	if e.popup != nil {
		e.popup = nil
		e.ver++
	}
}

// openCompletion asks the completer at the caret; explicit (Ctrl+Space)
// opens it even for an empty prefix.
func (e *Editor) openCompletion(explicit bool) {
	if e.opt.Completer == nil || e.opt.ReadOnly {
		return
	}
	list := e.opt.Completer.Complete(e.S, e.S.Doc.Primary().Head)
	if len(list.Items) == 0 {
		e.closePopup()
		return
	}
	p := editor.NewPopup(e.S, list)
	if p == nil || (!explicit && e.S.Doc.Primary().Head == list.From) {
		e.closePopup()
		return
	}
	e.popup = &popupState{p: p}
	e.ver++
}

// maybeComplete opens the popup as a key is typed (letters at a key or
// value position), as CodeMirror's activateOnTyping does.
func (e *Editor) maybeComplete(typed string) {
	if e.popup != nil || e.opt.Completer == nil {
		return
	}
	r := []rune(typed)
	if len(r) != 1 || !(r[0] == '_' || r[0] >= 'a' && r[0] <= 'z' || r[0] >= 'A' && r[0] <= 'Z') {
		return
	}
	e.openCompletion(false)
}

// popupKey handles keys while the popup is open; false lets them through.
func (e *Editor) popupKey(ev *gui.Event) (bool, bool) {
	p := e.popup.p
	switch ev.KeyCode {
	case gui.KeyUp:
		p.Move(-1, popupRows)
	case gui.KeyDown:
		p.Move(1, popupRows)
	case gui.KeyPageUp:
		p.Move(-popupRows, popupRows)
	case gui.KeyPageDown:
		p.Move(popupRows, popupRows)
	case gui.KeyEnter, gui.KeyKPEnter, gui.KeyTab:
		p.Accept(e.S)
		e.closePopup()
		return true, true
	case gui.KeyEscape:
		e.closePopup()
	default:
		return false, false
	}
	e.ver++
	return true, false
}

func (e *Editor) popupClick(x, y float32) bool {
	ps := e.popup
	if x < ps.x || x > ps.x+ps.w || y < ps.y || y > ps.y+ps.rowH*popupRows {
		return false
	}
	i := ps.p.Scroll + int((y-ps.y)/ps.rowH)
	if i >= len(ps.p.Filtered) {
		return true
	}
	ps.p.Selected = i
	textVer := e.S.Doc.TextVersion()
	ps.p.Accept(e.S)
	e.closePopup()
	e.changed(textVer, true)
	return true
}

// overlayVersion changes whenever the overlay canvas must redraw.
func (e *Editor) overlayVersion(w *gui.Window) uint64 {
	v := e.ver
	if e.focused && w.IMEComposing() {
		v ^= uint64(len(w.IMECompText())+1) << 40
	}
	return v
}

// drawPopup draws the completion list under the caret (above it when
// there is no room), with the selected entry's description beside it.
func (e *Editor) drawPopup(dc *gui.DrawContext) {
	if e.popup == nil {
		return
	}
	ps := e.popup
	p := ps.p
	v := &e.S.View
	c := e.c
	st := e.style
	rowH := v.LineHeight
	n := min(popupRows, len(p.Filtered)-p.Scroll)
	// Width from the longest visible label and detail.
	maxL, maxD := 0, 0
	for _, it := range p.Filtered[p.Scroll : p.Scroll+n] {
		maxL = max(maxL, len([]rune(it.Label))+2)
		maxD = max(maxD, len([]rune(it.Detail)))
	}
	w := float32(maxL+maxD+3) * v.CharWidth
	h := float32(n) * rowH
	cx, cy := e.caretPoint()
	x := min(cx-v.CharWidth*float32(len([]rune(e.S.Doc.Text().Slice(p.List.From, e.S.Doc.Primary().Head)))), dc.Width-w-4)
	x = max(x, 0)
	y := cy + v.LineHeight
	if y+h > dc.Height && cy-h > 0 {
		y = cy - h
	}
	ps.x, ps.y, ps.w, ps.rowH = x, y, w, rowH
	dc.FilledRect(x-1, y-1, w+2, h+2, c.Border)
	dc.FilledRect(x, y, w, h, c.Surface)
	for i := range n {
		it := p.Filtered[p.Scroll+i]
		ry := y + float32(i)*rowH
		if p.Scroll+i == p.Selected {
			dc.FilledRect(x, ry, w, rowH, c.Selection)
		}
		st.Color = c.Fg
		label := it.Label
		if it.Required {
			label += " *"
		}
		dc.Text(x+v.CharWidth/2, ry+e.ascentPad, label, st)
		if it.Detail != "" {
			st.Color = c.Muted
			dc.Text(x+w-float32(len([]rune(it.Detail))+1)*v.CharWidth, ry+e.ascentPad, it.Detail, st)
		}
	}
	// The description panel.
	sel := p.Filtered[p.Selected]
	if sel.Doc == "" {
		return
	}
	cols := 56
	lines := wrap(sel.Doc, cols, 12)
	dw := float32(cols+2) * v.CharWidth
	dx := x + w + 4
	if dx+dw > dc.Width {
		dx = max(0, x-dw-4)
	}
	dh := float32(len(lines)) * rowH
	dc.FilledRect(dx-1, y-1, dw+2, dh+2, c.Border)
	dc.FilledRect(dx, y, dw, dh, c.Surface)
	st.Color = c.Fg
	for i, l := range lines {
		dc.Text(dx+v.CharWidth, y+float32(i)*rowH+e.ascentPad, l, st)
	}
}

// wrap breaks text into lines of at most cols runes, at most maxLines.
func wrap(s string, cols, maxLines int) []string {
	var out []string
	for _, para := range strings.Split(s, "\n") {
		words := strings.Fields(para)
		line := ""
		for _, w := range words {
			if line != "" && len([]rune(line))+1+len([]rune(w)) > cols {
				out = append(out, line)
				line = ""
			}
			if line != "" {
				line += " "
			}
			line += w
		}
		out = append(out, line)
		if len(out) >= maxLines {
			out = out[:maxLines]
			out[maxLines-1] += " …"
			break
		}
	}
	return out
}

// hoverAt shows the diagnostics under the pointer, or the field's
// description from the completer, after the pointer rests on a word.
func (e *Editor) hoverAt(x, y float32) {
	r := e.S.Doc.Text()
	if !e.S.View.Ready() || y > e.S.View.Height || x > e.S.View.Width {
		return
	}
	off := e.offsetAt(x, y)
	line := r.LineOf(off)
	lt := r.Line(line)
	// Past the end of the line is not over text.
	if x-e.textLeft() > e.S.View.X(lt, len(lt), e.S.Doc.Tab)+e.S.View.CharWidth {
		e.clearHover()
		return
	}
	var msgs []string
	for _, d := range e.S.DiagsOnLine(line) {
		if off >= d.From && off <= max(d.To, d.From+1) || (d.From == d.To && line == r.LineOf(d.From)) {
			msgs = append(msgs, d.Severity.String()+": "+d.Message)
		}
	}
	text := strings.Join(msgs, "\n")
	if text == "" && e.opt.Completer != nil {
		text = e.opt.Completer.Hover(e.S, off)
	}
	if text == "" {
		e.clearHover()
		return
	}
	if e.hover != nil && e.hover.text == text {
		return
	}
	e.hover = &hoverState{off: off, text: text, x: x, y: e.S.View.LineY(line) + e.S.View.LineHeight}
	e.ver++
}

func (e *Editor) clearHover() {
	if e.hover != nil {
		e.hover = nil
		e.ver++
	}
}

func (e *Editor) drawHover(dc *gui.DrawContext) {
	h := e.hover
	if h == nil || e.popup != nil {
		return
	}
	v := &e.S.View
	c := e.c
	lines := wrap(h.text, 64, 10)
	maxLen := 0
	for _, l := range lines {
		maxLen = max(maxLen, len([]rune(l)))
	}
	w := float32(maxLen+2) * v.CharWidth
	ht := float32(len(lines)) * v.LineHeight
	x := min(h.x, dc.Width-w-4)
	y := h.y + 2
	if y+ht > dc.Height {
		y = h.y - v.LineHeight - ht - 2
	}
	dc.FilledRect(x-1, y-1, w+2, ht+2, c.Border)
	dc.FilledRect(x, y, w, ht, c.Surface)
	st := e.style
	st.Color = c.Fg
	for i, l := range lines {
		if strings.HasPrefix(l, "error:") {
			st.Color = c.Error
		} else if strings.HasPrefix(l, "warning:") {
			st.Color = c.Warning
		}
		dc.Text(x+v.CharWidth, y+float32(i)*v.LineHeight+e.ascentPad, l, st)
	}
}
