package terminal

import (
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// Run is a style that applies from byte offset Off of a StyledLine's text
// to the next run's offset (or the end).
type Run struct {
	Off    uint32
	Fg, Bg Color
	Attr   Attr
	Link   uint16
}

func (r Run) pen() Pen { return Pen{Fg: r.Fg, Bg: r.Bg, Attr: r.Attr, Link: r.Link} }

// StyledLine is a compact logical line: its text, one grapheme cluster per
// cell (blank cells as spaces, wide characters once), and style runs. It is
// how scrollback keeps lines (about 1 byte per ASCII cell plus 16 per style
// change, against 16 per cell on screen) and what the log view stores.
type StyledLine struct {
	Text string
	Runs []Run
}

// lineBuilder accumulates cells into a StyledLine.
type lineBuilder struct {
	text  []byte
	runs  []Run
	width int  // display columns
	wide  bool // has a wide character
}

func (b *lineBuilder) reset() {
	b.text, b.runs, b.width, b.wide = b.text[:0], b.runs[:0], 0, false
}

func (b *lineBuilder) style(p Pen) {
	if n := len(b.runs); n > 0 {
		last := &b.runs[n-1]
		if last.Fg == p.Fg && last.Bg == p.Bg && last.Attr == p.Attr && last.Link == p.Link {
			return
		}
		if last.Off == uint32(len(b.text)) {
			last.Fg, last.Bg, last.Attr, last.Link = p.Fg, p.Bg, p.Attr, p.Link
			if n > 1 {
				prev := b.runs[n-2]
				if prev.Fg == p.Fg && prev.Bg == p.Bg && prev.Attr == p.Attr && prev.Link == p.Link {
					b.runs = b.runs[:n-1]
				}
			}
			return
		}
	}
	b.runs = append(b.runs, Run{Off: uint32(len(b.text)), Fg: p.Fg, Bg: p.Bg, Attr: p.Attr, Link: p.Link})
}

// addCells appends a row's cells (wide continuations skipped).
func (b *lineBuilder) addCells(l *Line, n int) {
	for x := 0; x < n && x < len(l.Cells); x++ {
		c := l.Cells[x]
		if c.Attr&AttrWideCont != 0 {
			continue
		}
		b.style(Pen{Fg: c.Fg, Bg: c.Bg, Attr: c.Attr & styleMask, Link: c.Link})
		switch {
		case c.Attr&AttrCluster != 0:
			s, _ := l.Cluster(x)
			b.text = append(b.text, s...)
		case c.R == 0:
			b.text = append(b.text, ' ')
		case c.R < utf8.RuneSelf:
			b.text = append(b.text, byte(c.R))
		default:
			b.text = utf8.AppendRune(b.text, c.R)
		}
		if c.Attr&AttrWide != 0 {
			b.width += 2
			b.wide = true
		} else {
			b.width++
		}
	}
}

// trim drops trailing blank cells (spaces in a run without background or
// visible attributes).
func (b *lineBuilder) trim() {
	for len(b.text) > 0 && b.text[len(b.text)-1] == ' ' {
		r := b.runs[len(b.runs)-1]
		if r.Bg != ColorDefault || r.Attr&(AttrInverse|underlines|AttrStrike|AttrOverline) != 0 || r.Link != 0 {
			break
		}
		b.text = b.text[:len(b.text)-1]
		b.width--
		if uint32(len(b.text)) == r.Off && len(b.runs) > 0 {
			b.runs = b.runs[:len(b.runs)-1]
		}
	}
}

func (b *lineBuilder) line() StyledLine {
	return StyledLine{Text: string(b.text), Runs: append([]Run(nil), b.runs...)}
}

// nextCell returns the grapheme cluster at byte i of s, its width and the
// next offset. ASCII takes a fast path.
func nextCell(s string, i int) (cl string, w int, next int) {
	if c := s[i]; c < utf8.RuneSelf && (i+1 == len(s) || s[i+1] < utf8.RuneSelf) {
		return s[i : i+1], 1, i + 1
	}
	cl, _, _, _ = uniseg.FirstGraphemeClusterInString(s[i:], -1)
	r, size := utf8.DecodeRuneInString(cl)
	if size == len(cl) {
		w = runeWidth(r)
	} else {
		w = clusterWidth(cl)
	}
	if w < 1 {
		w = 1
	}
	if w > 2 {
		w = 2
	}
	return cl, w, i + len(cl)
}

// Cells decodes the line into cells; clusters receives multi-rune clusters
// by cell index (wide characters take two cells, the second a
// continuation). It returns the cells appended to dst.
func (l *StyledLine) Cells(dst []Cell, clusters map[int]string) []Cell {
	s := l.Text
	ri := 0
	var pen Pen
	for i := 0; i < len(s); {
		for ri < len(l.Runs) && int(l.Runs[ri].Off) <= i {
			pen = l.Runs[ri].pen()
			ri++
		}
		cl, w, next := nextCell(s, i)
		r, size := utf8.DecodeRuneInString(cl)
		c := pen.Cell(r)
		if c.R == ' ' {
			c.R = 0
		}
		if size != len(cl) && clusters != nil {
			clusters[len(dst)] = cl
			c.Attr |= AttrCluster
		}
		if w == 2 {
			c.Attr |= AttrWide
			dst = append(dst, c)
			cont := pen.Cell(0)
			cont.Attr |= AttrWideCont
			dst = append(dst, cont)
		} else {
			dst = append(dst, c)
		}
		i = next
	}
	return dst
}
