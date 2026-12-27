// Package chart draws an internal/ui/chart: the grid, the series, limits and
// events on one canvas, and what moves with the pointer on another over it, so
// that the lines are not made again while it does. Below them is the legend with
// the values at the cursor.
package chart

import (
	"cmp"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/chart"
	"github.com/Vilsol/klados/internal/ui/list"
)

const (
	hit      = 8 // how near an event is read
	drags    = 4 // what is less is a click
	doubles  = 400 * time.Millisecond
	mostKeys = 12
)

// dashes tell apart what has no colour of its own, or is seen without.
// sizes are those of what is drawn, for the text size of the theme.
type sizes struct {
	gutter        float32 // the labels of the values, as wide on every chart of a page
	below         float32 // those of the times
	above, beside float32
	height        float32
	stroke        float32
	label, tick   float32 // from a label to its scale: of a value, and of a time or a limit
	row, column   float32 // the least between two values, and two times, that are named
	mark, point   float32
	axis, limit   gui.TextStyle // without a colour
	text          gui.TextStyle
}

func (v *View) sizesNow() sizes {
	height := look.ChartHeight.Px()
	if v.Height > 0 {
		height = look.Px(v.Height)
	}
	return sizes{
		gutter: look.Px(68), below: look.Px(18), above: look.Px(6), beside: look.Px(6), height: height, stroke: look.ChartLine.Set(),
		label: look.SpaceM.Px(), tick: look.SpaceXS.Px(), row: look.Px(30), column: look.Px(80), mark: look.Px(4), point: look.Px(5),
		axis: look.PlainStyle(gui.Color{}, look.ChartAxisText.Set()), limit: look.StrongStyle(gui.Color{}, look.ChartAxisText.Set()-1), text: look.PlainStyle(gui.Color{}, look.TextSmall.Set()),
	}
}

var dashes = [4][2]float32{{}, {9, 4}, {2, 3}, {18, 5}}

// View is a chart of a page. The charts that have the same Span show the same
// time and share the cursor.
type View struct {
	ID     string
	Span   *core.Span
	Height float32 // of the canvas, as at the usual text size; 0 is that of charts
	// Name is for a screen reader, where the title is not enough.
	Name string
	// Note stands beside the title: that what is drawn is not what was asked for, say.
	Note string
	// Like is a chart whose series look the same here, if they are in both. It is
	// Set first.
	Like *View

	c       *core.Chart
	slots   map[string]int // the look of a series, whoever else comes and goes
	off     map[string]bool
	allKeys bool
	table   bool

	// Draws counts how often the lines were drawn, for tests.
	Draws   int
	is      look.Drawing
	version uint64 // of the lines
	px      sizes
	drawn   look.Measure
	over    uint64 // and of what is over them
	look    *look.Colors
	shown   core.Range
	axis    core.Range
	summary string
	width   float32
	focused bool
	at      core.Reading
	on      bool
	from    float64 // where a drag began, and where it is
	to      float64
	drag    bool
	pressed time.Time
	pressX  float32
}

func New(id string, span *core.Span) *View {
	return &View{ID: id, Span: span, is: look.NewDrawing(), slots: map[string]int{}, off: map[string]bool{}, c: core.New(core.Data{})}
}

// Set has the chart show d. What the user chose stays.
func (v *View) Set(d core.Data) {
	v.c = core.New(d)
	old, used := v.slots, map[int]bool{}
	v.slots = map[string]int{}
	take := func(from map[string]int) {
		for _, s := range v.c.Series {
			if slot, ok := from[s.Name]; ok && !used[slot] && !v.has(s.Name) {
				v.slots[s.Name], used[slot] = slot, true
			}
		}
	}
	if v.Like != nil {
		take(v.Like.slots)
	}
	take(old)
	next := 0
	for _, s := range v.c.Series {
		if !v.has(s.Name) {
			for used[next] {
				next++
			}
			v.slots[s.Name], used[next] = next, true
		}
	}
	v.look = nil // draw it again
}

func (v *View) has(series string) bool { _, ok := v.slots[series]; return ok }

func (v *View) name() string { return cmp.Or(v.Name, v.c.Title) }

func (v *View) hidden(i int) bool { return v.off[v.c.Series[i].Name] }

func (v *View) style(i int, c *look.Colors) (gui.Color, [2]float32) {
	slot := v.slots[v.c.Series[i].Name]
	n := len(c.Series)
	return c.Series[slot%n], dashes[(slot+slot/n)%len(dashes)]
}

