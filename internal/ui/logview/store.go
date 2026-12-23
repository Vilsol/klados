// Package logview is the log viewer without its drawing: a store of a million
// lines and more with ANSI colours turned into style runs, and a view of it
// that follows its end, wraps, filters, searches and selects. A widget draws
// its rows with the terminal's painter of cells.
//
// All of it belongs to one goroutine, the UI's. Filters and searches scan on a
// goroutine of their own, over a snapshot: text, once stored, never moves.
package logview

import (
	"slices"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/Vilsol/klados/internal/ui/term"
	"github.com/Vilsol/klados/internal/ui/term/vtparse"
)

const (
	chunkSize = 1 << 20
	// kept is the part of the limits that stays when the oldest lines go, so
	// that they do not go one by one.
	kept = 0.9
)

// Limits of a Store: over one of them, the oldest lines go.
type Limits struct {
	Lines int
	// Bytes of memory, about.
	Bytes int
}

// DefaultLimits are those of a log in the client.
var DefaultLimits = Limits{Lines: 500_000, Bytes: 128 << 20}

// Line is a line as it comes.
type Line struct {
	// From is whose line it is, of those that View.Origin names, 0 for nobody's.
	From int
	Time time.Time // zero for none
	Text []byte
	// Note is a remark of klados' own.
	Note bool
}

// rec is one stored line, beside its text.
type rec struct {
	chunk uint32
	off   uint32
	n     uint32
	runs  int32 // index into the chunk's, -1 for an unstyled line
	ts    int64 // Unix nanoseconds, 0 for none
	from  uint32
	flags uint8
}

const (
	nonASCII = 1 << iota
	note
)

type chunk struct {
	text  []byte
	runs  [][]term.Run
	lines int // how many are kept
	size  int // of the runs
}

// Store keeps lines. Each has a number for life: the first one stored is 0, and
// those put before it count down.
type Store struct {
	limits Limits
	chunks []*chunk // nil once none of its lines is kept
	lines  []rec
	base   int64 // number of lines[0]
	bytes  int
	gone   int  // lines dropped
	older  int  // how often lines were put before the first
	shared bool // a snapshot has lines too

	p    vtparse.Parser
	sink styleSink
}

// NewStore is an empty store.
func NewStore(limits Limits) *Store {
	s := &Store{limits: limits}
	s.p.H = &s.sink
	return s
}

// Append adds a line at the end.
func (s *Store) Append(l Line) {
	s.lines = append(s.lines, s.put(l))
	if len(s.lines) > s.limits.Lines || s.bytes > s.limits.Bytes {
		s.drop()
	}
}

// Prepend puts lines before the first one, the newest ones of them as far as
// there is room, and returns how many that were.
func (s *Store) Prepend(lines []Line) int {
	older := make([]rec, len(lines))
	from := len(lines)
	for from > 0 && len(s.lines)+len(lines)-from < s.limits.Lines && s.bytes < s.limits.Bytes {
		from--
		older[from] = s.put(lines[from])
	}
	s.lines = append(older[from:], s.lines...)
	s.base -= int64(len(lines) - from)
	s.older++
	return len(lines) - from
}

