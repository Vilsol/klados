package term

import "github.com/Vilsol/klados/internal/ui/term/vtparse"

// Pen is the current graphic rendition: what SGR sets and printed cells
// take. The log view uses it too, to turn ANSI colours into style runs.
type Pen struct {
	Fg, Bg Color
	Attr   Attr
	Link   uint16
}

// Cell returns a cell of rune r in the pen's style.
func (p Pen) Cell(r rune) Cell { return Cell{R: r, Fg: p.Fg, Bg: p.Bg, Attr: p.Attr, Link: p.Link} }

// ApplySGR applies a Select Graphic Rendition sequence's parameters.
// Unknown parameters are ignored; malformed colour groups end the sequence.
func (p *Pen) ApplySGR(ps *vtparse.Params) {
	n := ps.Len()
	if n == 0 {
		p.resetStyle()
		return
	}
	for i := 0; i < n; i++ {
		v := ps.At(i, 0)
		end := ps.GroupEnd(i)
		switch {
		case v == 0:
			p.resetStyle()
		case v == 1:
			p.Attr |= AttrBold
		case v == 2:
			p.Attr |= AttrFaint
		case v == 3:
			p.Attr |= AttrItalic
		case v == 4:
			p.Attr &^= underlines
			style := 1
			if end > i+1 {
				style = ps.At(i+1, 1)
			}
			switch style {
			case 0:
			case 2:
				p.Attr |= AttrDoubleUnderline
			case 3:
				p.Attr |= AttrCurlyUnderline
			default:
				p.Attr |= AttrUnderline
			}
		case v == 5 || v == 6:
			p.Attr |= AttrBlink
		case v == 7:
			p.Attr |= AttrInverse
		case v == 8:
			p.Attr |= AttrHidden
		case v == 9:
			p.Attr |= AttrStrike
		case v == 21:
			p.Attr = p.Attr&^underlines | AttrDoubleUnderline
		case v == 22:
			p.Attr &^= AttrBold | AttrFaint
		case v == 23:
			p.Attr &^= AttrItalic
		case v == 24:
			p.Attr &^= underlines
		case v == 25:
			p.Attr &^= AttrBlink
		case v == 27:
			p.Attr &^= AttrInverse
		case v == 28:
			p.Attr &^= AttrHidden
		case v == 29:
			p.Attr &^= AttrStrike
		case v >= 30 && v <= 37:
			p.Fg = Indexed(uint8(v - 30))
		case v == 38 || v == 48 || v == 58:
			c, next, ok := extColor(ps, i, end)
			if !ok {
				return
			}
			switch v {
			case 38:
				p.Fg = c
			case 48:
				p.Bg = c
			}
			// 58 (underline colour) is parsed and not kept.
			i = next - 1
			continue
		case v == 39:
			p.Fg = ColorDefault
		case v >= 40 && v <= 47:
			p.Bg = Indexed(uint8(v - 40))
		case v == 49:
			p.Bg = ColorDefault
		case v == 53:
			p.Attr |= AttrOverline
		case v == 55:
			p.Attr &^= AttrOverline
		case v >= 90 && v <= 97:
			p.Fg = Indexed(uint8(v - 90 + 8))
		case v >= 100 && v <= 107:
			p.Bg = Indexed(uint8(v - 100 + 8))
		}
		// Skip the rest of a colon group this case did not consume.
		i = end - 1
	}
}

// extColor reads an extended colour starting at i (38, 48 or 58): either
// colon form (38:5:n, 38:2::r:g:b, 38:2:r:g:b) inside one group, or the
// legacy semicolon form (38;5;n, 38;2;r;g;b). It returns the index after
// what it consumed.
func extColor(ps *vtparse.Params, i, end int) (Color, int, bool) {
	if end > i+1 {
		// Colon form: everything is in the group.
		kind := ps.At(i+1, -1)
		switch kind {
		case 5:
			if end-i < 3 {
				return 0, end, false
			}
			return Indexed(uint8(ps.At(i+2, 0))), end, true
		case 2:
			// 38:2:cs:r:g:b (with colour space id) or 38:2:r:g:b.
			vals := end - (i + 2)
			j := i + 2
			if vals >= 4 {
				j++ // skip the colour space id
			}
			if end-j < 3 {
				return 0, end, false
			}
			return RGB(uint8(ps.At(j, 0)), uint8(ps.At(j+1, 0)), uint8(ps.At(j+2, 0))), end, true
		}
		return 0, end, false
	}
	n := ps.Len()
	if i+1 >= n {
		return 0, n, false
	}
	switch ps.At(i+1, -1) {
	case 5:
		if i+2 >= n {
			return 0, n, false
		}
		return Indexed(uint8(ps.At(i+2, 0))), i + 3, true
	case 2:
		if i+4 >= n {
			return 0, n, false
		}
		return RGB(uint8(ps.At(i+2, 0)), uint8(ps.At(i+3, 0)), uint8(ps.At(i+4, 0))), i + 5, true
	}
	return 0, n, false
}

func (p *Pen) resetStyle() {
	p.Fg, p.Bg, p.Attr = ColorDefault, ColorDefault, 0
}

// Palette is the 256-colour palette as 0xRRGGBB.
type Palette [256]uint32

// DefaultPalette has klados' dark theme's colours.
var DefaultPalette = NewPalette([16]uint32{
	0x1e293b, 0xef4444, 0x22c55e, 0xeab308, 0x3b82f6, 0xa855f7, 0x06b6d4, 0xcbd5e1,
	0x475569, 0xf87171, 0x4ade80, 0xfacc15, 0x60a5fa, 0xc084fc, 0x22d3ee, 0xf8fafc,
})

// NewPalette is xterm's palette with these for its first 16 colours.
func NewPalette(ansi [16]uint32) Palette {
	var p Palette
	copy(p[:], ansi[:])
	steps := [6]uint32{0, 95, 135, 175, 215, 255}
	for i := range 216 {
		p[16+i] = steps[i/36]<<16 | steps[i/6%6]<<8 | steps[i%6]
	}
	for i := range 24 {
		v := uint32(8 + i*10)
		p[232+i] = v<<16 | v<<8 | v
	}
	return p
}
