// Package look is what klados' own widgets have in common: the two themes and
// their colours, coordinates on whole pixels, a scroll bar and small controls.
package look

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/fonts"
	"github.com/Vilsol/klados/internal/ui/list"
)

// Tone draws a badge: text on a fill, with a line around it.
type Tone struct{ Text, Fill, Line gui.Color }

func tone(text, base int) Tone {
	c := gui.Hex(base)
	return Tone{Text: gui.Hex(text), Fill: c.WithOpacity(0.16), Line: c.WithOpacity(0.45)}
}

// Colors of a theme. Text has a contrast of 4.5:1 or more on everything it is
// drawn on (TestContrast): Fg and Muted on Bg, Surface, Hover and the
// selection, Info, Warn, Bad and Link on Bg and Surface, that of a Tone also on
// its Fill.
type Colors struct {
	Dark               bool
	Bg, Surface, Hover gui.Color
	Fg, Muted          gui.Color
	// Border is around things, Line between the columns and rows of a list.
	Border, Line gui.Color
	// Selected is behind a selected row, SelectedIdle while its list does not
	// have the keyboard.
	Selected, SelectedIdle        gui.Color
	Accent, Link, Info, Warn, Bad gui.Color
	// Fill is behind white text: the thing to do now.
	Fill, FillHot   gui.Color
	Thumb, ThumbHot gui.Color
	// Placeholder is what stands in for text on its way.
	Placeholder gui.Color
	Scrim       gui.Color
	Tones       [6]Tone // by list.Tone
	Violet      Tone
	Teal        Tone
	// States of containers.
	Creating, Starting, Healthy, Failed gui.Color
	// ANSI are the colours that programs ask for by number: readable on Bg, but
	// for black.
	ANSI [16]gui.Color
	// Series are the lines and areas of a chart, in this order: 3:1 on Bg and
	// Surface, and neighbours differ for who is colour-blind, too. No chart tells
	// them apart by colour alone.
	Series [8]gui.Color
	// Behind text of a terminal or a log: what is selected, what a search
	// found, and the match it is at.
	TextSelected, Match, MatchNow gui.Color
}

func series(hex ...int) (out [8]gui.Color) {
	for i, h := range hex {
		out[i] = gui.Hex(h)
	}
	return out
}

func hexes(hex ...int) (out [16]gui.Color) {
	for i, h := range hex {
		out[i] = gui.Hex(h)
	}
	return out
}

// White is the text on Fill and Danger.
var White = gui.Hex(0xffffff)

// Danger is behind the text on a button that destroys something.
var Danger, DangerHot = gui.Hex(0xdc2626), gui.Hex(0xb91c1c)

