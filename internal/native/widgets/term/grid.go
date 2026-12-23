// Package term is the terminal widget over internal/ui/term, and the Painter of
// rows of cells that the log view shares with it. Keys are those of xterm.js in
// the web app (input.go).
//
// Rows are drawn in bands, a canvas each, so that a line of output draws one or
// two of them again.
package term

import (
	"math"
	"unicode/utf8"

	glyph "github.com/go-gui-org/go-glyph"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/term"
)

// Painter draws rows of cells on a grid: one text call per run of cells with
// one style, single cells for what is not ASCII (a fallback font has its own
// advances, so a run would drift off the grid), and rectangles for backgrounds,
// selection, matches, decorations and the cursor. A canvas draws its text after
// its shapes, which is the order wanted here.
type Painter struct {
	// CellW and CellH are the size of a cell.
	CellW, CellH float32
	// Reverse swaps the colours of text and background (DECSCNM).
	Reverse bool

	c       *look.Colors
	fg, bg  uint32
	palette *core.Palette
	style   gui.TextStyle
	ascent  float32 // offset of the text box inside the row
	scale   float32 // device pixels per logical pixel, for snapping
	theme   string
	size    float32

	left float32 // where column 0 is
	run  []byte
}

// Setup makes the Painter fit the window, the theme with its text size, and the
// size of the font, and is true if anything of it is not as it was.
func (p *Painter) Setup(w *gui.Window, size float32) bool {
	theme, tm := gui.CurrentTheme(), w.TextMeasurer()
	size = look.Size(size)
	key, scale := theme.Name, max(w.BackingScale, 1)
	if tm != nil {
		key += "+"
	}
	if key == p.theme && scale == p.scale && size == p.size {
		return false
	}
	p.theme, p.scale, p.size = key, scale, size
	p.c = look.Current()
	p.fg, p.bg = hex(p.c.Fg), hex(p.c.Bg)
	palette := Palette(p.c)
	p.palette = &palette
	p.style = gui.TextStyle{Family: theme.TextStyleCodeSmall.Family, Size: size, Color: p.c.Fg}
	if tm == nil {
		p.CellW, p.CellH, p.ascent = size*0.6, float32(math.Ceil(float64(size*1.4))), size*0.1
		return true
	}
	height := tm.FontHeight(p.style)
	// At least 1: nothing has a size where no font is found.
	p.CellW = max(tm.TextWidth("MMMMMMMMMM", p.style)/10, 1)
	p.CellH = max(float32(math.Ceil(float64(height*1.15))), 1)
	p.ascent = (p.CellH - height) / 2
	return true
}

// Palette has the colours by number of a theme.
func Palette(c *look.Colors) core.Palette {
	var ansi [16]uint32
	for i, color := range c.ANSI {
		ansi[i] = hex(color)
	}
	return core.NewPalette(ansi)
}

func hex(c gui.Color) uint32 { return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B) }

func rgb(c uint32) gui.Color { return gui.RGB(uint8(c>>16), uint8(c>>8), uint8(c)) }

func (p *Painter) snap(v float32) float32 {
	if p.scale <= 0 {
		return v
	}
	return float32(math.Round(float64(v*p.scale))) / p.scale
}

func (p *Painter) colX(c int) float32 { return p.snap(p.left + float32(c)*p.CellW) }

// Deco is what is drawn over a row besides its cells.
type Deco struct {
	SelFrom, SelTo int // selected columns [from, to); to <= from for none
	Matches        []Span
	Cursor         int // its column, -1 for none
	CursorStyle    core.CursorStyle
	Hollow         bool // the cursor, without the keyboard
	HoverLink      uint16
}

// Span is a match in columns [From, To).
type Span struct {
	From, To int
	Now      bool // the one that the search is at
}

