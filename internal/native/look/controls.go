package look

import (
	"cmp"
	"time"

	"github.com/go-gui-org/go-glyph"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/ui/list"
)

// Text is a line of text. The size of a text is given as at the usual text size
// (Length.Set) here and in all of the below.
func Text(s string, c gui.Color, size float32) gui.View {
	return gui.Text(gui.TextCfg{Text: s, TextStyle: style(c, size, false)})
}

// Strong is a line of bold text.
func Strong(s string, c gui.Color, size float32) gui.View {
	return gui.Text(gui.TextCfg{Text: s, TextStyle: style(c, size, true)})
}

// StrongStyle is that of Strong.
func StrongStyle(c gui.Color, size float32) gui.TextStyle { return style(c, size, true) }

// PlainStyle is that of Text.
func PlainStyle(c gui.Color, size float32) gui.TextStyle { return style(c, size, false) }

func style(c gui.Color, size float32, bold bool) gui.TextStyle {
	s := gui.CurrentTheme().TextStyleBody
	s.Color, s.Size = c, Size(size)
	if bold {
		s.Typeface = glyph.TypefaceBold
	}
	return s
}

// Cut is s as far as it fits into a width, with a … if that is not all.
func Cut(w *gui.Window, s string, size float32, bold bool, width float32) string {
	tm, st := w.TextMeasurer(), style(gui.Color{}, size, bold)
	return list.Cut(s, width, func(s string) float32 {
		if tm == nil {
			return float32(len(s)) * st.Size * 0.6
		}
		return tm.TextWidth(s, st)
	})
}

// CutMiddle is Cut for a name whose end tells it from others, as that of the
// ARN of a cluster does.
func CutMiddle(w *gui.Window, s string, size float32, bold bool, width float32) string {
	if Cut(w, s, size, bold, width) == s {
		return s
	}
	r := []rune(s)
	for n := len(r) - 1; n > 1; n-- {
		end := n * 2 / 3
		short := string(r[:n-end]) + "…" + string(r[len(r)-end:])
		if Cut(w, short, size, bold, width) == short {
			return short
		}
	}
	return Cut(w, s, size, bold, width)
}

// Width is how wide a line of text for a bar is.
func Width(w *gui.Window, s string) float32 { return TextWidth(w, s, TextSmall.Set(), false) }

// TextWidth is how wide a line of text is.
func TextWidth(w *gui.Window, s string, size float32, bold bool) float32 {
	if tm := w.TextMeasurer(); tm != nil {
		return tm.TextWidth(s, style(gui.Color{}, size, bold))
	}
	return float32(len(s)) * Size(size) * 0.6
}

// Icon is a sign of go-gui's icon font.
func Icon(s string, c gui.Color, size float32) gui.View {
	style := gui.CurrentTheme().TextStyleIconSmall
	style.Color, style.Size = c, Size(size)
	return gui.Text(gui.TextCfg{Text: s, TextStyle: style})
}

// Badge is a word on the colours of its tone.
func Badge(s string, t Tone) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFit, Color: t.Fill, ColorBorder: t.Line, SizeBorder: BadgeBorder.Border(), Radius: BadgeRadius.Radius(),
		Padding: Pad(BadgePadY, BadgePadX), Content: []gui.View{Text(s, t.Text, BadgeText.Set())},
	})
}

// Dot is a round sign in a colour, of a size as at the usual text size.
func Dot(c gui.Color, size float32) gui.View {
	size = Px(size)
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: size, Height: size, Color: c, Radius: gui.RadiusPx(size / 2), SizeBorder: gui.NoBorder, Padding: gui.PaddingNone,
	})
}

// Gap takes the room that the others in a row leave.
func Gap() gui.View {
	return gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 1, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder})
}

// Small is a line of text for a bar.
func Small(s string, c gui.Color) gui.View { return Text(s, c, TextSmall.Set()) }

