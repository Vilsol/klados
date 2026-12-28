package tmpl

import (
	"math"
	"strings"
	"time"

	"github.com/go-gui-org/go-glyph"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	rows "github.com/Vilsol/klados/internal/native/widgets/list"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// Sizes of text.
func small() float32  { return look.TextSmall.Set() }
func medium() float32 { return look.TextBody.Set() }

// none is no space between things.
var none *look.Length

// inset is what a box with a line around it takes of the width of its content.
func inset(pad, border *look.Length) float32 { return 2 * (pad.Px() + border.Set()) }

// Ink is how a text is written. The zero one is small and in the colour of the
// theme.
type Ink struct {
	Size               float32
	Color              gui.Color
	Bold, Italic, Mono bool
}

func (at Place) style(k Ink) gui.TextStyle {
	theme := gui.CurrentTheme()
	s := theme.TextStyleBody
	if k.Mono {
		s = theme.TextStyleCodeSmall
	}
	if s.Size, s.Color = look.Size(k.Size), k.Color; s.Size == 0 {
		s.Size = look.Size(small())
	}
	if !k.Color.IsSet() {
		s.Color = at.Colors.Fg
	}
	switch {
	case k.Bold && k.Italic:
		s.Typeface = glyph.TypefaceBoldItalic
	case k.Bold:
		s.Typeface = glyph.TypefaceBold
	case k.Italic:
		s.Typeface = glyph.TypefaceItalic
	}
	return s
}

// tones by the names of the model.
const toneError = list.Bad

func toneOf(name string) list.Tone { return list.ToneNamed(name) }

// tint is the colour of a text of a tone, or other for none.
func (at Place) tint(tone string, other gui.Color) gui.Color {
	switch t := toneOf(tone); t {
	case list.NoTone:
		return other
	case list.Neutral:
		return at.Colors.Muted
	default:
		return at.Colors.Tones[t].Text
	}
}

// solid is the colour of a bar, a dot or a square of a tone.
func (at Place) solid(tone string) gui.Color {
	return rows.Solid(at.Colors, toneOf(tone))
}

// leaded is a style for a text of several lines, with some room between them.
func leaded(s gui.TextStyle) gui.TextStyle {
	s.LineSpacing = max(float32(math.Round(float64(s.Size)*0.2)), 1)
	return s
}

func (at Place) width(s string, style gui.TextStyle) float32 {
	if tm := at.Window.TextMeasurer(); tm != nil {
		return tm.TextWidth(s, style)
	}
	return float32(len([]rune(s))) * style.Size * 0.6
}

// maxLine bounds a text of one line, which is measured to be cut.
const maxLine = 4 << 10

// Line is a text on one line, cut with a … where it does not fit. says is its
// description; a screen reader gets all of the text.
func (at Place) Line(text string, k Ink, says string) gui.View {
	style := at.style(k)
	whole := panelview.Clean(text)
	return gui.Text(gui.TextCfg{
		Text: at.cut(whole, style), TextStyle: style,
		A11YCfg: gui.A11YCfg{A11YLabel: whole, A11YDescription: says},
	})
}

// cutShort says whether Line cuts the text.
func (at Place) cutShort(text string, k Ink) bool {
	return len(text) > maxLine || at.width(text, at.style(k)) > at.Width
}

// Text is a text with all its lines, wrapped to the width.
func (at Place) Text(text string, k Ink) gui.View { return at.wrapped(text, k, gui.TextAlignLeft, "") }

func (at Place) wrapped(text string, k Ink, align gui.TextAlignment, says string) gui.View {
	style := leaded(at.style(k))
	style.Align = align
	text = panelview.Clean(text)
	return gui.Text(gui.TextCfg{
		Text: at.breakable(text, style), TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit,
		A11YCfg: gui.A11YCfg{A11YLabel: text, A11YDescription: says},
	})
}

// breakable lets words that are wider than the place go on in the next line,
// which the toolkit does only between words.
func (at Place) breakable(text string, style gui.TextStyle) string {
	fits := max(int(at.Width/style.Size), 1) // of the widest letters
	var b strings.Builder
	done := 0
	word := func(from, to int) {
		if to-from <= fits || at.width(text[from:to], style) <= at.Width {
			return
		}
		b.WriteString(text[done:from])
		done = to
		for runes := []rune(text[from:to]); len(runes) > 0; {
			n := min(len(runes), 5*fits) // of the narrowest
			for n > 1 {
				w := at.width(string(runes[:n]), style)
				if w <= at.Width {
					break
				}
				n = max(min(n-1, int(float32(n)*at.Width/w)), 1)
			}
			b.WriteString(string(runes[:n]))
			if runes = runes[n:]; len(runes) > 0 {
				b.WriteRune('\u200b')
			}
		}
	}
	from := 0
	for i := range len(text) {
		if c := text[i]; c == ' ' || c == '\n' || c == '\t' {
			word(from, i)
			from = i + 1
		}
	}
	word(from, len(text))
	if done == 0 {
		return text
	}
	return b.String() + text[done:]
}

// Silent is a text that says nothing which its neighbour, or the control it is
// in, does not say already: a screen reader skips it. It wraps to the width if
// that is wanted, or is cut as a Line.
func (at Place) Silent(text string, k Ink, wraps bool) gui.View {
	style := at.style(k)
	cfg := gui.RTFCfg{Mode: gui.TextModeSingleLine}
	text = panelview.Clean(text)
	if wraps {
		cfg.Mode = gui.TextModeWrap
		style = leaded(style)
		text = at.breakable(text, style)
	} else {
		text = at.cut(text, style)
	}
	// The toolkit takes the name of a text from a Text, and has none for this.
	cfg.RichText.Runs = []gui.RichTextRun{gui.RichRun(text, style)}
	return gui.RTF(cfg)
}

func (at Place) cut(text string, style gui.TextStyle) string {
	line := strings.ReplaceAll(panelview.Head(text, maxLine), "\n", " ")
	return list.Cut(line, at.Width, func(s string) float32 { return at.width(s, style) })
}

// group is a container without looks of its own.
func (at Place) group(cfg gui.ContainerCfg, content ...gui.View) gui.View {
	cfg.Content = append(cfg.Content, content...)
	return gui.Column(bare(cfg))
}

// bare turns off what the theme gives a container that does not say.
func bare(cfg gui.ContainerCfg) gui.ContainerCfg {
	if cfg.Sizing == (gui.Sizing{}) {
		cfg.Sizing = gui.FillFit
	}
	if !cfg.Padding.IsSet() {
		cfg.Padding = gui.PaddingNone
	}
	if !cfg.SizeBorder.IsSet() {
		cfg.SizeBorder = gui.NoBorder
	}
	if !cfg.Radius.IsSet() {
		cfg.Radius = gui.NoRadius
	}
	if !cfg.Spacing.IsSet() {
		cfg.Spacing = gui.NoSpacing
	}
	return cfg
}

func (at Place) column(gap *look.Length, content ...gui.View) gui.View {
	return gui.Column(bare(gui.ContainerCfg{Spacing: gap.Gap(), Content: content}))
}

func (at Place) row(gap *look.Length, content ...gui.View) gui.View {
	return gui.Row(bare(gui.ContainerCfg{Spacing: gap.Gap(), VAlign: gui.VAlignMiddle, Content: content}))
}

// fit is content on one line, no wider than it is.
func (at Place) fit(gap *look.Length, content ...gui.View) gui.View {
	return gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit, Spacing: gap.Gap(), VAlign: gui.VAlignMiddle, Content: content}))
}

