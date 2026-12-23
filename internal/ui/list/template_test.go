package list

import (
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

type reader func(*realtime.Record) Cell

func (r *reader) Cell(rec *realtime.Record) Cell { return (*r)(rec) }

// A template says what a cell is by more than the text of one: another tone of
// the same text is drawn, and what turns by itself is, when it does.
func TestCellsThatATemplateDescribes(t *testing.T) {
	tone := OK
	read := reader(func(rec *realtime.Record) Cell { return Cell{Kind: Badge, Text: "same", Tone: tone} })
	turning := reader(func(rec *realtime.Record) Cell {
		return Turning(Cell{Kind: Progress}, noon, func(c *Cell, now time.Time) time.Time {
			c.Text, c.Fraction = now.Sub(noon).String(), 0.5
			return now.Add(time.Minute)
		})
	})
	r := newRig(t, 3)
	r.table.SetLayout(Layout{Shown: []Column{{ID: "state", Title: "State", From: &read}, {ID: "left", Title: "Left", From: &turning, Unsorted: true}}})
	r.poll()
	row := func() (out *Row) {
		r.table.Rows(func(i int, _ float32, row *Row) {
			if i == 0 {
				out = row
			}
		})
		return out
	}
	testza.AssertEqual(t, "p000, State same", row().Label, "without what turns")
	testza.AssertFalse(t, r.set([]*realtime.Record{r.rec(name(0), 1), r.recs[1], r.recs[2]}), "nothing on screen changed")
	tone = Bad
	testza.AssertTrue(t, r.set([]*realtime.Record{r.rec(name(0), 2), r.recs[1], r.recs[2]}))
	testza.AssertEqual(t, Bad, row().Cells[0].Tone)

	first := row().Cells[1].Text
	testza.AssertFalse(t, r.table.Wake().IsZero())
	r.now = r.table.Wake().Add(time.Second)
	testza.AssertTrue(t, r.table.Poll())
	testza.AssertNotEqual(t, first, row().Cells[1].Text)

	r.table.ToggleSort("left")
	testza.AssertLen(t, r.asked, 0, "there is no order by it")
	r.table.ToggleSort("state")
	testza.AssertLen(t, r.asked, 1)
}

func TestPickOneOrNone(t *testing.T) {
	r := newRig(t, 100)
	r.table.picking = PickOne
	r.table.Pick(3)
	r.table.Pick(5)
	r.hasPicked(name(5))
	r.table.PickTo(7)
	r.table.PickAll()
	r.hasPicked(name(5))
	r.table.Pick(5)
	r.hasPicked()
	r.table.picking = PickNone
	r.table.Pick(5)
	r.hasPicked()
	testza.AssertEqual(t, name(5), r.selected())
}

// slow is a source that takes a while to answer.
type slow struct {
	*realtimetest.View
	pending bool
}

func (s *slow) Pending() bool { return s.pending }

// Whoever comes back to a list finds it where they left it.
func TestResume(t *testing.T) {
	r := newRig(t, 1000)
	r.table.ScrollTo(5000)
	r.table.Frame(300, 100)
	again := &slow{View: realtimetest.NewView(), pending: true}
	r.table.Resume(again)
	r.poll()
	testza.AssertEqual(t, names(500, 510), r.shown())
	again.pending = false
	again.SetStatus(realtime.Status{State: realtime.StateSyncing})
	r.poll()
	testza.AssertEqual(t, names(500, 510), r.shown())
	again.Set(r.recs[100:]...)
	again.SetStatus(realtime.Status{State: realtime.StateLive})
	r.poll()
	testza.AssertEqual(t, names(500, 510), r.shown(), "100 before them are gone")
	testza.AssertEqual(t, 900, r.table.Total())

	r.table.Resume(&slow{View: r.view, pending: true})
	r.table.ToggleSort("n")
	r.poll()
	r.table.src.(*slow).pending = false
	r.poll()
	testza.AssertEqual(t, names(0, 10), r.shown(), "another order starts at its top")
}

func TestTheWheelAtTheEnds(t *testing.T) {
	r := newRig(t, 100)
	testza.AssertFalse(t, r.table.ScrollBy(-30, true))
	testza.AssertTrue(t, r.table.ScrollBy(30, true))
	r.table.ScrollTo(1e9)
	testza.AssertFalse(t, r.table.ScrollBy(30, false))
	testza.AssertFalse(t, r.table.ScrollBy(30, true))
	testza.AssertTrue(t, r.table.ScrollBy(-30, false))
}
