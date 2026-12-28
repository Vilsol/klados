// Package logview is the log widget over internal/ui/logview. It is drawn again
// only when what is in view changed: new lines beyond it, or while the user
// reads further up, cost nothing.
//
//	Up, Down, PageUp, PageDown, Home   scroll; it follows the end no more
//	End                                go to the end, and follow it
//	Left, Right, Shift+wheel           scroll sideways, without word wrap
//	Shift+Up, Shift+Down               select lines
//	Ctrl+Up, Ctrl+Down                 go from line to line
//	Enter, or a click before the line  open a line that is JSON, or fold it again
//	Ctrl+A, Ctrl+C, Escape             select all, copy, select nothing
//	Ctrl+F, F3 or Ctrl+G, with Shift   search, next line, the one before
//	double, triple click               select words, lines
package logview

import (
	"slices"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/term"
	"github.com/Vilsol/klados/internal/ui/list"
	core "github.com/Vilsol/klados/internal/ui/logview"
)

const (
	// said is how much of a line is said without being asked for.
	said = 300
)

// gutter is what is left free before the text, with the marks of the lines that open, and
// margin what is after it.
func gutter() float32 { return look.Px(16) }
func margin() float32 { return look.SpaceS.Px() }

// Options of a Log.
type Options struct {
	// ID is unique in the window, and that of what has the keyboard.
	ID string
	// Label says whose log it is.
	Label string
	// OnStart runs when the user scrolls up at the first line.
	OnStart func()
	// OnKey has the keys that are letters, and is true for one it took.
	OnKey func(key rune, w *gui.Window) bool
}

// Log is the widget. It belongs to the UI goroutine.
type Log struct {
	V *core.View
	// Size is that of the font.
	Size float32
	opt  Options

	w       *gui.Window // that it was drawn in
	p       term.Painter
	focused bool
	is      look.Drawing
	drawn   core.Drawn
	version uint64
	// Where the text is in the window, and its size, from the last layout.
	x, y, width, height float32
	vbar, hbar          look.Bar
	wheel               float32

	find bool // the search bar is open
	drag *drag

	click struct {
		at    time.Time
		x, y  float32
		count int
	}

	// Draws counts the frames the text was drawn for, for tests.
	Draws int

	spoken spoken
}

// drag is a selection that the pointer still makes.
type drag struct {
	from  core.Pos
	unit  core.Unit
	x, y  float32
	moved bool
	again bool // it is to scroll on
}

// New is the widget for a view.
func New(v *core.View, opt Options) *Log {
	l := &Log{V: v, Size: term.FontSize, opt: opt, is: look.NewDrawing()}
	l.spoken.l = l
	l.vbar = look.Bar{
		ID: l.id("vbar"),
		Range: func() (size, content, pos float64) {
			page, lines, first := v.Place()
			if v.Follow() && lines > page {
				first = lines - page // also when wrapped lines leave room for fewer
			}
			return float64(page), float64(lines), float64(first)
		},
		Scroll: func(w *gui.Window, pos float64) {
			page, lines, _ := v.Place()
			if pos >= float64(lines-page) {
				v.ToEnd()
			} else {
				v.ScrollTo(int(pos + 0.5))
			}
			l.Changed(w)
		},
		Wheel: l.onWheel,
	}
	l.hbar = look.Bar{
		ID: l.id("hbar"), Across: true,
		Range: func() (size, content, pos float64) {
			cols, _ := l.size()
			return float64(cols), float64(v.Width()), float64(v.Left())
		},
		Scroll: func(w *gui.Window, pos float64) {
			v.ScrollLeft(int(pos + 0.5))
			l.Changed(w)
		},
		Wheel: l.onWheel,
	}
	return l
}

func (l *Log) id(part string) string { return l.opt.ID + ":" + part }

// SetID is for a log that goes to another part of the window.
func (l *Log) SetID(id string) { l.opt.ID, l.vbar.ID, l.hbar.ID = id, id+":vbar", id+":hbar" }

// Focus gives the log the keyboard.
func (l *Log) Focus(w *gui.Window) { w.SetFocus(l.opt.ID) }

// Changed has the window look at the view again, after it or its store changed.
func (l *Log) Changed(w *gui.Window) { w.InvalidateLayout() }

