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
	testza.AssertEqual(t, r.shape("list:body-main").X, r.shape("list:head-main").X)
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
	carried := columnIDs(r.l)[1]
	s, body := r.shape(r.l.titleID(carried)), r.shape("list:body-main")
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
	testza.AssertEqual(t, carried, columnIDs(r.l)[len(columnIDs(r.l))-1])
	testza.AssertNil(t, r.l.moving)
	draws := r.l.Draws
	for range 5 {
		r.w.FrameFn()
	}
	testza.AssertEqual(t, draws, r.l.Draws, "it is over")
}

// The line is where the column would go, and there is none where it is now.
func TestWhereAColumnWouldGo(t *testing.T) {
	r := newRig(t, 1000, 300, core.Options{Layout: core.Layout{Shown: []core.Column{
		{ID: core.NameID, Pinned: true, Fixed: true, Width: 100}, {ID: "a", Fixed: true, Width: 100}, {ID: "b", Fixed: true, Width: 100}, {ID: "c", Fixed: true, Width: 100},
	}}})
	r.w.FrameFn()
	r.w.FrameFn()
	type drop struct {
		to   int
		line float32
	}
	at := func(id string, x float32) drop {
		r.l.moving = &moving{id: id, x: r.l.px.gutter + x}
		to, line := r.l.dropAt()
		return drop{to, line}
	}
	testza.AssertEqual(t, drop{0, -1}, at("a", 140))
	testza.AssertEqual(t, drop{0, -1}, at("a", 240))
	testza.AssertEqual(t, drop{1, 200}, at("a", 260))
	testza.AssertEqual(t, drop{2, 300}, at("a", 900))
	testza.AssertEqual(t, drop{0, 0}, at("c", 10))
	testza.AssertEqual(t, drop{1, 100}, at("c", 160))
	testza.AssertEqual(t, drop{2, -1}, at("c", 260))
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

// While an edge is dragged no column changes its place under the mouse. They stand as
// there is room for them once it is let go of.
func TestDraggingAnEdgeWithoutRoom(t *testing.T) {
	r := openList(t, startEngine(t, "pods=30"), synthetic.GVRPods, 900, 400)
	r.live(30)
	width := func(id string) float32 { return r.l.T.Spans()[r.l.columnOf(id)].W }
	was, status := width("Namespace"), width("Status")
	col := r.shape("list:col:Namespace")
	x, y := col.X+col.Width-2, col.Y+10
	before := columnIDs(r.l)
	r.mouse(gui.EventMouseDown, x, y)
	for _, by := range []float32{100, 200, 210} {
		r.mouse(gui.EventMouseMove, x+by, y)
		testza.AssertEqual(t, before, columnIDs(r.l))
		testza.AssertEqual(t, was+by, width("Namespace"))
	}
	r.mouse(gui.EventMouseUp, x+210, y)
	testza.AssertEqual(t, []string{"Name", "Status"}, columnIDs(r.l)[:2], "they changed places")
	testza.AssertEqual(t, was+210, width("Namespace"))
	testza.AssertEqual(t, status, width("Status"))
}
