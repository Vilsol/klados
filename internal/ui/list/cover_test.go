package list

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

// What lies over the right end of a list moves none of its columns, and each can be
// scrolled from under it, also where the pinned one is wider than what is left.
func TestTable_Cover(t *testing.T) {
	for _, width := range []float32{1000, 700} { // one that leaves room, and one too narrow for all
		table := New(Options{Layout: Layout{Shown: []Column{{ID: NameID, Pinned: true, Grows: true}, {ID: "a", Width: 100}, {ID: "b", Width: 150}, {ID: "c", Width: 200}}}})
		table.Frame(width, 400)
		// at is where a column begins and ends in the viewport.
		at := func(i int) (from, to float32) {
			s := table.Spans()[i]
			if s.Held {
				return s.X, min(s.X+s.W, table.PinnedWidth())
			}
			from = table.PinnedWidth() + s.X - table.Left()
			return from, from + s.W
		}
		var before [4][2]float32
		for i := range before {
			before[i][0], before[i][1] = at(i)
		}
		same := func(when string) {
			t.Helper()
			for i := range before {
				from, to := at(i)
				testza.AssertEqual(t, before[i], [2]float32{from, to}, when, width, i)
			}
		}
		const covered = 500
		view := width - covered
		table.Cover(covered)
		table.Frame(view, 400)
		same("covered")
		size, content, left := table.Across()
		testza.AssertEqual(t, float32(0), left)
		testza.AssertTrue(t, content > size)

		for i := 1; i < 4; i++ {
			table.RevealColumn(i)
			from, to := at(i)
			testza.AssertTrue(t, from >= table.PinnedWidth(), width, i, from, table.PinnedWidth())
			testza.AssertTrue(t, to <= view || from == table.PinnedWidth(), width, i, to)
		}
		table.ScrollLeft(10_000)
		_, to := at(3)
		testza.AssertEqual(t, view, to, "the last one is at the edge")
		size, content, left = table.Across()
		testza.AssertEqual(t, content-size, left)
		table.RevealColumn(1)
		from, _ := at(1)
		testza.AssertEqual(t, table.PinnedWidth(), from)

		table.ScrollLeft(-10_000)
		same("scrolled back")
		table.ScrollLeft(10_000)
		table.Cover(0)
		table.Frame(width, 400)
		table.ScrollLeft(-10_000)
		same("not covered any more")
	}
}