// size is the room there is, in cells.
func (l *Log) size() (cols, rows int) {
	return max(int((l.width-gutter()-margin())/l.p.CellW), 1), max(int(l.height/l.p.CellH), 1)
}

// rows is the version of the text: another one whenever something in view is not
// as it was drawn. It is asked for right before that, after the layout.
func (l *Log) rows() uint64 {
	if now := l.V.Drawn(); now != l.drawn {
		l.drawn = now
		l.version++
	}
	return l.is.Version(l.version)
}

// View is the widget, as large as there is room.
func (l *Log) View(w *gui.Window) gui.View {
	if l.w != w {
		l.w = w
		l.version++
	}
	if l.p.Setup(w, l.Size) {
		l.version++
		if l.width > 0 {
			l.V.SetSize(l.size())
		}
	}
	if f := w.IsFocus(l.opt.ID); f != l.focused {
		l.focused = f
		l.version++
	}
	l.V.Sync()
	c := look.Current()
	plain := gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Color: c.Bg, Clip: true}
	body, over, root := plain, plain, plain
	over.Content = []gui.View{gui.DrawCanvas(gui.DrawCanvasCfg{
		ID: l.id("text"), Sizing: gui.FillFill, Color: c.Bg, Clip: true, VersionFn: l.rows, OnDraw: l.draw,
		OnClick: l.onPress, OnMouseScroll: l.onWheel, OnMouseMove: func(ctx gui.EventCtx) { ctx.Window.SetMouseCursorIBeam() },
	})}
	if !l.V.Follow() {
		over.Content = append(over.Content, l.toEnd(c))
	}
	body.Content = []gui.View{gui.Stack(over), l.vbar.View(c, func() uint64 {
		_, lines, first := l.V.Place()
		return uint64(first)<<32 ^ uint64(lines)<<1 ^ l.rows()<<20
	})}

	if l.find {
		root.Content = append(root.Content, l.findBar(c), look.Rule(c))
	}
	root.Content = append(root.Content, gui.Row(body))
	if !l.V.Wrap() {
		root.Content = append(root.Content, l.hbar.View(c, l.rows))
	}
	root.ID, root.Focusable, root.OnKeyDown, root.AmendLayout = l.opt.ID, true, l.onKey, l.placed
	root.OnChar = func(ctx gui.EventCtx) {
		if l.opt.OnKey != nil && l.opt.OnKey(rune(ctx.Event.CharCode), ctx.Window) {
			ctx.Consume()
			l.Changed(ctx.Window)
		}
	}
	root.A11YRole, root.A11YState = gui.AccessRoleTextArea, gui.AccessStateReadOnly
	root.A11YCfg = gui.A11YCfg{A11YLabel: l.opt.Label, A11YDescription: l.says()}
	root.A11YText = &l.spoken
	return gui.Column(root)
}

// says describes the log to a screen reader: the line that the search is at, or the
// last one in view, with how many there are.
func (l *Log) says() string {
	v := l.V
	says := counted(v.S.Len(), "line")
	if v.Lines() < v.S.Len() {
		says = list.Count(v.Lines()) + " of " + says
	}
	switch n := v.New(); {
	case v.Follow():
		says += ", following"
	case n > 0:
		says += ", " + list.Count(n) + " new below"
	}
	text := v.LastText()
	if at, _, _ := v.Found(); at > 0 {
		text = v.FoundText()
	}
	if v.Selected() {
		text = v.HereText()
	}
	text = brief(text)
	if can, open := v.Opens(v.Here()); can && open {
		says += ". Its fields are open"
	} else if can {
		says += ". Enter opens its fields"
	}
	if text != "" {
		says += ". " + text
	}
	return says
}

func brief(text string) string {
	if len(text) > said {
		return strings.ToValidUTF8(text[:said], "")
	}
	return text
}

func counted(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return list.Count(n) + " " + what
}

// toEnd is the button over the log that goes back to its end.
func (l *Log) toEnd(c *look.Colors) gui.View {
	label, says := "To the end  ↓", "Go to the end of the log, and follow it"
	n := l.V.New()
	if n > 0 {
		label = list.Count(n) + " new  ↓"
		says = counted(n, "new line") + ". " + says
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Padding: gui.NewPadding(0, look.SpaceXL.Px(), look.SpaceL.Px(), 0), SizeBorder: gui.NoBorder, HAlign: gui.HAlignRight, VAlign: gui.VAlignBottom,
		Content: []gui.View{look.Button{ID: l.id("end"), Label: label, Says: says, On: n > 0, Do: func(w *gui.Window) {
			l.V.ToEnd()
			l.Focus(w)
			l.Changed(w)
		}}.View(c)},
	})
}