// prepare works out what only new data, another time or another theme change.
func (v *View) prepare(w *gui.Window, c *look.Colors, width float32) {
	shown := v.Span.Shown()
	measure := look.Measured()
	v.px = v.sizesNow()
	if v.look != c || v.shown != shown || v.drawn != measure {
		v.look, v.shown, v.drawn = c, shown, measure
		v.axis = v.c.Values(shown, v.hidden)
		v.summary = v.c.Summary(shown, v.hidden, time.Local)
		v.version++
		v.over++
	}
	v.width = width
	at, on := core.Reading{}, false
	if t, there := v.Span.Cursor(); there && t >= shown.From && t <= shown.To {
		at, on = v.c.At(t, hit*shown.Width()/float64(max(v.plotW(), 1)), v.hidden)
	}
	if on != v.on || at.T != v.at.T {
		v.over++
	}
	v.at, v.on = at, on
	if f := w.IsFocus(v.ID); f != v.focused {
		v.focused = f
		v.over++
	}
}

func (v *View) plotW() float32 { return v.width - v.px.gutter - v.px.beside }
func (v *View) plotH() float32 { return v.px.height - v.px.above - v.px.below }

func (v *View) x(t float64) float32 { return v.px.gutter + float32(v.shown.Pos(t, float64(v.plotW()))) }
func (v *View) y(value float64) float32 {
	h := v.plotH()
	return v.px.above + h - float32(v.axis.Pos(value, float64(h)))
}

// timeAt is the time at x of the canvas.
func (v *View) timeAt(x float32) float64 {
	return v.shown.Value(float64(min(max(x-v.px.gutter, 0), v.plotW())), float64(v.plotW()))
}

// View is the chart in so much room.
func (v *View) View(w *gui.Window, width float32) gui.View {
	c := look.Current()
	v.prepare(w, c, width)
	content := []gui.View{v.head(w, c)}
	if v.table {
		content = append(content, v.values(w, c))
	} else {
		content = append(content, v.plot())
	}
	if len(v.c.Series)+len(v.c.Limits) > 0 {
		content = append(content, v.legend(w, c))
	}
	return gui.Column(gui.ContainerCfg{
		ID: v.ID + ":chart", Sizing: gui.FixedFit, Width: width, Padding: gui.PaddingNone, Spacing: look.SpaceXXS.Gap(), SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: v.name()}, Content: content,
	})
}

func (v *View) plot() gui.View {
	says := v.summary
	if v.on && v.focused {
		says = v.c.Says(v.at, v.shown, v.hidden, time.Local)
	}
	layer := gui.DrawCanvasCfg{Sizing: gui.FillFill, Clip: true}
	lines, over := layer, layer
	lines.ID, lines.Version, lines.OnDraw = v.ID+":lines", v.is.Version(v.version), v.drawLines
	over.ID, over.Version, over.OnDraw = v.ID+":over", v.is.Version(v.over), v.drawOver
	over.OnClick, over.OnMouseMove, over.OnMouseLeave = v.onPress, v.onMove, func(ctx gui.EventCtx) {
		if _, on := v.Span.Cursor(); on && !v.drag {
			v.Span.Leave()
			ctx.Window.InvalidateLayout()
		}
	}
	return gui.Stack(gui.ContainerCfg{
		ID: v.ID, Focusable: true, OnKeyDown: v.onKey, OnChar: v.onChar, A11YRole: gui.AccessRoleImage, A11YCfg: gui.A11YCfg{A11YLabel: v.name(), A11YDescription: says},
		Sizing: gui.FillFixed, Height: v.px.height, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true,
		Content: []gui.View{gui.DrawCanvas(lines), gui.DrawCanvas(over)},
	})
}

func (v *View) head(w *gui.Window, c *look.Colors) gui.View {
	kind, says := "Table", "Show "+v.name()+" as a table"
	if v.table {
		kind, says = "Chart", "Show "+v.name()+" as a chart"
	}
	room := v.width - look.Px(70)
	var buttons []gui.View
	if v.Span.Zoomed() {
		room -= look.Px(90)
		buttons = append(buttons, look.Button{ID: v.ID + ":reset", Label: "Reset zoom", Says: "Reset zoom of " + v.name(), Bare: true, Do: v.reset}.View(c))
	}
	buttons = append(buttons, look.Button{ID: v.ID + ":table", Label: kind, Says: says, Bare: true, Do: func(w *gui.Window) {
		v.table = !v.table
		w.InvalidateLayout()
	}}.View(c))
	title := look.Cut(w, v.c.Title, look.ChartTitle.Set(), true, max(room, 40))
	content := []gui.View{look.Strong(title, c.Fg, look.ChartTitle.Set())}
	left := max(room-look.TextWidth(w, title, look.ChartTitle.Set(), true)-2*look.SpaceM.Px(), 0)
	live := func(id, says string, text gui.View) gui.View {
		return gui.Row(gui.ContainerCfg{
			ID: v.ID + id, Sizing: gui.FitFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive,
			A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{text},
		})
	}
	if v.Note != "" {
		content = append(content, live(":note", v.Note, look.Small(look.Cut(w, v.Note, look.TextSmall.Set(), false, left), c.Tones[list.Warn].Text)))
	} else if v.on && !v.table {
		now := core.Clock(v.at.T, v.shown, time.Local)
		seen := map[string]bool{}
		for _, m := range v.at.Marks {
			if !seen[m.Label] {
				now += " · " + m.Label
			}
			seen[m.Label] = true
		}
		text := look.Small(look.Cut(w, now, look.TextSmall.Set(), false, left), c.Muted)
		if v.focused {
			// A screen reader says where the keys took the cursor.
			text = live(":now", v.c.Says(v.at, v.shown, v.hidden, time.Local), text)
		}
		content = append(content, text)
	}
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, Radius: gui.NoRadius, VAlign: gui.VAlignMiddle, Clip: true,
		Content: append(append(content, look.Gap()), buttons...),
	})
}

