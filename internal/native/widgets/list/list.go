// Package list draws an internal/ui/list Table with go-gui: a filter box and
// what there is to say about the rows, the header and the rows.
//
//	table := core.New(core.Options{Layout: core.Columns(…), RowHeight: look.ListRow.Px(), Query: …})
//	l := list.New(table, list.Options{ID: "pods", Label: "Pods", OnOpen: …})
//	table.SetSource(source)
//	…
//	l.View(w)     // in the view function
//	l.Changed(w)  // on the UI goroutine, when the source has news or is another
//	l.Close()     // when it is not shown any more
//
// The rows are drawn on canvases, which costs a tenth of a tree of cells. A
// canvas puts its text above all of its shapes and cuts neither, so whatever
// scrolls has one of its own: the pinned columns and the others, in the header
// and in the body. Behind them lies one empty shape per row and per column
// title, named "<id>:row:<uid>" and "<id>:col:<column>", with role and label:
// what screen readers and tests find.
//
// Nothing is drawn unless something on screen changed. The Table says when,
// and when to ask it again (an age that will turn).
package list

import (
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	core "github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/search"
)

const (
	// inBox is around the input within the filter box.
	inBox = 2
)

// Options of a List.
type Options struct {
	// ID is unique in the window, and the start of the IDs in it.
	ID string
	// Label says what is listed: "Pods".
	Label string
	// OnSelect runs when the user selected an object, OnOpen when they want to
	// see it: a click does both, the arrows only select, Enter opens.
	OnSelect, OnOpen func(*gui.Window, realtime.ObjectKey)
	// OnColumns has the user choose the columns (T.Layout, T.ShowColumn); nil
	// is no button for it.
	OnColumns func(*gui.Window)
	// Tools are more buttons, before that for the columns; nil is none.
	Tools func() []look.Button
	// Menu has the items of the menu of a row, asked for while it is open, and
	// OnMenu does what was chosen. The right button opens it, the Menu key and
	// Shift+F10; nil is none.
	Menu   func(realtime.ObjectKey) []gui.MenuItemCfg
	OnMenu func(w *gui.Window, item string, row realtime.ObjectKey)
	// Facets asks the source for the values that the filter box offers; nil
	// offers none. A newer call may replace one that has no answer yet.
	Facets func([]realtime.FacetRequest, func([]realtime.FacetResult))

	// The rest is for Rows, where the owner draws what is around them.

	// Box is the ID of the box to filter in, which / and Ctrl+F go to, "" for
	// none.
	Box string
	// OnCell is told of a click on a cell first, and says whether it was for it.
	OnCell func(w *gui.Window, row realtime.ObjectKey, column string) bool
	// Side draws the right end of each row, which does not scroll sideways, if it
	// has a Width.
	Side *Side
}

// Side is what stands at the right end of the rows. Pointer only: whatever it
// does is in the menu of the row too.
type Side struct {
	Title string
	Width float32
	Row   func(realtime.ObjectKey) gui.View
}

// List is the widget. It belongs to the UI goroutine.
type List struct {
	movedAt time.Time // when the pointer moved on the rows last
	T       *core.Table
	opt     Options

	c      *look.Colors
	theme  string
	body   gui.TextStyle
	small  gui.TextStyle
	head   gui.TextStyle
	mono   gui.TextStyle
	icon   gui.TextStyle // of a plugin
	bodyH  float32
	smallH float32
	headH  float32
	px     sizes

	// measure, measureSmall and measureMono are the widths of a string in body,
	// small and mono.
	measure, measureSmall, measureMono func(string) float32

	window  *gui.Window
	bare    bool // drawn by Rows
	focused bool
	is      look.Drawing
	version uint64 // of what is drawn but is not the Table's
	bodyY   float32
	width   float32 // of the rows
	height  float32
	// Covered is how much of the list lies under something that ends where the list
	// does (core.Table.Cover). The list is drawn in the room beside it, and its rows
	// go on right up to that, behind the bar to scroll with.
	Covered, covered float32

	vbar, hbar look.Bar

	tip    tip
	box    search.Box
	filled string // the Table's filter when it was the box's
	typing bool   // the box has the keyboard
	// counting is under way while the values that are offered are to be asked
	// for again.
	counting *time.Timer

	drag     int // the column being resized, -1 for none
	headOver int // the column title under the pointer, -1 for none
	edgeOver bool
	pressed  time.Time
	pressCol int

	titlePrefix  string // of the IDs of the titles
	titled       []title
	titledCols   []core.Column // those titled is of
	titledSort   realtime.Sort
	focusedCol   string // whose title has the keyboard, "" for none
	lastCol      string // whose had it last
	menuCol      string // whose menu it is
	menuRow      realtime.ObjectKey
	menus        int // how many were opened
	moving       *moving
	headX, headY float32 // of the header in the window

	timer    *time.Timer
	timeAt   time.Time
	closed   bool
	suggests bool // whether the keyboard is there or not (FilterInPage)

	points []float32 // of the line that is drawn

	// Draws counts the canvases drawn, for tests.
	Draws int
}

