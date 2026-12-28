package editor

import (
	"strconv"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/editor"
)

// foot is the line under the text: what is wrong with it, and where the caret
// is.
func (e *Editor) foot() gui.View {
	doc, problems := e.S.Doc, e.S.Problems()
	line, _ := doc.Text().Pos(doc.Primary().Head)
	says, color := "", e.c.Muted
	var next []gui.View
	if len(problems) > 0 {
		p := problems[e.problemAt(problems)]
		says, color = p.Message, e.inkOf(p)
		if p.To > 0 {
			says = "Line " + strconv.Itoa(doc.Text().LineOf(p.From)+1) + ": " + says
		}
		label := "Go to it"
		if len(problems) > 1 {
			label = "Next of " + strconv.Itoa(len(problems))
		}
		next = append(next, look.Button{ID: e.id("problem"), Label: label, Says: "Go to the next problem", Bare: true, Do: func(w *gui.Window) {
			e.nextProblem(w, false)
			e.Focus(w)
		}}.View(e.c))
	}
	col := doc.DisplayCol(doc.Primary().Head) + 1
	at := strconv.Itoa(line+1) + ":" + strconv.Itoa(col)
	// The text says itself what is wrong with the line of the caret.
	state := gui.AccessStateLive
	if e.problemOn(line) != nil {
		state = 0
	}
	return gui.Row(gui.ContainerCfg{
		ID: e.id("foot"), Sizing: gui.FillFixed, Height: look.CodeFoot.Px(), Color: e.c.Surface, Padding: gui.PadVH(0, look.StripPadX.Px()), Spacing: look.SpaceM.Gap(),
		SizeBorder: gui.NoBorder, Radius: gui.NoRadius, VAlign: gui.VAlignMiddle, Clip: true,
		Content: append(append([]gui.View{gui.Row(gui.ContainerCfg{
			ID: e.id("says"), Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Clip: true,
			A11YRole: gui.AccessRoleStaticText, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: says},
			Content: []gui.View{look.Small(says, color)},
		})}, next...), gui.Row(gui.ContainerCfg{
			Sizing: gui.FitFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
			A11YRole: gui.AccessRoleStaticText, A11YCfg: gui.A11YCfg{A11YLabel: "Line " + strconv.Itoa(line+1) + ", column " + strconv.Itoa(col)},
			Content: []gui.View{look.Small(at, e.c.Muted)},
		})),
	})
}

// problemAt is the problem that the foot is about: the one at the caret, or the
// next one, or the first.
func (e *Editor) problemAt(problems []core.Diagnostic) int {
	r := e.S.Doc.Text()
	line := r.LineOf(e.S.Doc.Primary().Head)
	for i, p := range problems {
		if r.LineOf(p.To) >= line {
			return i
		}
	}
	return 0
}

// nextProblem goes to the first problem after the caret, or before it.
func (e *Editor) nextProblem(w *gui.Window, back bool) {
	problems, head := e.S.Problems(), e.S.Doc.Primary().Head
	if len(problems) == 0 {
		return
	}
	to := problems[0]
	if back {
		to = problems[len(problems)-1]
		for _, p := range problems {
			if p.From < head {
				to = p
			}
		}
	} else {
		for i := len(problems) - 1; i >= 0; i-- {
			if problems[i].From > head {
				to = problems[i]
			}
		}
	}
	e.S.Doc.SetCursor(to.From, false)
	e.S.RevealPrimary()
	e.S.CenterPrimary()
	e.again(w)
}

func (e *Editor) inkOf(p core.Diagnostic) gui.Color {
	if p.Severity == core.SevWarning {
		return e.c.Warn
	}
	return e.c.Bad
}

