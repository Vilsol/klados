package gogui

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/terminal/logview"
)

// LogView is the log viewer widget: a toolbar (follow, wrap, timestamps,
// filter, search) over rows drawn with the terminal's cell painter.
// Keys: Ctrl+F search, Ctrl+Shift+F (or Ctrl+L) filter, Enter/Shift+Enter
// next/previous match, Ctrl+C copy, Ctrl+A select all, PageUp/PageDown,
// Home/End (End follows again), arrows scroll; W wrap, T timestamps, F
// follow, H level colours (as toggles in less).
type LogView struct {
	V   *logview.View
	id  string
	c   *Colors
	p   painter
	win *gui.Window

	wake atomic.Bool

	rows      []logview.Row
	ver       uint64
	lastState string
	width     float32
	height    float32
	originX   float32
	originY   float32
	sbW       float32

	filterText, searchText string
	caseSensitive, regex   bool

	clicks    int
	lastClick time.Time
	lastX     float32
	lastY     float32

	LastDraw time.Duration
}

// NewLogView makes the widget for a view.
func NewLogView(v *logview.View, id string, fontSize float32) *LogView {
	if fontSize == 0 {
		fontSize = 13
	}
	c := DarkColors
	lv := &LogView{V: v, id: id, c: &c, sbW: 10}
	lv.p.c = lv.c
	lv.p.palette = &lv.c.Palette
	lv.p.style.Size = fontSize
	return lv
}

// SetFontSize changes the font size (8 to 24).
func (l *LogView) SetFontSize(px float32) {
	l.p.style.Size = min(max(px, 8), 24)
	l.p.cellW = 0
	l.lastState = ""
	l.Wake()
}

// Wake asks for a frame (new lines, a finished scan); any goroutine.
func (l *LogView) Wake() {
	win := l.win
	if win == nil || !l.wake.CompareAndSwap(false, true) {
		return
	}
	win.QueueCommand(func(win *gui.Window) {
		l.wake.Store(false)
		win.UpdateWindow()
	})
}

func (l *LogView) metrics(win *gui.Window) {
	size := l.p.style.Size
	l.p.style = gui.TextStyle{Family: gui.CurrentTheme().TextStyleCodeSmall.Family, Size: size, Color: rgb(l.c.Fg)}
	tm := win.TextMeasurer()
	if tm == nil {
		l.p.cellW, l.p.cellH = size*0.6, size*1.3
		return
	}
	fh := tm.FontHeight(l.p.style)
	l.p.cellW = tm.TextWidth("MMMMMMMMMM", l.p.style) / 10
	l.p.cellH = float32(int(fh*1.3 + 0.99))
	l.p.ascent = (l.p.cellH - fh) / 2
}

func (l *LogView) sid(part string) string { return gui.ScopeID(l.id, part) }

// View returns the widget.
func (l *LogView) View(win *gui.Window) gui.View {
	l.win = win
	if l.p.cellW == 0 {
		l.metrics(win)
	}
	if s := win.BackingScale; s > 0 {
		l.p.scale = s
	}
	v := l.V
	page := max(1, int(l.height/max(l.p.cellH, 1)))
	v.Cols = max(10, int((l.width-l.sbW)/max(l.p.cellW, 1)))
	v.SetPage(page)
	v.Sync()
	l.rows = v.Rows(l.rows, page)
	// Redraw when what is shown changed.
	top, total := v.Position()
	state := fmt.Sprint(top, total, v.Cols, page, v.Wrap, v.Timestamps, v.Levels, v.ScrollX, l.V.S.Version(), v.HasSelection(), l.p.style.Size)
	ms, _, cur, _, _ := v.SearchState()
	state += fmt.Sprint(" ", len(ms), cur)
	if state != l.lastState {
		l.lastState = state
		l.ver++
	}
	rows := gui.DrawCanvas(gui.DrawCanvasCfg{
		ID:            l.sid("rows"),
		Sizing:        gui.FillFill,
		Version:       l.ver,
		Clip:          true,
		OnDraw:        l.draw,
		OnAnyClick:    l.onPress,
		OnMouseScroll: l.onScroll,
		OnMouseMove:   func(ctx gui.EventCtx) { ctx.Window.SetMouseCursorIBeam() },
	})
	return gui.Column(gui.ContainerCfg{
		ID:          l.id,
		Focusable:   true,
		Sizing:      gui.FillFill,
		Padding:     gui.PaddingNone,
		Spacing:     gui.NoSpacing,
		Color:       rgb(l.c.Bg),
		A11YRole:    gui.AccessRoleTextArea,
		A11YCfg:     gui.A11YCfg{A11YLabel: "Logs"},
		OnKeyDown:   l.onKeyDown,
		AmendLayout: l.amendLayout,
		Content:     []gui.View{l.toolbar(), rows, l.footer()},
	})
}

