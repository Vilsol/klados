// Package timeline draws an events.Timeline with go-gui: a bar for each step of
// the time, warnings below the others, and a range to choose with the mouse or
// the keyboard. The bars are on a canvas, which is drawn again only when they or
// the range changed, or what is under the pointer.
package timeline

import (
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/events"
)

const (
	// near is how close to an end of the range a press takes hold of it.
	near = 5
)

// Options of a View.
type Options struct {
	// ID is unique in the window, and the start of the IDs in it.
	ID string
	// OnRange has what the user chose, the zero Range for all of the time.
	OnRange func(*gui.Window, events.Range)
	// OnEnter runs when the user is done here with the keyboard.
	OnEnter func(*gui.Window)
	Now     func() time.Time
}

// View is the widget. It belongs to the UI goroutine.
type View struct {
	opt Options

	tl    *events.Timeline
	chose events.Range
	since string

	brush   events.Brush
	on      bool    // the brush is of chose, or being drawn; not if chose is out of sight
	drawing bool    // with the mouse
	held    int     // the step that a drag of the whole range is held at, -1 for none
	over    int     // the step under the pointer, -1 for none
	x, w    float32 // of the bars in the window

	is      look.Drawing
	version uint64
	drawn   any // what version is of
	// Draws counts how often the canvas was drawn, for tests.
	Draws int
}

func New(opt Options) *View { return &View{opt: opt, held: -1, over: -1, is: look.NewDrawing()} }

// Set is what to show: when the events were, the range that is chosen, and how
// far back they go, in words.
func (v *View) Set(tl *events.Timeline, chosen events.Range, since string) {
	if v.drawing {
		return // on what is there
	}
	v.tl, v.since = tl, since
	if v.chose = chosen; !v.on || tl.Range(v.brush) != chosen {
		v.brush, v.on = tl.Brush(chosen)
	}
	v.over = min(v.over, len(tl.Bins)-1)
}

// says is what is under the pointer, or chosen, or else how far back it goes.
func (v *View) says() string {
	now := v.opt.Now()
	switch {
	case v.drawing:
		return v.tl.Said(v.tl.Range(v.brush), now)
	case v.over >= 0:
		return v.tl.Said(v.tl.Range(events.Brush{From: v.over, At: v.over}), now)
	case !v.chose.IsZero():
		return v.tl.Said(v.chose, now)
	}
	return v.since
}

func (v *View) View(w *gui.Window) gui.View {
	c := look.Current()
	focused := w.IsFocus(v.opt.ID)
	state := struct {
		tl      *events.Timeline
		brush   events.Brush
		on      bool
		over    int
		focused bool
		c       *look.Colors
		measure look.Measure
	}{v.tl, v.brush, v.on, v.over, focused, c, look.Measured()}
	if v.drawn != any(state) {
		v.drawn = state
		v.version++
	}
	legend := func(color gui.Color, word string) []gui.View {
		return []gui.View{look.Dot(color, look.DotSmall.Set()), look.Small(word, c.Muted)}
	}
	width := v.w
	words := look.Cut(w, v.says(), look.TextSmall.Set(), false, max(width-look.Width(w, "Warning")-look.Width(w, "Normal")-look.Px(60), 60))
	caption := append([]gui.View{look.Small(words, c.Muted), look.Gap()}, append(legend(c.Failed, "Warning"), legend(normalInk(c), "Normal")...)...)
	if width < look.Px(420) {
		caption = caption[:1]
	}
	return gui.Column(gui.ContainerCfg{
		ID: v.opt.ID, Sizing: gui.FillFixed, Height: barsHeight() + look.Px(17) + look.Px(20), Focusable: true, Padding: gui.PadVH(0, look.ListBarPadX.Px()), Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder,
		A11YRole: gui.AccessRoleSlider, A11YCfg: gui.A11YCfg{A11YLabel: "When the events were", A11YDescription: v.says()},
		OnKeyDown: v.onKey,
		Content: []gui.View{
			gui.Row(gui.ContainerCfg{
				Sizing: gui.FillFixed, Height: look.Px(20), Padding: gui.PaddingNone, Spacing: look.DotGap.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Clip: true, Content: caption,
			}),
			gui.Column(gui.ContainerCfg{
				Sizing: gui.FillFill, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, AmendLayout: v.place, Content: []gui.View{gui.DrawCanvas(gui.DrawCanvasCfg{
					ID: v.opt.ID + ":bars", Sizing: gui.FillFill, Version: v.is.Version(v.version), Clip: true, OnDraw: func(dc *gui.DrawContext) { v.draw(dc, c, focused) },
					OnClick: v.onPress, OnMouseMove: v.onMove, OnMouseLeave: v.onLeave,
				})},
			}),
		},
	})
}

