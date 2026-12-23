package list

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

// News come at the top, and there only what the user selected holds its place.
func TestTable_FollowsTheNewestAtTheTop(t *testing.T) {
	r := newRig(t, 100)
	r.table.follows = true
	r.table.Point(5)
	r.insert(0, "new-1")
	testza.AssertEqual(t, 0.0, r.table.Top())

	r.table.ScrollTo(100)
	r.table.Point(5)
	r.insert(0, "new-2")
	testza.AssertEqual(t, 110.0, r.table.Top(), "who has scrolled reads")

	r.table.ScrollTo(0)
	r.poll()
	r.table.Select(1)
	r.table.Point(5)
	r.insert(0, "new-3")
	testza.AssertEqual(t, 10.0, r.table.Top())

	r.table.ClearSelection()
	r.table.ScrollTo(0)
	r.insert(0, "new-4")
	testza.AssertEqual(t, 0.0, r.table.Top())
}