func (p *Painter) colors(c core.Cell) (fg, bg uint32, defaultBg bool) {
	fg = c.Fg.Resolve(p.palette, p.fg)
	bg = c.Bg.Resolve(p.palette, p.bg)
	defaultBg = c.Bg.IsDefault()
	inv := c.Attr&core.AttrInverse != 0
	if p.Reverse {
		inv = !inv
	}
	if inv {
		fg, bg = bg, fg
		defaultBg = false
	}
	if c.Attr&core.AttrFaint != 0 {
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

func face(a core.Attr) glyph.Typeface {
	switch {
	case a&core.AttrBold != 0 && a&core.AttrItalic != 0:
		return glyph.TypefaceBoldItalic
	case a&core.AttrBold != 0:
		return glyph.TypefaceBold
	case a&core.AttrItalic != 0:
		return glyph.TypefaceItalic
	}
	return glyph.TypefaceRegular
}

// RowAt is Row with its first column at x.
func (p *Painter) RowAt(dc *gui.DrawContext, x, y float32, rv *core.RowView, d Deco) {
	p.left = x
	p.Row(dc, y, rv, d)
	p.left = 0
}

// Row draws a row at y.
func (p *Painter) Row(dc *gui.DrawContext, y float32, rv *core.RowView, d Deco) {
	cells := rv.Cells
	h := p.snap(y+p.CellH) - p.snap(y)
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
	for _, m := range d.Matches {
		col := p.c.Match
		if m.Now {
			col = p.c.MatchNow
		}
		x0 := p.colX(m.From)
		dc.FilledRect(x0, y, p.colX(m.To)-x0, h, col)
	}
	if d.SelTo > d.SelFrom {
		x0 := p.colX(d.SelFrom)
		dc.FilledRect(x0, y, p.colX(d.SelTo)-x0, h, p.c.TextSelected)
	}
	// The cursor's block goes behind the text; its cell's text is then
	// drawn in the background colour.
	cursorText := -1
	if d.Cursor >= 0 && d.Cursor < n {
		x0 := p.colX(d.Cursor)
		w := p.colX(d.Cursor+max(1, cells[d.Cursor].Width())) - x0
		cc := p.c.Accent
		switch {
		case d.Hollow:
			dc.Rect(x0+0.5, y+0.5, w-1, h-1, cc, 1)
		case d.CursorStyle == core.CursorBar:
			dc.FilledRect(x0, y, max(1, p.snap(p.CellW/8)), h, cc)
		case d.CursorStyle == core.CursorUnderline:
			dc.FilledRect(x0, y+h-2, w, 2, cc)
		default:
			dc.FilledRect(x0, y, w, h, cc)
			cursorText = d.Cursor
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
		if c.Attr&core.AttrWideCont != 0 {
			flush(x)
			continue
		}
		fg, bg, _ := p.colors(c)
		if x == cursorText {
			fg = bg
			if c.Attr&core.AttrInverse == 0 && !p.Reverse {
				fg = p.bg
			}
		}
		if c.Link != 0 && c.Link == d.HoverLink {
			fg = hex(p.c.Link)
		}
		hidden := c.Attr&core.AttrHidden != 0
		r := c.R
		if r == 0 {
			r = ' '
		}
		// Decorations.
		if c.Attr&(core.AttrUnderline|core.AttrDoubleUnderline|core.AttrCurlyUnderline|core.AttrStrike|core.AttrOverline) != 0 ||
			(c.Link != 0 && c.Link == d.HoverLink) {
			p.decorate(dc, x, c, y, h, fg, d.HoverLink)
		}
		if hidden || (r == ' ' && c.Attr&core.AttrCluster == 0) {
			if start >= 0 && key.fg == fg {
				p.run = append(p.run, ' ')
			} else {
				flush(x)
			}
			continue
		}
		if r >= utf8.RuneSelf || c.Attr&(core.AttrWide|core.AttrCluster) != 0 {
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
func (p *Painter) cell(dc *gui.DrawContext, x int, ty float32, c core.Cell, text string, fg uint32) {
	st := p.style
	st.Color = rgb(fg)
	st.Typeface = face(c.Attr)
	w := c.Width()
	x0 := p.colX(x)
	st.EmojiBoxWidth = p.colX(x+w) - x0
	if w >= 2 {
		st.CellWidth = p.CellW
	}
	dc.Text(x0, ty, text, st)
}

func (p *Painter) decorate(dc *gui.DrawContext, x int, c core.Cell, y, h float32, fg uint32, hover uint16) {
	x0 := p.colX(x)
	w := p.colX(x+max(1, c.Width())) - x0
	col := rgb(fg)
	base := y + h - 2
	switch {
	case c.Attr&core.AttrDoubleUnderline != 0:
		dc.FilledRect(x0, base-2, w, 1, col)
		dc.FilledRect(x0, base, w, 1, col)
	case c.Attr&core.AttrCurlyUnderline != 0:
		for i := float32(0); i < w; i += 2 {
			off := float32(0)
			if int(i/2)%2 == 1 {
				off = -1
			}
			dc.FilledRect(x0+i, base+off, 2, 1, col)
		}
	case c.Attr&core.AttrUnderline != 0 || (c.Link != 0 && c.Link == hover):
		dc.FilledRect(x0, base, w, 1, col)
	}
	if c.Attr&core.AttrStrike != 0 {
		dc.FilledRect(x0, y+h/2, w, 1, col)
	}
	if c.Attr&core.AttrOverline != 0 {
		dc.FilledRect(x0, y, w, 1, col)
	}
}