// barsHeight is that of the bars, without the axis below them.
func barsHeight() float32 { return look.Px(44) }

func normalInk(c *look.Colors) gui.Color { return look.Over(c.Muted.WithOpacity(0.6), c.Bg) }

func (v *View) place(ctx gui.EventCtx) {
	if s := ctx.Layout.Shape; s.X != v.x || s.Width != v.w {
		v.x, v.w = s.X, s.Width
		ctx.Window.InvalidateLayout() // the words are cut to it
	}
}

// step is the one at x, in the canvas.
func (v *View) step(x float32) int {
	if v.w <= 0 {
		return 0
	}
	n := len(v.tl.Bins)
	return min(max(int(x/v.w*float32(n)), 0), n-1)
}

func (v *View) edge(i int) float32 { return v.w * float32(i) / float32(len(v.tl.Bins)) }

func (v *View) onPress(ctx gui.EventCtx) {
	ctx.Consume()
	w, x := ctx.Window, ctx.Event.MouseX
	w.SetFocus(v.opt.ID)
	i := v.step(x)
	first, last := min(v.brush.From, v.brush.At), max(v.brush.From, v.brush.At)
	v.held = -1
	switch left, right := x-v.edge(first), v.edge(last+1)-x; {
	case v.on && left > -near && left < near && left < right:
		v.brush = events.Brush{From: last, At: first}
	case v.on && right > -near && right < near:
		v.brush = events.Brush{From: first, At: last}
	case v.on && left > 0 && right > 0 && last > first:
		v.held = i
	default:
		v.brush = events.Brush{From: i, At: i}
	}
	v.drawing, v.on, v.over = true, true, -1
	was, from := v.brush, i
	moved := false
	w.MouseLock(gui.MouseLockCfg{
		MouseMove: func(ctx gui.EventCtx) {
			at := v.step(ctx.Event.MouseX - v.x)
			moved = moved || at != from
			if v.held < 0 {
				v.brush.At = at
			} else {
				lo, hi := min(was.From, was.At), max(was.From, was.At)
				by := min(max(at-v.held, -lo), len(v.tl.Bins)-1-hi)
				v.brush = events.Brush{From: was.From + by, At: was.At + by}
			}
			ctx.Window.InvalidateLayout()
		},
		MouseUp: func(ctx gui.EventCtx) {
			ctx.Window.MouseUnlock()
			if v.held >= 0 && !moved {
				v.brush = events.Brush{From: from, At: from}
			}
			v.drawing, v.held = false, -1
			v.choose(ctx.Window)
		},
	})
	w.InvalidateLayout()
}

func (v *View) choose(w *gui.Window) {
	v.chose, v.on = v.tl.Range(v.brush), true
	v.opt.OnRange(w, v.chose)
	w.InvalidateLayout()
}

func (v *View) clear(w *gui.Window) {
	v.chose, v.on = events.Range{}, false
	v.opt.OnRange(w, v.chose)
	w.InvalidateLayout()
}

func (v *View) onMove(ctx gui.EventCtx) {
	if i := v.step(ctx.Event.MouseX); i != v.over && !v.drawing {
		v.over = i
		ctx.Window.InvalidateLayout()
	}
}

func (v *View) onLeave(ctx gui.EventCtx) {
	v.over = -1
	ctx.Window.InvalidateLayout()
}

// onKey: the arrows choose a step, or with Shift take in one more or one less;
// Escape chooses all of the time.
func (v *View) onKey(ctx gui.EventCtx) {
	e := ctx.Event
	if e.Modifiers&^gui.ModShift != 0 || v.drawing {
		return
	}
	extend, by := e.Modifiers == gui.ModShift, 0
	switch n := len(v.tl.Bins); e.KeyCode {
	case gui.KeyLeft:
		by = -1
	case gui.KeyRight:
		by = 1
	case gui.KeyHome:
		by = -n
	case gui.KeyEnd:
		by = n
	case gui.KeyEscape:
		if v.chose.IsZero() {
			return
		}
		ctx.Consume()
		v.clear(ctx.Window)
		return
	case gui.KeyEnter, gui.KeyKPEnter:
		ctx.Consume()
		v.opt.OnEnter(ctx.Window)
		return
	default:
		return
	}
	ctx.Consume()
	if !v.on {
		// The first one chosen is what happens now.
		if v.brush = (events.Brush{From: len(v.tl.Bins) - 1, At: len(v.tl.Bins) - 1}); by == 1 || by == -1 {
			by = 0
		}
	}
	v.brush = v.tl.Move(v.brush, by, extend)
	v.choose(ctx.Window)
}

