// Package gogui draws klados' native YAML editor (package editor) with
// go-gui. It is the only package that imports go-gui: it maps go-gui's
// events onto the editor's commands and draws the session's state on one
// DrawCanvas (text, selection, gutter, diagnostics, popups), with go-gui
// widgets only for the search bar. Everything else (buffer, undo,
// highlighting, viewport math, search, completion, validation) lives in
// the toolkit-agnostic core.
//
// Every go-gui API used is listed in the README ("go-gui surface"); keep
// it that way when adding calls, so a go-gui upgrade or a fork knows what
// it has to keep working.
package gogui

import (
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/editor"
)

// Options configure an Editor.
type Options struct {
	// ID is the focus ID of the editor's root (unique per window).
	ID string
	// ReadOnly allows motion, selection, search and copy only.
	ReadOnly bool
	// FontSize in logical pixels (default 13, as the current editor's
	// 12.5px rounded).
	FontSize float32
	// Completer, when set, offers completions (Ctrl+Space, and as you
	// type keys) and Hover text for diagnostics.
	Completer Completer
	// OnChange runs after every edit (on the UI thread).
	OnChange func()
	// OnSave runs on Ctrl+S.
	OnSave func()
	// Colors default to klados' dark theme.
	Colors *Colors
}

// Colors of the editor, from klados' dark tokens (packages/ui theme.css)
// and CodeMirror's One Dark highlight style for tokens.
type Colors struct {
	Bg, Fg, Muted, Surface, Border, Accent, Selection, ActiveLine gui.Color
	Error, Warning, Match, MatchCurrent                           gui.Color
	Key, String, Number, Atom, Comment, Punct, Meta, Block        gui.Color
}

// DarkColors are the defaults.
var DarkColors = Colors{
	Bg:           gui.Hex(0x0f172a),
	Fg:           gui.Hex(0xe2e8f0),
	Muted:        gui.Hex(0x64748b),
	Surface:      gui.Hex(0x1e293b),
	Border:       gui.Hex(0x334155),
	Accent:       gui.Hex(0x3b82f6),
	Selection:    gui.RGBA(59, 130, 246, 90),
	ActiveLine:   gui.RGBA(51, 65, 85, 90),
	Error:        gui.Hex(0xef4444),
	Warning:      gui.Hex(0xeab308),
	Match:        gui.RGBA(250, 204, 21, 60),
	MatchCurrent: gui.RGBA(250, 204, 21, 140),
	Key:          gui.Hex(0xe06c75),
	String:       gui.Hex(0x98c379),
	Number:       gui.Hex(0xd19a66),
	Atom:         gui.Hex(0xd19a66),
	Comment:      gui.Hex(0x7d8799),
	Punct:        gui.Hex(0xabb2bf),
	Meta:         gui.Hex(0x56b6c2),
	Block:        gui.Hex(0xc8d3df),
}

// Editor is one editor widget. Create it once (it holds view state) and
// call View from the window's view function every frame.
type Editor struct {
	S   *editor.Session
	opt Options
	c   *Colors

	ver       uint64 // bumped when anything drawn changes
	focused   bool
	style     gui.TextStyle
	fontH     float32
	ascentPad float32
	gutterW   float32
	sbW       float32
	// canvas origin in window coordinates and size, from the last layout
	originX, originY, width, height float32

	clicks    int
	lastClick time.Time
	lastX     float32
	lastY     float32
	dragUnit  int // 1 char, 2 word, 3 line
	dragFrom  int // anchor range start for word/line drags
	dragTo    int

	popup  *popupState
	hover  *hoverState
	window *gui.Window

	// Readout figures.
	LastDraw time.Duration
}

// New makes an editor for a session.
func New(s *editor.Session, opt Options) *Editor {
	if opt.ID == "" {
		opt.ID = "editor"
	}
	if opt.FontSize == 0 {
		opt.FontSize = 13
	}
	c := opt.Colors
	if c == nil {
		cc := DarkColors
		c = &cc
	}
	return &Editor{S: s, opt: opt, c: c, sbW: 10}
}

