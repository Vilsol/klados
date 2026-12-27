package look

import (
	"math"

	"github.com/go-gui-org/go-gui/gui"
)

// Slider sets a number between two of them, by steps: with the mouse, and with the arrow
// keys, Home and End, ten steps at a time with Shift. Unlike that of the toolkit it leaves
// the wheel to the page that it is on, stops at the steps while it is dragged too, and is
// dragged by where it was when that began, whatever becomes of the page meanwhile.
type Slider struct {
	ID string
	// Says is its name for a screen reader, and Hint what else there is to say of it.
	Says, Hint string
	Width      float32
	// Value may be between two steps, from Least on, or out of bounds.
	Least, Most, Step, Value float32
	// Do gets another value, and Done runs before and after a drag, whose values belong
	// together.
	Do   func(w *gui.Window, v float32)
	Done func()
}

// near is the step next to v.
func (s Slider) near(v float32) float32 {
	v = s.Least + float32(math.Round(float64((v-s.Least)/s.Step)))*s.Step
	return min(max(v, s.Least), s.Most)
}

// View is the slider in the colours c.
func (s Slider) View(w *gui.Window, c *Colors) gui.View {
	thumb, track := Px(14), Px(4)
	way := max(s.Width-thumb, 1)
	at := way * (min(max(s.Value, s.Least), s.Most) - s.Least) / (s.Most - s.Least)
	color, border := c.Accent, c.Bg
	if w.IsFocus(s.ID) {
		border = c.Fg
	} else if w.IsHovered(s.ID) || w.IsPressed(s.ID) {
		color = c.Link
	}
	line := func(sizing gui.Sizing, width float32, color gui.Color) gui.View {
		return gui.Row(gui.ContainerCfg{Sizing: sizing, Width: width, Height: track, Color: color, Radius: gui.RadiusPx(track / 2), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder})
	}
	return gui.Row(gui.ContainerCfg{
		ID: s.ID, Focusable: true, Sizing: gui.FixedFixed, Width: s.Width, Height: thumb + Px(6), Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle,
		Hover:    gui.HoverStyle{Cursor: gui.CursorPointingHand},
		A11YRole: gui.AccessRoleSlider, A11YCfg: gui.A11YCfg{A11YLabel: s.Says, A11YDescription: s.Hint}, A11YValue: gui.AccessValue{Now: s.Value, Min: s.Least, Max: s.Most},
		Content: []gui.View{
			line(gui.FixedFixed, at, c.Accent),
			gui.Row(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: thumb, Height: thumb, Color: color, ColorBorder: border, SizeBorder: gui.BorderPx(Px(2)), Radius: gui.RadiusPx(thumb / 2), Padding: gui.PaddingNone}),
			line(gui.FillFixed, 0, c.Thumb),
		},
		OnClick: func(ctx gui.EventCtx) {
			ctx.Consume()
			ctx.Window.SetFocus(s.ID)
			x := ctx.Event.MouseX
			if x == 0 && ctx.Event.MouseY == 0 {
				return // a screen reader's press, which is nowhere on it
			}
			s.Done()
			last, left := s.Value, ctx.Layout.Shape.X
			to := func(w *gui.Window, x float32) {
				if v := s.near(s.Least + (x-thumb/2)/way*(s.Most-s.Least)); v != last {
					last = v
					s.Do(w, v)
				}
			}
			// The thumb is taken where the pointer is on it.
			grip := x - at - thumb/2
			if grip < -thumb/2 || grip > thumb/2 {
				grip = 0
				to(ctx.Window, x)
			}
			ctx.Window.MouseLock(gui.MouseLockCfg{
				MouseMove: func(ctx gui.EventCtx) { to(ctx.Window, ctx.Event.MouseX-left-grip) },
				MouseUp: func(ctx gui.EventCtx) {
					ctx.Window.MouseUnlock()
					s.Done()
				},
			})
		},
		OnKeyDown: func(ctx gui.EventCtx) {
			by := s.Step
			switch ctx.Event.Modifiers {
			case 0:
			case gui.ModShift:
				by *= 10
			default:
				return
			}
			v := s.Value
			switch ctx.Event.KeyCode {
			case gui.KeyLeft, gui.KeyDown:
				v -= by
			case gui.KeyRight, gui.KeyUp:
				v += by
			case gui.KeyHome:
				v = s.Least
			case gui.KeyEnd:
				v = s.Most
			default:
				return
			}
			ctx.Consume()
			if v = s.near(v); v != s.Value {
				s.Do(ctx.Window, v)
			}
		},
	})
}