// Merge puts lines, which are in the order of their times, among those that are
// there by time, each behind the last one of its own; one without a time goes
// with the one before. It returns how many of them had room. The lines from
// number at on have other numbers then, that of line at+i is to[i].
func (s *Store) Merge(lines []Line) (room int, at int64, to []int64) {
	first := slices.IndexFunc(s.lines, func(r rec) bool { return r.ts != 0 })
	if first >= 0 {
		older := 0
		for older < len(lines) && (lines[older].Time.IsZero() || lines[older].Time.UnixNano() < s.lines[first].ts) {
			older++
		}
		// What was written before lines that were dropped would stand alone.
		if older > 0 && s.gone == 0 {
			room = s.Prepend(lines[:older])
		}
		lines = lines[older:]
	}
	_, at = s.Range()
	if len(lines) == 0 {
		return room, at, nil
	}
	room += len(lines)
	i := len(s.lines)
	if start := lines[0].Time; !start.IsZero() {
		for j := i - 1; j >= 0; j-- {
			if ts := s.lines[j].ts; ts > start.UnixNano() {
				i = j
			} else if ts != 0 {
				break
			}
		}
	}
	tail := slices.Clone(s.lines[i:])
	if len(tail) > 0 && s.shared {
		s.lines, s.shared = slices.Clone(s.lines), false
	}
	s.lines = s.lines[:i]
	at = s.base + int64(i)
	for _, l := range lines {
		for !l.Time.IsZero() && len(to) < len(tail) && tail[len(to)].ts <= l.Time.UnixNano() {
			to = append(to, s.base+int64(len(s.lines)))
			s.lines = append(s.lines, tail[len(to)-1])
		}
		s.lines = append(s.lines, s.put(l))
	}
	for _, r := range tail[len(to):] {
		to = append(to, s.base+int64(len(s.lines)))
		s.lines = append(s.lines, r)
	}
	if len(s.lines) > s.limits.Lines || s.bytes > s.limits.Bytes {
		s.drop()
	}
	return room, at, to
}

// Full: there is no room for older lines.
func (s *Store) Full() bool {
	return s.gone > 0 || len(s.lines) >= s.limits.Lines || s.bytes >= s.limits.Bytes
}

// Dropped is how many lines went because of the limits.
func (s *Store) Dropped() int { return s.gone }

// Bytes is the memory the lines take, about.
func (s *Store) Bytes() int { return s.bytes }

// put stores the text of a line.
func (s *Store) put(l Line) rec {
	r := rec{runs: -1, from: uint32(l.From)}
	if !l.Time.IsZero() {
		r.ts = l.Time.UnixNano()
	}
	if l.Note {
		r.flags |= note
	}
	line := l.Text
	if n := len(line); n > 0 && line[n-1] == '\r' {
		line = line[:n-1]
	}
	var runs []term.Run
	for _, c := range line {
		if c < 0x20 {
			// ANSI sequences, tabs or other control characters.
			s.sink.reset()
			s.p.Reset()
			s.p.Feed(line)
			if line = s.sink.text; len(s.sink.runs) > 1 || (len(s.sink.runs) == 1 && s.sink.runs[0] != (term.Run{})) {
				runs = append(runs, s.sink.runs...)
			}
			break
		}
	}
	for _, c := range line {
		if c >= utf8.RuneSelf {
			r.flags |= nonASCII
			break
		}
	}
	// A line longer than a chunk has one of its own.
	if n := len(s.chunks); n == 0 || len(s.chunks[n-1].text)+len(line) > chunkSize {
		s.chunks = append(s.chunks, &chunk{text: make([]byte, 0, max(chunkSize, len(line)))})
		s.bytes += max(chunkSize, len(line))
	}
	c := s.chunks[len(s.chunks)-1]
	r.chunk, r.off, r.n = uint32(len(s.chunks)-1), uint32(len(c.text)), uint32(len(line))
	c.text = append(c.text, line...)
	c.lines++
	size := int(unsafe.Sizeof(r))
	if runs != nil {
		r.runs = int32(len(c.runs))
		c.runs = append(c.runs, runs)
		own := int(unsafe.Sizeof(runs)) + cap(runs)*int(unsafe.Sizeof(term.Run{}))
		c.size += own
		size += own
	}
	s.bytes += size
	return r
}

// drop lets the oldest lines go, until there is some room again.
func (s *Store) drop() {
	n := 0
	for n < len(s.lines)-1 && (float64(len(s.lines)-n) > kept*float64(s.limits.Lines) || float64(s.bytes) > kept*float64(s.limits.Bytes)) {
		at := s.lines[n].chunk
		c := s.chunks[at]
		s.bytes -= int(unsafe.Sizeof(rec{}))
		if c.lines--; c.lines == 0 && int(at) < len(s.chunks)-1 {
			s.bytes -= cap(c.text) + c.size
			s.chunks[at] = nil
		}
		n++
	}
	s.lines = s.lines[n:] // append copies what is left once there is no room
	s.base += int64(n)
	s.gone += n
}