func (v *View) draw(dc *gui.DrawContext, c *look.Colors, focused bool) {
	v.Draws++
	barsHeight := barsHeight()
	tl, n := v.tl, len(v.tl.Bins)
	at := func(i int) float32 { return look.Snap(dc, dc.Width*float32(i)/float32(n)) }
	if known := tl.Oldest.Sub(tl.From); known > 0 && !tl.Oldest.IsZero() {
		hatch(dc, dc.Width*float32(known)/float32(tl.To.Sub(tl.From)), c.Border) // nothing is known of it
	}
	first, last := min(v.brush.From, v.brush.At), max(v.brush.From, v.brush.At)
	if v.on {
		dc.FilledRect(at(first), 0, at(last+1)-at(first), barsHeight, c.Selected)
	}
	if v.over >= 0 {
		dc.FilledRect(at(v.over), 0, at(v.over+1)-at(v.over), barsHeight, c.Fg.WithOpacity(0.1))
	}
	height := func(count int) float32 {
		if count == 0 {
			return 0
		}
		return look.Snap(dc, max(float32(count)/float32(max(tl.Most, 1))*(barsHeight-6), 2))
	}
	for i, b := range tl.Bins {
		if b.All == 0 {
			continue
		}
		x, w := at(i), at(i+1)-at(i)
		if w >= 4 {
			w -= 1
		}
		fade := func(color gui.Color) gui.Color {
			if v.on && (i < first || i > last) {
				return color.WithOpacity(0.4)
			}
			return color
		}
		bar := func(from, high float32, color gui.Color) {
			dc.FilledRect(x, barsHeight-from-high, w, high, fade(color))
		}
		warnings, normal := height(b.Warnings), height(b.Normal)
		if all := height(b.All); all > warnings+normal {
			bar(warnings+normal, all-warnings-normal, c.Placeholder)
		}
		bar(0, warnings, c.Failed)
		bar(warnings, normal, normalInk(c))
	}
	dc.FilledRect(0, barsHeight, dc.Width, 1, c.Border)
	if v.on {
		dc.FilledRect(at(first), 0, 2, barsHeight, c.Accent)
		dc.FilledRect(at(last+1)-2, 0, 2, barsHeight, c.Accent)
	}
	if focused {
		dc.RoundedRect(0.75, 0.75, dc.Width-1.5, barsHeight-0.5, 3, c.Accent, 1.5)
	}
	v.axis(dc, c)
}

// hatch draws slanted lines over what is left of x.
func hatch(dc *gui.DrawContext, x float32, color gui.Color) {
	const apart = 9
	barsHeight := barsHeight()
	for from := -barsHeight; from < x; from += apart {
		left, right := max(from, 0), min(from+barsHeight, x)
		dc.Line(left, barsHeight-(left-from), right, barsHeight-(right-from), color, 1)
	}
	dc.FilledRect(look.Snap(dc, x), 0, 1, barsHeight, color)
}

func (v *View) axis(dc *gui.DrawContext, c *look.Colors) {
	barsHeight := barsHeight()
	style := look.PlainStyle(c.Muted, look.ChartAxisText.Set())
	slot := dc.Width / float32(len(v.tl.Bins))
	end := float32(0)
	for _, tick := range v.tl.Ticks(float64(look.Px(90)/slot), v.opt.Now().Location()) {
		x := look.Snap(dc, float32(tick.At)*slot)
		width := dc.TextWidth(tick.Label, style)
		dc.FilledRect(x, barsHeight, 1, 4, c.Thumb)
		left := min(max(x-width/2, 0), dc.Width-width)
		if left < end {
			continue
		}
		dc.Text(look.Snap(dc, left), barsHeight+look.SpaceXS.Px(), tick.Label, style)
		end = left + width + 8
	}
}