func (l *LogView) amendLayout(ctx gui.EventCtx) {
	lay := ctx.Layout
	if lay == nil || len(lay.Children) < 2 || lay.Children[1].Shape == nil {
		return
	}
	sh := lay.Children[1].Shape
	l.originX, l.originY = sh.X, sh.Y
	if sh.Width != l.width || sh.Height != l.height {
		l.width, l.height = sh.Width, sh.Height
		ctx.Window.QueueCommand(func(win *gui.Window) { win.UpdateWindow() })
	}
}

func (l *LogView) toggle(label string, on bool, flip func()) gui.View {
	v := gui.ButtonGhost
	if on {
		v = gui.ButtonPrimary
	}
	return gui.Button(gui.ButtonCfg{ID: l.sid(label), Label: label, Variant: v, OnClick: func(ctx gui.EventCtx) {
		flip()
		l.Wake()
		ctx.Consume()
	}})
}

func (l *LogView) query(text string) logview.Query {
	return logview.Query{Text: text, CaseSensitive: l.caseSensitive, Regex: l.regex}
}

func (l *LogView) toolbar() gui.View {
	v := l.V
	muted := gui.CurrentTheme().TextStyleBody
	muted.Color = rgb(l.c.Muted)
	muted.Size = 12
	fstatus := ""
	if active, done, err, took := v.FilterState(); active {
		switch {
		case err != nil:
			fstatus = "bad regexp"
		case !done:
			fstatus = "filtering…"
		default:
			fstatus = fmt.Sprintf("%d lines (%d ms)", v.VisibleLen(), took.Milliseconds())
		}
	}
	sstatus := ""
	if ms, done, cur, err, _ := v.SearchState(); l.searchText != "" {
		switch {
		case err != nil:
			sstatus = "bad regexp"
		case !done:
			sstatus = "searching…"
		case cur >= 0:
			sstatus = fmt.Sprintf("%d/%d", cur+1, len(ms))
		default:
			sstatus = fmt.Sprintf("%d matches", len(ms))
		}
	}
	rerun := func() {
		_ = v.SetFilter(l.query(l.filterText), l.Wake)
		_ = v.SetSearch(l.query(l.searchText), l.Wake)
	}
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFit,
		Padding: gui.PadAll(4),
		Spacing: gui.SpacingSmall,
		Color:   rgb(l.c.Surface),
		VAlign:  gui.VAlignMiddle,
		Content: []gui.View{
			l.toggle("Follow", v.Follow, func() {
				v.Follow = !v.Follow
			}),
			l.toggle("Wrap", v.Wrap, func() { v.Wrap = !v.Wrap; v.ScrollX = 0 }),
			l.toggle("Time", v.Timestamps, func() { v.Timestamps = !v.Timestamps }),
			l.toggle("HL", v.Levels, func() { v.Levels = !v.Levels }),
			gui.Input(gui.InputCfg{
				ID: l.sid("filter"), Text: l.filterText, Placeholder: "Filter lines", Width: 220,
				OnTextChanged: func(t string, _ gui.EventCtx) {
					l.filterText = t
					_ = v.SetFilter(l.query(t), l.Wake)
					_ = v.SetSearch(l.query(l.searchText), l.Wake)
				},
				OnKeyDown: l.fieldKeys,
			}),
			gui.Text(gui.TextCfg{Text: fstatus, TextStyle: muted}),
			gui.Input(gui.InputCfg{
				ID: l.sid("search"), Text: l.searchText, Placeholder: "Search", Width: 200,
				OnTextChanged: func(t string, _ gui.EventCtx) {
					l.searchText = t
					_ = v.SetSearch(l.query(t), l.Wake)
				},
				OnEnter: func(ctx gui.EventCtx) {
					dir := 1
					if ctx.Event != nil && ctx.Event.Modifiers.Has(gui.ModShift) {
						dir = -1
					}
					v.SearchStep(dir)
					l.Wake()
					ctx.Consume()
				},
				OnKeyDown: l.fieldKeys,
			}),
			gui.Text(gui.TextCfg{Text: sstatus, TextStyle: muted}),
			l.toggle("Aa", l.caseSensitive, func() { l.caseSensitive = !l.caseSensitive; rerun() }),
			l.toggle(".*", l.regex, func() { l.regex = !l.regex; rerun() }),
		},
	})
}