// Dark and Light are the web app's colours (packages/ui/src/lib/theme.css),
// with what is too faint there made readable.
var (
	Dark = Colors{
		Dark: true,
		Bg:   gui.Hex(0x0f172a), Surface: gui.Hex(0x1e293b), Hover: gui.Hex(0x2a384e),
		Fg: gui.Hex(0xf8fafc), Muted: gui.Hex(0xa3b1c6),
		Border: gui.Hex(0x334155), Line: gui.Hex(0x1e293b),
		Selected: gui.Hex(0x1d3a70), SelectedIdle: gui.Hex(0x1c2d4f),
		Accent: gui.Hex(0x3b82f6), Link: gui.Hex(0x7db4fd), Info: gui.Hex(0x93c5fd), Warn: gui.Hex(0xfcd34d), Bad: gui.Hex(0xfca5a5),
		Fill: gui.Hex(0x2563eb), FillHot: gui.Hex(0x1d4ed8),
		Thumb: gui.Hex(0x475569), ThumbHot: gui.Hex(0x64748b), Placeholder: gui.Hex(0x273449),
		Scrim: gui.RGBA(2, 6, 23, 150),
		Tones: [6]Tone{
			list.NoTone:  tone(0xf8fafc, 0x94a3b8),
			list.Neutral: tone(0xcbd5e1, 0x94a3b8),
			list.OK:      tone(0x86efac, 0x4ade80),
			list.Info:    tone(0x93c5fd, 0x3b82f6),
			list.Warn:    tone(0xfcd34d, 0xfbbf24),
			list.Bad:     tone(0xfecaca, 0xef4444),
		},
		Violet:   tone(0xd8b4fe, 0xa855f7),
		Teal:     tone(0x5eead4, 0x14b8a6),
		Creating: gui.Hex(0xf59e0b), Starting: gui.Hex(0x9575cd), Healthy: gui.Hex(0x22c55e), Failed: gui.Hex(0xef4444),
		ANSI: hexes(
			0x1e293b, 0xf26161, 0x22c55e, 0xeab308, 0x5b9bf8, 0xb873f9, 0x06b6d4, 0xcbd5e1,
			0x8593a8, 0xf87171, 0x4ade80, 0xfacc15, 0x60a5fa, 0xc084fc, 0x22d3ee, 0xf8fafc,
		),
		Series:       series(0x338ced, 0xe76624, 0x00a888, 0xd28e05, 0xe24d8b, 0x0aac23, 0x9887ef, 0xeb6263),
		TextSelected: gui.Hex(0x254a8f), Match: gui.Hex(0x57471a), MatchNow: gui.Hex(0x8a5a00),
	}
	Light = Colors{
		Bg: gui.Hex(0xffffff), Surface: gui.Hex(0xf8fafc), Hover: gui.Hex(0xf1f5f9),
		Fg: gui.Hex(0x0f172a), Muted: gui.Hex(0x526074),
		Border: gui.Hex(0xcbd5e1), Line: gui.Hex(0xe8edf3),
		Selected: gui.Hex(0xdbeafe), SelectedIdle: gui.Hex(0xe8eef7),
		Accent: gui.Hex(0x2563eb), Link: gui.Hex(0x1d4ed8), Info: gui.Hex(0x1d4ed8), Warn: gui.Hex(0x854d0e), Bad: gui.Hex(0xb91c1c),
		Fill: gui.Hex(0x2563eb), FillHot: gui.Hex(0x1d4ed8),
		Thumb: gui.Hex(0xb6c2d1), ThumbHot: gui.Hex(0x94a3b8), Placeholder: gui.Hex(0xe2e8f0),
		Scrim: gui.RGBA(15, 23, 42, 90),
		Tones: [6]Tone{
			list.NoTone:  tone(0x0f172a, 0x64748b),
			list.Neutral: tone(0x3f4d60, 0x64748b),
			list.OK:      tone(0x166534, 0x16a34a),
			list.Info:    tone(0x1d4ed8, 0x3b82f6),
			list.Warn:    tone(0x854d0e, 0xd97706),
			list.Bad:     tone(0xa31818, 0xef4444),
		},
		Violet:   tone(0x7e22ce, 0xa855f7),
		Teal:     tone(0x0f6b64, 0x14b8a6),
		Creating: gui.Hex(0xf59e0b), Starting: gui.Hex(0x9575cd), Healthy: gui.Hex(0x22c55e), Failed: gui.Hex(0xef4444),
		ANSI: hexes(
			0x0f172a, 0xb91c1c, 0x166534, 0x854d0e, 0x1d4ed8, 0x7e22ce, 0x0e6f8a, 0x526074,
			0x64707f, 0xc81e1e, 0x15803d, 0x92580a, 0x2563eb, 0x9333ea, 0x0b7285, 0x334155,
		),
		Series:       series(0x257de0, 0xd95f1a, 0x009a80, 0xb07a00, 0xd9538c, 0x008a17, 0x6a4ce2, 0xdd3d3e),
		TextSelected: gui.Hex(0xbfdbfe), Match: gui.Hex(0xfdeeb0), MatchNow: gui.Hex(0xfcc94f),
	}
)

// ThemeDark and ThemeLight are go-gui's themes in those colours, for its own
// widgets (inputs, toggles, scroll bars, tooltips).
var (
	ThemeDark  = theme("klados-dark", gui.ThemeDark, &Dark, UsualSize)
	ThemeLight = theme("klados-light", gui.ThemeLight, &Light, UsualSize)
)

