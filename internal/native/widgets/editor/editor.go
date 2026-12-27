// Package editor draws an internal/ui/editor Session with go-gui: to read, or,
// after SetEditable, to change. With Options.Help it completes what is typed, and
// says what the field under the pointer is.
//
//	e := editor.New(core.NewSession(text), editor.Options{ID: "yaml", Label: "YAML of pod web-1"})
//	…
//	e.View(w)     // in the view function
//	e.Changed(w)  // on the UI goroutine, after the session was changed from outside
//
// Keys are those of the web app's editor (CodeMirror), where it has one:
//
//	arrows, Home, End, PageUp, PageDown, with Ctrl and Shift   move, select
//	Ctrl+Up, Ctrl+Down                     scroll by a line
//	Ctrl+A, Ctrl+L, Ctrl+D, Ctrl+C         select all, the line, the next one like it; copy
//	Ctrl+F; Enter, F3, Ctrl+G, with Shift  search; next and previous match
//	Ctrl+Alt+G                             go to a line
//	Ctrl+Shift+[ and ]                     fold and unfold where the caret is
//	Ctrl+Alt+[ and ]                       fold and unfold everything
//	F8, with Shift                         the next problem, and the one before
//	Menu, Shift+F10, the right button      the menu
//
// and to change the text:
//
//	Tab, Shift+Tab, Ctrl+] and Ctrl+[      indent, and the other way
//	Ctrl+Z, Ctrl+Y or Ctrl+Shift+Z         undo, redo
//	Ctrl+X, Ctrl+V                         cut, paste
//	Ctrl+Backspace, Ctrl+Delete            delete a word
//	Alt+Up, Alt+Down, Ctrl+Shift+K         move the line, delete it
//	Ctrl+/                                 comment it out
//	Format, which the menu has too         the spaces that klados writes itself
//	Ctrl+Space; Up, Down, Enter, Tab       complete, choose
//	Escape, then Tab                       leave the text
//
// The text, the numbers beside it and the scroll bars are canvases of their
// own: go-gui draws the text of a canvas above all of its shapes, and cuts it
// only at the canvas' edges. Nothing is drawn unless something changed.
package editor

