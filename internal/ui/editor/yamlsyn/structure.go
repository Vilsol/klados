package yamlsyn

import (
	"slices"
	"strconv"
	"strings"

	"github.com/Vilsol/klados/internal/ui/editor/text"
)

// Structure answers questions about the block structure around a position
// from the lines themselves: it reads indentation, "- " items and "key:"
// entries, using the Highlighter's line states to skip block scalar
// content and multi-line strings. Keys in braces and brackets are known to At
// alone. It is approximate where YAML is ambiguous line by line, which is good
// enough for completion and a breadcrumb; the validator parses properly.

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
	named := -1 // where the anchor or the tag of what follows begins, which is its column
	for _, t := range buf {
		switch {
		case t.Kind == Punct && s[t.Start:t.End] == "-":
			out = append(out, entry{col: t.Start, item: true})
			named = -1
		case t.Kind == Key:
			if named < 0 {
				named = t.Start
			}
			out = append(out, entry{col: named, key: Unquote(s[t.Start:t.End])})
			return out, buf
		case t.Kind == Anchor || t.Kind == Tag:
			if named < 0 {
				named = t.Start
			}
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
	case isDocStart(s):
		return true
	case st.depth() > 0 || st.mode() == modeQuoted:
		return false
	case st.mode() == modeBlock:
		ind := indentOf(s)
		return ind < len(s) && ind <= st.blockParent()
	}
	return true
}

