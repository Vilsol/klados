package list

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	core "github.com/Vilsol/klados/internal/ui/list"
)

func columnIDs(l *List) (out []string) {
	for _, c := range l.T.Columns() {
		out = append(out, c.ID)
	}
	return out
}

func narrow(t *testing.T) *rig {
	r := openList(t, startEngine(t, "pods=30"), synthetic.GVRPods, 700, 400)
	r.live(30)
	return r
}

func TestScrollingSideways(t *testing.T) {
	r := narrow(t)
	left := func(id string, e gui.Event) float32 {
		s := r.shape(id)
		before := r.l.T.Left()
		e.Type, e.MouseX, e.MouseY = gui.EventMouseScroll, s.X+20, s.Y+10
		r.event(e)
		return r.l.T.Left() - before
	}
	wheel := gui.Event{ScrollY: -3, Modifiers: gui.ModShift}
	testza.AssertGreater(t, left("list:body-main", wheel), float32(0))
	testza.AssertEqual(t, float64(0), r.l.T.Top())
	testza.AssertGreater(t, left("list:head-main", wheel), float32(0), "over the titles")
	testza.AssertLess(t, left("list:body-pinned", gui.Event{ScrollX: 1}), float32(0), "a wheel that tilts")
	testza.AssertGreater(t, left("list:body-main", gui.Event{ScrollX: -0.4, ScrollPrecise: true}), float32(0), "a trackpad")

	// What the title says and where the cells are drawn is the same place.
	r.w.FrameFn()
	for i, s := range r.l.T.Spans() {
		sh := r.shape(r.l.titleID(columnIDs(r.l)[i]))
		x := s.X
		if !s.Held {
			x += r.l.T.PinnedWidth() - r.l.T.Left()
		}
		if x >= r.l.T.PinnedWidth() && x+s.W <= r.l.width {
			testza.AssertEqual(t, r.l.headX+x, sh.X)
			testza.AssertEqual(t, s.W, sh.Width)
		}
	}
}

// Held at the edge, a column scrolls the others until it is where it is to go.
func TestAColumnIsCarriedToTheEnd(t *testing.T) {
	r := narrow(t)
	testza.AssertEqual(t, "Namespace", columnIDs(r.l)[1])
	s, body := r.shape("list:col:Namespace"), r.shape("list:body-main")
	mouse := func(kind gui.EventType, x float32) {
		r.event(gui.Event{Type: kind, MouseButton: gui.MouseLeft, MouseX: x, MouseY: s.Y + 5})
	}
	mouse(gui.EventMouseDown, s.X+20)
	mouse(gui.EventMouseMove, s.X+23)
	testza.AssertNil(t, r.l.moving, "a hand that shakes drags nothing")
	mouse(gui.EventMouseMove, body.X+body.Width-10)
	r.until("the last column", func() bool {
		_, line := r.l.dropAt()
		size, content := r.l.across()
		return r.l.T.Left() == float32(content-size) && line > 0
	})
	mouse(gui.EventMouseUp, body.X+body.Width-10)
	testza.AssertEqual(t, "Namespace", columnIDs(r.l)[len(columnIDs(r.l))-1])
	testza.AssertNil(t, r.l.moving)
	draws := r.l.Draws
	for range 5 {
		r.w.FrameFn()
	}
	testza.AssertEqual(t, draws, r.l.Draws, "it is over")
}

func TestTheKeysReachColumnsOutOfView(t *testing.T) {
	r := narrow(t)
	key := func(k gui.KeyCode, mods gui.Modifier) {
		t.Helper()
		testza.AssertNoError(t, r.w.TestKey(r.w.FocusID(), k, mods))
		r.w.FrameFn()
	}
	cols := columnIDs(r.l)
	r.w.SetFocus("list:col:" + cols[1])
	for range len(cols) {
		key(gui.KeyRight, gui.ModNone)
		i := r.l.columnOf(r.l.focusedCol)
		from, to := r.l.titleSpan(i)
		testza.AssertEqual(t, r.l.T.Spans()[i].W, to-from, r.l.focusedCol+" is all in view")
	}
	testza.AssertEqual(t, cols[len(cols)-1], r.l.focusedCol)
	key(gui.KeyLeft, gui.ModCtrl)
	testza.AssertEqual(t, len(cols)-2, r.l.columnOf(r.l.focusedCol), "the keyboard stays with the column")
	key(gui.KeyHome, gui.ModNone)
	key(gui.KeyRight, gui.ModCtrl)
	testza.AssertEqual(t, core.NameID, columnIDs(r.l)[0], "it is pinned")
}
