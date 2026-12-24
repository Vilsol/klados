// Package text is the editor's document store: an immutable rope of UTF-8
// text with a line index, and the conversions between byte offsets, runes,
// grapheme clusters and display columns that an editor needs.
//
// A Rope is a persistent B-tree whose leaves hold up to leafMax bytes and
// whose nodes carry the byte and newline counts of their subtree. Every edit
// returns a new Rope that shares all untouched leaves with the old one
// (O(log n) new nodes), so an old Rope is a free, immutable snapshot: undo
// keeps whole versions, and background work (validation, search counts)
// reads a version while the user keeps typing.
//
// Offsets are bytes. Callers keep them on rune boundaries; the rope never
// splits a UTF-8 sequence across leaves when they do. Lines are separated by
// '\n' alone; a '\r' before it is ordinary text.
package text

import (
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

const (
	leafMax   = 2048
	leafMin   = leafMax / 4
	branchMax = 16
)

type node struct {
	bytes  int
	lines  int // '\n' count
	height int // 0 for a leaf
	leaf   string
	kids   []*node
	// counted is the number of runes and one more, 0 until somebody asks. Two
	// goroutines that ask at once find the same.
	counted atomic.Int64
}

// Rope is an immutable text value. The zero Rope is empty.
type Rope struct{ root *node }

func newLeaf(s string) *node {
	return &node{bytes: len(s), lines: strings.Count(s, "\n"), leaf: s}
}

func newBranch(kids []*node) *node {
	n := &node{height: kids[0].height + 1, kids: kids}
	for _, k := range kids {
		n.bytes += k.bytes
		n.lines += k.lines
	}
	return n
}

// New builds a Rope from s in O(len(s)).
func New(s string) Rope {
	if s == "" {
		return Rope{}
	}
	var level []*node
	for len(s) > 0 {
		cut := min(len(s), leafMax)
		if cut < len(s) {
			cut = runeCut(s, cut)
		}
		level = append(level, newLeaf(s[:cut]))
		s = s[cut:]
	}
	for len(level) > 1 {
		next := make([]*node, 0, (len(level)+branchMax-1)/branchMax)
		for len(level) > 0 {
			cut := min(len(level), branchMax)
			// Avoid a lone last child: split the tail evenly.
			if rest := len(level) - cut; rest > 0 && rest < 2 {
				cut = len(level) / 2
			}
			next = append(next, newBranch(level[:cut:cut]))
			level = level[cut:]
		}
		level = next
	}
	return Rope{root: level[0]}
}

// runeCut moves i back to the start of the rune it falls in.
func runeCut(s string, i int) int {
	for j := i; j > i-utf8.UTFMax && j > 0; j-- {
		if utf8.RuneStart(s[j]) {
			return j
		}
	}
	return i
}

// Len is the length in bytes.
func (r Rope) Len() int {
	if r.root == nil {
		return 0
	}
	return r.root.bytes
}

// Lines is the number of lines: newlines plus one.
func (r Rope) Lines() int {
	if r.root == nil {
		return 1
	}
	return r.root.lines + 1
}

// Same reports whether r and o are the same version (not merely equal text).
func (r Rope) Same(o Rope) bool { return r.root == o.root }

// String flattens the rope. O(n); meant for saving and for tests.
func (r Rope) String() string { return r.Slice(0, r.Len()) }

// Slice returns bytes [from, to).
func (r Rope) Slice(from, to int) string {
	from, to = max(from, 0), min(to, r.Len())
	if from >= to {
		return ""
	}
	var first string
	var b strings.Builder
	r.Chunks(from, to, func(s string) bool {
		if len(s) == to-from {
			first = s // inside one leaf: share it, no copy
			return false
		}
		if b.Len() == 0 {
			b.Grow(to - from)
		}
		b.WriteString(s)
		return true
	})
	if b.Len() == 0 {
		return first
	}
	return b.String()
}

// Chunks calls fn with consecutive pieces of [from, to) in order, without
// copying, until fn returns false.
func (r Rope) Chunks(from, to int, fn func(string) bool) {
	if r.root == nil || from >= to {
		return
	}
	chunks(r.root, max(from, 0), min(to, r.Len()), fn)
}

func chunks(n *node, from, to int, fn func(string) bool) bool {
	if n.height == 0 {
		return fn(n.leaf[from:to])
	}
	off := 0
	for _, k := range n.kids {
		end := off + k.bytes
		if end > from && off < to {
			if !chunks(k, max(from-off, 0), min(to-off, k.bytes), fn) {
				return false
			}
		}
		if end >= to {
			break
		}
		off = end
	}
	return true
}

// ByteAt returns the byte at off.
func (r Rope) ByteAt(off int) byte {
	n := r.root
	for n.height > 0 {
		for _, k := range n.kids {
			if off < k.bytes {
				n = k
				break
			}
			off -= k.bytes
		}
	}
	return n.leaf[off]
}

// LineStart is the byte offset where line (0-based) starts. Lines past the
// end clamp to the last line.
func (r Rope) LineStart(line int) int {
	if line <= 0 || r.root == nil {
		return 0
	}
	if line > r.root.lines {
		line = r.root.lines
	}
	// Find the line-th newline and return the offset after it.
	n, off := r.root, 0
	for n.height > 0 {
		for _, k := range n.kids {
			if line <= k.lines {
				n = k
				break
			}
			line -= k.lines
			off += k.bytes
		}
	}
	s := n.leaf
	for i := 0; ; i++ {
		j := strings.IndexByte(s[i:], '\n')
		i += j
		line--
		if line == 0 {
			return off + i + 1
		}
	}
}

// LineEnd is the offset of line's newline, or Len for the last line.
func (r Rope) LineEnd(line int) int {
	if line >= r.Lines()-1 {
		return r.Len()
	}
	return r.LineStart(line+1) - 1
}

// LineOf is the line containing byte off (the number of newlines before it).
func (r Rope) LineOf(off int) int {
	if r.root == nil || off <= 0 {
		return 0
	}
	off = min(off, r.Len())
	n, line := r.root, 0
	for n.height > 0 {
		found := false
		for _, k := range n.kids {
			if off < k.bytes {
				n, found = k, true
				break
			}
			off -= k.bytes
			line += k.lines
		}
		if !found { // off == Len
			return line
		}
	}
	return line + strings.Count(n.leaf[:off], "\n")
}

func (n *node) runes() int {
	if c := n.counted.Load(); c > 0 {
		return int(c - 1)
	}
	c := utf8.RuneCountInString(n.leaf)
	for _, k := range n.kids {
		c += k.runes()
	}
	n.counted.Store(int64(c + 1))
	return c
}

// RuneOf is the number of runes before byte off. The first question about a
// text costs its length, and any other one a descent, also after an edit.
func (r Rope) RuneOf(off int) int {
	if r.root == nil || off <= 0 {
		return 0
	}
	if off >= r.root.bytes {
		return r.root.runes()
	}
	n, runes := r.root, 0
	for n.height > 0 {
		for _, k := range n.kids {
			if off < k.bytes {
				n = k
				break
			}
			off -= k.bytes
			runes += k.runes()
		}
	}
	return runes + utf8.RuneCountInString(n.leaf[:off])
}

// ByteOf is the offset of rune i, Len for one past the end.
func (r Rope) ByteOf(i int) int {
	if r.root == nil || i <= 0 {
		return 0
	}
	if i >= r.root.runes() {
		return r.root.bytes
	}
	n, off := r.root, 0
	for n.height > 0 {
		for _, k := range n.kids {
			if i < k.runes() {
				n = k
				break
			}
			i -= k.runes()
			off += k.bytes
		}
	}
	return off + ByteOfRune(n.leaf, i)
}

// Line returns line's text without its newline.
func (r Rope) Line(line int) string { return r.Slice(r.LineStart(line), r.LineEnd(line)) }

// Pos converts off to a line and a byte offset within it.
func (r Rope) Pos(off int) (line, col int) {
	line = r.LineOf(off)
	return line, off - r.LineStart(line)
}

// Offset converts a line and a byte column to an offset, clamping both.
func (r Rope) Offset(line, col int) int {
	line = max(0, min(line, r.Lines()-1))
	s := r.LineStart(line)
	return s + max(0, min(col, r.LineEnd(line)-s))
}

// Height is the tree height (0 for a single leaf); for tests and the readout.
func (r Rope) Height() int {
	if r.root == nil {
		return 0
	}
	return r.root.height
}

// Replace returns the rope with [from, to) replaced by s.
func (r Rope) Replace(from, to int, s string) Rope {
	from = max(0, min(from, r.Len()))
	to = max(from, min(to, r.Len()))
	if from == to && s == "" {
		return r
	}
	left, rest := split(r.root, from)
	_, right := split(rest, to-from)
	return Rope{root: unwrap(join(join(left, New(s).root), right))}
}

// Insert is Replace(off, off, s).
func (r Rope) Insert(off int, s string) Rope { return r.Replace(off, off, s) }

// Delete is Replace(from, to, "").
func (r Rope) Delete(from, to int) Rope { return r.Replace(from, to, "") }

func unwrap(n *node) *node {
	for n != nil && n.height > 0 && len(n.kids) == 1 {
		n = n.kids[0]
	}
	return n
}

// split returns [0, off) and [off, n.bytes) of n.
func split(n *node, off int) (*node, *node) {
	switch {
	case n == nil:
		return nil, nil
	case off <= 0:
		return nil, n
	case off >= n.bytes:
		return n, nil
	case n.height == 0:
		return newLeaf(n.leaf[:off]), newLeaf(n.leaf[off:])
	}
	for i, k := range n.kids {
		if off < k.bytes {
			l, r := split(k, off)
			return join(group(n.kids[:i]), l), join(r, group(n.kids[i+1:]))
		}
		off -= k.bytes
	}
	panic("unreachable")
}

// group makes one node of siblings (nil for none).
func group(kids []*node) *node {
	switch len(kids) {
	case 0:
		return nil
	case 1:
		return kids[0]
	}
	return newBranch(kids[:len(kids):len(kids)])
}

// join concatenates a and b, keeping every leaf at the same depth.
func join(a, b *node) *node {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case a.height == b.height:
		return merge(a, b)
	case a.height > b.height:
		last := a.kids[len(a.kids)-1]
		r := join(last, b)
		kids := append(a.kids[:len(a.kids)-1:len(a.kids)-1], expand(r, a.height-1)...)
		return pack(kids)
	default:
		r := join(a, b.kids[0])
		kids := append(expand(r, b.height-1), b.kids[1:]...)
		return pack(kids)
	}
}