// New is the widget for t.
func New(t *core.Table, opt Options) *List {
	l := &List{T: t, opt: opt, is: look.NewDrawing(), drag: -1, headOver: -1, pressCol: -1, titlePrefix: opt.ID + ":col:"}
	l.vbar = look.Bar{
		ID: l.id("vbar"),
		Range: func() (size, content, pos float64) {
			return float64(l.height), float64(t.Total()) * float64(t.RowHeight()), t.Top()
		},
		Scroll: func(w *gui.Window, pos float64) {
			t.ScrollTo(pos)
			l.again(w)
		},
		Wheel: l.onWheel,
	}
	l.hbar = look.Bar{
		ID: l.id("hbar"), Across: true,
		Range: func() (size, content, pos float64) {
			s, c, at := t.Across()
			return float64(s), float64(c), float64(at)
		},
		Scroll: func(w *gui.Window, pos float64) {
			_, _, at := t.Across()
			t.ScrollLeft(float32(pos) - at)
			l.again(w)
		},
		Wheel: l.onWheel,
	}
	return l
}

// SetLabel says what is listed from now on.
func (l *List) SetLabel(label string) { l.opt.Label = label }

func (l *List) id(part string) string { return l.opt.ID + ":" + part }

// Changed takes in what is new at the source, and draws if that shows. Call it
// on the UI goroutine whenever the source may have changed; it is cheap, and
// has its own pace.
func (l *List) Changed(w *gui.Window) {
	l.T.Changed()
	l.poll(w)
	l.count(w)
}

func (l *List) poll(w *gui.Window) {
	if l.closed || l.T.Restless() && w.IsOccluded() {
		return // what such a list is sorted by is asked for as long as somebody looks
	}
	if l.T.Poll() {
		w.InvalidateLayout()
	}
	l.wake(w)
}

// wake sets the timer for the next time something changes by itself.
func (l *List) wake(w *gui.Window) {
	at := l.T.Wake()
	if at.Equal(l.timeAt) {
		return
	}
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
	if l.timeAt = at; at.IsZero() || l.closed {
		return
	}
	l.timer = time.AfterFunc(time.Until(at), func() {
		w.QueueCommand(func(w *gui.Window) {
			l.timeAt = time.Time{}
			l.poll(w)
		})
	})
}

// Rest does nothing by itself until the List is drawn again.
func (l *List) Rest() {
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
	l.timeAt = time.Time{}
	if l.counting != nil {
		l.counting.Stop()
		l.counting = nil
	}
	if l.tip.timer != nil {
		l.tip.timer.Stop()
	}
}

// Close stops the timer. The List is not to be used afterwards.
func (l *List) Close() {
	l.closed = true
	l.Rest()
}

// Focus gives the rows the keyboard.
func (l *List) Focus(w *gui.Window) { w.SetFocus(l.id("rows")) }

// FocusFilter gives it to the filter box.
func (l *List) FocusFilter(w *gui.Window) {
	id := l.id("filter")
	if l.bare {
		id = l.opt.Box
	}
	w.SetFocus(id)
	w.InvalidateLayout()
}

// Shortcut handles the keys that work wherever the focus is: / and Ctrl+F go
// to the filter box. The owner passes on what nothing else took.
func (l *List) Shortcut(e *gui.Event, w *gui.Window) bool {
	if l.closed || (l.bare && l.opt.Box == "") {
		return false
	}
	if (e.Type == gui.EventKeyDown && e.KeyCode == gui.KeyF && e.Modifiers == gui.ModCtrl) ||
		(e.Type == gui.EventChar && e.CharCode == '/') {
		l.FocusFilter(w)
		e.IsHandled = true
	}
	return e.IsHandled
}

// again redraws after a change the user made.
func (l *List) again(w *gui.Window) {
	w.InvalidateLayout()
	l.wake(w)
}