// legend names the series and the limits with their values at the cursor, or at
// the end. A series is a switch.
func (v *View) legend(w *gui.Window, c *look.Colors) gui.View {
	at := v.at
	if !v.on || v.table {
		at, _ = v.c.At(v.shown.To, 0, v.hidden)
	}
	value := func(values []float64, i int) string {
		if i >= len(values) || math.IsNaN(values[i]) {
			return "—"
		}
		return v.c.Unit.Format(values[i])
	}
	// room is for a name, beside its line and what is read there.
	room := func(now string, gap float32) float32 {
		beside := look.Px(readingW)
		if tm := w.TextMeasurer(); tm != nil {
			beside = max(beside, tm.TextWidth(now, look.StrongStyle(c.Fg, look.TextSmall.Set())))
		}
		return min(v.width-look.Px(keyW)-2*gap-look.Px(12)-beside, look.Px(200))
	}
	var items []gui.View
	keys := len(v.c.Series)
	if keys > mostKeys+1 && !v.allKeys {
		keys = mostKeys
	}
	for i, s := range v.c.Series[:keys] {
		color, dash := v.style(i, c)
		ink, state, now := c.Fg, gui.AccessStateChecked, value(at.Values, i)
		if v.hidden(i) {
			color, ink, state, now = c.Muted, c.Muted, gui.AccessStateNone, "hidden"
		}
		clear := c.Bg.WithOpacity(0)
		items = append(items, gui.Button(gui.ButtonCfg{
			ID: v.ID + ":series-" + s.Name, Padding: look.Pad(look.SpaceXS, look.SpaceS), SizeBorder: gui.BorderPx(1), Radius: look.ButtonRadius.Radius(),
			Colors:   gui.ColorSet{Base: clear, Hover: c.Hover, Click: c.Hover, Focus: clear, Border: clear, BorderFocus: c.Accent},
			A11YRole: gui.AccessRoleCheckbox, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: s.Name, A11YDescription: now},
			OnClick: func(ctx gui.EventCtx) {
				ctx.Consume()
				v.off[s.Name], v.look = !v.off[s.Name], nil
				ctx.Window.InvalidateLayout()
			},
			Content: []gui.View{v.key(fmt.Sprint(":key-", i), color, dash, 2), look.Small(look.Cut(w, s.Name, look.TextSmall.Set(), false, room(now, gui.CurrentTheme().SpacingMedium)), ink), reading(now, ink)},
		}))
	}
	if left := len(v.c.Series) - keys; left > 0 {
		items = append(items, look.Button{ID: v.ID + ":more", Label: fmt.Sprintf("%d more", left), Says: fmt.Sprintf("Show %d more series of %s", left, v.name()), Bare: true, Do: func(w *gui.Window) {
			v.allKeys = true
			w.InvalidateLayout()
		}}.View(c))
	}
	for i, l := range v.c.Limits {
		now := value(at.Limits, i)
		items = append(items, gui.Row(gui.ContainerCfg{
			ID: fmt.Sprint(v.ID, ":limit-", i), Sizing: gui.FitFit, Padding: gui.PadVH(look.SpaceXS.Px()+1, look.SpaceS.Px()+1), Spacing: look.SpaceS.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle,
			Content: []gui.View{v.key(fmt.Sprint(":limit-key-", i), inkOf(l.Tone, c), [2]float32{4, 3}, 1), look.Small(look.Cut(w, l.Label, look.TextSmall.Set(), false, room(now, look.SpaceS.Px())), c.Muted), reading(now, c.Muted)},
		}))
	}
	return gui.Wrap(gui.ContainerCfg{Sizing: gui.FixedFit, Width: v.width, Padding: gui.PaddingNone, Spacing: look.SpaceXXS.Gap(), SizeBorder: gui.NoBorder, Content: items})
}

