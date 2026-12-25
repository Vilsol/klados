package tmpl

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
)

// hostRig is a case of the suite with a cluster.
func hostRig(t *testing.T, name string, width int) *rig {
	t.Helper()
	dir := filepath.Join(suite, "render", name)
	data, err := os.ReadFile(filepath.Join(dir, "model.json"))
	testza.AssertNoError(t, err)
	return newRigIn(t, width, 800, string(data), dir)
}

func (r *rig) counts(role gui.AccessRole) (n int) {
	for _, node := range r.desk.nodes {
		if node.Role == role {
			n++
		}
	}
	return n
}

// Events as a table where there is room for one, and the ones that somebody
// looks for.
func TestEventsBlock(t *testing.T) {
	r := hostRig(t, "host-events", 1000)
	id := "panel:0"
	rows := func() int { return r.counts(gui.AccessRoleGridCell) / len(eventColumns) }
	all := rows()
	testza.AssertNoError(t, r.w.TestClick(id+":warnings"))
	r.frames(2)
	testza.AssertEqual(t, all-2, rows(), "only the warning of three")
	testza.AssertNoError(t, r.w.TestClick(id+":warnings"))
	r.frames(2)
	testza.AssertEqual(t, all, rows())
	testza.AssertNoError(t, r.w.TestClick(id+":e-1:1"))
	testza.AssertEqual(t, []string{"open worker-1"}, r.done)

	// The last warning goes while only those are shown.
	testza.AssertNoError(t, r.w.TestClick(id+":warnings"))
	r.cluster.Remove("core.v1.events", "e-3")
	r.cluster.Changed()
	r.frames(4)
	testza.AssertEqual(t, all-3, rows())
	testza.AssertNoError(t, r.w.TestClick(id+":warnings"))
	r.frames(2)
	testza.AssertEqual(t, all-1, rows())

	narrow := hostRig(t, "host-events", 500)
	testza.AssertEqual(t, 0, narrow.counts(gui.AccessRoleGrid))
	testza.AssertEqual(t, 5, narrow.counts(gui.AccessRoleListItem))
}

// Many events take the room of a table and no more, and only those in sight are
// built; the keys scroll them.
func TestManyEvents(t *testing.T) {
	r := hostRig(t, "host-events", 1000)
	for i := range 400 {
		r.cluster.Set("core.v1.events", fmt.Sprintf(`{"metadata":{"uid":"m%d","name":"m%d","namespace":"shop"},"involvedObject":{"uid":"u-web-1"},"reason":"R%d","message":"m","lastTimestamp":"2026-12-19T10:00:00Z"}`, i, i, i))
	}
	r.cluster.Changed()
	r.frames(4)
	testza.AssertLess(t, r.counts(gui.AccessRoleGridCell)/len(eventColumns), 60)
	r.w.SetFocus("panel:0:table")
	r.frames(1)
	r.w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: gui.KeyPageDown})
	r.frames(2)
	testza.AssertTrue(t, r.w.ScrollVerticalOffset("panel:0:rows") != 0)
}

// A panel that nobody looks at reads nothing, and what it had is there at once
// when somebody does again.
func TestRest(t *testing.T) {
	r := hostRig(t, "host-owned", 600)
	testza.AssertTrue(t, r.p.Settled())
	testza.AssertTrue(t, r.cluster.Watched() > 0)
	r.p.Rest()
	testza.AssertEqual(t, 0, r.cluster.Watched())
	r.cluster.State = "syncing"
	r.w.InvalidateLayout()
	r.frames(3)
	testza.AssertTrue(t, r.cluster.Watched() > 0)
	links := r.counts(gui.AccessRoleButton)
	r.p.Rest()
	r.w.InvalidateLayout()
	r.frames(1)
	testza.AssertEqual(t, links, r.counts(gui.AccessRoleButton))

	// A block that is gone from the model reads nothing either.
	r.set(`{"model":"model/1.0","blocks":[{"t":"text","k":"0","text":"x"}]}`)
	r.frames(2)
	testza.AssertEqual(t, 0, r.cluster.Watched())
}

func TestLongAnnotation(t *testing.T) {
	r := hostRig(t, "host-object", 900)
	tall := func() float32 { return r.w.TestRender(nil).Children[0].Children[0].Shape.Height }
	short := tall()
	testza.AssertNoError(t, r.w.TestClick("panel:0.0:more-1"))
	r.frames(2)
	testza.AssertGreater(t, tall(), short)
	testza.AssertNoError(t, r.w.TestClick("panel:0.0:owner1"))
	testza.AssertEqual(t, []string{"open web"}, r.done)
}
