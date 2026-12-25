package yamledit

import (
	"bytes"
	"cmp"
	"io"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Vilsol/klados/internal/ui/editor/yamlsyn"
)

const (
	// mostErrors is how many a Check reports.
	mostErrors = 100
	// parseCost is what a byte costs that the YAML package reads, against one that
	// is only looked at.
	parseCost = 8
	// large is what is not read in vain, and huge what is not read once more for
	// what is right in it.
	large, huge = 64 << 10, 4 << 20
)

// Check reads a text as ParseAll does, but goes on after what is wrong with it.
// wrong is all of that, by line, without what only follows from something else.
// docs are the objects, a list being one of them (Items), as they are without
// the lines that are wrong (Partial).
//
// The YAML package stops at the first error. So what it cannot read is read
// again in pieces, field by field and item by item, and what can still not be
// read in smaller ones. That ends when it took twice as long as the text did, or
// for a small one some milliseconds; one error is always found.
func Check(text string) (docs []Doc, wrong []Error) {
	text = strings.TrimPrefix(text, "\ufeff")
	left, lines, aliased := 2*parseCost*len(text)+4<<20, 0, 0
	for _, part := range documents(text) {
		if len(wrong) >= mostErrors {
			break
		}
		before := len(wrong)
		roots, err := rootsOf(strings.NewReader(part))
		if err != nil {
			c := &checker{text: []byte(part), starts: startsOf(part), left: left}
			c.document(err)
			for _, w := range c.wrong {
				wrong = append(wrong, Error{lines + w.Line, w.Text})
			}
			left = c.left
			if roots = nil; len(part) <= huge {
				if left, err := rootsOf(bytes.NewReader(c.rest(part))); err == nil {
					roots = left
				}
			}
		}
		partial := len(wrong) > before
		for _, root := range roots {
			if partial && root.Kind != yaml.MappingNode {
				continue // for all that is known, it is one
			}
			moved(root, lines)
			obj, bad := valuesOf(root, &aliased)
			if wrong = append(wrong, bad...); obj != nil {
				docs = append(docs, Doc{Object: obj, Line: root.Line, Partial: partial || len(bad) > 0, Node: root})
			}
		}
		lines += strings.Count(part, "\n")
	}
	for i, w := range wrong { // to YAML more ends a line than to an editor
		wrong[i].Line = min(w.Line, lines+1)
	}
	slices.SortStableFunc(wrong, func(a, b Error) int { return cmp.Compare(a.Line, b.Line) })
	return docs, wrong[:min(len(wrong), mostErrors)]
}

// CheckOne is Check for a text that is to be one object, as Parse has it.
func CheckOne(text string) (docs []Doc, wrong []Error) {
	docs, wrong = Check(text)
	if len(docs) > 1 {
		wrong = append(wrong, *second(docs[1].Line))
		docs = docs[:1]
	} else if len(docs)+len(wrong) == 0 {
		wrong = []Error{*errNone}
	}
	return docs, wrong
}

// CheckValue reads a text that is a value of any type, or none yet. The docs have a
// Node and no Object, and of its syntax the first error is found.
func CheckValue(text string) (docs []Doc, wrong []Error) {
	roots, err := rootsOf(strings.NewReader(text))
	if err != nil {
		wrong = append(wrong, *broken(err))
	}
	aliased := 0
	for _, root := range roots {
		in := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str"}, root}}
		obj, bad := valuesOf(in, &aliased)
		if wrong = append(wrong, bad...); obj != nil {
			docs = append(docs, Doc{Line: root.Line, Partial: err != nil || len(bad) > 0, Node: root})
		}
	}
	return docs, wrong
}

// documents splits a text where one begins, which nothing in YAML can hide.
func documents(text string) (parts []string) {
	start, cut := 0, 0 // from cut on there are only comments and directives, unless it is -1
	for at := 0; at < len(text); {
		line, _, _ := strings.Cut(text[at:], "\n")
		end := min(at+len(line)+1, len(text))
		switch {
		case marks(line, "---"):
			if cut < 0 {
				cut = at
			}
			if cut > start {
				parts = append(parts, text[start:cut])
				start = cut
			}
			cut = -1
		case marks(line, "..."):
			cut = end
		case line != "" && line[0] != '#' && line[0] != '%' && strings.TrimSpace(line) != "":
			cut = -1
		}
		at = end
	}
	return append(parts, text[start:])
}

func marks(line, marker string) bool {
	rest, is := strings.CutPrefix(line, marker)
	return is && (rest == "" || strings.ContainsRune(" \t\r", rune(rest[0])))
}

// rootsOf reads documents, but those with nothing in them.
func rootsOf(r io.Reader) (roots []*yaml.Node, err error) {
	dec := yaml.NewDecoder(r)
	for {
		var doc yaml.Node
		if err := dec.Decode(&doc); err == io.EOF {
			return roots, nil
		} else if err != nil {
			return roots, err
		}
		if root := doc.Content[0]; root.ShortTag() != "!!null" {
			roots = append(roots, root)
		}
	}
}

func moved(n *yaml.Node, by int) {
	n.Line += by
	for _, child := range n.Content {
		moved(child, by)
	}
}

