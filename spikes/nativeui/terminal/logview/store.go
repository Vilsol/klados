// Package logview is the toolkit-agnostic core of the native log viewer,
// the counterpart of today's logs panel: an append-only store for very
// large logs (a million lines and more) with ANSI colours turned into
// style runs at ingest, Kubernetes timestamps split off, a filter and a
// search that run on goroutines over immutable prefixes of the store, and
// a view model for follow mode, wrapping and selection. A widget draws
// its rows with the terminal's cell painter.
package logview

import (
	"bytes"
	"sync"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/Vilsol/klados/spikes/nativeui/terminal"
	"github.com/Vilsol/klados/spikes/nativeui/terminal/vtparse"
)

const chunkSize = 1 << 20

// rec is one stored line: 24 bytes plus its text.
type rec struct {
	chunk uint32
	off   uint32
	n     uint32 // text length; the top bit marks non-ASCII text
	runs  int32  // index into Store.runs, -1 for an unstyled line
	ts    int64  // Unix nanoseconds of the line's timestamp, 0 for none
}

const nonASCII = 1 << 31

// Store keeps lines. Append runs on the stream's goroutine, everything
// else on the UI's; a mutex guards them, and text, once written, never
// moves, so readers hold it only to copy a slice header.
type Store struct {
	mu       sync.Mutex
	chunks   [][]byte
	lines    []rec
	runs     [][]terminal.Run
	base     int64 // absolute number of lines[0]
	maxLines int
	partial  []byte
	scratch  []byte
	stamps   bool // lines start with an RFC 3339 timestamp (kubectl logs --timestamps)
	version  uint64
	bytes    int64

	// ANSI parsing state for styled lines
	p    vtparse.Parser
	sink styleSink
}

// NewStore keeps at most maxLines lines (older ones are dropped; 0 means
// 2,000,000). With timestamps, a leading RFC 3339 timestamp is split off
// each line so it can be shown, hidden or formatted without the text.
func NewStore(maxLines int, timestamps bool) *Store {
	if maxLines <= 0 {
		maxLines = 2_000_000
	}
	s := &Store{maxLines: maxLines, stamps: timestamps}
	s.p.H = &s.sink
	return s
}

// Append adds bytes of log output; a line is stored when its newline
// arrives (Flush stores a last line without one).
func (s *Store) Append(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bytes += int64(len(b))
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			s.partial = append(s.partial, b...)
			break
		}
		if len(s.partial) > 0 {
			s.partial = append(s.partial, b[:i]...)
			s.addLine(s.partial)
			s.partial = s.partial[:0]
		} else {
			s.addLine(b[:i])
		}
		b = b[i+1:]
	}
	s.version++
}

// Flush stores a pending line that has no newline yet (end of stream).
func (s *Store) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.partial) > 0 {
		s.addLine(s.partial)
		s.partial = s.partial[:0]
		s.version++
	}
}

func (s *Store) addLine(line []byte) {
	if n := len(line); n > 0 && line[n-1] == '\r' {
		line = line[:n-1]
	}
	var ts int64
	if s.stamps {
		// "<ts> text", or "[container] <ts> text" from a multi-container
		// stream (internal/logs prefixes each line with its container).
		var prefix []byte
		rest := line
		if len(rest) > 0 && rest[0] == '[' {
			if j := bytes.Index(rest, []byte("] ")); j > 0 && j < 64 {
				prefix, rest = rest[:j+2], rest[j+2:]
			}
		}
		if sp := bytes.IndexByte(rest, ' '); sp > 0 && sp < 40 {
			if t, err := time.Parse(time.RFC3339Nano, string(rest[:sp])); err == nil {
				ts = t.UnixNano()
				if prefix == nil {
					line = rest[sp+1:]
				} else {
					s.scratch = append(append(s.scratch[:0], prefix...), rest[sp+1:]...)
					line = s.scratch
				}
			}
		}
	}
	r := rec{ts: ts, runs: -1}
	plain := line
	ascii := true
	special := false
	for _, c := range line {
		if c >= utf8.RuneSelf {
			ascii = false
		}
		if c < 0x20 {
			special = true
		}
	}
	if special {
		// ANSI sequences, tabs or control characters: parse into text and
		// style runs.
		s.sink.reset()
		s.p.Reset()
		s.p.Feed(line)
		plain = s.sink.text
		if len(s.sink.runs) > 1 || (len(s.sink.runs) == 1 && s.sink.runs[0] != (terminal.Run{})) {
			r.runs = int32(len(s.runs))
			s.runs = append(s.runs, append([]terminal.Run(nil), s.sink.runs...))
		}
		ascii = true
		for _, c := range plain {
			if c >= utf8.RuneSelf {
				ascii = false
				break
			}
		}
	}
	// Text goes into the current chunk (a line longer than a chunk gets its
	// own).
	if len(s.chunks) == 0 || len(s.chunks[len(s.chunks)-1])+len(plain) > chunkSize {
		s.chunks = append(s.chunks, make([]byte, 0, max(chunkSize, len(plain))))
	}
	ci := len(s.chunks) - 1
	r.chunk, r.off, r.n = uint32(ci), uint32(len(s.chunks[ci])), uint32(len(plain))
	if !ascii {
		r.n |= nonASCII
	}
	s.chunks[ci] = append(s.chunks[ci], plain...)
	s.lines = append(s.lines, r)
	if len(s.lines) > s.maxLines {
		s.dropHead(len(s.lines) - s.maxLines*9/10)
	}
}