// sized is content in a room of a fixed width.
func (at Place) sized(width float32, content ...gui.View) gui.View {
	return gui.Column(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: width, Content: content}))
}

func (at Place) bar(width, height float32, color gui.Color) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: width, Height: height, Color: color, Radius: gui.RadiusPx(min(height/2, look.BadgeRadius.Px())), SizeBorder: gui.NoBorder, Padding: gui.PaddingNone,
	})
}

// boxFill is behind a banner of a tone.
func (at Place) boxFill(tone list.Tone) gui.Color {
	if tone == list.NoTone || tone == list.Neutral {
		return at.Colors.Surface
	}
	return at.Colors.Tones[tone].Fill.WithOpacity(0.6)
}

// box is a banner in the colours of a tone.
func (at Place) box(tone list.Tone, cfg gui.ContainerCfg, content ...gui.View) gui.View {
	c := at.Colors
	cfg.Sizing, cfg.Radius, cfg.SizeBorder, cfg.Padding, cfg.Spacing = gui.FillFit, look.CalloutRadius.Radius(), look.CalloutBorder.Border(), look.Pad(look.CalloutPadY, look.CalloutPadX), look.CalloutGap.Gap()
	cfg.Color, cfg.ColorBorder = at.boxFill(tone), c.Border
	if tone != list.NoTone && tone != list.Neutral {
		cfg.ColorBorder = c.Tones[tone].Line
	}
	cfg.Content = content
	return gui.Row(cfg)
}

