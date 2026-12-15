package gogui

import (
	"strconv"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/editor/diff"
	"github.com/Vilsol/klados/spikes/nativeui/editor/text"
	"github.com/Vilsol/klados/spikes/nativeui/editor/yamlsyn"
)

// DiffView shows a diff.Result side by side: the old text left, the new
// right, rows aligned, removed and added lines tinted, changed spans
// within a line marked, both panes scrolling together. Read-only: it is
// the review before Apply and the conflict view after Refresh.
type DiffView struct {
	ID     string
	Result *diff.Result
	// LeftTitle and RightTitle label the panes.
	LeftTitle, RightTitle string
	// OnApply runs on Ctrl+Enter or Ctrl+S, OnClose on Escape.
	OnApply, OnClose func()

	ed      *Editor // for metrics and colors
	hlA     *yamlsyn.Highlighter
	hlB     *yamlsyn.Highlighter
	scrollY float32
	scrollX float32
	height  float32
	width   float32
	ver     uint64
	hunk    int
}

// NewDiffView compares old and new; ed lends its font metrics and colors.
func NewDiffView(id string, ed *Editor, oldText, newText string) *DiffView {
	r := diff.Compare(oldText, newText)
	d := &DiffView{ID: id, Result: r, ed: ed, hunk: -1,
		hlA: yamlsyn.NewHighlighter(text.New(oldText)), hlB: yamlsyn.NewHighlighter(text.New(newText))}
	if len(r.Hunks) > 0 {
		d.NextHunk(1)
	}
	return d
}

// Summary is "3 changes: +12 −4".
func (d *DiffView) Summary() string {
	r := d.Result
	if len(r.Hunks) == 0 {
		return "no changes"
	}
	return strconv.Itoa(len(r.Hunks)) + " changes: +" + strconv.Itoa(r.Added) + " −" + strconv.Itoa(r.Removed)
}

// NextHunk scrolls to the next (dir 1) or previous (dir -1) change.
func (d *DiffView) NextHunk(dir int) {
	h := d.Result.Hunks
	if len(h) == 0 {
		return
	}
	d.hunk = (d.hunk + dir + len(h)) % len(h)
	lh := d.ed.S.View.LineHeight
	d.scrollY = max(0, float32(h[d.hunk])*lh-3*lh)
	d.clamp()
	d.ver++
}

func (d *DiffView) clamp() {
	lh := d.ed.S.View.LineHeight
	d.scrollY = max(0, min(d.scrollY, float32(len(d.Result.Rows)+1)*lh-d.height))
	d.scrollX = max(0, d.scrollX)
}

// View is the two panes; the caller adds its buttons around it.
func (d *DiffView) View(w *gui.Window) gui.View {
	pane := func(side int) gui.View {
		return gui.DrawCanvas(gui.DrawCanvasCfg{
			ID:            gui.ScopeIDN(d.ID, "pane", side),
			Sizing:        gui.FillFill,
			Version:       d.ver<<1 | uint64(side),
			Clip:          true,
			OnDraw:        func(dc *gui.DrawContext) { d.draw(dc, side) },
			OnMouseScroll: d.onScroll,
			OnClick: func(ctx gui.EventCtx) {
				ctx.Window.SetFocus(d.ID)
				ctx.Consume()
			},
		})
	}
	return gui.Column(gui.ContainerCfg{
		ID:          d.ID,
		Focusable:   true,
		Sizing:      gui.FillFill,
		Padding:     gui.PaddingNone,
		Spacing:     gui.NoSpacing,
		Color:       d.ed.c.Bg,
		OnKeyDown:   d.onKey,
		AmendLayout: d.amend,
		Content: []gui.View{
			gui.Row(gui.ContainerCfg{
				Sizing:  gui.FillFit,
				Padding: gui.NewPadding(2, 8, 2, 8),
				Spacing: gui.SpacingPx(2),
				Color:   d.ed.c.Surface,
				Content: []gui.View{d.title(d.LeftTitle), d.title(d.RightTitle)},
			}),
			gui.Row(gui.ContainerCfg{
				Sizing:  gui.FillFill,
				Padding: gui.PaddingNone,
				Spacing: gui.SpacingPx(2),
				Color:   d.ed.c.Border,
				Content: []gui.View{pane(0), pane(1)},
			}),
		},
	})
}

func (d *DiffView) title(s string) gui.View {
	st := d.ed.style
	st.Color = d.ed.c.Muted
	return gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone,
		Content: []gui.View{gui.Text(gui.TextCfg{Text: s, TextStyle: st})}})
}

func (d *DiffView) amend(ctx gui.EventCtx) {
	l := ctx.Layout
	if l == nil || l.Shape == nil {
		return
	}
	if l.Shape.Height != d.height || l.Shape.Width != d.width {
		d.height, d.width = l.Shape.Height, l.Shape.Width
		d.ver++
	}
}

