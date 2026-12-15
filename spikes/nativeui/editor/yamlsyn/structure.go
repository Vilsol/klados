package yamlsyn

import (
	"slices"
	"strconv"
	"strings"

	"github.com/Vilsol/klados/spikes/nativeui/editor/text"
)

// Structure answers questions about the block structure around a position
// from the lines themselves: it reads indentation, "- " items and "key:"
// entries, using the Highlighter's line states to skip block scalar
// content and multi-line strings. It is approximate where YAML is
// ambiguous line by line (flow collections spanning lines, keys after
// anchors or tags), which is good enough for completion and a breadcrumb;
// the validator parses properly.

// PathElem is one step from the document root: a mapping key, or a
// sequence index (Key empty).
type PathElem struct {
	Key   string
	Index int
}

// Path is a key path.
type Path []PathElem

func (p Path) String() string {
	var b strings.Builder
	for _, e := range p {
		if e.Key == "" {
			b.WriteString("[" + strconv.Itoa(e.Index) + "]")
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		b.WriteString(e.Key)
	}
	return b.String()
}

// entry is a node start on a line: a sequence item or a mapping key.
type entry struct {
	col  int
	key  string // "" for a "- " item
	item bool
}

// entries lists the node starts on a line: "- - key: v" gives two items
// and a key. Lines that are content of a block scalar or a string give
// none.
func (h *Highlighter) entries(line int, s string, buf []Token) ([]entry, []Token) {
	st, _ := h.StateAt(line)
	if !structural(st, s) {
		return nil, buf
	}
	buf, _ = Lex(s, st, buf[:0])
	var out []entry
	for _, t := range buf {
		switch {
		case t.Kind == Punct && s[t.Start:t.End] == "-":
			out = append(out, entry{col: t.Start, item: true})
		case t.Kind == Key:
			out = append(out, entry{col: t.Start, key: unquote(s[t.Start:t.End])})
			return out, buf
		case t.Kind == Punct && s[t.Start:t.End] == "?":
		default:
			return out, buf
		}
	}
	return out, buf
}

// structural reports whether a line that starts in state st holds block
// structure: not inside a flow collection or a quoted string, and not the
// content of a block scalar (a less indented line ends the scalar).
func structural(st State, s string) bool {
	switch {
	case st.depth() > 0 || st.mode() == modeQuoted:
		return false
	case st.mode() == modeBlock:
		ind := indentOf(s)
		return ind < len(s) && ind <= st.blockParent()
	}
	return true
}

func unquote(k string) string {
	if len(k) >= 2 && (k[0] == '"' || k[0] == '\'') && k[len(k)-1] == k[0] {
		if k[0] == '"' {
			if u, err := strconv.Unquote(k); err == nil {
				return u
			}
		}
		return strings.ReplaceAll(k[1:len(k)-1], "''", "'")
	}
	return k
}

// isDocStart reports a "---" line.
func isDocStart(s string) bool {
	return strings.HasPrefix(s, "---") && (len(s) == 3 || s[3] == ' ' || s[3] == '\t')
}

// Ancestors returns the path to the node that would start at column col
// on line (the parents of a key typed there), scanning upward. It stops
// at the start of the document.
func (h *Highlighter) Ancestors(line, col int) Path {
	var rev []PathElem
	target := col
	var buf []Token
	// For a sequence item ancestor at column c, count the items above it
	// at the same column to know its index.
	countCol, count := -1, 0
	for k := line - 1; k >= 0 && target > 0; k-- {
		s := h.r.Line(k)
		if isDocStart(s) {
			break
		}
		var es []entry
		es, buf = h.entries(k, s, buf)
		if len(es) == 0 {
			continue
		}
		// A key at the column of a sequence's items is the sequence's
		// parent ("key:\n- item", an indentless sequence).
		indentless := countCol == target && es[0].col == target && !es[0].item
		if es[0].col >= target && !indentless {
			if countCol >= 0 && es[0].col == countCol && es[0].item {
				count++
			}
			continue
		}
		if countCol >= 0 {
			rev[len(rev)-1].Index = count
		}
		countCol = -1
		// Entries left of target are ancestors, innermost last.
		var anc []entry
		for _, e := range es {
			if e.col < target || (indentless && e.col == target) {
				anc = append(anc, e)
			}
		}
		for i := len(anc) - 1; i >= 0; i-- {
			e := anc[i]
			if e.item {
				rev = append(rev, PathElem{})
				if i == 0 {
					countCol, count = e.col, 0
				}
				continue
			}
			rev = append(rev, PathElem{Key: e.key})
		}
		target = anc[0].col
	}
	if countCol >= 0 && len(rev) > 0 {
		rev[len(rev)-1].Index = count
	}
	out := make(Path, len(rev))
	for i, e := range rev {
		out[len(rev)-1-i] = e
	}
	return out
}

// Position says what kind of place an offset is, for completion.
type Position struct {
	// Path leads to the mapping whose keys are typed here (KeyPos) or to
	// the key whose value is typed here (ValuePos).
	Path Path
	// Value is true when the offset is in a value after "key:".
	Value bool
	// Prefix is the partial word before the offset and PrefixStart its
	// start offset: what a completion replaces.
	Prefix      string
	PrefixStart int
	// Col is the column of keys in the mapping (KeyPos).
	Col int
	// Siblings are the keys the mapping already has (KeyPos).
	Siblings []string
	// InScalar is true inside a block scalar, comment or quoted string,
	// where no completion applies.
	InScalar bool
}

// At describes the position at byte offset off. Ensure the highlighter up
// to off's line first for exact results.
func (h *Highlighter) At(off int) Position {
	line, col := h.r.Pos(off)
	start := h.r.LineStart(line)
	s := h.r.Line(line)
	st, _ := h.StateAt(line)
	if !structural(st, s) {
		return Position{InScalar: true}
	}
	toks, _ := Lex(s, st, nil)
	// The token the cursor is in or at the end of.
	cur := -1
	for i, t := range toks {
		if t.Start < col && col <= t.End {
			cur = i
		}
	}
	prefixStart := col
	if cur >= 0 {
		switch t := toks[cur]; t.Kind {
		case Comment, BlockText, Directive, DocMarker, Anchor, Alias, Tag:
			return Position{InScalar: true}
		case String:
			if col < t.End {
				return Position{InScalar: true}
			}
			prefixStart = t.Start
		case Punct:
			// Right after "-", "[", ":" and the like: nothing typed yet.
		default:
			prefixStart = t.Start
		}
	}
	pos := Position{Prefix: s[prefixStart:col], PrefixStart: start + prefixStart}
	// The token before the prefix decides: ":" means a value.
	prev := -1
	for i, t := range toks {
		if t.End <= prefixStart {
			prev = i
		}
	}
	if prev >= 0 && toks[prev].Kind == Punct && s[toks[prev].Start:toks[prev].End] == ":" {
		for k := prev - 1; k >= 0; k-- {
			if toks[k].Kind == Key {
				pos.Path = append(h.lineAncestors(line, toks[k].Start), PathElem{Key: unquote(s[toks[k].Start:toks[k].End])})
				pos.Value = true
				return pos
			}
		}
		return Position{InScalar: true}
	}
	if prev >= 0 && !(toks[prev].Kind == Punct && (s[toks[prev].Start:toks[prev].End] == "-" || s[toks[prev].Start:toks[prev].End] == "?")) {
		return Position{InScalar: true} // after a value or inside a flow collection
	}
	// Key position: keys of the mapping at the prefix's column.
	pos.Col = prefixStart
	pos.Path = h.lineAncestors(line, prefixStart)
	es, _ := h.entries(line, s, nil)
	opened := len(es) > 0 && es[0].item && es[0].col < prefixStart
	pos.Siblings = h.siblings(line, prefixStart, opened)
	return pos
}

// lineAncestors is Ancestors plus the "- " items on the line itself left
// of col (a key typed after "- " belongs to the item's mapping).
func (h *Highlighter) lineAncestors(line, col int) Path {
	s := h.r.Line(line)
	es, _ := h.entries(line, s, nil)
	first := col
	var items int
	for _, e := range es {
		if e.item && e.col < col {
			if items == 0 {
				first = e.col
			}
			items++
		}
	}
	path := h.Ancestors(line, first)
	if items > 0 {
		// The first item's index: items at its column above it.
		idx := 0
		var buf []Token
		for k := line - 1; k >= 0; k-- {
			t := h.r.Line(k)
			if isDocStart(t) {
				break
			}
			var ks []entry
			ks, buf = h.entries(k, t, buf)
			if len(ks) == 0 {
				continue
			}
			if ks[0].col < first {
				break
			}
			if ks[0].col == first && ks[0].item {
				idx++
			}
		}
		path = append(path, PathElem{Index: idx})
		for range items - 1 {
			path = append(path, PathElem{})
		}
	}
	return path
}

// siblings lists keys at column col in the mapping around line: above
// and below, skipping deeper lines, stopping at a shallower line or at a
// "- " item at that column. A "- key:" line above that opens the item
// contributes its key, unless the item is opened on line itself.
func (h *Highlighter) siblings(line, col int, openedHere bool) []string {
	var out []string
	var buf []Token
	scan := func(k int, up bool) bool {
		s := h.r.Line(k)
		if isDocStart(s) {
			return false
		}
		var es []entry
		es, buf = h.entries(k, s, buf)
		switch {
		case len(es) == 0 || es[0].col > col:
			return true
		case es[0].col == col:
			if es[0].key == "" {
				return false
			}
			out = append(out, es[0].key)
			return true
		}
		if up {
			for i := 1; i < len(es); i++ {
				if es[i].col == col && es[i].key != "" && es[i-1].item {
					out = append(out, es[i].key)
				}
			}
		}
		return false
	}
	if !openedHere {
		for k := line - 1; k >= 0 && scan(k, true); k-- {
		}
	}
	for k := line + 1; k < h.r.Lines() && scan(k, false); k++ {
	}
	slices.Sort(out)
	return out
}

// KeyPath is the path of the node at off, for a breadcrumb: the key on
// the line plus its ancestors.
func (h *Highlighter) KeyPath(off int) Path {
	line := h.r.LineOf(off)
	s := h.r.Line(line)
	es, _ := h.entries(line, s, nil)
	if len(es) == 0 {
		return h.Ancestors(line, text.Indent(s))
	}
	last := es[len(es)-1]
	path := h.lineAncestors(line, last.col)
	if last.key != "" {
		path = append(path, PathElem{Key: last.key})
	}
	return path
}

// Document returns the line range [first, end) of the YAML document that
// contains line, bounded by "---" lines (outside block scalars).
func (h *Highlighter) Document(line int) (int, int) {
	first := 0
	for k := line; k >= 0; k-- {
		if st, _ := h.StateAt(k); isDocStart(h.r.Line(k)) && structural(st, h.r.Line(k)) {
			first = k + 1
			if k == line {
				first = k
			}
			break
		}
	}
	end := h.r.Lines()
	for k := line + 1; k < h.r.Lines(); k++ {
		if st, _ := h.StateAt(k); isDocStart(h.r.Line(k)) && structural(st, h.r.Line(k)) {
			end = k
			break
		}
	}
	return first, end
}