import (
	"strconv"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/yamlsyn"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// Options of an Editor.
type Options struct {
	// ID is unique in the window, has a ":" (go-gui then takes it as it is), and
	// is the start of the IDs in it.
	ID string
	// Label says what is shown: "YAML of pod web-1".
	Label string
	// Plain is a text that is not YAML: it has no colours and nothing to fold.
	Plain bool
	// OnEdit runs after the user changed the text.
	OnEdit func()
	// Open opens a link of what Help says. Without it that has none.
	Open func(w *gui.Window, url string)
	// Say tells the user why the text was not formatted. Without it the menu does
	// not offer that.
	Say func(string)
	// Help completes and explains the text, nil for neither.
	Help core.Completer
}

// Editor is the widget. It belongs to the UI goroutine.
type Editor struct {
	S   *core.Session
	opt Options

	guides, wrap bool
	editable     bool
	// leaves: Escape came last, so Tab goes on to the next control.
	leaves bool
	blink  int // the caret is off while it is odd
	// preedit is what an input method composes at the caret.
	preedit string
	// lines are those of a comparison (NewDiff).
	lines []yamledit.Line

	c      *look.Colors
	syntax *syntax
	theme  string
	style  gui.TextStyle
	fontH  float32
	// numberPad is on either side of the line numbers, foldWidth is for the arrows after
	// them, each of which is two of foldArrow high.
	numberPad, foldWidth, foldArrow float32
	advances                        map[string]float32

	is      look.Drawing
	version uint64 // of all that is drawn, but for the session's own
	focused bool
	// told is what tellHere said last, and toldIn whether the text had the
	// keyboard then: who comes to it hears its description.
	told   string
	toldIn bool
	// Where the text canvas is in the window, and its size, from the last layout.
	x, y, width, height float32
	// ownX and ownY is where the widget is.
	ownX, ownY float32
	vbar, hbar look.Bar

	bar  bar // over the text: search, or go to a line
	goTo string
	// find is a search for the next match that waits for the matches.
	find findNext

	window *gui.Window

	popup *core.Popup // the completions, nil for none
	hint  hint

	drag  drag
	click struct {
		at    time.Time
		x, y  float32
		count int
	}

	// seen is what is known of the lines drawn lately, in text version seenIn.
	seen    map[int]*seen
	seenIn  uint64
	scratch []yamlsyn.Token

	// Draws counts the frames the text was drawn for, for tests.
	Draws int
}

// seen is what of a line does not have to be found out for every frame.
type seen struct {
	measured bool
	// The tokens of a long one, which starts in state from.
	from yamlsyn.State
	toks []yamlsyn.Token
	// body is whether there is something under it, once that is certain.
	body, bodyKnown bool
}

// New is the widget for a session.
func New(s *core.Session, opt Options) *Editor {
	e := &Editor{S: s, opt: opt, guides: !opt.Plain, is: look.NewDrawing()}
	e.vbar = look.Bar{
		ID:     e.id("vbar"),
		Range:  func() (size, content, pos float64) { return float64(s.View.Height), e.contentHeight(), s.View.ScrollY },
		Scroll: func(w *gui.Window, pos float64) { e.scroll(w, float64(s.View.ScrollX), pos) },
		Wheel:  e.onWheel,
	}
	e.hbar = look.Bar{
		ID: e.id("hbar"), Across: true,
		Range: func() (size, content, pos float64) {
			v := &s.View
			return float64(v.Width), float64(v.ContentWidth + 4*v.CharWidth), float64(v.ScrollX)
		},
		Scroll: func(w *gui.Window, pos float64) { e.scroll(w, pos, s.View.ScrollY) },
		Wheel:  e.onWheel,
	}
	return e
}

func (e *Editor) id(part string) string { return e.opt.ID + ":" + part }

// contentHeight is that of all rows, and the empty one that Viewport.Clamp
// leaves room for.
func (e *Editor) contentHeight() float64 {
	return float64(e.S.Rows.Count()+1) * float64(e.S.View.LineHeight)
}

// Height is what all of the text takes, with its scroll bar.
func (e *Editor) Height() float32 { return float32(e.contentHeight()) + look.BarSize.Px() }

// Focus gives the text the keyboard.
func (e *Editor) Focus(w *gui.Window) { w.SetFocus(e.opt.ID) }

// Changed draws the session again after it was changed from outside, and
// searches a new text for what the old one was searched for.
func (e *Editor) Changed(w *gui.Window) {
	if e.bar == barFind && !e.S.Search.Ready(e.S.Doc.TextVersion()) {
		e.search(w)
	}
	e.again(w)
}

// Guides reports whether levels of indentation are marked, as they are at
// first; SetGuides changes that.
func (e *Editor) Guides() bool { return e.guides }

// SetGuides marks levels of indentation or not.
func (e *Editor) SetGuides(w *gui.Window, on bool) {
	e.guides = on
	e.again(w)
}

// Wrap reports whether lines too long for the view go on in the next row,
// which they do not at first; SetWrap changes that.
func (e *Editor) Wrap() bool { return e.wrap }

// SetWrap wraps long lines or not. What is at the top stays there.
func (e *Editor) SetWrap(w *gui.Window, on bool) {
	e.wrap = on
	e.S.View.ScrollX = 0
	e.layout()
	e.again(w)
}

// again draws once more.
func (e *Editor) again(w *gui.Window) {
	e.version++
	w.InvalidateLayout()
}

// drawn is the version of what the canvases show.
func (e *Editor) drawn() uint64 { return e.is.Version(e.version, e.S.Doc.Version()) }

func (e *Editor) setStyles(w *gui.Window) {
	theme := gui.CurrentTheme()
	tm := w.TextMeasurer()
	key := theme.Name
	if tm != nil {
		key += "+"
	}
	if key == e.theme {
		return
	}
	e.theme = key
	e.version++
	e.c, e.syntax = look.Current(), &light
	if e.c.Dark {
		e.syntax = &dark
	}
	e.style = gui.TextStyle{Family: theme.TextStyleCodeSmall.Family, Size: look.Size(look.CodeText.Set()), Color: e.c.Fg}
	e.numberPad, e.foldWidth, e.foldArrow = look.CodePadX.Px(), look.IconLarge.Px(), look.Px(2)
	v := &e.S.View
	if tm == nil {
		e.fontH, v.CharWidth, v.Measure = e.style.Size*1.2, e.style.Size*0.6, nil
	} else {
		e.fontH = tm.FontHeight(e.style)
		v.CharWidth = tm.TextWidth("0000000000", e.style) / 10
		e.advances = map[string]float32{}
		v.Measure = measurer(func(s string) float32 {
			advance, ok := e.advances[s]
			if !ok {
				advance = tm.TextWidth(s, e.style)
				e.advances[s] = advance
			}
			return advance
		})
	}
	v.LineHeight, v.ContentWidth = float32(int(e.fontH*1.35+0.5)), 0
	e.seen = nil
}

type measurer func(string) float32

func (m measurer) Width(s string) float32 { return m(s) }

// View is the widget, as large as there is room.
func (e *Editor) View(w *gui.Window) gui.View {
	e.window = w
	e.setStyles(w)
	if f := w.IsFocus(e.opt.ID); f != e.focused {
		e.focused = f
		e.version++
		e.solid(w)
	}
	preedit := ""
	if e.focused && e.editable && w.IMEComposing() {
		preedit = w.IMECompText()
	}
	if preedit != e.preedit {
		e.preedit = preedit
		e.version++
	}
	canvas := func(cfg gui.DrawCanvasCfg, version func() uint64) gui.View {
		cfg.ID, cfg.VersionFn, cfg.Clip, cfg.OnMouseScroll = e.id(cfg.ID), version, true, e.onWheel
		return gui.DrawCanvas(cfg)
	}
	var content []gui.View
	switch e.bar {
	case barFind:
		content = append(content, e.findBar())
	case barLine:
		content = append(content, e.lineBar())
	}
	content = append(content, gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder,
		Content: []gui.View{
			canvas(gui.DrawCanvasCfg{
				ID: "gutter", Sizing: gui.FixedFill, Width: e.gutterWidth(), Color: e.c.Surface,
				OnDraw: e.drawGutter, OnClick: e.onGutter, OnMouseMove: e.onGutterMove,
			}, e.drawn),
			canvas(gui.DrawCanvasCfg{
				ID: "text", Sizing: gui.FillFill, Color: e.c.Bg,
				OnDraw: e.draw, OnClick: e.onPress, OnMouseMove: e.onMove, OnMouseLeave: func(ctx gui.EventCtx) { e.noHint(ctx.Window) },
			}, func() uint64 { return e.drawn()<<1 | uint64(e.blink%2) }),
			e.vbar.View(e.c, e.drawn),
		},
	}))
	if !e.wrap {
		content = append(content, e.hbar.View(e.c, e.drawn))
	}
	here := e.here()
	e.tellHere(w, here)
	state := gui.AccessStateReadOnly
	if e.editable {
		state = 0
	}
	if e.editable || len(e.S.Problems()) > 0 {
		content = append(content, e.foot())
	}
	return e.withMenu(w, gui.Column(gui.ContainerCfg{
		ID: e.opt.ID, Focusable: true, AcceptsTextInput: e.editable, Sizing: gui.FillFill,
		Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		Clip: true, Color: e.c.Bg,
		A11YRole:  gui.AccessRoleTextArea,
		A11YState: state,
		A11YCfg:   gui.A11YCfg{A11YLabel: e.opt.Label, A11YDescription: e.says(here)}, A11YActive: e.offerID(),
		A11YText:    spoken{e},
		OnKeyDown:   e.onKey,
		OnChar:      e.onChar,
		AmendLayout: e.placed,
		Content:     append(content, e.help(w)...),
	}))
}