// columnsFor is how many columns of at least wide pixels fit, most at the most.
func columnsFor(width, wide, gap float32, most int) int {
	return min(max(int((width+gap)/(wide+gap)), 1), max(most, 1))
}

// cells puts n parts in columns of the same width, those of a row as high as
// the highest.
func (at Place) cells(columns int, gapX, gapY *look.Length, part func(i int, at Place) []gui.View, n int) gui.View {
	width := float32(math.Floor(float64((at.Width - float32(columns-1)*gapX.Px()) / float32(columns))))
	in := at.In(width)
	var rows []gui.View
	for from := 0; from < n; from += columns {
		row := make([]gui.View, 0, columns)
		for i := from; i < min(from+columns, n); i++ {
			row = append(row, gui.Column(bare(gui.ContainerCfg{Sizing: gui.FixedFill, Width: width, Content: part(i, in)})))
		}
		rows = append(rows, gui.Row(bare(gui.ContainerCfg{Spacing: gapX.Gap(), Content: row})))
	}
	return at.column(gapY, rows...)
}

// Press is a part of a panel that does something: a link, a tab, a button.
type Press struct {
	ID   string
	Role gui.AccessRole
	// Says is its name, More its description and tooltip, which is why it is
	// off for one that has Off.
	Says, More string
	// Tells is a description that can be seen already, so it is no tooltip.
	Tells string
	Off   bool
	State gui.AccessState
	// Skip: Tab does not stop here, an arrow key of a sibling gets here.
	Skip    bool
	Keys    func(gui.EventCtx)
	Padding gui.Padding
	Color   gui.Color
	Border  gui.Color
	Radius  float32
	Edge    *look.Length // the width of its Border, nil for 1
	Width   float32      // 0: as wide as the content
	Height  float32
	X, Y    float32 // its place on a canvas
	Do      func(*gui.Window)
	Sizing  gui.Sizing
	// Hot is the colour under the pointer.
	Hot gui.Color
	Gap float32 // 0: 4
	// Left and Top: the content starts there, and is not in the middle.
	Left, Top bool
	// Line of a menu: Hot is also its look with the keyboard, without a line
	// around it.
	Line bool
}

// outline draws a line around what has the keyboard, for which nothing makes
// room: it is outside the part, which stands as it would without.
func (at Place) outline(id string) func(gui.EventCtx) {
	accent := at.Colors.Accent
	return func(ctx gui.EventCtx) {
		if !ctx.Window.IsFocus(id) {
			return
		}
		at.Panel.sight(ctx)
		s := ctx.Layout.Shape
		const out = 2
		s.X, s.Y, s.Width, s.Height = s.X-out, s.Y-out, s.Width+2*out, s.Height+2*out
		s.SizeBorder, s.ColorBorder, s.Radius = 1.5, accent, s.Radius+out
	}
}

