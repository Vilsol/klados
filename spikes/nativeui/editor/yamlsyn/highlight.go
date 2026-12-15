package yamlsyn

import (
	"slices"
	"time"

	"github.com/Vilsol/klados/spikes/nativeui/editor/text"
)

// Highlighter keeps the lexer state at the start of every line of one
// document and brings it up to date incrementally:
//
//   - after an edit, only lines from the edited one on are unverified, and
//     re-lexing stops as soon as a line's start state equals the one stored
//     before the edit (convergence: typing inside a line usually re-lexes
//     that line alone);
//   - work is done on demand, up to the last line about to be drawn, and
//     within a time budget, so opening a 20 MB file or an edit that changes
//     every following line (opening a quote) never blocks a frame: lines
//     past the frontier are drawn from a guessed state and refined on later
//     frames.
//
// Not safe for concurrent use; it belongs to the UI thread with the Doc.
type Highlighter struct {
	r      text.Rope
	states []State // states[i]: state at the start of line i
	valid  int     // states[:valid] are verified
	// Stored states past valid that were right before later edits: each
	// segment is a chain computed over text that has not changed after
	// its conv line, so a verified state equal to the stored one at a line
	// k >= conv means the whole segment from k on is right again.
	segs []segment

	// LastWork and LastLines describe the most recent Ensure that did
	// any work (the readout's "tokenise" figure).
	LastWork  time.Duration
	LastLines int

	buf []Token
}

type segment struct{ start, end, conv int }

const maxSegments = 16

// NewHighlighter starts with nothing lexed.
func NewHighlighter(r text.Rope) *Highlighter {
	h := &Highlighter{}
	h.Reset(r)
	return h
}

// Reset forgets all states (a new document).
func (h *Highlighter) Reset(r text.Rope) {
	h.r = r
	h.states = make([]State, r.Lines())
	h.valid = 1
	h.segs = nil
}

// Edit tells the highlighter that bytes [from, oldTo) of old became
// [from, newTo) of new.
func (h *Highlighter) Edit(old, new text.Rope, from, oldTo, newTo int) {
	first := old.LineOf(from)
	oldEnd := old.LineOf(oldTo)
	newEnd := new.LineOf(newTo)
	shift := newEnd - oldEnd
	// Lines first+1..oldEnd are replaced by first+1..newEnd.
	switch {
	case shift > 0:
		h.states = slices.Insert(h.states, oldEnd+1, make([]State, shift)...)
	case shift < 0:
		h.states = slices.Delete(h.states, newEnd+1, oldEnd+1)
	}
	// Only stored states after the edited lines can still be right.
	var segs []segment
	keep := func(start, end, conv int) {
		start = max(start, oldEnd+1)
		if start >= end {
			return
		}
		conv = max(conv, oldEnd+1)
		segs = append(segs, segment{start: start + shift, end: end + shift, conv: conv + shift})
	}
	keep(first+1, h.valid, oldEnd+1)
	for _, sg := range h.segs {
		keep(sg.start, sg.end, sg.conv)
	}
	if len(segs) > maxSegments {
		segs = segs[:maxSegments]
	}
	h.segs = segs
	h.valid = min(h.valid, first+1)
	h.r = new
}

// Ensure verifies line states up to and including line, spending at most
// budget (0: no limit). It reports whether line is now verified.
func (h *Highlighter) Ensure(line int, budget time.Duration) bool {
	line = min(line, len(h.states)-1)
	if line < h.valid {
		return true
	}
	start := time.Now()
	lexed := 0
	for h.valid <= line {
		outOfTime, jumped := false, false
		h.r.EachLine(h.valid-1, func(prev int, s string) bool {
			var st State
			h.buf, st = Lex(s, h.states[prev], h.buf[:0])
			lexed++
			k := prev + 1
			for len(h.segs) > 0 && h.segs[0].end <= k {
				h.segs = h.segs[1:]
			}
			if len(h.segs) > 0 {
				if sg := h.segs[0]; k >= sg.start && k >= sg.conv && h.states[k] == st {
					h.valid = sg.end // the rest of the segment was right
					h.segs = h.segs[1:]
					jumped = true
					return false
				}
			}
			h.states[k] = st
			h.valid = k + 1
			if h.valid > line {
				return false
			}
			if budget > 0 && lexed&255 == 0 && time.Since(start) > budget {
				outOfTime = true
				return false
			}
			return true
		})
		if outOfTime || !jumped {
			break
		}
	}
	h.LastWork, h.LastLines = time.Since(start), lexed
	return line < h.valid
}

// Frontier is the number of lines whose start state is verified.
func (h *Highlighter) Frontier() int { return h.valid }

// StateAt is the start state of line; Exact is false when it is a guess
// (past the frontier: the last stored state, or the plain start state).
func (h *Highlighter) StateAt(line int) (st State, exact bool) {
	if line < 0 || line >= len(h.states) {
		return 0, false
	}
	if line < h.valid {
		return h.states[line], true
	}
	for _, sg := range h.segs {
		if line >= sg.start && line < sg.end {
			return h.states[line], false
		}
	}
	return 0, false
}

// Tokens lexes line (from its stored or guessed state) into out.
func (h *Highlighter) Tokens(line int, out []Token) []Token {
	st, _ := h.StateAt(line)
	out, _ = Lex(h.r.Line(line), st, out)
	return out
}

// TokensOf lexes a line's text whose number is line, for callers that
// already hold the text.
func (h *Highlighter) TokensOf(line int, s string, out []Token) []Token {
	st, _ := h.StateAt(line)
	out, _ = Lex(s, st, out)
	return out
}
