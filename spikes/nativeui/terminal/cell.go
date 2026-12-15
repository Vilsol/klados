// Package terminal is klados' toolkit-agnostic terminal core: an xterm-
// compatible emulator (screen model, scrollback with reflow, modes, input
// encoding), selection, search and damage tracking. It knows nothing about
// windows or drawing; a widget reads rows under the terminal's lock and
// draws them. The escape sequence parser is package vtparse.
package terminal

import (
	"sync"

	"github.com/rivo/uniseg"
)

// Color is a cell colour: the default, one of the 256 indexed colours, or
// a 24-bit RGB value.
type Color uint32

const (
	ColorDefault Color = 0
	colorIndexed Color = 1 << 24
	colorRGB     Color = 2 << 24
)

// Indexed is palette colour i (0-15 ANSI, 16-231 cube, 232-255 greys).
func Indexed(i uint8) Color { return colorIndexed | Color(i) }

// RGB is a true colour.
func RGB(r, g, b uint8) Color { return colorRGB | Color(r)<<16 | Color(g)<<8 | Color(b) }

// IsDefault reports the default colour.
func (c Color) IsDefault() bool { return c == ColorDefault }

// Index returns the palette index of an indexed colour.
func (c Color) Index() (uint8, bool) { return uint8(c), c&0xff000000 == colorIndexed }

// RGBValue returns the components of a true colour.
func (c Color) RGBValue() (r, g, b uint8, ok bool) {
	return uint8(c >> 16), uint8(c >> 8), uint8(c), c&0xff000000 == colorRGB
}

// Resolve turns a colour into RGB with a palette (defaults to def).
func (c Color) Resolve(p *Palette, def uint32) uint32 {
	switch c & 0xff000000 {
	case colorIndexed:
		return p[uint8(c)]
	case colorRGB:
		return uint32(c & 0xffffff)
	}
	return def
}

// Attr are cell attributes.
type Attr uint16

const (
	AttrBold Attr = 1 << iota
	AttrFaint
	AttrItalic
	AttrUnderline
	AttrDoubleUnderline
	AttrCurlyUnderline
	AttrBlink
	AttrInverse
	AttrHidden
	AttrStrike
	AttrOverline
	// AttrWide marks the first cell of a double-width character; the cell
	// after it carries AttrWideCont and no text.
	AttrWide
	AttrWideCont
	// AttrCluster: the cell's text is a multi-rune grapheme cluster kept in
	// the line's cluster map (Cell.R holds its first rune).
	AttrCluster

	// styleMask are the attributes a pen sets (not layout flags).
	styleMask = AttrBold | AttrFaint | AttrItalic | AttrUnderline | AttrDoubleUnderline | AttrCurlyUnderline |
		AttrBlink | AttrInverse | AttrHidden | AttrStrike | AttrOverline
	underlines = AttrUnderline | AttrDoubleUnderline | AttrCurlyUnderline
)

// Cell is one grid cell: 16 bytes.
type Cell struct {
	R      rune // 0: never written (drawn as a space)
	Fg, Bg Color
	Attr   Attr
	Link   uint16 // OSC 8 hyperlink id, 0 for none
}

// Blank reports a cell that shows nothing: no text, no background, no
// visible attribute. Trailing blanks are trimmed from scrollback and reflow.
func (c Cell) Blank() bool {
	return (c.R == 0 || c.R == ' ') && c.Bg == ColorDefault && c.Attr&(AttrInverse|underlines|AttrStrike|AttrOverline|AttrWideCont) == 0 && c.Link == 0
}

// Width is the number of columns the cell's character covers (0 for the
// continuation half of a wide character).
func (c Cell) Width() int {
	switch {
	case c.Attr&AttrWideCont != 0:
		return 0
	case c.Attr&AttrWide != 0:
		return 2
	}
	return 1
}

// Line is one screen row.
type Line struct {
	Cells []Cell
	// Wrapped: the row's text continues on the next row (a soft wrap made
	// by autowrap), so the two are one logical line for copy, search and
	// reflow.
	Wrapped bool
	// clusters holds multi-rune grapheme clusters by column (rare).
	clusters map[int]string
}

func newLine(cols int, bg Color) *Line {
	l := &Line{Cells: make([]Cell, cols)}
	if bg != ColorDefault {
		for i := range l.Cells {
			l.Cells[i].Bg = bg
		}
	}
	return l
}

// Text returns the text of column x (a space for an empty cell).
func (l *Line) Text(x int) string {
	c := l.Cells[x]
	if c.Attr&AttrCluster != 0 {
		if s, ok := l.clusters[x]; ok {
			return s
		}
	}
	if c.R == 0 {
		return " "
	}
	return string(c.R)
}

// Cluster returns the grapheme cluster at x when the cell has one.
func (l *Line) Cluster(x int) (string, bool) {
	if l.Cells[x].Attr&AttrCluster == 0 {
		return "", false
	}
	s, ok := l.clusters[x]
	return s, ok
}