// sight scrolls what the keyboard just came to into sight. What the pointer is
// on stays where it is, or the click would miss it.
func (p *Panel) sight(ctx gui.EventCtx) {
	w, s := ctx.Window, ctx.Layout.Shape
	if p.sighted == w.FocusID() {
		return
	}
	if p.sighted = w.FocusID(); w.IsHovered(s.ID) {
		return
	}
	const edge = 8
	by := func(at, size, from, room float32) float32 {
		above, below := from+edge-at, at+size-(from+room-edge)
		if above > 0 || below > 0 {
			return max(above, -below)
		}
		return 0
	}
	x, y := s.X, s.Y
	for up := ctx.Layout.Parent; up != nil; up = up.Parent {
		box := up.Shape
		if !box.Scrollable {
			continue
		}
		var dx, dy float32
		if box.ScrollMode != gui.ScrollVerticalOnly {
			dx = by(x, s.Width, box.X, box.Width)
		}
		if box.ScrollMode != gui.ScrollHorizontalOnly {
			dy = by(y, s.Height, box.Y, box.Height)
		}
		if id := box.ID; dx != 0 || dy != 0 {
			w.QueueCommand(func(w *gui.Window) {
				w.ScrollHorizontalBy(id, dx)
				w.ScrollVerticalBy(id, dy)
				w.InvalidateLayout()
			})
		}
		x, y = x+dx, y+dy
	}
}

// Large is the Press as a button of a form, a dialog or a page.
func (b Press) Large() Press {
	b.Padding, b.Radius, b.Edge, b.Gap = look.Pad(look.LargeButtonPadY, look.LargeButtonPadX), look.LargeButtonRadius.Px(), look.LargeButtonBorder, look.LargeButtonGap.Px()
	return b
}

// InRow is the Press as a button in the row of a table or a list.
func (b Press) InRow() Press {
	b.Padding, b.Radius, b.Edge, b.Gap = look.Pad(look.RowButtonPadY, look.RowButtonPadX), look.RowButtonRadius.Px(), look.RowButtonBorder, look.RowButtonGap.Px()
	return b
}

// View is the part around its content.
func (b Press) View(at Place, content ...gui.View) gui.View {
	cfg := bare(gui.ContainerCfg{
		ID: b.ID, Sizing: b.Sizing, Focusable: true, FocusSkip: b.Skip, ClickOnEnter: true, ClickOnSpace: b.Role != gui.AccessRoleLink,
		Color: b.Color, Radius: gui.RadiusPx(max(b.Radius, look.Px(2))), Padding: b.Padding, AmendLayout: at.outline(b.ID),
		VAlign: gui.VAlignMiddle, HAlign: gui.HAlignCenter, Spacing: look.SpaceXS.Gap(), Width: b.Width, Height: b.Height, X: b.X, Y: b.Y,
		A11YRole: b.Role, A11YState: b.State, A11YCfg: gui.A11YCfg{A11YLabel: b.Says, A11YDescription: or(b.More, b.Tells)}, OnKeyDown: b.Keys, Content: content,
	})
	if b.Sizing == (gui.Sizing{}) {
		cfg.Sizing = gui.FitFit
	}
	if b.Keys == nil {
		cfg.OnKeyDown = at.Keys
	}
	if b.Line {
		if cfg.AmendLayout = nil; at.Window.IsFocus(b.ID) {
			cfg.Color = b.Hot
		}
	}
	if b.Gap > 0 {
		cfg.Spacing = gui.SpacingPx(b.Gap)
	}
	if b.Left {
		cfg.HAlign = gui.HAlignLeft
	}
	if b.Top {
		cfg.VAlign = gui.VAlignTop
	}
	if b.Border.IsSet() {
		cfg.ColorBorder, cfg.SizeBorder = b.Border, gui.BorderPx(1)
		if b.Edge != nil {
			cfg.SizeBorder = b.Edge.Border()
		}
	}
	if b.Off {
		cfg.A11YState |= gui.AccessStateDisabled
	} else {
		cfg.Hover = gui.HoverStyle{Color: b.Hot, Cursor: gui.CursorPointingHand}
	}
	cfg.OnClick = func(ctx gui.EventCtx) {
		if ctx.Consume(); !b.Off {
			b.Do(ctx.Window)
		}
	}
	return at.Tip(b.ID, b.More, gui.Row(cfg))
}