// expand returns r as a list of nodes of height h: r itself, or its kids
// when a join grew it to h+1.
func expand(r *node, h int) []*node {
	if r.height == h {
		return []*node{r}
	}
	return r.kids
}

// merge joins two nodes of equal height.
func merge(a, b *node) *node {
	if a.height == 0 {
		if a.bytes+b.bytes <= leafMax {
			return newLeaf(a.leaf + b.leaf)
		}
		if a.bytes < leafMin || b.bytes < leafMin {
			s := a.leaf + b.leaf
			cut := runeCut(s, len(s)/2)
			a, b = newLeaf(s[:cut]), newLeaf(s[cut:])
		}
		return newBranch([]*node{a, b})
	}
	kids := make([]*node, 0, len(a.kids)+len(b.kids))
	kids = append(kids, a.kids...)
	// Merge small neighbours at the seam so repeated edits in one place do
	// not leave a trail of tiny leaves.
	i := len(kids) - 1
	kids = append(kids, b.kids...)
	if l, r := kids[i], kids[i+1]; l.height == 0 && l.bytes+r.bytes <= leafMax {
		kids[i] = newLeaf(l.leaf + r.leaf)
		kids = append(kids[:i+1], kids[i+2:]...)
	} else if l.height > 0 && len(l.kids)+len(r.kids) <= branchMax {
		kids[i] = merge(l, r)
		kids = append(kids[:i+1], kids[i+2:]...)
	}
	return pack(kids)
}