func (l *Line) setCluster(x int, s string) {
	if l.clusters == nil {
		l.clusters = map[int]string{}
	}
	l.clusters[x] = s
	l.Cells[x].Attr |= AttrCluster
}

func (l *Line) clearCluster(x int) {
	if l.Cells[x].Attr&AttrCluster != 0 {
		delete(l.clusters, x)
		l.Cells[x].Attr &^= AttrCluster
	}
}

// clear blanks columns [a, b) with the erase colour bg.
func (l *Line) clear(a, b int, bg Color) {
	if a < 0 {
		a = 0
	}
	if b > len(l.Cells) {
		b = len(l.Cells)
	}
	if l.clusters != nil {
		for x := a; x < b; x++ {
			delete(l.clusters, x)
		}
	}
	if bg == ColorDefault {
		clear(l.Cells[a:b])
		return
	}
	for x := a; x < b; x++ {
		l.Cells[x] = Cell{Bg: bg}
	}
}

// fixWideAt repairs a wide character that an edit at x cut in half.
func (l *Line) fixWideAt(x int) {
	if x < 0 || x >= len(l.Cells) {
		return
	}
	c := &l.Cells[x]
	if c.Attr&AttrWideCont != 0 && x > 0 {
		l.clearCluster(x - 1)
		l.Cells[x-1].R, l.Cells[x-1].Attr = 0, l.Cells[x-1].Attr&^(AttrWide|AttrCluster)
		c.Attr &^= AttrWideCont
		c.R = 0
	}
	if c.Attr&AttrWide != 0 && x+1 < len(l.Cells) {
		n := &l.Cells[x+1]
		if n.Attr&AttrWideCont != 0 {
			n.Attr &^= AttrWideCont
			n.R = 0
		}
	}
}

// resize pads or truncates to cols.
func (l *Line) resize(cols int) {
	if cols <= len(l.Cells) {
		for x := cols; x < len(l.Cells); x++ {
			if l.clusters != nil {
				delete(l.clusters, x)
			}
		}
		l.Cells = l.Cells[:cols]
		if cols > 0 && l.Cells[cols-1].Attr&AttrWide != 0 {
			l.Cells[cols-1].Attr &^= AttrWide | AttrCluster
			l.Cells[cols-1].R = 0
		}
		return
	}
	if cap(l.Cells) >= cols {
		n := len(l.Cells)
		l.Cells = l.Cells[:cols]
		clear(l.Cells[n:])
		return
	}
	nc := make([]Cell, cols)
	copy(nc, l.Cells)
	l.Cells = nc
}

// runeWidth is the column width of a lone rune: 0 for combining and other
// zero-width characters, 2 for East Asian wide and emoji presentation, 1
// otherwise. The same function decides widths when scrollback is decoded,
// so reflow reproduces what was printed.
func runeWidth(r rune) int {
	if r < 0x300 {
		if r < 0x20 || (r >= 0x7f && r < 0xa0) {
			return 0
		}
		return 1
	}
	if r < 0x10000 {
		bmpOnce.Do(fillBMP)
		return int(bmpWidth[r])
	}
	var b [4]byte
	n := encodeRune(b[:], r)
	return uniseg.StringWidth(string(b[:n]))
}

// bmpWidth holds runeWidth for the Basic Multilingual Plane, computed once
// on first use (about 10 ms) so printing CJK text does not ask uniseg per
// character.
var (
	bmpWidth [0x10000]uint8
	bmpOnce  sync.Once
)

func fillBMP() {
	var b [4]byte
	for r := rune(0x300); r < 0x10000; r++ {
		if r >= 0xD800 && r < 0xE000 {
			continue
		}
		n := encodeRune(b[:], r)
		bmpWidth[r] = uint8(uniseg.StringWidth(string(b[:n])))
	}
}

// clusterWidth is the width of a grapheme cluster as uniseg sees it.
func clusterWidth(s string) int {
	if len(s) == 1 {
		return 1
	}
	_, _, w, _ := uniseg.FirstGraphemeClusterInString(s, -1)
	return w
}

func encodeRune(b []byte, r rune) int {
	switch {
	case r < 0x80:
		b[0] = byte(r)
		return 1
	case r < 0x800:
		b[0] = 0xC0 | byte(r>>6)
		b[1] = 0x80 | byte(r)&0x3F
		return 2
	case r < 0x10000:
		b[0] = 0xE0 | byte(r>>12)
		b[1] = 0x80 | byte(r>>6)&0x3F
		b[2] = 0x80 | byte(r)&0x3F
		return 3
	default:
		b[0] = 0xF0 | byte(r>>18)
		b[1] = 0x80 | byte(r>>12)&0x3F
		b[2] = 0x80 | byte(r>>6)&0x3F
		b[3] = 0x80 | byte(r)&0x3F
		return 4
	}
}
