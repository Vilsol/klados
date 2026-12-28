package keys

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// Line is a line of the help: what some keys do.
type Line struct {
	Keys []Chord
	// Mouse does it, too.
	Mouse string
	What  string
	// Words find the line, too.
	Words string
	// Note is what became of the keys. Problem: they are not what was wanted.
	Note    string
	Problem bool
	// Off: there is nothing for them to do on this screen.
	Off bool
}

// Group is a part of the help.
type Group struct {
	Name  string
	Lines []Line
}

// Find leaves the lines that have every word of the query: in what they say, in
// the name of their group, or as a key. One character is a key alone, and the
// whole of one ("Ctrl+S") does not find those that it begins ("Ctrl+Shift+F").
func Find(groups []Group, query string) (out []Group) {
	words := strings.Fields(strings.ToLower(query))
	whole := make([]bool, len(words))
	for _, g := range groups {
		for _, l := range g.Lines {
			for _, c := range l.Keys {
				for i, word := range words {
					whole[i] = whole[i] || strings.ToLower(c.String()) == word
				}
			}
		}
	}
	for _, g := range groups {
		var lines []Line
		for _, l := range g.Lines {
			text := strings.ToLower(strings.Join([]string{g.Name, l.What, l.Words, l.Mouse, l.Note}, " "))
			if !slices.ContainsFunc(words, func(word string) bool {
				return !l.has(word, whole[slices.Index(words, word)]) && (utf8.RuneCountInString(word) == 1 || !strings.Contains(text, word))
			}) {
				lines = append(lines, l)
			}
		}
		if len(lines) > 0 {
			out = append(out, Group{g.Name, lines})
		}
	}
	return out
}

// has says whether one of the keys is the word, or has it as a part.
func (l Line) has(word string, whole bool) bool {
	return slices.ContainsFunc(l.Keys, func(c Chord) bool {
		name := strings.ToLower(c.String())
		if _, last, _ := cutLast(name); utf8.RuneCountInString(word) == 1 {
			return last == word
		}
		return name == word || !whole && strings.Contains("+"+name, "+"+word)
	})
}

// cutLast cuts the key off what is held down for it. The key may be a "+".
func cutLast(name string) (held, key string, ok bool) {
	i := strings.LastIndex(name[:len(name)-1], "+")
	if i < 0 {
		return "", name, false
	}
	return name[:i], name[i+1:], true
}

// Split is how many of the groups, which are so high, go into the first of two
// columns, so that the higher one is as low as can be. Their order stays.
func Split(heights []float32) (first int) {
	var total, left float32
	for _, h := range heights {
		total += h
	}
	best := total
	first = len(heights)
	for i, h := range heights {
		if left += h; max(left, total-left) < best {
			best, first = max(left, total-left), i+1
		}
	}
	return first
}
