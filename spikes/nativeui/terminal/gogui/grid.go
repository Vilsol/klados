// Package gogui draws klados' terminal core (package terminal) and log
// view core (package logview) with go-gui. It maps go-gui's events to the
// cores' input encoders and selection, and draws rows of cells on
// DrawCanvases: bands of rows, so damage tracking redraws only the bands
// whose rows changed. It does not import klados.
//
// Every go-gui API used is listed in the README ("go-gui surface").
package gogui

import (
	"math"
	"unicode/utf8"

	glyph "github.com/go-gui-org/go-glyph"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/terminal"
)

// Colors of the widgets, from klados' dark tokens.
type Colors struct {
	Bg, Fg, Cursor, Selection, Match, MatchCurrent, Link, Scrollbar, ScrollThumb, Muted, Surface uint32
	Palette                                                                                        terminal.Palette
}

// DarkColors are the defaults: klados' dark theme (packages/ui theme.css)
// with the terminal core's ANSI palette.
var DarkColors = Colors{
	Bg: 0x0f172a, Fg: 0xe2e8f0, Cursor: 0x3b82f6, Selection: 0x1d4ed8, Match: 0x854d0e, MatchCurrent: 0xca8a04,
	Link: 0x60a5fa, Scrollbar: 0x1e293b, ScrollThumb: 0x475569, Muted: 0x94a3b8, Surface: 0x1e293b,
	Palette: terminal.DefaultPalette,
}

func rgb(c uint32) gui.Color { return gui.RGB(uint8(c>>16), uint8(c>>8), uint8(c)) }

// painter draws rows of cells on a grid: one text call per run of cells
// with one style, single cells for non-ASCII text (font fallback has its
// own advances, so a run would drift off the grid), and rectangles for
// backgrounds, selection, matches, decorations and the cursor. go-gui
// draws a canvas's text after its shapes, which is the order a terminal
// wants anyway.
type painter struct {
	style        gui.TextStyle
	cellW, cellH float32
	ascent       float32 // offset of the text box inside the row
	scale        float32 // device pixels per logical pixel, for snapping
	c            *Colors
	palette      *terminal.Palette
	reverse      bool // DECSCNM

	run []byte
}

func (p *painter) snap(v float32) float32 {
	if p.scale <= 0 {
		return v
	}
	return float32(math.Round(float64(v*p.scale))) / p.scale
}

func (p *painter) colX(c int) float32 { return p.snap(float32(c) * p.cellW) }

// rowDeco is what is drawn over a row besides its cells.
type rowDeco struct {
	selFrom, selTo int // selected columns [from, to); to <= from for none
	matches        []span
	cursor         int // cursor column, -1 for none
	cursorStyle    terminal.CursorStyle
	cursorHollow   bool // unfocused
	hoverLink      uint16
}

type span struct {
	from, to int // columns [from, to)
	current  bool
}

func (p *painter) colors(c terminal.Cell) (fg, bg uint32, defaultBg bool) {
	fg = c.Fg.Resolve(p.palette, p.c.Fg)
	bg = c.Bg.Resolve(p.palette, p.c.Bg)
	defaultBg = c.Bg.IsDefault()
	inv := c.Attr&terminal.AttrInverse != 0
	if p.reverse {
		inv = !inv
	}
	if inv {
		fg, bg = bg, fg
		defaultBg = false
	}
	if c.Attr&terminal.AttrFaint != 0 {
		fg = mix(fg, bg)
	}
	return fg, bg, defaultBg
}

func mix(a, b uint32) uint32 {
	r := (a>>16&0xff + b>>16&0xff) / 2
	g := (a>>8&0xff + b>>8&0xff) / 2
	bl := (a&0xff + b&0xff) / 2
	return r<<16 | g<<8 | bl
}

type runKey struct {
	fg   uint32
	face glyph.Typeface
}

func face(a terminal.Attr) glyph.Typeface {
	switch {
	case a&terminal.AttrBold != 0 && a&terminal.AttrItalic != 0:
		return glyph.TypefaceBoldItalic
	case a&terminal.AttrBold != 0:
		return glyph.TypefaceBold
	case a&terminal.AttrItalic != 0:
		return glyph.TypefaceItalic
	}
	return glyph.TypefaceRegular
}