// tip is the one tooltip of a panel: that of the element under the pointer for
// a while, or of the one that got the keyboard by a key.
type tip struct {
	over   string // the element under the pointer
	since  time.Time
	within string // what the pointer is in now, as far as it was drawn
	focus  string
}

// tipDelay is how long the pointer rests on an element first.
const tipDelay = 500 * time.Millisecond

func (t *tip) start(w *gui.Window) {
	if t.within != t.over {
		t.over = t.within
	}
	t.within, t.focus = "", w.FocusID()
}

// Tip gives an element of that ID a tooltip, "" for none. It shows for the
// keyboard as well as for the pointer.
func (at Place) Tip(id, text string, view gui.View) gui.View {
	if text == "" {
		return view
	}
	p := at.Panel
	show := at.Window.IsFocus(id)
	if at.Window.IsHovered(id) {
		if p.tip.over != id {
			p.tip.over, p.tip.since = id, p.now
		}
		p.tip.within = id
		if at := p.tip.since.Add(tipDelay); p.now.Before(at) {
			Place{Panel: p}.Until(at)
		} else {
			show = true
		}
	}
	if !show {
		return view
	}
	return gui.Column(bare(gui.ContainerCfg{Sizing: gui.FitFit, Content: []gui.View{view, gui.Tooltip(gui.TooltipCfg{
		ID: id + ":tip", Anchor: gui.Some(gui.FloatBottomLeft), TieOff: gui.Some(gui.FloatTopLeft), FloatZIndex: 10, OffsetY: gui.SomeF(look.TipGap.Px()), Padding: look.Pad(look.TipPadY, look.TipPadX), Radius: look.TipRadius.Radius(), SizeBorder: look.TipBorder.Border(),
		Content: []gui.View{gui.Text(gui.TextCfg{Text: panelview.Head(panelview.Clean(text), 2000), TextStyle: at.style(Ink{Size: look.TipText.Set()}), Mode: gui.TextModeWrap})},
	})}}))
}

// Icon is one of the vocabulary's, of a size in pixels. With a name it is an
// image; without one it is decoration, which the toolkit cannot say: it is an
// image without a name then.
func (at Place) Icon(name, says string, size *look.Length, color gui.Color) gui.View {
	body, ok := icons()[name]
	if !ok { // a dashed box says that it is missing
		return gui.Row(gui.ContainerCfg{
			Sizing: gui.FixedFixed, Width: size.Px(), Height: size.Px(), SizeBorder: gui.BorderPx(1), ColorBorder: color, Radius: gui.RadiusPx(look.Px(2)), Padding: gui.PaddingNone,
			A11YRole: gui.AccessRoleImage, A11YCfg: gui.A11YCfg{A11YLabel: says, A11YDescription: "This version has no icon of that name"},
		})
	}
	return at.svg(body, says, size, color)
}

func (at Place) svg(body, says string, size *look.Length, color gui.Color) gui.View {
	return gui.Svg(gui.SvgCfg{
		SvgData: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#000" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`,
		Width:   size.Px(), Height: size.Px(), Sizing: gui.FixedFixed, Color: color, NoAnimate: true, Padding: gui.PaddingNone, A11YCfg: gui.A11YCfg{A11YLabel: says},
	})
}
