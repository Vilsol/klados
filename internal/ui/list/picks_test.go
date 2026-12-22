package list

import (
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
)

func (r *rig) picked() (out []string) {
	for _, k := range r.table.Picks() {
		out = append(out, k.UID)
	}
	return out
}

func (r *rig) hasPicked(uids ...string) {
	r.Helper()
	testza.AssertEqual(r.T, uids, r.picked())
	testza.AssertEqual(r.T, len(uids), r.table.PickedCount())
	for _, k := range r.shown() {
		testza.AssertEqual(r.T, slices.Contains(uids, k), r.table.IsPicked(k), k)
	}
}

// row is the number of the row of an object on screen.
func (r *rig) row(uid string) (at int) {
	r.table.Rows(func(i int, _ float32, row *Row) {
		if row.Key.UID == uid {
			at = i
		}
	})
	return at
}

func TestPickOneByOneAndRanges(t *testing.T) {
	r := newRig(t, 1000)
	r.table.Pick(3)
	r.table.Pick(5)
	r.table.Pick(3)
	r.hasPicked(name(5))
	testza.AssertEqual(t, name(3), r.selected())

	r.table.Pick(1)
	r.table.PickTo(3)
	r.hasPicked(name(1), name(2), name(3), name(5))
	r.table.PickTo(0) // the same range, to another end
	r.hasPicked(name(0), name(1), name(5))

	r.table.Unpick()
	r.hasPicked()
	r.table.Select(4)
	r.table.PickTo(6)
	r.hasPicked(name(4), name(5), name(6))
}

func TestPickWithTheKeysReachesWhatIsNotLoaded(t *testing.T) {
	r := newRig(t, 1000)
	r.table.Select(2)
	r.table.MovePicking(Down)
	r.table.MovePicking(Down)
	r.hasPicked(names(2, 5)...)
	r.table.MovePicking(Up)
	r.hasPicked(names(2, 4)...)
	r.table.MovePicking(End)
	testza.AssertEqual(t, 998, r.table.PickedCount())
	testza.AssertEqual(t, names(2, 1000), r.picked())
}

func TestPickAllIsWhatTheQueryFinds(t *testing.T) {
	r := newRig(t, 1000)
	r.table.PickAll()
	testza.AssertTrue(t, r.table.AllPicked())
	testza.AssertEqual(t, names(0, 1000), r.picked())
	r.table.Pick(1)
	r.insert(0, "new")
	testza.AssertEqual(t, 1000, r.table.PickedCount(), "one more, one left out")
	testza.AssertEqual(t, "new", r.picked()[0])
	r.remove(name(1))
	testza.AssertEqual(t, 1000, r.table.PickedCount(), "the one left out is gone")
	r.table.SortBy("n", true)
	testza.AssertEqual(t, 1000, r.table.PickedCount(), "a sort finds the same")

	r.table.SetFilter("web")
	r.now = r.now.Add(typing)
	r.poll()
	testza.AssertEqual(t, 0, r.table.PickedCount(), "all of another query are others")
	r.table.PickAll()
	r.table.PickAll()
	testza.AssertEqual(t, 0, r.table.PickedCount())
}

// All is all of what was typed, also before it was asked for and answered.
func TestPickAllWaitsForTheFilter(t *testing.T) {
	r := newRig(t, 100)
	r.table.SetFilter("web")
	r.table.PickAll()
	testza.AssertEqual(t, "web", r.table.Filter())
	testza.AssertLen(t, r.asked[len(r.asked)-1].Filter.Terms, 1)
	testza.AssertLen(t, r.table.Picks(), 0, "nobody knows yet which")
	testza.AssertFalse(t, r.table.PicksKnown())
	r.view.Set(r.recs[:3]...)
	r.table.SetSource(r.view)
	r.poll()
	testza.AssertTrue(t, r.table.PicksKnown())
	testza.AssertEqual(t, names(0, 3), r.picked())
}

// Picks are objects: they stay wherever their rows go, and leave with them.
func TestPicksUnderChurn(t *testing.T) {
	r := newRig(t, 100)
	r.table.Pick(2)
	r.table.Pick(4)
	r.table.ScrollTo(900)
	r.poll()
	r.table.Pick(90)
	r.table.ScrollTo(0)
	r.poll()
	r.insert(0, "a", "b", "c")
	r.hasPicked(name(2), name(4), name(90))
	r.remove(name(4), "a")
	r.hasPicked(name(2), name(90))
	r.insert(2, name(4))
	r.hasPicked(name(2), name(90))

	// The end of a range is where its object is by now.
	r.table.Unpick()
	r.table.Pick(r.row(name(1)))
	r.insert(0, "d", "e")
	r.table.PickTo(r.row(name(3)))
	r.hasPicked(name(1), name(2), name(3))
}

// A list that loads again lacks rows that the cluster still has.
func TestPicksOutliveAReload(t *testing.T) {
	r := newRig(t, 100)
	r.table.Pick(2)
	all := r.recs
	r.view.SetStatus(realtime.Status{State: realtime.StateSyncing})
	r.set(nil)
	testza.AssertEqual(t, 1, r.table.PickedCount())
	r.set(all[:50])
	r.view.SetStatus(realtime.Status{State: realtime.StateLive})
	r.set(all)
	r.hasPicked(name(2))
}

// Many picks are looked for once in a while, and are right in the end.
func TestManyPicksAreLookedForLater(t *testing.T) {
	r := newRig(t, 3*manyPicks)
	r.table.Select(0)
	r.table.MovePicking(End)
	r.remove(name(0))
	r.remove(name(1))
	r.remove(name(2))
	testza.AssertTrue(t, r.table.PickedCount() > 3*manyPicks-3)
	r.now = r.table.Wake()
	r.table.Poll()
	testza.AssertEqual(t, 3*manyPicks-3, r.table.PickedCount())
	testza.AssertEqual(t, 3*manyPicks-3, len(r.table.Picks()))
}