func startsOf(text string) []int {
	starts := []int{0}
	for i := range len(text) {
		if text[i] == '\n' && i+1 < len(text) {
			starts = append(starts, i+1)
		}
	}
	return append(starts, len(text))
}

// checker finds what is wrong with a document that cannot be read. Its lines
// count from 0, and a piece of it is those from one to before another.
type checker struct {
	text    []byte // what it takes to read a piece by itself is changed in it
	starts  []int  // of the lines, and the end
	left    int    // how much may still be read
	wrong   []fault
	anchors map[string]int // where each one is first
	alias   int            // the line of the first one that was made a word
}

// fault is an error, and the bytes without which the text may be right.
type fault struct {
	Error
	from, to int
}

func (c *checker) document(err error) {
	n := len(c.starts) - 1
	split := true
	for i := range n {
		line := c.line(i)
		if marks(line, "---") || marks(line, "...") {
			copy(c.text[c.starts[i]:], "   ")
		}
		split = split && !strings.HasPrefix(line, "%") && !marks(line, "--- |") && !marks(line, "--- >")
	}
	first := c.settle(err, "", 0, n)
	if first == nil {
		if len(c.wrong) == 0 { // what looked like the anchor is none
			c.add(Error{c.alias + 1, broken(err).Text}, c.alias, c.alias+1)
		}
		return
	}
	before := len(c.wrong)
	if split {
		c.block(0, n)
	}
	if len(c.wrong) == before {
		c.add(*first, 0, n)
	}
}

func (c *checker) line(i int) string {
	return strings.TrimRight(string(c.text[c.starts[i]:c.starts[i+1]]), "\r\n")
}

func (c *checker) size(from, to int) int { return c.starts[to] - c.starts[from] }

// add has an error of a piece, which begins behind the dash of an item that is
// looked into.
func (c *checker) add(e Error, from, to int) {
	c.wrong = append(c.wrong, fault{e, c.starts[from] + indentOf(c.line(from)), c.starts[to]})
}