// Button is a small button for a bar.
type Button struct {
	ID, Label string
	// Says is its name for a screen reader, if that is not the Label.
	Says string
	// On: it is a switch that is on, or the thing to do now.
	On bool
	// Danger: what it does cannot be undone. Outlined is for one beside a worse
	// one or a plainer one.
	Danger   bool
	Outlined bool
	Disabled bool
	// Off is why it does nothing now. Unlike one that is Disabled it can be
	// reached, and says so.
	Off string
	// Hint is what else there is to say of one that is on.
	Hint string
	// MinWidth is as at the usual text size.
	MinWidth float32
	// Icon stands before the Label.
	Icon string
	// Bare: without a border, until the pointer or the keyboard is on it.
	Bare bool
	// Careful: a key that is held down is no press of it.
	Careful bool
	Do      func(*gui.Window)
}

// Reveal is the button that shows the values of a Secret, or hides them again.
func Reveal(id, of string, shown bool, do func(*gui.Window)) Button {
	b := Button{ID: id, Icon: gui.IconEye, Label: "Reveal values", Do: do}
	if shown {
		b.Label = "Hide values"
	}
	b.Says = b.Label + " of " + of
	return b
}

// Width is the room that the button needs.
func (b Button) Width(w *gui.Window) float32 {
	width := 2*ButtonBorder.Set() + 2*ButtonPadX.Px()
	if b.Icon != "" {
		width += Size(ButtonIcon.Set() + 2)
	}
	if b.Icon != "" && b.Label != "" {
		width += ButtonGap.Px()
	}
	if b.Label != "" {
		width += TextWidth(w, b.Label, ButtonText.Set(), false)
	}
	return max(width, Px(b.MinWidth))
}

// ReadTime is how long a question of klados takes no yes: what brought it up may
// be the first of two clicks, or a key that is still down.
const ReadTime = 500 * time.Millisecond

// NoRepeat takes the keys that are held down.
func NoRepeat(ctx gui.EventCtx) {
	if ctx.Event.KeyRepeat {
		ctx.Consume()
	}
}

// View is the button in the colours c.
func (b Button) View(c *Colors) gui.View {
	colors := gui.ColorSet{Base: c.Bg, Hover: c.Hover, Click: c.Hover, Focus: c.Bg, Border: c.Border, BorderFocus: c.Accent}
	ink := c.Fg
	off := b.Disabled || b.Off != ""
	if b.Danger && b.Outlined && !off {
		colors.Border, ink = c.Tones[list.Bad].Line, c.Tones[list.Bad].Text
	} else if b.Danger && !off {
		colors = gui.ColorSet{Base: Danger, Hover: DangerHot, Click: DangerHot, Focus: Danger, Border: Danger, BorderFocus: c.Fg}
		ink = White
	} else if b.On && !off {
		colors = gui.ColorSet{Base: c.Fill, Hover: c.FillHot, Click: c.FillHot, Focus: c.Fill, Border: c.Fill, BorderFocus: c.Fg}
		ink = White
	}
	if b.Bare {
		clear := c.Surface.WithOpacity(0)
		colors.Base, colors.Focus, colors.Border = clear, clear, clear
	}
	if off {
		ink = c.Muted.WithOpacity(0.5)
	}
	var content []gui.View
	if b.Icon != "" {
		content = append(content, Icon(b.Icon, ink, ButtonIcon.Set()))
	}
	if b.Label != "" {
		content = append(content, Text(b.Label, ink, ButtonText.Set()))
	}
	if len(content) > 1 { // a button of the toolkit has the space between parts of a page
		content = []gui.View{gui.Row(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: ButtonGap.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: content})}
	}
	state := gui.AccessStateNone
	if b.On {
		state = gui.AccessStateSelected
	}
	if b.Off != "" {
		state |= gui.AccessStateDisabled
	}
	if b.Says == "" {
		b.Says = b.Label
	}
	if b.Careful {
		return gui.Row(gui.ContainerCfg{
			ID: b.ID, Sizing: gui.FitFit, Disabled: b.Disabled, Focusable: true, ClickOnEnter: true, ClickOnSpace: true, OnKeyDown: NoRepeat,
			Color: colors.Base, ColorBorder: colors.Border, SizeBorder: ButtonBorder.Border(), Radius: ButtonRadius.Radius(), Padding: Pad(ButtonPadY, ButtonPadX),
			MinWidth: Px(b.MinWidth), HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle, Hover: gui.HoverStyle{Color: colors.Hover, Cursor: gui.CursorPointingHand},
			A11YRole: gui.AccessRoleButton, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: b.Says, A11YDescription: cmp.Or(b.Off, b.Hint)}, Content: content,
			AmendLayout: func(ctx gui.EventCtx) {
				if ctx.Window.IsFocus(b.ID) {
					ctx.Layout.Shape.ColorBorder = colors.BorderFocus
				}
			},
			OnClick: func(ctx gui.EventCtx) {
				ctx.Consume()
				b.Do(ctx.Window)
			},
		})
	}
	return gui.Button(gui.ButtonCfg{
		ID: b.ID, Disabled: b.Disabled, MinWidth: Px(b.MinWidth), Colors: colors, SizeBorder: ButtonBorder.Border(), Radius: ButtonRadius.Radius(),
		Padding: Pad(ButtonPadY, ButtonPadX), A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: b.Says, A11YDescription: cmp.Or(b.Off, b.Hint)},
		Content: content,
		OnClick: func(ctx gui.EventCtx) {
			if ctx.Consume(); b.Off == "" {
				b.Do(ctx.Window)
			}
		},
	})
}