// readingW is room for most values, and keyW that of the line before a name.
const readingW, keyW = float32(62), float32(22)

// reading is as wide whatever the value, so that nothing moves with the cursor.
func reading(value string, ink gui.Color) gui.View {
	return gui.Row(gui.ContainerCfg{Sizing: gui.FitFit, MinWidth: look.Px(readingW), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{look.Strong(value, ink, look.TextSmall.Set())}})
}

func (v *View) key(id string, color gui.Color, dash [2]float32, width float32) gui.View {
	return gui.DrawCanvas(gui.DrawCanvasCfg{
		ID: v.ID + id, Sizing: gui.FixedFixed, Width: look.Px(keyW), Height: look.Px(14), Version: v.is.Version(v.version), OnDraw: func(dc *gui.DrawContext) {
			y := look.Snap(dc, dc.Height/2) + width/2
			dc.DashedLine(0, y, dc.Width, y, color, width, dash[0], dash[1])
		},
	})
}

func inkOf(tone list.Tone, c *look.Colors) gui.Color {
	switch tone {
	case list.Bad:
		return c.Bad
	case list.Warn:
		return c.Warn
	case list.Info:
		return c.Info
	}
	return c.Muted
}

// cells of the table.
const (
	rowH  = 24
	timeW = 130
	cellW = 96
)

// values is the table: a row for each time, the newest first.
func (v *View) values(w *gui.Window, c *look.Colors) gui.View {
	rowH, timeW, cellW := look.Px(rowH), look.Px(timeW), look.Px(cellW)
	var cols []int
	most := max(int((v.width-timeW-look.BarSize.Px())/cellW), 1)
	left := 0
	for i := range v.c.Series {
		switch {
		case v.hidden(i):
		case len(cols) < most:
			cols = append(cols, i)
		default:
			left++
		}
	}
	times := v.c.Times(v.shown, v.hidden)
	line := func(id, name string, height float32, cells ...gui.View) gui.View {
		return gui.Row(gui.ContainerCfg{ID: id, Sizing: gui.FillFixed, Height: height, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: name}, Content: cells})
	}
	cell := func(text string, width float32, ink gui.Color) gui.View {
		return gui.Row(gui.ContainerCfg{
			Sizing: gui.FixedFit, Width: width, Padding: gui.PadVH(0, look.SpaceS.Px()), SizeBorder: gui.NoBorder, Clip: true, A11YRole: gui.AccessRoleGridCell, A11YCfg: gui.A11YCfg{A11YLabel: text},
			Content: []gui.View{look.Small(look.Cut(w, text, look.TextSmall.Set(), false, width-2*look.SpaceS.Px()), ink)},
		})
	}
	titles := []gui.View{cell("Time", timeW, c.Muted)}
	for _, i := range cols {
		titles = append(titles, cell(v.c.Series[i].Name, cellW, c.Muted))
	}
	content := []gui.View{line(v.ID+":titles", "Titles", rowH, titles...), look.Rule(c)}
	if left > 0 {
		content = append(content, look.Small(fmt.Sprintf("%d more series have no room. Switch others off below to see them.", left), c.Muted))
	}
	rows := v.px.height - rowH - 1
	content = append(content, gui.VirtualList(gui.VirtualListCfg{
		ID: v.ID + ":rows", Sizing: gui.FillFixed, Height: rows, ItemCount: len(times), Color: c.Bg, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		A11YCfg:    gui.A11YCfg{A11YLabel: "Values of " + v.name()},
		ItemHeight: func(int, float32) float32 { return rowH },
		ItemKey:    func(i int) string { return fmt.Sprint(times[i]) },
		ItemView: func(i int, _ float32) gui.View {
			at, _ := v.c.At(times[i], 0, v.hidden)
			when := core.At(times[i], time.Local).Format("2 Jan, 15:04:05")
			cells, says := []gui.View{cell(when, timeW, c.Muted)}, []string{when}
			for _, i := range cols {
				text := v.c.Unit.Format(at.Values[i])
				cells, says = append(cells, cell(text, cellW, c.Fg)), append(says, v.c.Series[i].Name+" "+text)
			}
			return line(fmt.Sprint(v.ID, ":row-", times[i]), strings.Join(says, ", "), rowH, cells...)
		},
	}))
	return gui.Column(gui.ContainerCfg{
		ID: v.ID + ":values", Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		A11YRole: gui.AccessRoleGrid, A11YCfg: gui.A11YCfg{A11YLabel: v.name(), A11YDescription: fmt.Sprintf("%d rows, the newest first", len(times))}, Content: content,
	})
}