func (l *List) setStyles(w *gui.Window) {
	theme := gui.CurrentTheme()
	tm := w.TextMeasurer()
	key := theme.Name
	if tm != nil {
		key += "+"
	}
	if key == l.theme {
		return
	}
	l.theme = key
	l.version++
	l.T.Reformat()
	l.c = look.Current()
	l.body = gui.TextStyle{Family: theme.TextStyleBody.Family, Size: look.Size(look.ListText.Set()), Color: l.c.Fg}
	l.small, l.head = l.body, l.body
	l.mono = gui.TextStyle{Family: theme.TextStyleCodeSmall.Family, Size: look.Size(look.ListText.Set() - 1), Color: l.c.Fg}
	l.small.Size, l.head.Size = look.Size(look.BadgeText.Set()), look.Size(look.ListHeadText.Set())
	l.head.Color, l.head.LetterSpacing = l.c.Muted, 0.5
	l.icon = theme.TextStyleIconSmall
	l.icon.Color, l.icon.Size = l.c.Muted, look.Size(look.ButtonIcon.Set())
	width := func(style gui.TextStyle) func(string) float32 {
		if tm == nil {
			return func(s string) float32 { return float32(len(s)) * style.Size * 0.6 }
		}
		return func(s string) float32 { return tm.TextWidth(s, style) }
	}
	height := func(style gui.TextStyle) float32 {
		if tm == nil {
			return style.Size * 1.2
		}
		return tm.FontHeight(style)
	}
	l.measure, l.measureSmall, l.measureMono = width(l.body), width(l.small), width(l.mono)
	l.bodyH, l.smallH, l.headH = height(l.body), height(l.small), height(l.head)
	l.px = sizesNow(l.smallH)
	gutter := float32(0)
	if l.ticks() {
		gutter = l.px.gutter
	}
	l.T.SetScale(look.Scale(), gutter)
}

// View is the widget, as large as there is room.
func (l *List) View(w *gui.Window) gui.View {
	l.prepare(w)
	return gui.Column(gui.ContainerCfg{
		Sizing:     gui.FillFill,
		Color:      l.c.Bg,
		Padding:    gui.PaddingNone,
		Spacing:    gui.NoSpacing,
		SizeBorder: gui.NoBorder,
		Content:    []gui.View{l.toolbar(), l.grid(w)},
	})
}

// Height is what Rows needs to show so many of them.
func (l *List) Height(rows int) float32 {
	h := look.ListHead.Px() + float32(rows)*l.T.RowHeight()
	if size, across := l.across(); across > size && size > 0 {
		h += look.BarSize.Px()
	}
	return h
}

// Rows is the header and the rows alone, without a colour behind them.
func (l *List) Rows(w *gui.Window) gui.View {
	l.bare = true
	l.prepare(w)
	return l.grid(w)
}

// InPage is the widget with room for so many rows, where a page scrolls around it.
func (l *List) InPage(w *gui.Window, rows int) gui.View {
	l.prepare(w)
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, Color: l.c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Content: []gui.View{
			l.toolbar(), gui.Column(gui.ContainerCfg{Sizing: gui.FillFixed, Height: l.Height(rows), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{l.grid(w)}}),
		},
	})
}

func (l *List) prepare(w *gui.Window) {
	l.window = w
	l.setStyles(w)
	if f := w.IsFocus(l.id("rows")); f != l.focused {
		l.focused = f
		l.version++
	}
	l.noteFocus(w)
	l.carry(w)
	if l.T.Frame(l.width, l.height) {
		w.QueueCommand(func(w *gui.Window) { w.InvalidateLayout() })
	}
	l.wake(w)
}

func (l *List) text(s string, style gui.TextStyle, c gui.Color) gui.View {
	style.Color = c
	return gui.Text(gui.TextCfg{Text: s, TextStyle: style})
}