// drawWave underlines what of bytes from to to of a line is on a row.
func (e *Editor) drawWave(dc *gui.DrawContext, r core.Row, from, to int, y float32, color gui.Color) {
	v, t := &e.S.View, r.String()
	x0 := e.left() + v.X(t, max(from-r.From, 0), e.S.Doc.Tab)
	x1 := e.left() + v.X(t, min(to-r.From, len(t)), e.S.Doc.Tab)
	x0, x1 = max(x0, 0), min(max(x1, x0+v.CharWidth), dc.Width)
	const step = 3
	var points []float32
	for x, up := x0, false; x <= x1; x, up = x+step, !up {
		dy := float32(1)
		if up {
			dy = -1
		}
		points = append(points, x, y+dy)
	}
	if len(points) >= 4 {
		dc.Polyline(points, color, 1.2)
	}
}

// withMenu puts the menu of the right button over the text.
func (e *Editor) withMenu(w *gui.Window, text gui.View) gui.View {
	d := e.S.Doc
	var items []gui.MenuItemCfg
	do := map[string]func(*gui.Window) bool{}
	add := func(id, label string, fn func(*gui.Window)) {
		items = append(items, gui.MenuItemText(id, label))
		do[id] = func(w *gui.Window) bool {
			fn(w)
			return true
		}
	}
	if e.editable {
		add("undo", "Undo", func(*gui.Window) { d.Undo() })
		add("redo", "Redo", func(*gui.Window) { d.Redo() })
		items = append(items, gui.MenuSeparator())
		add("cut", "Cut", func(w *gui.Window) { w.SetClipboard(d.Cut()) })
	}
	add("copy", "Copy", func(w *gui.Window) { w.SetClipboard(d.Copy()) })
	if e.editable {
		add("paste", "Paste", e.paste)
	}
	add("all", "Select all", func(*gui.Window) { d.SelectAll() })
	if !e.opt.Plain {
		items = append(items, gui.MenuSeparator())
		add("fold", "Fold all", func(*gui.Window) { e.S.FoldAll() })
		add("unfold", "Unfold all", func(*gui.Window) { e.S.UnfoldAll() })
		if e.editable && e.opt.Say != nil {
			add("format", "Format", e.Format)
		}
	}
	return look.ContextMenu(w, gui.ContextMenuCfg{
		ID: e.id("menu"), Sizing: gui.FillFill, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Items: items, Content: []gui.View{text},
		OnAnyClick: func(ctx gui.EventCtx) {
			if ctx.Event.MouseButton == gui.MouseRight {
				e.pressedRight(ctx)
			}
		},
		Action: func(id string, ctx gui.EventCtx) {
			e.change(ctx.Window, func() bool { return do[id](ctx.Window) })
			e.S.View.Clamp(e.S.Rows.Count())
		},
	})
}

// openMenu opens the menu where a press of the right button on the caret would.
func (e *Editor) openMenu(w *gui.Window) {
	row, x := e.S.Caret(e.S.Doc.Primary().Head)
	ev := gui.Event{Type: gui.EventMouseDown, MouseButton: gui.MouseRight, MouseX: e.x + e.left() + x, MouseY: e.y + e.S.View.LineY(row) + e.S.View.LineHeight/2}
	w.EventFn(&ev)
	ev.Type, ev.IsHandled = gui.EventMouseUp, false
	w.EventFn(&ev)
}

// pressedRight puts the caret where the menu opens, unless that is in the
// selection.
func (e *Editor) pressedRight(ctx gui.EventCtx) {
	x, y := ctx.Event.MouseX+ctx.Layout.Shape.X-e.x, ctx.Event.MouseY+ctx.Layout.Shape.Y-e.y
	if x < 0 || y < 0 || y >= e.height {
		return
	}
	at := e.offsetAt(x, y)
	for _, sel := range e.S.Doc.Selections() {
		if !sel.Empty() && sel.From() <= at && at <= sel.To() {
			return
		}
	}
	e.S.Doc.SetCursor(at, false)
	e.Focus(ctx.Window)
	e.again(ctx.Window)
}