func theme(name string, base gui.Theme, c *Colors, size int) gui.Theme {
	cfg := base.Cfg
	cfg.Name = name
	cfg.TextStyleDef.Color = c.Fg
	cfg.TextStyleDef.Family, cfg.MonoFontFamily = fonts.Sans, fonts.Mono
	cfg.ColorBackground, cfg.ColorPanel, cfg.ColorInterior = c.Bg, c.Surface, c.Bg
	cfg.ColorHover, cfg.ColorFocus, cfg.ColorActive = c.Hover, c.Hover, c.Hover
	cfg.ColorBorder, cfg.ColorBorderFocus, cfg.ColorSeparator = c.Border, c.Accent, c.Border
	cfg.ColorTextSecondary, cfg.ColorTextLabel, cfg.ColorTextPlaceholder = c.Muted, c.Muted, c.Muted
	cfg.ColorSelect, cfg.ColorAccent = c.Fill, c.Fill
	cfg.ColorAccentHover, cfg.ColorAccentPressed = c.FillHot, c.FillHot
	cfg.ColorTextOnSelect, cfg.ColorTextOnAccent = White, White
	cfg.SizeFocusRing = gui.SomeF(0) // the border says it on every fill (Button.View); a ring inside it would be a second one
	larger := float32(size) / UsualSize
	px := func(l *Length) float32 { return l.Set() * larger }
	pad := func(y, x *Length) gui.Padding { return gui.PadVH(px(y), px(x)) }
	cfg.PaddingField, cfg.PaddingButton = pad(FieldPadY, FieldPadX), pad(ButtonPadY, ButtonPadX)
	cfg.PaddingSmall = pad(TipPadY, TipPadX) // that of a tooltip; a menu has its own, below
	cfg.RadiusSmall = px(TipRadius)
	for _, p := range []*gui.Padding{&cfg.Padding, &cfg.PaddingMedium, &cfg.PaddingLarge} {
		*p = gui.NewPadding(p.Top*larger, p.Right*larger, p.Bottom*larger, p.Left*larger)
	}
	for _, length := range []*float32{
		&cfg.SizeFieldMinWidth, &cfg.Radius, &cfg.RadiusMedium, &cfg.RadiusLarge, &cfg.SpacingTight, &cfg.SpacingSmall, &cfg.SpacingMedium, &cfg.SpacingLarge,
		&cfg.SizeSwitchWidth, &cfg.SizeSwitchHeight, &cfg.SizeRadio, &cfg.SizeScrollbar, &cfg.SizeScrollbarMin, &cfg.SizeProgressBar, &cfg.SizeSlider, &cfg.SizeSliderThumb,
	} {
		*length *= larger
	}
	t := gui.ThemeMaker(cfg)
	if size != UsualSize {
		var err error
		if t, err = t.AdjustFontSize(usualBody*(larger-1), 1, 100); err != nil {
			panic(err) // no text has that size
		}
	}
	return t.With(gui.MenuPatch{
		Padding: gui.PadAll(px(MenuPad)), PaddingMenuItem: pad(MenuItemPadY, MenuItemPadX), SizeBorder: MenuBorder.Border(), Radius: gui.RadiusPx(px(MenuRadius)), RadiusMenuItem: gui.RadiusPx(px(MenuItemRadius)), SpacingItems: gui.NoSpacing,
	})
}

// UsualSize is the text size of the settings (fontSize, in pixels) with which text
// is as large as the widgets say; the web app's text is drawn for it too.
const UsualSize = 16

// sizesOf is before what tells the user's own sizes in the name of a theme.
const sizesOf = ", sizes "

// Theme is one of the two with text for a size of the settings, the user's own colours
// and the sizes that are set. It has another name for each of these, under which is kept
// what was drawn with it.
func Theme(dark bool, size int, own Own) gui.Theme {
	name, base, c := ThemeLight.Name, gui.ThemeLight, &Light
	if dark {
		name, base, c = ThemeDark.Name, gui.ThemeDark, &Dark
	}
	if own != (Own{}) {
		name += fmt.Sprint("-", own)
		c = c.with(own)
	}
	if size != UsualSize {
		name += "-" + strconv.Itoa(size)
	}
	if again, ok := made.LoadOrStore(name, c); ok {
		c = again.(*Colors) // something may be kept under it
	}
	if ownSizes != "" && !usual {
		name += sizesOf + ownSizes // not in made: there are as many as steps of a slider
	}
	return theme(name, base, c, size)
}

// Size is a text size as large as the theme has text.
func Size(px float32) float32 { return px * Scale() }

// Room is a height, or a width, with text in it: larger with larger text, and not
// smaller with smaller.
func Room(px float32) float32 { return max(px, Size(px)) }

// Current are the colours that go with go-gui's theme.
func Current() *Colors {
	name, _, _ := strings.Cut(gui.CurrentTheme().Name, sizesOf)
	if c, ok := made.Load(name); ok {
		return c.(*Colors)
	}
	bg := gui.CurrentTheme().Cfg.ColorBackground
	if int(bg.R)+int(bg.G)+int(bg.B) > 3*128 {
		return &Light
	}
	return &Dark
}

// Snap moves a coordinate to a whole pixel of the screen, where text and lines
// are sharp.
func Snap(dc *gui.DrawContext, v float32) float32 {
	return float32(math.Round(float64(v*dc.Scale))) / dc.Scale
}

// Contrast of two opaque colours, from 1 to 21 (WCAG 2).
func Contrast(a, b gui.Color) float64 {
	luminance := func(c gui.Color) float64 {
		part := func(v uint8) float64 {
			f := float64(v) / 255
			if f <= 0.03928 {
				return f / 12.92
			}
			return math.Pow((f+0.055)/1.055, 2.4)
		}
		return 0.2126*part(c.R) + 0.7152*part(c.G) + 0.0722*part(c.B)
	}
	x, y := luminance(a), luminance(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// Over is the colour of top drawn on bottom, which is opaque.
func Over(top, bottom gui.Color) gui.Color {
	mix := func(t, b uint8) uint8 {
		a := float64(top.A) / 255
		return uint8(math.Round(float64(t)*a + float64(b)*(1-a)))
	}
	return gui.RGB(mix(top.R, bottom.R), mix(top.G, bottom.G), mix(top.B, bottom.B))
}