// placed learns where the text is. It comes before that is drawn, so what is
// drawn fits.
func (l *Log) placed(ctx gui.EventCtx) {
	rows := ctx.Layout.Children
	if l.find {
		rows = rows[2:]
	}
	s := rows[0].Children[0].Shape
	l.x, l.y = s.X, s.Y
	if s.Width != l.width || s.Height != l.height {
		l.width, l.height = s.Width, s.Height
		l.V.SetSize(l.size())
	}
}

func (l *Log) draw(dc *gui.DrawContext) {
	l.Draws++
	rows := l.V.Rows()
	for i := range rows {
		r := &rows[i]
		if r.Line == nil {
			break
		}
		d := term.Deco{Cursor: -1}
		if from, to, ok := l.V.SelectedCols(r); ok {
			d.SelFrom, d.SelTo = from, to
		}
		marks, now := l.V.Marks(r)
		for _, m := range marks {
			d.Matches = append(d.Matches, term.Span{From: m[0], To: m[1], Now: now})
		}
		y := float32(i) * l.p.CellH
		l.p.RowAt(dc, gutter(), y, &r.RowView, d)
		if can, open := l.V.OpensAt(r); can {
			mark(dc, y+l.p.CellH/2, open)
		}
	}
}

// mark is a triangle: to the right for a line that opens, down for one that is open.
func mark(dc *gui.DrawContext, y float32, open bool) {
	x, long, half := look.Px(4), look.Px(5), look.Px(7)/2
	points := []float32{x, y - half, x + long, y, x, y + half}
	if open {
		points = []float32{x - 1, y - long/2, x - 1 + 2*half, y - long/2, x - 1 + half, y + long/2}
	}
	dc.FilledPolygon(points, look.Current().Muted)
}

func (l *Log) onKey(ctx gui.EventCtx) {
	ev, v := ctx.Event, l.V
	shift := ev.Modifiers.Has(gui.ModShift)
	page, _, _ := v.Place()
	scroll := func(rows int) {
		if rows < 0 && v.AtStart() {
			l.atStart()
		}
		v.ScrollRows(rows)
	}
	switch k := ev.KeyCode; ev.Modifiers &^ gui.ModShift {
	case 0:
		switch {
		case shift && k == gui.KeyUp:
			v.SelectLines(-1)
		case shift && k == gui.KeyDown:
			v.SelectLines(1)
		case k == gui.KeyUp:
			scroll(-1)
		case k == gui.KeyDown:
			scroll(1)
		case k == gui.KeyPageUp:
			scroll(-max(page-1, 1))
		case k == gui.KeyPageDown:
			scroll(max(page-1, 1))
		case k == gui.KeyHome:
			if v.AtStart() {
				l.atStart()
			}
			v.ToStart()
		case k == gui.KeyEnd:
			v.ToEnd()
		case k == gui.KeyLeft && !v.Wrap():
			v.ScrollLeft(v.Left() - 8)
		case k == gui.KeyRight && !v.Wrap():
			v.ScrollLeft(v.Left() + 8)
		case k == gui.KeyEnter && !shift:
			n := v.Here()
			can, open := v.Opens(n)
			if !can {
				return
			}
			if !v.Selected() {
				v.Walk(0)
			}
			v.Open(n, !open)
		case k == gui.KeyEscape && v.Selected():
			v.Unselect()
		case k == gui.KeyEscape && l.find:
			l.closeFind(ctx.Window)
		default:
			return
		}
	case gui.ModCtrl:
		switch {
		case k == gui.KeyUp:
			v.Walk(-1)
		case k == gui.KeyDown:
			v.Walk(1)
		case k == gui.KeyA:
			v.SelectAll()
		case k == gui.KeyC && v.Selected():
			ctx.Window.SetClipboard(v.SelectedText())
		default:
			return
		}
	default:
		return
	}
	ctx.Consume()
	l.Changed(ctx.Window)
}

