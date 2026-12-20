package shell

import (
	"unicode"
	"unicode/utf8"
)

// Fuzzy scores how well query matches s as a case-insensitive subsequence
// (fzf's v1 idea, simplified): consecutive runs, matches at word starts
// (after a separator or a lower-to-upper change) and at the start score
// higher; gaps cost. ok is false when query is not a subsequence. pos holds
// the byte offsets of the matched runes in s, for highlighting.
func Fuzzy(query, s string) (score int, pos []int, ok bool) {
	if query == "" {
		return 0, nil, true
	}
	qi := 0
	q := []rune(query)
	prev := rune(0)
	prevMatched := false
	gap := 0
	for i, r := range s {
		if qi == len(q) {
			break
		}
		if unicode.ToLower(r) == unicode.ToLower(q[qi]) {
			bonus := 1
			switch {
			case i == 0:
				bonus += 8
			case isSep(prev) || (unicode.IsLower(prev) && unicode.IsUpper(r)):
				bonus += 6
			}
			if prevMatched {
				bonus += 4
			}
			if r == q[qi] {
				bonus++
			}
			score += bonus - min(gap, 3)
			pos = append(pos, i)
			qi++
			prevMatched = true
			gap = 0
		} else {
			if prevMatched || qi > 0 {
				gap++
			}
			prevMatched = false
		}
		prev = r
	}
	if qi < len(q) {
		return 0, nil, false
	}
	// Shorter candidates win ties.
	score -= utf8.RuneCountInString(s) / 8
	return score, pos, true
}

func isSep(r rune) bool {
	switch r {
	case ' ', '.', '-', '_', '/', ':':
		return true
	}
	return false
}
