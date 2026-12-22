package editor

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestFolds_GoThroughEdits(t *testing.T) {
	folded := func() *Session {
		s := open(object)
		s.Fold(line(s, "  labels"), true)
		s.Fold(line(s, "  - args"), true)
		return s
	}
	const labels, args = "  labels: …", "  - args: …"
	for _, c := range []struct {
		name string
		edit func(s *Session)
		want []string // of the two folds
	}{
		{"a line above", func(s *Session) { s.Doc.SetCursor(at(s, "kind", 0), false); s.Doc.Type("\n") }, []string{labels, args}},
		{"lines above gone", func(s *Session) { s.Doc.SelectRange(0, at(s, "metadata", 0)); s.Doc.Backspace() }, []string{labels, args}},
		{"between them", func(s *Session) { s.Doc.SetCursor(at(s, "name: web-1", 0), false); s.Doc.Paste("a: b\n  c: d\n  ") }, []string{labels, args}},
		{"below", func(s *Session) { s.Doc.SetCursor(s.Doc.Text().Len(), false); s.Doc.Paste("x: 1\ny: 2\n") }, []string{labels, args}},
		{"its own line", func(s *Session) { s.Doc.SetCursor(at(s, "labels", 6), false); s.Doc.Type("s") }, []string{"  labelss: …", args}},
		{"both ends at once", func(s *Session) {
			s.Doc.SetCursor(at(s, "v1", 2), false)
			s.Doc.AddCursor(at(s, "Running", 7))
			s.Doc.Type("x")
		}, []string{labels, args}},
		{"inside one", func(s *Session) {
			s.Doc.ReplaceMany([][2]int{{at(s, "web\n", 0), at(s, "web\n", 3)}}, []string{"a\n    b: c"}, "replace")
		}, []string{labels, args}},
		// What is under the line is not the same any more.
		{"a new line at its end", func(s *Session) { s.Doc.SetCursor(at(s, "labels:", 7), false); s.Doc.Type("\n") }, []string{args}},
		{"its end gone", func(s *Session) { s.Doc.SelectRange(at(s, "team", 0), at(s, "spec", 0)); s.Doc.Backspace() }, []string{args}},
		{"all of it gone", func(s *Session) {
			s.Doc.SelectRange(at(s, "  labels", 0), at(s, "  name: web-1", 0))
			s.Doc.Backspace()
		}, []string{args}},
	} {
		s := folded()
		hidden := s.Rows.Count()
		c.edit(s)
		var marks []string
		for _, row := range shown(s) {
			if len(row) > 3 && row[len(row)-len("…"):] == "…" {
				marks = append(marks, row)
			}
		}
		testza.AssertEqual(t, c.want, marks, c.name)
		// What each hides is what is under it.
		s.Rows.Each(0, s.Rows.Count()-1, func(_ int, r Row) {
			if r.Hides > 0 {
				testza.AssertEqual(t, s.HL.Body(r.Line), r.Line+r.Hides, c.name)
			}
		})
		s.Doc.Undo()
		if len(c.want) == 2 {
			testza.AssertEqual(t, hidden, s.Rows.Count(), "%s, undone", c.name)
		}
	}
}

// Rows that went through edits are those that a new text would have.
func TestRows_AfterEdits(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	s := open(object)
	s.Rows.Wrap(12)
	for range 400 {
		randomCommand(rng, s.Doc)
		fresh := open(s.Doc.Text().String())
		fresh.Rows.Wrap(12)
		if !slices.Equal(shown(fresh), shown(s)) {
			t.Fatalf("not the rows of\n%s", s.Doc.Text().String())
		}
	}
}