// dropHead forgets the oldest n lines and the chunks only they used.
func (s *Store) dropHead(n int) {
	s.lines = append(s.lines[:0:0], s.lines[n:]...)
	s.base += int64(n)
	if len(s.lines) == 0 {
		return
	}
	first := s.lines[0].chunk
	for i := uint32(0); i < first; i++ {
		s.chunks[i] = nil
	}
}

// Len is the number of kept lines; First the absolute number of the oldest.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.lines)
}

// Range returns the absolute numbers of the first and one past the last
// kept line.
func (s *Store) Range() (int64, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.base, s.base + int64(len(s.lines))
}

// Version changes with every append.
func (s *Store) Version() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// Bytes is the number of bytes appended so far.
func (s *Store) Bytes() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bytes
}

// Line is one line as stored.
type Line struct {
	Num   int64 // absolute line number
	Text  string
	Runs  []terminal.Run
	TS    time.Time // zero without a timestamp
	ASCII bool
}

// Line returns absolute line n (false if it is not kept).
func (s *Store) Line(n int64) (Line, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lineLocked(n)
}

func (s *Store) lineLocked(n int64) (Line, bool) {
	i := n - s.base
	if i < 0 || i >= int64(len(s.lines)) {
		return Line{}, false
	}
	r := s.lines[i]
	l := Line{Num: n, Text: s.text(r), ASCII: r.n&nonASCII == 0}
	if r.runs >= 0 {
		l.Runs = s.runs[r.runs]
	}
	if r.ts != 0 {
		l.TS = time.Unix(0, r.ts).UTC()
	}
	return l, true
}

func (s *Store) text(r rec) string {
	c := s.chunks[r.chunk]
	n := r.n &^ nonASCII
	return unsafeString(c[r.off : r.off+n])
}

func unsafeString(b []byte) string { return unsafe.String(unsafe.SliceData(b), len(b)) }

// snapshot is an immutable view of lines [from, to) for a goroutine:
// chunk slices only grow and are never rewritten, so their bytes are safe
// to read without the lock.
type snapshot struct {
	base   int64
	lines  []rec
	chunks [][]byte
}

func (s *Store) snapshot(from int64) snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := max(from-s.base, 0)
	if i > int64(len(s.lines)) {
		i = int64(len(s.lines))
	}
	chunks := make([][]byte, len(s.chunks))
	copy(chunks, s.chunks)
	return snapshot{base: s.base + i, lines: s.lines[i:len(s.lines):len(s.lines)], chunks: chunks}
}

func (sn *snapshot) text(k int) string {
	r := sn.lines[k]
	c := sn.chunks[r.chunk]
	n := r.n &^ nonASCII
	return unsafeString(c[r.off : r.off+n])
}

// styleSink turns a parsed line into plain text and style runs: SGR sets
// the pen, tabs expand to the next multiple of 8, other controls and
// non-SGR sequences are dropped (a log viewer is not a terminal).
type styleSink struct {
	text []byte
	runs []terminal.Run
	pen  terminal.Pen
	col  int
}

func (k *styleSink) reset() {
	k.text, k.runs, k.pen, k.col = k.text[:0], k.runs[:0], terminal.Pen{}, 0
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
	k.runs = append(k.runs, terminal.Run{Off: uint32(len(k.text)), Fg: k.pen.Fg, Bg: k.pen.Bg, Attr: k.pen.Attr})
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