func (l *Log) atStart() {
	if l.opt.OnStart != nil {
		l.opt.OnStart()
	}
}

// Shortcut handles the keys that work wherever the focus is in what the log
// belongs to: those of the search. The owner passes on what nothing else took.
func (l *Log) Shortcut(ev *gui.Event, w *gui.Window) bool {
	shift, ctrl := ev.Modifiers.Has(gui.ModShift), ev.Modifiers&^gui.ModShift == gui.ModCtrl
	switch k := ev.KeyCode; {
	case k == gui.KeyF && ctrl && !shift:
		l.OpenFind(w)
	case k == gui.KeyF3, k == gui.KeyG && ctrl:
		l.next(w, shift)
	default:
		return false
	}
	return true
}

func (l *Log) onWheel(ctx gui.EventCtx) {
	dx, dy := ctx.Event.ScrollX, ctx.Event.ScrollY
	if ctx.Event.Modifiers.Has(gui.ModShift) && dx == 0 {
		dx, dy = dy, 0
	}
	ctx.Consume()
	if dx != 0 {
		l.V.ScrollLeft(l.V.Left() - int(dx*3))
	}
	// Parts of a row, from a touchpad, add up.
	l.wheel -= dy
	n := int(l.wheel)
	l.wheel -= float32(n)
	if n < 0 && l.V.AtStart() {
		l.atStart()
	}
	if n != 0 {
		l.V.ScrollRows(n)
	}
	l.Changed(ctx.Window)
}

// at is the place of the log under a point of the text.
func (l *Log) at(x, y float32) core.Pos {
	rows := l.V.Rows()
	i := min(max(int(y/l.p.CellH), 0), len(rows)-1)
	return l.V.PosAt(&rows[i], max(int((x-gutter())/l.p.CellW), 0))
}

func near(a, b float32) bool { return a-b < 4 && b-a < 4 }

func (l *Log) onPress(ctx gui.EventCtx) {
	ctx.Consume()
	w := ctx.Window
	l.Focus(w)
	if l.V.S.Len() == 0 {
		return
	}
	x, y, now := ctx.Event.MouseX, ctx.Event.MouseY, w.Now()
	if rows := l.V.Rows(); x < gutter() && int(y/l.p.CellH) < len(rows) {
		if r := &rows[int(y/l.p.CellH)]; r.Line != nil {
			if can, open := l.V.OpensAt(r); can {
				l.V.Open(r.Number(), !open)
				l.Changed(w)
				return
			}
		}
	}
	c := &l.click
	if now.Sub(c.at) < 400*time.Millisecond && near(x, c.x) && near(y, c.y) {
		c.count = c.count%3 + 1
	} else {
		c.count = 1
	}
	c.at, c.x, c.y = now, x, y

	g := &drag{unit: [...]core.Unit{core.Cells, core.Words, core.WholeLines}[c.count-1], x: x, y: y}
	from, on := l.V.SelectedFrom()
	switch {
	case ctx.Event.Modifiers.Has(gui.ModShift) && on:
		g.from, g.moved = from, true
	default:
		g.from, g.moved = l.at(x, y), g.unit != core.Cells
		l.V.Unselect()
	}
	l.drag = g
	l.dragged(w)
	w.MouseLock(gui.MouseLockCfg{
		MouseMove: func(ctx gui.EventCtx) {
			g.x, g.y, g.moved = ctx.Event.MouseX-l.x, ctx.Event.MouseY-l.y, true
			l.dragged(ctx.Window)
		},
		MouseUp: func(ctx gui.EventCtx) {
			ctx.Window.MouseUnlock()
			l.drag = nil
		},
	})
}

// dragged selects up to the pointer. While that is above or below the text it
// scrolls there, the faster the further away.
func (l *Log) dragged(w *gui.Window) {
	g := l.drag
	defer l.Changed(w)
	if !g.moved {
		return
	}
	if beyond := min(g.y, 0) + max(g.y-l.height, 0); beyond != 0 && !g.again {
		g.again = true
		n := int(beyond / (2 * l.p.CellH))
		if beyond < 0 {
			n--
		} else {
			n++
		}
		l.V.ScrollRows(n)
		time.AfterFunc(16*time.Millisecond, func() {
			w.QueueCommand(func(w *gui.Window) {
				if g.again = false; l.drag == g {
					l.dragged(w)
				}
			})
		})
	}
	l.V.Select(g.from, l.at(g.x, g.y), g.unit)
}

