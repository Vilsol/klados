package look

import "github.com/go-gui-org/go-gui/gui"

// Bar is a scroll bar: a canvas of its own beside what it scrolls, because a
// canvas draws its text over all else. Its fields are set once; it keeps
// whether it is under the pointer.
type Bar struct {
	ID string
	// Across: it scrolls sideways, and lies below.
	Across bool
	// Over: it lies over what it scrolls, which shows behind it.
	Over bool
	// Range is how much is in view, of how much, and how far it is scrolled.
	Range func() (size, content, pos float64)
	// Scroll goes to a position, which may be out of range, and Wheel does
	// what the wheel does over what the Bar scrolls. Both see to the redraw.
	Scroll func(w *gui.Window, pos float64)
	Wheel  func(gui.EventCtx)

	over    bool
	version uint64
	least   float64 // the thumb, as of the last View
}

// thumb is where the thumb is on a track; ok is false when all is in view.
func (b *Bar) thumb(track, size, content, pos float64) (at, length float64, ok bool) {
	if content <= size || track <= 0 {
		return 0, 0, false
	}
	length = min(max(track*size/content, b.least), track)
	return (track - length) * min(max(pos/(content-size), 0), 1), length, true
}

// View is the bar. version is that of what is scrolled: it changes when Range
// does. It is asked for when the frame is drawn, after the layout.
func (b *Bar) View(c *Colors, version func() uint64) gui.View {
	pad := BarPad.Px()
	b.least = float64(BarThumb.Px())
	cfg := gui.DrawCanvasCfg{
		ID: b.ID, Sizing: gui.FixedFill, Width: BarSize.Px(), Clip: true, Color: c.Bg,
		VersionFn: func() uint64 { return version()<<8 ^ b.version },
		OnDraw: func(dc *gui.DrawContext) {
			color := c.Thumb
			if b.over {
				color = c.ThumbHot
			}
			size, content, pos := b.Range()
			thick := dc.Height
			if !b.Across {
				thick = dc.Width
			}
			thick = max(thick-2*pad+1, 1)
			if at, length, ok := b.thumb(b.track(dc.Width, dc.Height), size, content, pos); ok && b.Across {
				dc.FilledRoundedRect(float32(at)+2, pad, float32(length)-4, thick, thick/2, color)
			} else if ok {
				dc.FilledRoundedRect(pad, float32(at)+2, thick, float32(length)-4, thick/2, color)
			}
		},
		OnClick:       b.press,
		OnMouseMove:   func(ctx gui.EventCtx) { b.hover(ctx.Window, true) },
		OnMouseLeave:  func(ctx gui.EventCtx) { b.hover(ctx.Window, false) },
		OnMouseScroll: b.Wheel,
	}
	if b.Over {
		cfg.Color = c.Bg.WithOpacity(0)
	}
	says := "Scroll up and down"
	if b.Across {
		cfg.Sizing, cfg.Width, cfg.Height, says = gui.FillFixed, 0, BarSize.Px(), "Scroll sideways"
	}
	// A canvas is an image to assistive technology, whatever it is for.
	return gui.Row(gui.ContainerCfg{
		Sizing: cfg.Sizing, Width: cfg.Width, Height: cfg.Height, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		A11YRole: gui.AccessRoleScrollBar, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{gui.DrawCanvas(cfg)},
	})
}

func (b *Bar) track(width, height float32) float64 {
	if b.Across {
		return float64(width)
	}
	return float64(height)
}

func (b *Bar) hover(w *gui.Window, over bool) {
	if b.over != over {
		b.over = over
		b.version++
		w.InvalidateLayout()
	}
}

// press takes the thumb, or turns a page towards the pointer beside it.
func (b *Bar) press(ctx gui.EventCtx) {
	ctx.Consume()
	along := func(x, y float32) float64 {
		if b.Across {
			return float64(x)
		}
		return float64(y)
	}
	shape := ctx.Layout.Shape
	track, origin := b.track(shape.Width, shape.Height), along(shape.X, shape.Y)
	size, content, pos := b.Range()
	at, length, ok := b.thumb(track, size, content, pos)
	if !ok {
		return
	}
	switch p := along(ctx.Event.MouseX, ctx.Event.MouseY); {
	case p < at:
		b.Scroll(ctx.Window, pos-size)
	case p > at+length:
		b.Scroll(ctx.Window, pos+size)
	case track > length:
		ctx.Window.MouseLock(gui.MouseLockCfg{
			MouseMove: func(ctx gui.EventCtx) {
				moved := along(ctx.Event.MouseX, ctx.Event.MouseY) - origin - p
				b.Scroll(ctx.Window, pos+moved*(content-size)/(track-length))
			},
			MouseUp: func(ctx gui.EventCtx) { ctx.Window.MouseUnlock() },
		})
	}
}
