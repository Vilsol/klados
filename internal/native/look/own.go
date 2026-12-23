package look

import (
	"sync"

	"github.com/go-gui-org/go-gui/gui"
)

// Own are the colours that the user chose, as "#rrggbb", "" for klados' own.
type Own struct{ Accent, Creating, Starting, Healthy string }

// made has the Colors of every theme that Theme made, by its name.
var made sync.Map

// with has the user's colours in place of klados'. Shades of the accent that text
// is written on or in are made as light or dark as that takes.
func (c Colors) with(own Own) *Colors {
	for to, from := range map[*gui.Color]string{&c.Creating: own.Creating, &c.Starting: own.Starting, &c.Healthy: own.Healthy} {
		if v, ok := gui.ColorFromHexString(from); ok {
			*to = v
		}
	}
	accent, ok := gui.ColorFromHexString(own.Accent)
	if !ok {
		return &c
	}
	away := gui.Hex(0)
	if c.Dark {
		away = White
	}
	c.Accent = shade(accent, away, func(x gui.Color) bool { return Contrast(x, c.Bg) >= 3 && Contrast(x, c.Surface) >= 3 })
	c.Link = shade(accent, away, func(x gui.Color) bool { return Contrast(x, c.Bg) >= 4.5 && Contrast(x, c.Surface) >= 4.5 })
	c.Fill = shade(accent, gui.Hex(0), func(x gui.Color) bool { return Contrast(x, White) >= 4.5 })
	c.FillHot = Over(gui.Hex(0).WithOpacity(0.18), c.Fill)
	c.Selected = shade(Over(accent.WithOpacity(0.35), c.Bg), c.Bg, c.readable)
	c.SelectedIdle = shade(Over(accent.WithOpacity(0.18), c.Bg), c.Bg, c.readable)
	return &c
}

// readable says whether all that is written in a row can be read on under.
func (c Colors) readable(under gui.Color) bool {
	for _, t := range append(c.Tones[:], c.Violet, c.Teal) {
		if Contrast(t.Text, Over(t.Fill, under)) < 4.5 {
			return false
		}
	}
	return Contrast(c.Fg, under) >= 4.5 && Contrast(c.Muted, under) >= 4.5
}

// shade goes from a colour to another one until it will do.
func shade(from, to gui.Color, will func(gui.Color) bool) gui.Color {
	for part := range 50 {
		if x := Over(to.WithOpacity(float32(part)/50), from); will(x) {
			return x
		}
	}
	return to
}