func (l *LogView) fieldKeys(ctx gui.EventCtx) {
	if ctx.Event.KeyCode == gui.KeyEscape {
		ctx.Window.SetFocus(l.id)
		ctx.Consume()
	}
}

func (l *LogView) footer() gui.View {
	first, end := l.V.S.Range()
	st := gui.CurrentTheme().TextStyleBody
	st.Color = rgb(l.c.Muted)
	st.Size = 12
	live := ""
	if l.V.Follow {
		live = "  ·  following"
	}
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFixed, Height: 22, Padding: gui.NewPadding(0, 8, 0, 8), Color: rgb(l.c.Surface), VAlign: gui.VAlignMiddle,
		Content: []gui.View{gui.Text(gui.TextCfg{Text: fmt.Sprintf("%d lines kept (%d dropped)  ·  %.1f MB received%s", end-first, first, float64(l.V.S.Bytes())/(1<<20), live), TextStyle: st})},
	})
}

func (l *LogView) draw(dc *gui.DrawContext) {
	start := time.Now()
	dc.FilledRect(0, 0, dc.Width, dc.Height, rgb(l.c.Bg))
	v := l.V
	for i, r := range l.rows {
		if r.Line < 0 {
			continue
		}
		d := rowDeco{cursor: -1}
		if a, b, ok := v.SelectionCells(r); ok {
			d.selFrom, d.selTo = a, b
		}
		for _, m := range v.MatchCells(r) {
			d.matches = append(d.matches, span{from: m[0], to: m[1], current: m[2] == 1})
		}
		rv := r.View
		l.p.drawRow(dc, float32(i)*l.p.cellH, &rv, d)
	}
	// Scrollbar over the visible lines.
	top, total := v.Position()
	if total > len(l.rows) {
		track := dc.Height
		h := max(24, track*float32(len(l.rows))/float32(total))
		y0 := (track - h) * float32(top) / float32(max(1, total-len(l.rows)))
		dc.FilledRect(dc.Width-l.sbW, 0, l.sbW, dc.Height, rgb(l.c.Scrollbar))
		dc.FilledRoundedRect(dc.Width-l.sbW+2, y0, l.sbW-4, h, 3, rgb(l.c.ScrollThumb))
	}
	l.LastDraw = time.Since(start)
}

func (l *LogView) onKeyDown(ctx gui.EventCtx) {
	ev := ctx.Event
	v := l.V
	ctrl, shift := ev.Modifiers.Has(gui.ModCtrl), ev.Modifiers.Has(gui.ModShift)
	page := max(1, len(l.rows)-1)
	switch {
	case ctrl && (ev.KeyCode == gui.KeyL || (shift && ev.KeyCode == gui.KeyF)):
		ctx.Window.SetFocus(l.sid("filter"))
	case ctrl && ev.KeyCode == gui.KeyF:
		ctx.Window.SetFocus(l.sid("search"))
	case ctrl && ev.KeyCode == gui.KeyC:
		if s := v.SelectedText(); s != "" {
			ctx.Window.SetClipboard(s)
		}
	case ctrl && ev.KeyCode == gui.KeyA:
		v.SelectAll()
	case ev.KeyCode == gui.KeyPageUp:
		v.ScrollRows(-page, len(l.rows))
	case ev.KeyCode == gui.KeyPageDown:
		v.ScrollRows(page, len(l.rows))
	case ev.KeyCode == gui.KeyUp:
		v.ScrollRows(-1, len(l.rows))
	case ev.KeyCode == gui.KeyDown:
		v.ScrollRows(1, len(l.rows))
	case ev.KeyCode == gui.KeyLeft && !v.Wrap:
		v.ScrollX = max(0, v.ScrollX-8)
	case ev.KeyCode == gui.KeyRight && !v.Wrap:
		v.ScrollX += 8
	case ev.KeyCode == gui.KeyHome:
		v.ScrollFraction(0)
	case ev.KeyCode == gui.KeyEnd:
		v.Follow = true
	case ev.KeyCode == gui.KeyEnter || ev.KeyCode == gui.KeyF3:
		if shift {
			v.SearchStep(-1)
		} else {
			v.SearchStep(1)
		}
	case ev.KeyCode == gui.KeyEscape:
		v.ClearSelection()
	case !ctrl && ev.KeyCode == gui.KeyW:
		v.Wrap = !v.Wrap
		v.ScrollX = 0
	case !ctrl && ev.KeyCode == gui.KeyT:
		v.Timestamps = !v.Timestamps
	case !ctrl && ev.KeyCode == gui.KeyF:
		v.Follow = !v.Follow
	case !ctrl && ev.KeyCode == gui.KeyH:
		v.Levels = !v.Levels
	default:
		return
	}
	ctx.Consume()
	l.Wake()
}