// Types reports whether keys without Ctrl go into the search.
func (l *Log) Types(w *gui.Window) bool { return w.IsFocus(l.id("find")) }

// OpenFind opens the search, for a word that is selected.
func (l *Log) OpenFind(w *gui.Window) {
	l.find = true
	if s := l.V.SelectedText(); s != "" && len(s) < 200 && !slices.Contains([]byte(s), '\n') {
		q := l.V.Query()
		q.Text = s
		l.V.Search(q)
	}
	w.QueueCommand(func(w *gui.Window) { w.SetFocus(l.id("find")) })
	l.Changed(w)
}

func (l *Log) closeFind(w *gui.Window) {
	l.find = false
	l.V.SetOnly(false)
	l.V.Search(core.Query{})
	w.QueueCommand(l.Focus)
	l.Changed(w)
}

func (l *Log) next(w *gui.Window, back bool) {
	if !l.find {
		l.OpenFind(w)
		return
	}
	l.V.Step(back)
	l.Changed(w)
}

func (l *Log) findBar(c *look.Colors) gui.View {
	q := l.V.Query()
	ask := func(w *gui.Window, change func(*core.Query)) {
		change(&q)
		l.V.Search(q)
		l.Changed(w)
	}
	toggle := func(id, label, says string, on bool, do func(*gui.Window)) gui.View {
		return look.Button{ID: l.id(id), Label: label, Says: says, On: on, Do: do}.View(c)
	}
	at, lines, busy := l.V.Found()
	found := counted(lines, "line")
	switch {
	case l.V.Err() != nil:
		found = "Not a regular expression"
	case q.Text == "":
		found = ""
	case busy:
		found = "Searching…"
	case at > 0:
		found = list.Count(at) + " of " + found
	case lines == 0:
		found = "Nothing found"
	}
	return look.Strip(l.id("bar"), c,
		gui.Input(look.Typed(c, true, gui.InputCfg{
			ID: l.id("find"), Text: q.Text, Placeholder: "Search the log", Width: max(min(l.width-look.Px(400), look.Px(320)), look.Px(90)), A11YCfg: gui.A11YCfg{A11YLabel: "Search the log"},
			OnTextChanged: func(t string, ctx gui.EventCtx) { ask(ctx.Window, func(q *core.Query) { q.Text = t }) },
			OnEnter: func(ctx gui.EventCtx) {
				l.next(ctx.Window, ctx.Event.Modifiers.Has(gui.ModShift))
				ctx.Consume()
			},
			OnKeyDown: func(ctx gui.EventCtx) {
				if ctx.Event.KeyCode == gui.KeyEscape {
					l.closeFind(ctx.Window)
					ctx.Consume()
				} else if l.Shortcut(ctx.Event, ctx.Window) {
					ctx.Consume()
				}
			},
		})),
		toggle("case", "Aa", "Match case", q.CaseSensitive, func(w *gui.Window) { ask(w, func(q *core.Query) { q.CaseSensitive = !q.CaseSensitive }) }),
		toggle("regexp", ".*", "Regular expression", q.Regexp, func(w *gui.Window) { ask(w, func(q *core.Query) { q.Regexp = !q.Regexp }) }),
		toggle("only", "Filter", "Show only the lines that match", l.V.Only(), func(w *gui.Window) {
			l.V.SetOnly(!l.V.Only())
			l.Changed(w)
		}),
		look.Button{ID: l.id("previous"), Label: "↑", Says: "Previous match", Do: func(w *gui.Window) { l.next(w, true) }}.View(c),
		look.Button{ID: l.id("next"), Label: "↓", Says: "Next match", Do: func(w *gui.Window) { l.next(w, false) }}.View(c),
		look.Button{ID: l.id("close"), Icon: gui.IconClose, Says: "Close the search", Bare: true, Do: l.closeFind}.View(c),
		gui.Row(gui.ContainerCfg{
			ID: l.id("found"), Sizing: gui.FitFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
			A11YRole: gui.AccessRoleStaticText, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: found}, Content: []gui.View{look.Small(found, c.Muted)},
		}),
	)
}