// Unquote is what a scalar in quotes, or without, says.
func Unquote(k string) string {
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
func (h *Highlighter) Ancestors(line, col int) Path { return h.ancestors(line, col, false) }

// ancestors is Ancestors, of an item of a sequence with item.
func (h *Highlighter) ancestors(line, col int, item bool) Path {
	var rev []PathElem
	target := col
	var buf []Token
	// For a sequence item ancestor at column c, count the items above it
	// at the same column to know its index.
	countCol, count := -1, 0
	for k := line - 1; k >= 0 && (target > 0 || item || countCol == 0); k-- {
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
		indentless := (item || countCol == target) && es[0].col == target && !es[0].item
		if es[0].col >= target && !indentless {
			if countCol >= 0 && es[0].col == countCol && es[0].item {
				count++
			}
			continue
		}
		if countCol >= 0 {
			rev[len(rev)-1].Index = count
		}
		countCol, item = -1, false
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
	// Path leads to the mapping whose keys are typed here, or to the item, or with
	// Value to the key whose value is typed here.
	Path Path
	// Value is true when the offset is in a value after "key:".
	Value bool
	// Prefix is the partial word before the offset and PrefixStart its
	// start offset, Suffix what the word has after it: what a completion replaces.
	Prefix      string
	PrefixStart int
	Suffix      string
	// Quote is the one that the word begins with, before PrefixStart, 0 for none; Closed:
	// it ends right after Suffix, too.
	Quote  byte
	Closed bool
	// Named: a ":" follows the word.
	Named bool
	// Siblings are the other keys that the mapping already has.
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
	if ind := indentOf(s); st.Block() && (ind < len(s) && !structural(st, s) || ind == len(s) && col > st.blockParent()) {
		return Position{InScalar: true}
	}
	toks, after := Lex(s, st, nil)
	// The token the cursor is in or at the end of.
	cur := -1
	for i, t := range toks {
		if t.Start < col && col <= t.End {
			cur = i
		}
	}
	prefixStart := col
	pos := Position{}
	if cur >= 0 {
		switch t := toks[cur]; t.Kind {
		case Comment, BlockText, Directive, DocMarker, Anchor, Alias, Tag:
			return Position{InScalar: true}
		case Punct:
			// Right after "-", "[", ":" and the like: nothing typed yet.
		default:
			if cur == 0 && st.Quoted() {
				return Position{InScalar: true} // of a line above
			}
			prefixStart = t.Start
			if closed := cur < len(toks)-1 || !after.Quoted(); (s[t.Start] == '"' || s[t.Start] == '\'') && (col < t.End || !closed) {
				pos.inQuotes(s, t, col, closed)
			}
		}
	}
	if pos.Quote == 0 {
		pos.Prefix = s[prefixStart:col]
	}
	pos.PrefixStart = start + col - len(pos.Prefix)
	if pos.Quote == 0 && prefixStart < col {
		end := toks[cur].End
		pos.Suffix, _, _ = strings.Cut(s[col:end], " ")
		pos.Named = toks[cur].Kind == Key && col+len(pos.Suffix) == end
	}
	if h.inFlow(line, prefixStart, col+len(pos.Suffix), &pos) {
		return pos
	}
	// The token before the prefix decides: ":" means a value.
	prev, at := -1, prefixStart
	for i, t := range toks {
		if t.End <= prefixStart {
			prev = i
		}
	}
	for prev >= 0 && (toks[prev].Kind == Anchor || toks[prev].Kind == Tag) {
		at = toks[prev].Start
		prev--
	}
	if prev >= 0 && toks[prev].Kind == Punct && s[toks[prev].Start:toks[prev].End] == ":" {
		for k := prev - 1; k >= 0; k-- {
			if toks[k].Kind == Key {
				pos.Path = append(h.lineAncestors(line, toks[k].Start), PathElem{Key: Unquote(s[toks[k].Start:toks[k].End])})
				pos.Value = true
				return pos
			}
		}
		return Position{InScalar: true}
	}
	if prev >= 0 && !(toks[prev].Kind == Punct && (s[toks[prev].Start:toks[prev].End] == "-" || s[toks[prev].Start:toks[prev].End] == "?")) {
		return Position{InScalar: true} // after a value
	}
	// Key position: keys of the mapping at the prefix's column.
	pos.Path = h.lineAncestors(line, at)
	es, _ := h.entries(line, s, nil)
	opened := len(es) > 0 && es[0].item && es[0].col < at
	pos.Siblings = h.siblings(line, at, opened)
	return pos
}

// inQuotes describes col in the string t of the line s. A quote further on may be that
// of another word, while this one has none yet: a word has no space in it.
func (p *Position) inQuotes(s string, t Token, col int, closed bool) {
	p.Quote, p.Prefix = s[t.Start], s[t.Start+1:col]
	rest := s[col:t.End]
	if closed {
		rest = rest[:len(rest)-1]
	}
	p.Suffix = rest
	if i := strings.IndexAny(rest, " \t,:{}[]"); i >= 0 {
		p.Suffix, closed = rest[:i], false
	}
	p.Closed, p.Named = closed, closed && t.Kind == Key
}

// flow is a collection in braces, or in brackets, that is open at some place.
type flow struct {
	braces bool
	keys   []string
	value  bool // of the last key
	index  int
}

type flows []flow

// take goes past the i-th token of the line s.
func (o *flows) take(s string, toks []Token, i int) {
	word, last := s[toks[i].Start:toks[i].End], len(*o)-1
	switch {
	case toks[i].Kind == Punct && (word == "{" || word == "["):
		*o = append(*o, flow{braces: word == "{"})
	case last < 0:
	case toks[i].Kind == Key:
		(*o)[last].keys = append((*o)[last].keys, Unquote(word))
	case toks[i].Kind != Punct:
	case word == "}" || word == "]":
		*o = (*o)[:last]
	case word == ":":
		if i == 0 || toks[i-1].Kind != Key { // of none, or of one that is no word on this line
			(*o)[last].keys = append((*o)[last].keys, "")
		}
		(*o)[last].value = true
	case word == ",":
		(*o)[last].value = false
		(*o)[last].index++
	}
}

// path leads from the outermost to what comes next.
func (o flows) path() (path Path) {
	for _, f := range o {
		if !f.braces {
			path = append(path, PathElem{Index: f.index})
		} else if f.value {
			path = append(path, PathElem{Key: f.keys[len(f.keys)-1]})
		}
	}
	return path
}

// inFlow describes a place in braces or brackets, if it is in some: that of a word
// from column from to column to on line, or of none yet.
func (h *Highlighter) inFlow(line, from, to int, pos *Position) bool {
	top := line
	for top > 0 {
		if st, _ := h.StateAt(top); st.depth() == 0 {
			break
		}
		top--
	}
	var open flows
	var path Path // to the outermost
	before := ""  // the token before the place, if it is punctuation
	there := func() bool {
		if len(open) == 0 {
			return false
		}
		pos.InScalar = !strings.Contains("{[,:", before)
		last := open[len(open)-1]
		pos.Value = last.braces && last.value
		pos.Path = append(path, open.path()...)
		return true
	}
	st, _ := h.StateAt(top)
	var toks []Token
	inner := 0 // how many are open at the place, once it was reached
	for k := top; k < h.r.Lines(); k++ {
		s := h.r.Line(k)
		if k > top && isDocStart(s) {
			break
		}
		toks, st = Lex(s, st, toks[:0])
		var key *Token
		for i, t := range toks {
			if k == line && inner == 0 && t.Start >= from {
				if !there() {
					return false
				}
				if inner = len(open); t.Start < to {
					continue // the word itself
				}
			}
			word := s[t.Start:t.End]
			switch {
			case t.Kind == Key:
				key, before = &toks[i], "none"
			case t.Kind == Anchor || t.Kind == Tag:
				before = ""
			case t.Kind != Punct:
				before = "none"
			default:
				before = word
				if len(open) == 0 && key != nil {
					path = append(h.lineAncestors(k, key.Start), PathElem{Key: Unquote(s[key.Start:key.End])})
				} else if len(open) == 0 {
					path = h.lineAncestors(k, t.Start)
				}
				if (word == "}" || word == "]") && inner > 0 && inner == len(open) {
					pos.Siblings = open[inner-1].keys
					slices.Sort(pos.Siblings)
					return true
				}
			}
			open.take(s, toks, i)
		}
		if k == line && pos.Quote != 0 && !pos.Closed {
			st = st.unquoted()
		}
		if k == line && inner == 0 {
			if !there() {
				return false
			}
			inner = len(open)
		}
	}
	if inner > 0 {
		pos.Siblings = open[inner-1].keys
	}
	return inner > 0
}

// FlowField is the scalar that key has in the mapping that path leads to, in the
// document of line, if that is in braces, as JSON is: "" without one.
func (h *Highlighter) FlowField(key string, path Path, line int) string {
	first, end := h.Document(line)
	var open flows
	var toks []Token
	st, _ := h.StateAt(first)
	for k := first; k < end; k++ {
		s := h.r.Line(k)
		toks, st = Lex(s, st, toks[:0])
		for i, t := range toks {
			switch t.Kind {
			case Plain, String:
				if n := len(open); n == len(path)+1 && open[n-1].braces && open[n-1].value && slices.Equal(open.path(), append(path[:n-1:n-1], PathElem{Key: key})) {
					return Unquote(s[t.Start:t.End])
				}
			}
			if open.take(s, toks, i); len(open) == 0 && t.Kind != Comment && t.Kind != DocMarker {
				return ""
			}
		}
		if k == line {
			st = st.unquoted() // of the word that is being written
		}
	}
	return ""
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
	path := h.ancestors(line, first, items > 0)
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
			if ks[0].col < first || ks[0].col == first && !ks[0].item {
				break
			}
			if ks[0].col == first {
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
// and below, skipping deeper lines and the "- " items at that column (of a
// key above them), stopping at a shallower line. A "- key:" line above that
// opens the item contributes its key, unless the item is opened on line itself.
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
			if !es[0].item {
				out = append(out, es[0].key)
			}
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

// Field is the value of a key at column col in the lines [first, end): the scalar
// on its line, "" if there is none.
func (h *Highlighter) Field(key string, col, first, end int) string {
	for k := first; k < min(end, h.r.Lines()); k++ {
		s := h.r.Line(k)
		if !strings.Contains(s, key) {
			continue
		}
		if st, _ := h.StateAt(k); !structural(st, s) {
			continue
		}
		toks := h.TokensOf(k, s, nil)
		for i, t := range toks {
			if t.Kind != Key || t.Start != col || Unquote(s[t.Start:t.End]) != key {
				continue
			}
			for _, v := range toks[i+1:] {
				if v.Kind == Plain || v.Kind == String {
					return Unquote(s[v.Start:v.End])
				}
			}
			return ""
		}
	}
	return ""
}

// Item is where the n-th item of the sequence is that key has at the top of the
// document of line: its lines [first, end), and the column of its keys, -1 without any.
func (h *Highlighter) Item(key string, n, line int) (first, end, col int) {
	first, end = h.Document(line)
	at, items, inside := -1, -1, false
	from := end
	col = -1
	var buf []Token
	for k := first; k < end; k++ {
		var es []entry
		if es, buf = h.entries(k, h.r.Line(k), buf); len(es) == 0 {
			continue
		}
		if e := es[0]; !e.item && e.col == 0 {
			if inside {
				return from, k, col
			}
			inside = e.key == key
			continue
		} else if inside && e.item && (items < 0 || e.col == items) {
			if at, items = at+1, e.col; at > n {
				return from, k, col
			} else if at == n {
				from = k
			}
		}
		if last := es[len(es)-1]; at == n && col < 0 && !last.item {
			col = last.col
		}
	}
	return from, end, col
}