// ID is the editor's focus ID.
func (e *Editor) ID() string { return e.opt.ID }

// SetReadOnly switches between viewing and editing.
func (e *Editor) SetReadOnly(ro bool) {
	e.opt.ReadOnly = ro
	e.Invalidate()
}

// SetCompleter installs completion and hover (nil removes them).
func (e *Editor) SetCompleter(c Completer) {
	e.opt.Completer = c
	e.popup = nil
	e.Invalidate()
}

// ReadOnly reports the mode.
func (e *Editor) ReadOnly() bool { return e.opt.ReadOnly }

// Invalidate marks the editor for redraw (after changing the session from
// outside: loading text, new diagnostics).
func (e *Editor) Invalidate() { e.ver++ }

// Wake asks go-gui for a frame from any goroutine (background search and
// validation results).
func (e *Editor) Wake() {
	if w := e.window; w != nil {
		w.QueueCommand(func(w *gui.Window) {
			e.S.Search.Poll()
			e.S.PollLint()
			e.ver++
			w.UpdateWindow()
		})
	}
}

func (e *Editor) metrics(w *gui.Window) {
	e.style = gui.TextStyle{Family: gui.CurrentTheme().TextStyleCodeSmall.Family, Size: e.opt.FontSize, Color: e.c.Fg}
	tm := w.TextMeasurer()
	v := &e.S.View
	if tm == nil {
		e.fontH = e.opt.FontSize * 1.2
		v.CharWidth = e.opt.FontSize * 0.6
	} else {
		e.fontH = tm.FontHeight(e.style)
		v.CharWidth = tm.TextWidth("0000000000", e.style) / 10
		v.Measure = measurer{tm: tm, style: e.style}
	}
	v.LineHeight = float32(int(e.fontH*1.35 + 0.5))
	e.ascentPad = (v.LineHeight - e.fontH) / 2
}

type measurer struct {
	tm    gui.TextMeasurer
	style gui.TextStyle
}

func (m measurer) Width(s string) float32 { return m.tm.TextWidth(s, m.style) }

// View returns the editor's view: the search bar when open, and the
// canvas.
func (e *Editor) View(w *gui.Window) gui.View {
	e.window = w
	if e.style.Size == 0 {
		e.metrics(w)
	}
	if e.S.Search.Poll() {
		e.ver++
	}
	if e.S.PollLint() {
		e.ver++
	}
	focused := w.IsFocus(e.opt.ID)
	if focused != e.focused {
		e.focused = focused
		e.ver++
	}
	content := []gui.View{}
	if e.S.Search.Open {
		content = append(content, e.searchBar(w))
	}
	e.gutterW = e.gutterWidth()
	ver := e.ver<<32 ^ e.S.Doc.Version()
	// go-gui draws a canvas's text after all of its shapes, so anything
	// that must cover text (the gutter beside scrolled text, popups) is
	// its own canvas: the gutter beside the text, the overlay stacked on
	// top of it.
	gutter := gui.DrawCanvas(gui.DrawCanvasCfg{
		ID:      e.opt.ID + "-gutter",
		Sizing:  gui.FixedFill,
		Width:   e.gutterW,
		Version: ver,
		Clip:    true,
		OnDraw:  e.drawGutter,
		OnClick: e.onGutterClick,
	})
	main := gui.DrawCanvas(gui.DrawCanvasCfg{
		ID:            e.opt.ID + "-text",
		Sizing:        gui.FillFill,
		Version:       ver,
		Clip:          true,
		OnDraw:        e.draw,
		OnClick:       e.onClick,
		OnMouseMove:   e.onMouseMove,
		OnMouseScroll: e.onScroll,
		OnMouseLeave:  e.onMouseLeave,
	})
	overlay := gui.DrawCanvas(gui.DrawCanvasCfg{
		ID:      e.opt.ID + "-overlay",
		Sizing:  gui.FillFill,
		Version: e.overlayVersion(w),
		Clip:    true,
		OnDraw:  e.drawOverlay,
	})
	content = append(content, gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Padding: gui.PaddingNone,
		Spacing: gui.NoSpacing,
		Content: []gui.View{gutter, gui.Stack(gui.ContainerCfg{
			Sizing:  gui.FillFill,
			Padding: gui.PaddingNone,
			Content: []gui.View{main, overlay},
		})},
	}))
	return gui.Column(gui.ContainerCfg{
		ID:               e.opt.ID,
		Focusable:        true,
		AcceptsTextInput: !e.opt.ReadOnly,
		Sizing:           gui.FillFill,
		Padding:          gui.PaddingNone,
		Spacing:          gui.NoSpacing,
		Clip:             true,
		Color:            e.c.Bg,
		A11YRole:         gui.AccessRoleTextArea,
		A11YCfg:          gui.A11YCfg{A11YLabel: "YAML editor"},
		OnKeyDown:        e.onKeyDown,
		OnChar:           e.onChar,
		AmendLayout:      e.amendLayout,
		Content:          content,
	})
}