func (l *List) toolbar() gui.View {
	t := l.T
	total := core.Count(t.Total()) + " items"
	switch body := t.Body(); {
	case t.Total() == 1:
		total = "1 item"
	case body != core.BodyRows && body != core.BodyEmpty:
		total = "" // not known
	}
	st := t.Status()
	order, why := t.Order()
	// The status and the buttons have their room first, then the filter box, and the
	// rest is said if there is some left.
	var buttons []look.Button
	if l.opt.OnColumns != nil {
		buttons = append(l.tools(), look.Button{ID: l.id("columns"), Label: "Columns", Says: "Choose columns", Do: l.opt.OnColumns})
	}
	barPad, barGap := look.ListBarPadX.Px(), look.ListBarGap.Px()
	least := look.Px(leastBox) // before the box gets less than it needs, words go
	room := l.width - 2*barPad - 2*barGap - look.Width(l.window, st.Label) - 2*look.BadgePadX.Px()
	for _, b := range buttons {
		room -= barGap + b.Width(l.window)
	}
	if i := len(buttons) - 1; i >= 0 && room < leastBox {
		words := buttons[i].Width(l.window)
		buttons[i].Label, buttons[i].Icon = "", gui.IconColumns
		room += words - buttons[i].Width(l.window)
	}
	fits := func(says string) string {
		need := barGap + look.Width(l.window, says)
		if says == "" || room-need < least {
			return ""
		}
		room -= need
		return says
	}
	order = fits(order)
	total = fits(total)
	label := st.Label
	if room < leastBox {
		label = look.Cut(l.window, label, look.BadgeText.Set(), false, max(look.Width(l.window, label)-leastBox+room, 40))
	}
	box := room
	if l.explains() {
		box -= look.Px(explainWidth)
	}
	box = max(min(look.Px(mostBox), box), leastBox)
	content := []gui.View{l.filterBox(l.window, box)}
	if total != "" {
		content = append(content, l.text(total, l.small, l.c.Muted))
	}
	tone := l.c.Tones[st.Tone]
	content = append(content,
		look.Tip(l.window, l.id("status"), st.Message, gui.Row(gui.ContainerCfg{
			ID:         l.id("status"),
			Sizing:     gui.FitFit,
			Color:      tone.Fill,
			Radius:     look.BadgeRadius.Radius(),
			SizeBorder: gui.NoBorder,
			Padding:    look.Pad(look.BadgePadY, look.BadgePadX),
			A11YCfg:    gui.A11YCfg{A11YLabel: st.Label, A11YDescription: st.Message},
			Content:    []gui.View{l.text(label, l.small, tone.Text)},
		})),
	)
	if left := room - box - barGap; l.explains() && left > look.Px(60) {
		content = append(content, l.text(look.Cut(l.window, line(st.Message), look.BadgeText.Set(), false, left), l.small, l.c.Muted))
	}
	if order != "" {
		content = append(content, look.Tip(l.window, l.id("order"), why, gui.Row(gui.ContainerCfg{
			ID: l.id("order"), Sizing: gui.FitFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
			A11YCfg: gui.A11YCfg{A11YLabel: order, A11YDescription: why},
			Content: []gui.View{l.text(order, l.small, l.c.Muted)},
		})))
	}
	if len(buttons) > 0 {
		content = append(content, look.Gap())
		for _, b := range buttons {
			content = append(content, b.View(l.c))
		}
	}
	return gui.Row(gui.ContainerCfg{
		Sizing:     gui.FillFit,
		Padding:    look.Pad(look.ListBarPadY, look.ListBarPadX),
		Spacing:    look.ListBarGap.Gap(),
		SizeBorder: gui.NoBorder,
		VAlign:     gui.VAlignMiddle,
		Clip:       true,
		Content:    content,
	})
}

// explains says whether the message of the status is there to be read, and not
// only a tip.
func (l *List) explains() bool {
	st, body := l.T.Status(), l.T.Body()
	return st.Message != "" && (st.Stale && body == core.BodyRows || !st.Stale && st.Tone == core.Warn)
}

func (l *List) tools() []look.Button {
	if l.opt.Tools == nil {
		return nil
	}
	return l.opt.Tools()
}