// placed learns where the text canvas is. It comes before the canvases are
// drawn, so what is drawn fits.
func (e *Editor) placed(ctx gui.EventCtx) {
	rows := ctx.Layout.Children
	if e.bar != noBar {
		rows = rows[1:]
	}
	s := rows[0].Children[1].Shape
	e.x, e.y, e.ownX, e.ownY = s.X, s.Y, ctx.Layout.Shape.X, ctx.Layout.Shape.Y
	if s.Width != e.width || s.Height != e.height {
		row, _ := e.S.Caret(e.S.Doc.Primary().Head)
		y, line := e.S.View.LineY(row), e.S.View.LineHeight
		inView := y > -line && y < e.height
		e.width, e.height = s.Width, s.Height
		e.version++
		if e.layout(); e.editable && inView {
			e.S.RevealPrimary() // a bar above or below took its place
		}
	}
	if ctx.Window.IMEComposing() && e.focused {
		row, x := e.S.Caret(e.S.Doc.Primary().Head)
		ctx.Window.IMESetRect(e.x+e.left()+x, e.y+e.S.View.LineY(row), 1, e.S.View.LineHeight)
	}
}

// layout fits the view to the canvas. When lines are wrapped anew, the row at
// the top stays there.
func (e *Editor) layout() {
	if e.width == 0 {
		return // it was never drawn
	}
	v, rows := &e.S.View, &e.S.Rows
	v.Width, v.Height = max(1, e.width-e.left()), max(1, e.height)
	cols := 0
	if e.wrap {
		cols = max(10, int(v.Width/v.CharWidth))
	}
	top, _ := v.VisibleLines(rows.Count())
	first, into := rows.At(top), v.ScrollY-float64(top)*float64(v.LineHeight)
	if rows.Wrap(cols) {
		v.ScrollY = float64(rows.Of(first.Line, first.From))*float64(v.LineHeight) + into
	}
	v.Clamp(rows.Count())
}

// left is where column 0 is drawn on the text canvas.
func (e *Editor) left() float32 { return e.S.View.CharWidth / 2 }

func (e *Editor) gutterWidth() float32 {
	if e.lines != nil {
		return 2*float32(e.numbers())*e.S.View.CharWidth + 3*e.numberPad + e.foldWidth
	}
	digits := max(3, len(strconv.Itoa(e.S.Doc.Text().Lines())))
	return float32(digits)*e.S.View.CharWidth + 2*e.numberPad + e.foldWidth
}