// pack makes a parent of siblings (one level up, even for a single kid),
// splitting into two under a new parent when there are too many.
func pack(kids []*node) *node {
	if len(kids) <= branchMax {
		return newBranch(kids)
	}
	h := len(kids) / 2
	return newBranch([]*node{newBranch(kids[:h:h]), newBranch(kids[h:])})
}

// EachLine calls fn for lines from, from+1, ... with each line's text
// (without its newline) until fn returns false or the text ends. Walking
// lines this way costs O(bytes); calling Line for each costs a tree
// descent and a leaf scan per line.
func (r Rope) EachLine(from int, fn func(line int, s string) bool) {
	line := max(0, from)
	if line >= r.Lines() {
		return
	}
	var pending []byte // a line split across chunks
	cont := true
	r.Chunks(r.LineStart(line), r.Len(), func(c string) bool {
		for cont {
			i := strings.IndexByte(c, '\n')
			if i < 0 {
				pending = append(pending, c...)
				return true
			}
			if len(pending) > 0 {
				pending = append(pending, c[:i]...)
				cont = fn(line, string(pending))
				pending = pending[:0]
			} else {
				cont = fn(line, c[:i])
			}
			line++
			c = c[i+1:]
		}
		return false
	})
	if cont {
		fn(line, string(pending))
	}
}