func (l *List) grid(w *gui.Window) gui.View {
	pinned := l.T.PinnedWidth()
	ver := l.is.Version(l.T.Version(), l.version)
	version := func() uint64 { return ver }
	canvas := func(cfg gui.DrawCanvasCfg) gui.View {
		cfg.ID, cfg.Version, cfg.Clip = l.id(cfg.ID), ver, true
		return gui.DrawCanvas(cfg)
	}
	halves := func(part string, right gui.View, cfg gui.DrawCanvasCfg, draw func(*gui.DrawContext, bool)) gui.View {
		left, main := cfg, cfg
		left.ID, left.Sizing, left.Width = part+"-pinned", gui.FixedFill, pinned
		left.OnDraw = func(dc *gui.DrawContext) { draw(dc, true) }
		main.ID, main.Sizing = part+"-main", gui.FillFill
		main.OnDraw = func(dc *gui.DrawContext) { draw(dc, false) }
		return gui.Row(gui.ContainerCfg{
			Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder,
			Content: []gui.View{canvas(left), canvas(main), right},
		})
	}
	stack := func(cfg gui.ContainerCfg) gui.View {
		cfg.Padding, cfg.SizeBorder, cfg.Clip = gui.PaddingNone, gui.NoBorder, true
		return gui.Stack(cfg)
	}

	header := stack(gui.ContainerCfg{
		Sizing:      gui.FillFixed,
		Height:      look.ListHead.Px(),
		AmendLayout: l.placeTitles,
		Content: []gui.View{
			l.menu(w),
			l.titles(),
			halves("head", canvas(gui.DrawCanvasCfg{ID: "corner", Sizing: gui.FixedFill, Width: l.sideWidth() + l.lane(), OnDraw: l.drawCorner}),
				gui.DrawCanvasCfg{OnClick: l.onHeadPress, OnMouseMove: l.onHeadMove, OnMouseLeave: l.onHeadLeave, OnMouseScroll: l.onWheel}, l.drawHead),
		},
	})
	bar, over := l.bar(version)
	body := stack(gui.ContainerCfg{
		Sizing:      gui.FillFill,
		AmendLayout: l.placeRows,
		Content: append([]gui.View{
			l.rowMenu(w),
			l.rows(),
			halves("body", l.side(bar), gui.DrawCanvasCfg{
				OnClick: l.onPress, OnMouseMove: l.onMove, OnMouseLeave: l.onLeave, OnMouseScroll: l.onWheel,
			}, l.drawBody),
			over,
			l.message(),
		}, l.tipView()...),
	})
	content := []gui.View{header, body}
	if size, across := l.across(); across > size && size > 0 {
		content = append(content, l.hbar.View(l.c, version))
	}
	state, says := gui.AccessStateNone, core.Count(l.T.Total())+" items, "+l.T.Status().Label
	if l.T.Body() <= core.BodyLoading {
		if state = gui.AccessStateBusy; l.bare {
			says = ""
		}
	}
	at := ""
	if row, ok := l.T.Selected(); ok && l.T.Body() == core.BodyRows {
		at = l.id("row:" + row.UID)
	}
	return gui.Column(gui.ContainerCfg{
		ID:        l.id("rows"),
		Focusable: true,
		A11YRole:  gui.AccessRoleGrid,
		A11YState: state,
		A11YCfg:   gui.A11YCfg{A11YLabel: l.opt.Label, A11YDescription: says}, A11YActive: at,
		Sizing:     gui.FillFill,
		Padding:    gui.PaddingNone,
		Spacing:    gui.NoSpacing,
		SizeBorder: gui.NoBorder,
		Clip:       true,
		OnKeyDown:  l.onKey,
		OnChar: func(ctx gui.EventCtx) {
			if l.Shortcut(ctx.Event, ctx.Window) {
				ctx.Consume()
			}
		},
		Content: content,
	})
}

// lane is the room that the rows leave to the bar to scroll with.
func (l *List) lane() float32 {
	if l.Covered > 0 {
		return 0
	}
	return l.px.scroll
}

// bar is that beside the rows, or over them.
func (l *List) bar(version func() uint64) (beside, over gui.View) {
	l.vbar.Over = l.lane() == 0
	if !l.vbar.Over {
		return l.vbar.View(l.c, version), none()
	}
	return none(), gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Content: []gui.View{look.Gap(), l.vbar.View(l.c, version)},
	})
}

// rows are the shapes behind the rows; placeRows puts them in place.
func (l *List) rows() gui.View {
	var out []gui.View
	selected, _ := l.T.Selected()
	if l.T.Body() == core.BodyRows {
		l.T.Rows(func(_ int, _ float32, r *core.Row) {
			if r == nil {
				return
			}
			state, says := gui.AccessStateNone, strings.TrimPrefix(strings.TrimPrefix(r.Label, r.Key.Name), ", ")
			if r.Key.UID == selected.UID {
				state = gui.AccessStateSelected
			}
			if l.T.IsPicked(r.Key.UID) {
				says += ", in the selection"
			}
			out = append(out, gui.Row(gui.ContainerCfg{
				ID: l.id("row:" + r.Key.UID), Sizing: gui.FixedFixed, Width: 1, Height: 1, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
				A11YRole:  gui.AccessRoleListItem,
				A11YState: state,
				A11YCfg:   gui.A11YCfg{A11YLabel: r.Key.Name, A11YDescription: says},
				OnClick:   l.onRowAction,
			}))
		})
	}
	return bare(out)
}