// Clear forgets all lines, and that there were any.
func (s *Store) Clear() {
	s.base += int64(len(s.lines)) // no number is used twice
	s.chunks, s.lines, s.bytes, s.gone, s.shared = nil, nil, 0, 0, false
}

// Len is the number of lines kept.
func (s *Store) Len() int { return len(s.lines) }

// Range returns the numbers of the first and one past the last kept line.
func (s *Store) Range() (first, end int64) { return s.base, s.base + int64(len(s.lines)) }

// Stored is one line as it is kept.
type Stored struct {
	Text  string
	Runs  []term.Run
	Time  time.Time // zero for none
	From  int
	ASCII bool
	Note  bool
}

// Line returns line n, false if it is not kept.
func (s *Store) Line(n int64) (Stored, bool) {
	i := n - s.base
	if i < 0 || i >= int64(len(s.lines)) {
		return Stored{}, false
	}
	r := s.lines[i]
	c := s.chunks[r.chunk]
	l := Stored{Text: textOf(c.text, r), From: int(r.from), ASCII: r.flags&nonASCII == 0, Note: r.flags&note != 0}
	if r.runs >= 0 {
		l.Runs = c.runs[r.runs]
	}
	if r.ts != 0 {
		l.Time = time.Unix(0, r.ts).UTC()
	}
	return l, true
}

// textOf is the text of a line in the text of its chunk, not copied: neither
// ever changes.
func textOf(text []byte, r rec) string {
	b := text[r.off : r.off+r.n]
	return unsafe.String(unsafe.SliceData(b), len(b))
}

// snapshot is the store as it was, for another goroutine.
type snapshot struct {
	base  int64
	lines []rec
	texts [][]byte
}

func (s *Store) snapshot() snapshot {
	texts := make([][]byte, len(s.chunks))
	for i, c := range s.chunks {
		if c != nil {
			texts[i] = c.text
		}
	}
	s.shared = true
	return snapshot{base: s.base, lines: s.lines, texts: texts}
}

func (sn *snapshot) text(i int) string { return textOf(sn.texts[sn.lines[i].chunk], sn.lines[i]) }

// styleSink turns a line into plain text and style runs: SGR sets the pen, tabs
// go to the next multiple of 8, and all else that is not text is dropped, for a
// log is no terminal.
type styleSink struct {
	text []byte
	runs []term.Run
	pen  term.Pen
	col  int
}

func (k *styleSink) reset() {
	k.text, k.runs, k.pen, k.col = k.text[:0], k.runs[:0], term.Pen{}, 0
}

func (k *styleSink) mark() {
	if n := len(k.runs); n > 0 {
		last := &k.runs[n-1]
		if last.Fg == k.pen.Fg && last.Bg == k.pen.Bg && last.Attr == k.pen.Attr {
			return
		}
		if int(last.Off) == len(k.text) {
			last.Fg, last.Bg, last.Attr = k.pen.Fg, k.pen.Bg, k.pen.Attr
			return
		}
	}
	k.runs = append(k.runs, term.Run{Off: uint32(len(k.text)), Fg: k.pen.Fg, Bg: k.pen.Bg, Attr: k.pen.Attr})
}

func (k *styleSink) PrintASCII(b []byte) {
	k.mark()
	k.text = append(k.text, b...)
	k.col += len(b)
}

func (k *styleSink) Print(r rune) {
	k.mark()
	k.text = utf8.AppendRune(k.text, r)
	k.col++
}

func (k *styleSink) Execute(b byte) {
	if b == '\t' {
		k.mark()
		n := 8 - k.col%8
		for range n {
			k.text = append(k.text, ' ')
		}
		k.col += n
	}
}

func (k *styleSink) CSI(p *vtparse.Params, inter []byte, final byte) {
	if final == 'm' && p.Marker == 0 && len(inter) == 0 {
		k.pen.ApplySGR(p)
	}
}

func (k *styleSink) ESC([]byte, byte)                          {}
func (k *styleSink) OSC([]byte)                                {}
func (k *styleSink) DCS(*vtparse.Params, []byte, byte, []byte) {}
