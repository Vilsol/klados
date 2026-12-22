package yamlsyn

// maxGap is how many blank lines and comments HasBody looks through for what is
// under a line.
const maxGap = 200

// Body is the last line of the node that starts on line, or line itself when
// all of it is there: the keys of a mapping, the "- " items under a key also
// where they are not indented, a block scalar, a flow collection or a string
// over several lines. Blank lines and comments after it are not a part of it.
// Of "- name: web" the node is the item. Every line is verified on the way.
func (h *Highlighter) Body(line int) int {
	h.Ensure(line, 0)
	col, key, ok := h.nodeStart(line)
	if !ok {
		return line
	}
	last := line
	h.r.EachLine(line+1, func(k int, s string) bool {
		if k >= h.valid {
			h.Ensure(k+1024, 0)
		}
		in, sure := h.within(k, s, col, key)
		if in {
			last = k
		}
		return in || !sure
	})
	return last
}

// HasBody reports whether Body is more than the line. It takes the states as
// they are, verified or not, so that it can be asked for each line drawn.
func (h *Highlighter) HasBody(line int) bool {
	found, sure, own := false, false, indentOf(h.r.Line(line))
	var col int
	var key, asked, ok bool
	h.r.EachLine(line+1, func(k int, s string) bool {
		if indentOf(s) < own && !blank(s) {
			return false
		}
		if !asked {
			col, key, ok = h.nodeStart(line)
			asked = true
		}
		if !ok {
			return false
		}
		found, sure = h.within(k, s, col, key)
		return !found && !sure && k-line < maxGap
	})
	return found
}

func blank(s string) bool { return indentOf(s) == len(s) }

// nodeStart is the column of the first node that starts on line and whether
// that is a key, not an item.
func (h *Highlighter) nodeStart(line int) (col int, key, ok bool) {
	es, buf := h.entries(line, h.r.Line(line), h.buf)
	h.buf = buf
	if len(es) == 0 {
		return 0, false, false
	}
	return es[0].col, !es[0].item, true
}

// within reports whether line k with text s belongs to the node at column col
// above it. sure is false for a blank line or a comment: the next line tells.
func (h *Highlighter) within(k int, s string, col int, key bool) (in, sure bool) {
	if blank(s) {
		return false, false
	}
	if st, _ := h.StateAt(k); !structural(st, s) {
		return true, true
	}
	ind := indentOf(s)
	if s[ind] == '#' {
		return false, false
	}
	if isDocStart(s) {
		return false, true
	}
	item := s[ind] == '-' && (len(s) == ind+1 || s[ind+1] == ' ')
	return ind > col || (key && item && ind == col), true
}