// amendLayout records the canvas's place and size and positions the IME
// candidate window at the caret.
func (e *Editor) amendLayout(ctx gui.EventCtx) {
	l := ctx.Layout
	if l == nil || len(l.Children) == 0 {
		return
	}
	row := l.Children[len(l.Children)-1]
	if len(row.Children) < 2 || row.Children[1].Shape == nil {
		return
	}
	cv := row.Children[1].Shape
	if cv.Width != e.width || cv.Height != e.height {
		e.width, e.height = cv.Width, cv.Height
		e.ver++
	}
	e.originX, e.originY = cv.X, cv.Y
	e.layoutView()
	if e.focused && ctx.Window.IMEComposing() {
		x, y := e.caretPoint()
		ctx.Window.IMESetRect(e.originX+x, e.originY+y, 1, e.S.View.LineHeight)
	}
}

// layoutView sizes the viewport from the text canvas.
func (e *Editor) layoutView() {
	v := &e.S.View
	lines := e.S.Doc.Text().Lines()
	v.Width = max(1, e.width-e.sbW-v.CharWidth/2)
	v.Height = max(1, e.height-e.sbW)
	v.Clamp(lines)
}

// gutterWidth fits the largest line number, a diagnostics marker and a
// margin.
func (e *Editor) gutterWidth() float32 {
	digits := 1
	for n := e.S.Doc.Text().Lines(); n >= 10; n /= 10 {
		digits++
	}
	return float32(digits+3) * e.S.View.CharWidth
}

// caretPoint is the primary caret's top-left in canvas coordinates.
func (e *Editor) caretPoint() (float32, float32) {
	r := e.S.Doc.Text()
	h := e.S.Doc.Primary().Head
	line := r.LineOf(h)
	s := r.Line(line)
	return e.textLeft() + e.S.View.X(s, h-r.LineStart(line), e.S.Doc.Tab), e.S.View.LineY(line)
}

// textLeft is where column 0 is drawn in the text canvas.
func (e *Editor) textLeft() float32 { return e.S.View.CharWidth / 2 }

// changed is called after a command: keep the caret visible, redraw, and
// tell the owner about edits.
func (e *Editor) changed(textVer uint64, reveal bool) {
	e.ver++
	if reveal {
		e.S.RevealPrimary()
		e.S.View.Clamp(e.S.Doc.Text().Lines())
	}
	if e.S.Doc.TextVersion() != textVer {
		if e.S.Search.Open {
			e.S.Search.Start(e.S.Doc, e.Wake)
		}
		e.S.Lint(e.Wake)
		if e.opt.OnChange != nil {
			e.opt.OnChange()
		}
	}
}
