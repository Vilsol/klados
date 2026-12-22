package text

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// The functions below work on one line's text (no '\n'). Byte offsets are
// the canonical position; runes, grapheme clusters and display columns are
// derived from them on demand. Display columns expand a tab to the next
// multiple of tab and count East Asian wide characters and emoji as two
// (uniseg's width rules).

// isASCII reports whether s has only bytes < 0x80 and no tab, the common
// case where bytes, runes, graphemes and columns coincide.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= utf8.RuneSelf || c == '\t' {
			return false
		}
	}
	return true
}

// NextGrapheme is the offset after the grapheme cluster starting at i.
func NextGrapheme(s string, i int) int {
	if i >= len(s) {
		return len(s)
	}
	if s[i] < utf8.RuneSelf && (i+1 == len(s) || s[i+1] < utf8.RuneSelf) {
		// ASCII followed by ASCII: a cluster of one byte (CR LF aside,
		// which only matters inside a line's '\r').
		return i + 1
	}
	c, _, _, _ := uniseg.FirstGraphemeClusterInString(s[i:], -1)
	return i + len(c)
}

// PrevGrapheme is the start of the grapheme cluster ending at i.
func PrevGrapheme(s string, i int) int {
	if i <= 0 {
		return 0
	}
	if s[i-1] < utf8.RuneSelf && (i == len(s) || s[i] < utf8.RuneSelf) && (i < 2 || s[i-2] < utf8.RuneSelf) {
		return i - 1
	}
	// Walk clusters from a safe point: the start of the line. Lines are
	// short in YAML; a long line costs O(line) here, as in any editor
	// without a cluster index.
	prev, j := 0, 0
	for j < i {
		prev = j
		j = NextGrapheme(s, j)
	}
	return prev
}

// GraphemeStart snaps i down to the start of the cluster containing it.
func GraphemeStart(s string, i int) int {
	if i <= 0 {
		return 0
	}
	if i >= len(s) {
		return len(s)
	}
	j := 0
	for {
		n := NextGrapheme(s, j)
		if n > i {
			return j
		}
		j = n
	}
}

// RuneCol is the number of runes in s[:i].
func RuneCol(s string, i int) int { return utf8.RuneCountInString(s[:min(i, len(s))]) }

// ByteOfRune is the offset of the n-th rune (clamped to len(s)).
func ByteOfRune(s string, n int) int {
	for i := range s {
		if n == 0 {
			return i
		}
		n--
	}
	return len(s)
}

// GraphemeCol is the number of grapheme clusters in s[:i].
func GraphemeCol(s string, i int) int {
	i = min(i, len(s))
	if isASCII(s[:i]) {
		return i
	}
	n, j := 0, 0
	for j < i {
		j = NextGrapheme(s, j)
		n++
	}
	return n
}

// DisplayCol is the display column of offset i, with tabs to multiples of tab.
func DisplayCol(s string, i, tab int) int {
	i = min(i, len(s))
	if isASCII(s[:i]) {
		return i
	}
	col, j := 0, 0
	for j < i {
		n := NextGrapheme(s, j)
		col += clusterWidth(s[j:n], col, tab)
		j = n
	}
	return col
}

// OffsetOfCol is the offset of the cluster boundary nearest display column
// col (a click or a vertical move lands there); past the end gives len(s).
func OffsetOfCol(s string, col, tab int) int {
	if col <= 0 {
		return 0
	}
	if isASCII(s) {
		return min(col, len(s))
	}
	c, j := 0, 0
	for j < len(s) {
		n := NextGrapheme(s, j)
		w := clusterWidth(s[j:n], c, tab)
		if c+w > col {
			if col-c > (c+w)-col {
				return n
			}
			return j
		}
		c += w
		j = n
	}
	return len(s)
}

// Width is the display width of s.
func Width(s string, tab int) int { return DisplayCol(s, len(s), tab) }

func clusterWidth(c string, col, tab int) int {
	if c == "\t" {
		return tab - col%tab
	}
	if len(c) == 1 {
		return 1 // control characters too: one placeholder cell
	}
	return max(uniseg.StringWidth(c), 1)
}