// Tip shows text below what has the keyboard or the pointer, if there is one.
func Tip(w *gui.Window, id, text string, view gui.View) gui.View {
	if text == "" || (!w.IsFocus(id) && !w.IsHovered(id)) {
		return view
	}
	return Tipped(id, text, view)
}

// Tipped shows text below view.
func Tipped(id, text string, view gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: gui.NoSpacing, Content: []gui.View{view, tipView(id, text)}})
}

// TippedInPage is Tipped where the text takes room of its own, and lies over nothing.
func TippedInPage(id, text string, view gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Spacing: TipGap.Gap(), Content: []gui.View{view, InPage(tipView(id, text))}})
}

// InPage is a view that would lie over the page, in it: to be looked at beside others.
func InPage(view gui.View) gui.View { return inPage{view} }

type inPage struct{ gui.View }

func (v inPage) GenerateLayout(w *gui.Window) gui.Layout {
	l := gui.GenerateViewLayout(v.View, w)
	l.Shape.Float = false
	return l
}

func tipView(id, text string) gui.View {
	return gui.Tooltip(gui.TooltipCfg{
		ID: id + ":tip", Anchor: gui.Some(gui.FloatBottomLeft), TieOff: gui.Some(gui.FloatTopLeft), OffsetY: gui.SomeF(TipGap.Px()), FloatZIndex: 10, Padding: Pad(TipPadY, TipPadX), Radius: TipRadius.Radius(), SizeBorder: TipBorder.Border(),
		Content: []gui.View{gui.Text(gui.TextCfg{Text: text, TextStyle: style(Current().Fg, TipText.Set(), false), Mode: gui.TextModeWrap})},
	})
}

// Strip is a bar across the width of what it belongs to.
func Strip(id string, c *Colors, content ...gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFit, Color: c.Surface, Padding: Pad(StripPadY, StripPadX), Spacing: StripGap.Gap(),
		SizeBorder: gui.NoBorder, Radius: gui.NoRadius, VAlign: gui.VAlignMiddle, Clip: true, Content: content,
	})
}

// After runs functions on the UI goroutine after a while.
func After(w *gui.Window) func(d time.Duration, fn func()) {
	return func(d time.Duration, fn func()) {
		time.AfterFunc(d, func() { w.QueueCommand(func(*gui.Window) { fn() }) })
	}
}

// Rule is a line between two parts of a column.
func Rule(c *Colors) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFixed, Height: 1, Color: c.Border, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
	})
}