// drawRow paints one row at y.
func (p *painter) drawRow(dc *gui.DrawContext, y float32, rv *terminal.RowView, d rowDeco) {
	cells := rv.Cells
	h := p.snap(y+p.cellH) - p.snap(y)
	y = p.snap(y)
	n := len(cells)

	// Backgrounds: runs of one non-default colour.
	for x := 0; x < n; {
		_, bg, def := p.colors(cells[x])
		e := x + 1
		for e < n {
			_, bg2, def2 := p.colors(cells[e])
			if bg2 != bg || def2 != def {
				break
			}
			e++
		}
		if !def {
			x0 := p.colX(x)
			dc.FilledRect(x0, y, p.colX(e)-x0, h, rgb(bg))
		}
		x = e
	}
	// Search matches, then the selection.
	for _, m := range d.matches {
		col := p.c.Match
		if m.current {
			col = p.c.MatchCurrent
		}
		x0 := p.colX(m.from)
		dc.FilledRect(x0, y, p.colX(m.to)-x0, h, rgb(col))
	}
	if d.selTo > d.selFrom {
		x0 := p.colX(d.selFrom)
		dc.FilledRect(x0, y, p.colX(d.selTo)-x0, h, rgb(p.c.Selection))
	}
	// The cursor's block goes behind the text; its cell's text is then
	// drawn in the background colour.
	cursorText := -1
	if d.cursor >= 0 && d.cursor < n {
		x0 := p.colX(d.cursor)
		w := p.colX(d.cursor+max(1, cells[d.cursor].Width())) - x0
		cc := rgb(p.c.Cursor)
		switch {
		case d.cursorHollow:
			dc.Rect(x0+0.5, y+0.5, w-1, h-1, cc, 1)
		case d.cursorStyle == terminal.CursorBar:
			dc.FilledRect(x0, y, max(1, p.snap(p.cellW/8)), h, cc)
		case d.cursorStyle == terminal.CursorUnderline:
			dc.FilledRect(x0, y+h-2, w, 2, cc)
		default:
			dc.FilledRect(x0, y, w, h, cc)
			cursorText = d.cursor
		}
	}

	// Text.
	ty := y + p.ascent
	var key runKey
	start := -1
	flush := func(end int) {
		if start < 0 {
			return
		}
		b := p.run
		for len(b) > 0 && b[len(b)-1] == ' ' {
			b = b[:len(b)-1]
		}
		if len(b) > 0 {
			st := p.style
			st.Color = rgb(key.fg)
			st.Typeface = key.face
			dc.Text(p.colX(start), ty, string(b), st)
		}
		p.run = p.run[:0]
		start = -1
	}
	for x := 0; x < n; x++ {
		c := cells[x]
		if c.Attr&terminal.AttrWideCont != 0 {
			flush(x)
			continue
		}
		fg, bg, _ := p.colors(c)
		if x == cursorText {
			fg = bg
			if c.Attr&terminal.AttrInverse == 0 && !p.reverse {
				fg = p.c.Bg
			}
		}
		if c.Link != 0 && c.Link == d.hoverLink {
			fg = p.c.Link
		}
		hidden := c.Attr&terminal.AttrHidden != 0
		r := c.R
		if r == 0 {
			r = ' '
		}
		// Decorations.
		if c.Attr&(terminal.AttrUnderline|terminal.AttrDoubleUnderline|terminal.AttrCurlyUnderline|terminal.AttrStrike|terminal.AttrOverline) != 0 ||
			(c.Link != 0 && c.Link == d.hoverLink) {
			p.decorate(dc, x, c, y, h, fg, d.hoverLink)
		}
		if hidden || (r == ' ' && c.Attr&terminal.AttrCluster == 0) {
			if start >= 0 && key.fg == fg {
				p.run = append(p.run, ' ')
			} else {
				flush(x)
			}
			continue
		}
		if r >= utf8.RuneSelf || c.Attr&(terminal.AttrWide|terminal.AttrCluster) != 0 {
			flush(x)
			p.cell(dc, x, ty, c, rv.Text(x), fg)
			continue
		}
		k := runKey{fg, face(c.Attr)}
		if start < 0 || k != key {
			flush(x)
			start, key = x, k
		}
		p.run = append(p.run, byte(r))
	}
	flush(n)
}

// cell draws one non-ASCII cell pinned to its column; a wide one is boxed
// into two cells (go-glyph scales colour emoji and sizes CJK fallback
// faces to the box).
func (p *painter) cell(dc *gui.DrawContext, x int, ty float32, c terminal.Cell, text string, fg uint32) {
	st := p.style
	st.Color = rgb(fg)
	st.Typeface = face(c.Attr)
	w := c.Width()
	x0 := p.colX(x)
	st.EmojiBoxWidth = p.colX(x+w) - x0
	if w >= 2 {
		st.CellWidth = p.cellW
	}
	dc.Text(x0, ty, text, st)
}

func (p *painter) decorate(dc *gui.DrawContext, x int, c terminal.Cell, y, h float32, fg uint32, hover uint16) {
	x0 := p.colX(x)
	w := p.colX(x+max(1, c.Width())) - x0
	col := rgb(fg)
	base := y + h - 2
	switch {
	case c.Attr&terminal.AttrDoubleUnderline != 0:
		dc.FilledRect(x0, base-2, w, 1, col)
		dc.FilledRect(x0, base, w, 1, col)
	case c.Attr&terminal.AttrCurlyUnderline != 0:
		for i := float32(0); i < w; i += 2 {
			off := float32(0)
			if int(i/2)%2 == 1 {
				off = -1
			}
			dc.FilledRect(x0+i, base+off, 2, 1, col)
		}
	case c.Attr&terminal.AttrUnderline != 0 || (c.Link != 0 && c.Link == hover):
		dc.FilledRect(x0, base, w, 1, col)
	}
	if c.Attr&terminal.AttrStrike != 0 {
		dc.FilledRect(x0, y+h/2, w, 1, col)
	}
	if c.Attr&terminal.AttrOverline != 0 {
		dc.FilledRect(x0, y, w, 1, col)
	}
}