// ExpandTabs returns s with tabs replaced by spaces to the next stop, for
// drawing with a monospace font.
func ExpandTabs(s string, tab int) string {
	if !containsTab(s) {
		return s
	}
	out := make([]byte, 0, len(s)+8)
	col := 0
	for j := 0; j < len(s); {
		n := NextGrapheme(s, j)
		if s[j] == '\t' {
			w := tab - col%tab
			for range w {
				out = append(out, ' ')
			}
			col += w
		} else {
			out = append(out, s[j:n]...)
			col += clusterWidth(s[j:n], col, tab)
		}
		j = n
	}
	return string(out)
}

func containsTab(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\t' {
			return true
		}
	}
	return false
}

// Word classes for word motion and double-click: letters, digits and '_'
// form words; other non-space characters form punctuation runs; spaces
// separate. A cluster's class is its first rune's.
const (
	classSpace = iota
	classWord
	classPunct
)

func classOf(c string) int {
	r, _ := utf8.DecodeRuneInString(c)
	switch {
	case unicode.IsSpace(r):
		return classSpace
	case r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r):
		return classWord
	}
	return classPunct
}

// WordEnd is where a word motion right from i stops: past spaces, then to
// the end of the run of the class found.
func WordEnd(s string, i int) int {
	for i < len(s) {
		n := NextGrapheme(s, i)
		if classOf(s[i:n]) != classSpace {
			break
		}
		i = n
	}
	if i >= len(s) {
		return len(s)
	}
	k := classOf(s[i:NextGrapheme(s, i)])
	for i < len(s) {
		n := NextGrapheme(s, i)
		if classOf(s[i:n]) != k {
			break
		}
		i = n
	}
	return i
}

// WordStart is where a word motion left from i stops.
func WordStart(s string, i int) int {
	for i > 0 {
		p := PrevGrapheme(s, i)
		if classOf(s[p:i]) != classSpace {
			break
		}
		i = p
	}
	if i <= 0 {
		return 0
	}
	k := classOf(s[PrevGrapheme(s, i):i])
	for i > 0 {
		p := PrevGrapheme(s, i)
		if classOf(s[p:i]) != k {
			break
		}
		i = p
	}
	return i
}

// WordAt returns the run of one class around i (a double-click's range).
func WordAt(s string, i int) (int, int) {
	if len(s) == 0 {
		return 0, 0
	}
	i = GraphemeStart(s, min(i, len(s)))
	if i == len(s) {
		i = PrevGrapheme(s, i)
	}
	k := classOf(s[i:NextGrapheme(s, i)])
	a, b := i, i
	for a > 0 {
		p := PrevGrapheme(s, a)
		if classOf(s[p:a]) != k {
			break
		}
		a = p
	}
	for b < len(s) {
		n := NextGrapheme(s, b)
		if classOf(s[b:n]) != k {
			break
		}
		b = n
	}
	return a, b
}

// Indent is the number of leading spaces and tabs (in bytes).
func Indent(s string) int {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

// RowEnd is where a row of the line s that begins at byte from ends when at
// most cols columns fit: after the last space that fits, unless the word after
// it is too wide for a row of its own and may as well begin here. It takes one
// cluster at least.
func RowEnd(s string, from, cols, tab int) int {
	if rest := s[from:]; cols > 0 && isASCII(rest[:min(cols+1, len(rest))]) {
		if len(rest) <= cols {
			return len(s)
		}
		space := strings.LastIndexByte(rest[:cols], ' ') + 1
		if space == 0 || space == cols || !fits(rest[space:], cols, tab) {
			return from + cols
		}
		return from + space
	}
	end, space, col := from, from, 0
	for end < len(s) {
		n := NextGrapheme(s, end)
		w := clusterWidth(s[end:n], col, tab)
		if col+w > cols && end > from {
			break
		}
		col += w
		if s[end] == ' ' {
			space = n
		}
		end = n
	}
	if end == len(s) || space == from || space == end || !fits(s[space:], cols, tab) {
		return end
	}
	return space
}

// fits reports whether the first word of s is no wider than cols columns.
func fits(s string, cols, tab int) bool {
	if head := s[:min(cols+1, len(s))]; isASCII(head) {
		return len(s) <= cols || strings.IndexByte(head, ' ') >= 0
	}
	for i, col := 0, 0; i < len(s) && s[i] != ' '; {
		n := NextGrapheme(s, i)
		if col += clusterWidth(s[i:n], col, tab); col > cols {
			return false
		}
		i = n
	}
	return true
}