func bare(content []gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Clip: true, Content: content,
	})
}

func none() gui.View {
	return gui.Row(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: 0, Height: 0, Padding: gui.PaddingNone})
}

// message is what stands in place of rows.
func (l *List) message() gui.View {
	var title, text string
	clear := false
	switch l.T.Body() {
	case core.BodyEmpty:
		title = "No resources found"
		if l.T.Filtered() {
			title, clear = "No resources match this filter", true
		} else if l.bare {
			return none() // the owner has the words for it
		}
	case core.BodyStatus:
		title, text = l.T.Status().Label, l.T.Status().Message
	default:
		return none()
	}
	content := []gui.View{l.text(title, l.body, l.c.Fg)}
	if text != "" {
		style := l.body
		style.Color, style.Align = l.c.Muted, gui.TextAlignCenter
		content = append(content, gui.Column(gui.ContainerCfg{
			Sizing: gui.FixedFit, Width: min(look.Px(520), max(l.width-look.Px(40), 40)), Padding: gui.PaddingNone, HAlign: gui.HAlignCenter,
			Content: []gui.View{gui.Text(gui.TextCfg{Text: text, TextStyle: style, Mode: gui.TextModeWrap})},
		}))
	}
	if clear {
		content = append(content, gui.Button(gui.ButtonCfg{ID: l.id("clear-empty"), Label: "Clear filter", A11YCfg: gui.A11YCfg{A11YLabel: "Clear filter"}, OnClick: func(ctx gui.EventCtx) {
			l.T.SetFilter("")
			l.Focus(ctx.Window)
			l.again(ctx.Window)
			ctx.Consume()
		}}))
	}
	return gui.Column(gui.ContainerCfg{
		ID: l.id("message"), Sizing: gui.FillFill, HAlign: gui.HAlignCenter,
		Padding: gui.NewPadding(look.Px(56), look.Px(20), look.Px(20), look.Px(20)), Spacing: look.SpaceM.Gap(),
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: strings.TrimSpace(title + ". " + text)},
		Content: content,
	})
}

// placeRows runs once the window was laid out: it learns the size of the rows,
// and lays a shape behind each.
func (l *List) placeRows(ctx gui.EventCtx) {
	stack := ctx.Layout
	if len(stack.Children) < 3 {
		return
	}
	s := stack.Shape
	l.bodyY = s.Y
	if w, h := s.Width-l.lane()-l.sideWidth(), s.Height; w != l.width || h != l.height || l.Covered != l.covered {
		l.width, l.height, l.covered = w, h, l.Covered
		l.T.Cover(max(l.Covered-l.px.scroll, 0))
		l.T.Frame(w, h)
		ctx.Window.InvalidateLayout() // the columns are placed by the width
	}
	rows := stack.Children[1].Children
	i := 0
	l.T.Rows(func(_ int, y float32, r *core.Row) {
		if r == nil || i >= len(rows) {
			return
		}
		sh := rows[i].Shape
		sh.X, sh.Y, sh.Width, sh.Height = s.X, s.Y+y, l.width, l.T.RowHeight()
		i++
	})
}

func (l *List) placeTitles(ctx gui.EventCtx) {
	stack := ctx.Layout
	if len(stack.Children) < 2 {
		return
	}
	cells := stack.Children[1].Children
	l.headX, l.headY = stack.Shape.X, stack.Shape.Y
	place := func(cell *gui.Layout, from, to float32) {
		parts := []*gui.Shape{cell.Shape}
		for i := range cell.Children {
			parts = append(parts, cell.Children[i].Shape)
		}
		for _, sh := range parts {
			sh.X, sh.Y, sh.Width, sh.Height = l.headX+from, l.headY, to-from, stack.Shape.Height
		}
	}
	if l.ticks() && len(cells) > 0 {
		place(&cells[0], 0, l.px.gutter)
		cells = cells[1:]
	}
	for i := range min(len(cells), len(l.T.Columns())) {
		from, to := l.titleSpan(i)
		place(&cells[i], from, to)
	}
	if i := len(l.T.Columns()); i < len(cells) {
		place(&cells[i], l.width, l.width+l.sideWidth())
	}
}