func (l *LogView) rowAt(y float32) (logview.Row, bool) {
	i := int(y / l.p.cellH)
	if i < 0 || i >= len(l.rows) {
		return logview.Row{}, false
	}
	return l.rows[i], true
}

func (l *LogView) onPress(ctx gui.EventCtx) {
	ev := ctx.Event
	win := ctx.Window
	win.SetFocus(l.id)
	ctx.Consume()
	v := l.V
	x, y := ev.MouseX, ev.MouseY
	if x >= l.width-l.sbW {
		frac := float64(y / max(l.height, 1))
		v.ScrollFraction(frac)
		win.MouseLock(gui.MouseLockCfg{
			MouseMove: func(ctx gui.EventCtx) {
				v.ScrollFraction(float64((ctx.Event.MouseY - l.originY) / max(l.height, 1)))
				l.Wake()
			},
			MouseUp: func(ctx gui.EventCtx) { ctx.Window.MouseUnlock() },
		})
		l.Wake()
		return
	}
	if ev.MouseButton != gui.MouseLeft {
		return
	}
	now := time.Now()
	if now.Sub(l.lastClick) < 400*time.Millisecond && abs(x-l.lastX) < 4 && abs(y-l.lastY) < 4 {
		l.clicks = l.clicks%3 + 1
	} else {
		l.clicks = 1
	}
	l.lastClick, l.lastX, l.lastY = now, x, y
	r, ok := l.rowAt(y)
	if !ok {
		return
	}
	col := int(x / l.p.cellW)
	p := v.PosAt(r, col)
	if ev.Modifiers.Has(gui.ModShift) && v.HasSelection() {
		v.ExtendSelection(p)
	} else {
		v.StartSelection(p, l.clicks >= 2)
		if l.clicks == 1 {
			v.ClearSelection()
		}
	}
	anchor, lines := p, l.clicks >= 2
	moved := false
	l.Wake()
	win.MouseLock(gui.MouseLockCfg{
		MouseMove: func(ctx gui.EventCtx) {
			ly := ctx.Event.MouseY - l.originY
			if ly < 0 {
				v.ScrollRows(-1, len(l.rows))
			} else if ly > l.height {
				v.ScrollRows(1, len(l.rows))
			}
			r, ok := l.rowAt(min(max(ly, 0), l.height-1))
			if !ok {
				return
			}
			if !moved {
				v.StartSelection(anchor, lines)
				moved = true
			}
			v.ExtendSelection(v.PosAt(r, int((ctx.Event.MouseX-l.originX)/l.p.cellW)))
			l.Wake()
		},
		MouseUp: func(ctx gui.EventCtx) { ctx.Window.MouseUnlock() },
	})
}

func (l *LogView) onScroll(ctx gui.EventCtx) {
	ev := ctx.Event
	ctx.Consume()
	if ev.Modifiers.Has(gui.ModShift) && !l.V.Wrap {
		l.V.ScrollX = max(0, l.V.ScrollX-int(ev.ScrollY*4))
		l.Wake()
		return
	}
	n := int(-ev.ScrollY)
	if n == 0 && ev.ScrollY != 0 {
		n = -1
		if ev.ScrollY < 0 {
			n = 1
		}
	}
	l.V.ScrollRows(n, len(l.rows))
	l.Wake()
}
