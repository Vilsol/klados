package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Severity says whether a problem keeps its template from loading.
type Severity string

const (
	// SeverityError refuses the template (or, for a manifest problem, every
	// template it concerns).
	SeverityError Severity = "error"
	// SeverityWarning is shown on the plugin page; the template still loads.
	SeverityWarning Severity = "warning"
)

// Problem is one thing wrong with a plugin's templates, at a place an author
// can find: the file, the line and column in it (1-based; 0 when the problem
// concerns the whole file), and the JSON pointer of the node.
type Problem struct {
	File     string   `json:"file"`
	Line     int      `json:"line"`
	Column   int      `json:"column"`
	Path     string   `json:"path"`
	Message  string   `json:"message"`
	Fix      string   `json:"fix,omitempty"`
	Severity Severity `json:"severity"`
	// Pass is the loader pass that found the problem (1 to 5), for tests
	// and tools; the plugin page does not show it.
	Pass int `json:"pass"`
	// from is where the include stands that brought it in (mergeIncluded).
	from string
}

// Text is the message and its fix as one line.
func (p Problem) Text() string {
	if p.Fix == "" {
		return p.Message
	}
	return p.Message + "; " + p.Fix
}

// String formats the problem as `klados plugin check` prints it.
func (p Problem) String() string {
	loc := p.File
	if p.Line > 0 {
		loc = fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Column)
	}
	sev := ""
	if p.Severity == SeverityWarning {
		sev = "warning: "
	}
	if p.Path == "" {
		return fmt.Sprintf("%s: %s%s", loc, sev, p.Text())
	}
	return fmt.Sprintf("%s: %s%s: %s", loc, sev, p.Path, p.Text())
}

func sortProblems(ps []Problem) {
	slices.SortStableFunc(ps, func(a, b Problem) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Message, b.Message))
	})
}

// maxProblemText bounds the message and the fix of a problem, which may
// quote the author's text.
const maxProblemText = 500

// capProblems keeps the first MaxFileProblems of each file, which one
// mistake or a hostile file can exceed without end: they are logged and sent
// to the plugin page. ps is sorted.
func capProblems(ps []Problem) []Problem {
	out := ps[:0:0]
	for i := 0; i < len(ps); {
		if len(out) >= MaxProblems {
			return append(out, Problem{File: ps[i].File, Message: fmt.Sprintf("%d more problems, here and in the files after it, are not listed", len(ps)-i), Fix: "fix the first ones and load the plugin again", Severity: SeverityWarning, Pass: ps[i].Pass})
		}
		j := i
		for j < len(ps) && ps[j].File == ps[i].File {
			j++
		}
		for _, p := range ps[i:min(j, i+MaxFileProblems)] {
			p.Message, p.Fix, p.Path = cutString(p.Message, maxProblemText), cutString(p.Fix, maxProblemText), cutString(p.Path, maxProblemText)
			out = append(out, p)
		}
		if more := j - i - MaxFileProblems; more > 0 {
			sev := SeverityWarning
			for _, p := range ps[i+MaxFileProblems : j] {
				if p.Severity == SeverityError {
					sev = SeverityError
				}
			}
			out = append(out, Problem{File: ps[i].File, Message: fmt.Sprintf("%d more problems are not listed", more), Fix: "fix the first ones and load the plugin again", Severity: sev, Pass: ps[j-1].Pass})
		}
		i = j
	}
	return out
}

// Format lists problems grouped by file, as section 5.8 of
// docs/PLUGIN_UI.md shows them.
func Format(ps []Problem) string {
	var b strings.Builder
	for i := 0; i < len(ps); {
		j := i
		for j < len(ps) && ps[j].File == ps[i].File {
			j++
		}
		fmt.Fprintf(&b, "%s: %d %s\n", ps[i].File, j-i, plural(j-i, "problem"))
		for _, p := range ps[i:j] {
			pos := ""
			if p.Line > 0 {
				pos = fmt.Sprintf("%d:%d", p.Line, p.Column)
			}
			sev := ""
			if p.Severity == SeverityWarning {
				sev = "warning: "
			}
			path := ""
			if p.Path != "" {
				path = p.Path + ": "
			}
			fmt.Fprintf(&b, "  %-6s %s%s%s\n", pos, sev, path, p.Text())
		}
		i = j
	}
	return b.String()
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// nearest returns the candidate closest to s by edit distance, when it is
// close enough to be a likely typo, else "".
func nearest(s string, candidates []string) string {
	best, bestD := "", -1
	ls := strings.ToLower(s)
	for _, c := range candidates {
		d := distance(ls, strings.ToLower(c))
		if bestD < 0 || d < bestD || (d == bestD && c < best) {
			best, bestD = c, d
		}
	}
	if bestD < 0 {
		return ""
	}
	limit := max(1, min(len(s), len(best))/3)
	if bestD <= limit {
		return best
	}
	for _, c := range candidates {
		lc := strings.ToLower(c)
		if len(s) >= 3 && len(c) >= 3 && (strings.HasPrefix(lc, ls) || strings.HasPrefix(ls, lc)) {
			return c
		}
	}
	return ""
}

// distance is the Damerau-Levenshtein (optimal string alignment) distance.
func distance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	if len(ra) > 64 || len(rb) > 64 {
		if a == b {
			return 0
		}
		return 64
	}
	d := make([][]int, len(ra)+1)
	for i := range d {
		d[i] = make([]int, len(rb)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(ra); i++ {
		for j := 1; j <= len(rb); j++ {
			c := 1
			if ra[i-1] == rb[j-1] {
				c = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+c)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(ra)][len(rb)]
}

// didYouMean is a fix suggesting the nearest candidate, or "".
func didYouMean(s string, candidates []string) string {
	if n := nearest(s, candidates); n != "" && n != s {
		return fmt.Sprintf("did you mean %s?", n)
	}
	return ""
}

// DidYouMean is didYouMean, for the files beside templates.
func DidYouMean(s string, candidates []string) string { return didYouMean(s, candidates) }

// listWords joins words for a message, eliding the middle of a long list.
func listWords(words []string) string {
	if len(words) > 12 {
		return strings.Join(words[:6], ", ") + ", …, " + strings.Join(words[len(words)-3:], ", ")
	}
	return strings.Join(words, ", ")
}