// rest is text without what is wrong.
func (c *checker) rest(text string) []byte {
	out := []byte(text)
	for _, w := range c.wrong {
		for i := w.from; i < w.to; i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	return out
}

// read is what the YAML package says of a piece that comes after a line, nil if
// it can be read, or if too much was.
func (c *checker) read(before string, from, to int) *Error {
	if c.left < 0 || len(c.wrong) >= mostErrors {
		return nil
	}
	c.left -= parseCost * c.size(from, to)
	_, err := rootsOf(io.MultiReader(strings.NewReader(before), bytes.NewReader(c.text[c.starts[from]:c.starts[to]])))
	return c.settle(err, before, from, to)
}

var unknownAnchor = regexp.MustCompile(`unknown anchor '(.+)' referenced`)

// settle is what an error of a piece comes to. An anchor may be before it.
func (c *checker) settle(err error, before string, from, to int) *Error {
	if err == nil {
		return nil
	}
	if m := unknownAnchor.FindStringSubmatch(err.Error()); m != nil && c.unalias(m[1], from, to) {
		return c.read(before, from, to)
	}
	at := broken(err)
	i := from + min(max(at.Line-strings.Count(before, "\n"), 1), to-from) - 1
	if strings.Contains(at.Text, "tab character") { // it says where the value begins
		for j := i; j < to; j++ {
			if strings.HasPrefix(strings.TrimLeft(c.line(j), " "), "\t") {
				i = j
				break
			}
		}
	}
	at.Line = i + 1
	return at
}

var anchor = regexp.MustCompile(`(?:^|[\s\[{,])&([\w-]+)`)

// unalias makes words of the aliases for an anchor, which are wrong if it does not
// come before them.
func (c *checker) unalias(name string, from, to int) (did bool) {
	if len(name) > large {
		return false
	}
	if c.anchors == nil {
		c.anchors = map[string]int{}
		for _, m := range anchor.FindAllSubmatchIndex(c.text, -1) {
			if name := string(c.text[m[2]:m[3]]); c.anchors[name] == 0 {
				c.anchors[name] = m[2]
			}
		}
	}
	alias := regexp.MustCompile(`(?:^|[\s\[{,])(\*` + regexp.QuoteMeta(name) + `)(?:$|[^\w-])`)
	for i := from; i < to; i++ {
		for _, m := range alias.FindAllStringSubmatchIndex(c.line(i), -1) {
			at := c.starts[i] + m[2]
			c.text[at] = '_'
			if !did && len(c.wrong) == 0 {
				c.alias = i
			}
			did = true
			if first := c.anchors[name]; first == 0 || first > at {
				c.add(Error{i + 1, "unknown anchor '" + name + "' referenced"}, i, i+1)
			}
		}
	}
	return did
}

// shape is what a line begins with.
type shape int

const (
	nothing shape = iota // but a comment
	aKey
	aDash
	words
	// joined to the lines above: a tab, the end of a flow collection.
	joined
	// odd is what no piece is made of: "? a: b".
	odd
)

func shapeOf(line string) shape {
	rest := strings.TrimLeft(line, " ")
	if rest == "" || rest[0] == '#' || strings.TrimSpace(rest) == "" {
		return nothing
	}
	if strings.IndexByte("\t]},", rest[0]) >= 0 {
		return joined
	}
	tokens, _ := yamlsyn.Lex(line, 0, nil)
	switch t := tokens[0]; {
	case t.Kind == yamlsyn.Key:
		return aKey
	case t.Kind == yamlsyn.Punct && rest[0] == '-':
		return aDash
	case t.Kind == yamlsyn.Punct && (rest[0] == '?' || rest[0] == ':'):
		return odd
	}
	return words
}

func indentOf(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }

// block looks for errors in the fields of an object, or the items of a list, each
// by itself.
func (c *checker) block(from, to int) {
	if c.left -= c.size(from, to); c.left < 0 || from == to {
		return
	}
	shapes := make([]shape, to-from)
	least, first := -1, -1
	for i := range shapes {
		line := c.line(from + i)
		if shapes[i] = shapeOf(line); shapes[i] == nothing || shapes[i] == joined {
			continue
		}
		if ind := indentOf(line); least < 0 || ind < least {
			least = ind
		}
		if first < 0 {
			first = i
		}
	}
	if first < 0 || strings.IndexByte("[{", strings.TrimLeft(c.line(from+first), " ")[0]) >= 0 {
		return // nothing, or one piece
	}
	var kind shape
	starts := []int{} // of the pieces
	for i, s := range shapes {
		if s == nothing || s == joined || indentOf(c.line(from+i)) != least {
			continue
		}
		switch {
		case s == odd:
			return
		case kind == nothing, kind == words && s == aKey:
			kind = s
		case kind == aKey && s == aDash, kind == aDash && s != aDash:
			continue // it belongs to the field above, or is no item
		case s == words && shapes[starts[len(starts)-1]-from] == words:
			continue // one piece, as they would be if it was a text
		}
		starts = append(starts, from+i)
	}
	if kind == words {
		return
	}
	if starts[0] > from+first {
		c.block(from, starts[0]) // deeper than what comes after it
	}
	before := strings.Repeat(" ", least) + map[shape]string{aKey: "_: 0\n", aDash: "- 0\n"}[kind]
	starts = append(starts, to)
	one := 0 // to here they are looked at one by one
	for i := 0; i+1 < len(starts); {
		if i >= one {
			// Those that are fine are read faster together.
			for one = i + 1; one+1 < len(starts) && c.size(starts[i], starts[one+1]) <= large; one++ {
			}
			if one > i+1 && c.read(before, starts[i], starts[one]) == nil {
				i = one
				continue
			}
		}
		i += c.piece(before, starts[i:], 2*c.size(starts[i], starts[i+1]) > c.size(from, to))
	}
}

// piece looks at the first one of those that begin at starts, and says how many it
// took: a string or a flow collection may go on in the next ones. most: it is most
// of what cannot be read, so it is likely the one, and is read last.
func (c *checker) piece(before string, starts []int, most bool) int {
	from, to := starts[0], starts[1]
	most = most && c.size(from, to) > large
	var err *Error
	if !most {
		if err = c.read(before, from, to); err == nil {
			return 1
		}
	}
	if n, flow := c.closed(starts); n > 1 {
		if err := c.read(before, from, starts[n]); err == nil {
			return n
		} else if flow {
			c.add(*err, from, starts[n])
			return n
		}
	}
	found := len(c.wrong)
	c.inside(before, from, to)
	if len(c.wrong) > found {
		return 1
	}
	if most {
		err = c.read(before, from, to)
	}
	if err != nil {
		c.add(*err, from, to)
	}
	return 1
}

// closed is how many pieces what the first one leaves open goes on for, 0 if it
// leaves nothing open, or never ends.
func (c *checker) closed(starts []int) (n int, flow bool) {
	var state yamlsyn.State
	var tokens []yamlsyn.Token
	for n = range len(starts) - 1 {
		c.left -= c.size(starts[n], starts[n+1])
		for i := starts[n]; i < starts[n+1]; i++ {
			tokens, state = yamlsyn.Lex(c.line(i), state, tokens[:0])
		}
		if !state.Open() {
			if n == 0 {
				return 0, false
			}
			return n + 1, flow
		}
		if n == 0 {
			flow = !state.Quoted()
		}
		if c.left < 0 {
			break
		}
	}
	return 0, false
}

// inside looks for errors in the parts of a field or an item.
func (c *checker) inside(before string, from, to int) {
	line := c.line(from)
	tokens, state := yamlsyn.Lex(line, 0, nil)
	if shapeOf(line) == aDash {
		if len(tokens) == 1 || tokens[1].Kind == yamlsyn.Key || tokens[1].Kind == yamlsyn.Comment || line[tokens[1].Start] == '-' {
			at := c.starts[from] + tokens[0].Start
			c.text[at] = ' '
			c.block(from, to)
			c.text[at] = '-'
		}
		return
	}
	if state != 0 || from+1 == to {
		return
	}
	if err := c.read(before, from, from+1); err != nil {
		c.add(*err, from, from+1)
	}
	c.block(from+1, to)
}