func (d *DiffView) onScroll(ctx gui.EventCtx) {
	v := &d.ed.S.View
	dx, dy := ctx.Event.ScrollX, ctx.Event.ScrollY
	if ctx.Event.Modifiers.Has(gui.ModShift) && dx == 0 {
		dx, dy = dy, 0
	}
	d.scrollY -= dy * v.LineHeight
	d.scrollX -= dx * v.CharWidth * 3
	d.clamp()
	d.ver++
	ctx.Consume()
}

func (d *DiffView) onKey(ctx gui.EventCtx) {
	lh := d.ed.S.View.LineHeight
	ctrl := ctx.Event.Modifiers.Has(gui.ModCtrl)
	switch k := ctx.Event.KeyCode; {
	case ctrl && (k == gui.KeyEnter || k == gui.KeyKPEnter || k == gui.KeyS) && d.OnApply != nil:
		d.OnApply()
		ctx.Consume()
		return
	case k == gui.KeyEscape && d.OnClose != nil:
		d.OnClose()
		ctx.Consume()
		return
	}
	switch ctx.Event.KeyCode {
	case gui.KeyN, gui.KeyF7:
		d.NextHunk(1)
	case gui.KeyP:
		d.NextHunk(-1)
	case gui.KeyDown:
		d.scrollY += lh
	case gui.KeyUp:
		d.scrollY -= lh
	case gui.KeyPageDown:
		d.scrollY += d.height - lh
	case gui.KeyPageUp:
		d.scrollY -= d.height - lh
	case gui.KeyHome:
		d.scrollY = 0
	case gui.KeyEnd:
		d.scrollY = 1e12
	case gui.KeyRight:
		d.scrollX += 4 * d.ed.S.View.CharWidth
	case gui.KeyLeft:
		d.scrollX -= 4 * d.ed.S.View.CharWidth
	default:
		return
	}
	d.clamp()
	d.ver++
	ctx.Consume()
}

// draw paints one side: a gutter with line numbers, row tints, changed
// spans, and highlighted text.
func (d *DiffView) draw(dc *gui.DrawContext, side int) {
	e := d.ed
	v := e.S.View // a copy: metrics only, its own scroll below
	c := e.c
	if !v.Ready() {
		return
	}
	v.ScrollX, v.ScrollY = d.scrollX, d.scrollY
	dc.FilledRect(0, 0, dc.Width, dc.Height, c.Bg)
	rows := d.Result.Rows
	lines, hl := d.Result.A, d.hlA
	if side == 1 {
		lines, hl = d.Result.B, d.hlB
	}
	digits := len(strconv.Itoa(len(lines) + 1))
	gutter := float32(digits+2) * v.CharWidth
	left := gutter + v.CharWidth/2
	v.Width = dc.Width - left
	first := max(0, int(d.scrollY/v.LineHeight))
	last := min(len(rows)-1, int((d.scrollY+dc.Height)/v.LineHeight))
	removed, added := gui.RGBA(239, 68, 68, 45), gui.RGBA(34, 197, 94, 45)
	removedSpan, addedSpan := gui.RGBA(239, 68, 68, 110), gui.RGBA(34, 197, 94, 110)
	tint, spanCol := removed, removedSpan
	if side == 1 {
		tint, spanCol = added, addedSpan
	}
	var toks []yamlsyn.Token
	num := e.style
	for i := first; i <= last; i++ {
		row := rows[i]
		y := float32(i)*v.LineHeight - d.scrollY
		idx, spans := row.Left, row.LeftSpans
		if side == 1 {
			idx, spans = row.Right, row.RightSpans
		}
		if idx < 0 {
			// Filler opposite an added or removed line: hatched surface.
			dc.FilledRect(0, y, dc.Width, v.LineHeight, c.Surface)
			continue
		}
		if row.Kind != diff.Same {
			dc.FilledRect(0, y, dc.Width, v.LineHeight, tint)
		}
		lt := lines[idx]
		for _, sp := range spans {
			x0 := max(left, left+v.X(lt, sp.From, e.S.Doc.Tab))
			x1 := left + v.X(lt, sp.To, e.S.Doc.Tab)
			if x1 > x0 {
				dc.FilledRect(x0, y, x1-x0, v.LineHeight, spanCol)
			}
		}
		hl.Ensure(idx, 0)
		toks = hl.TokensOf(idx, lt, toks[:0])
		e.drawClipped(dc, &v, lt, toks, left, y+e.ascentPad)
		num.Color = c.Muted
		n := strconv.Itoa(idx + 1)
		dc.FilledRect(0, y, gutter, v.LineHeight, c.Surface)
		dc.Text(gutter-v.CharWidth*float32(len(n)+1), y+e.ascentPad, n, num)
	}
}
