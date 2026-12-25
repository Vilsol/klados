package list

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

func (r *rig) types(text string) {
	r.Helper()
	testza.AssertNoError(r, r.w.TestType("list:filter", text))
}

func (r *rig) press(keys ...gui.KeyCode) {
	r.Helper()
	for _, k := range keys {
		testza.AssertNoError(r, r.w.TestKey("list:filter", k, gui.ModNone))
	}
}

func (r *rig) offered() (out []string) {
	for _, o := range r.l.box.Offers {
		out = append(out, o.Value)
	}
	return out
}

func (r *rig) box(words, text string) {
	r.Helper()
	var got []string
	for _, w := range r.l.box.Words {
		got = append(got, w.Label())
	}
	testza.AssertEqual(r, words, strings.Join(got, " "))
	testza.AssertEqual(r, text, r.l.box.Text)
}

func TestTheFilterBox(t *testing.T) {
	r := openList(t, startEngine(t, "pods=60,namespaces=3,churn=0"), synthetic.GVRPods, 1000, 500)
	r.live(60)

	// With nothing typed the qualifiers are offered, none is taken by itself.
	r.l.FocusFilter(r.w)
	r.w.FrameFn()
	testza.AssertEqual(t, []string{"label:", "annotation:", "name:", "namespace:", "column:"}, r.offered())
	r.press(gui.KeyEnter)
	testza.AssertTrue(t, r.w.IsFocus("list:rows"))
	testza.AssertEqual(t, 0, len(r.offered()))
	r.l.FocusFilter(r.w)
	r.w.FrameFn()
	r.press(gui.KeyTab)
	testza.AssertFalse(t, r.w.IsFocus("list:filter"))
	testza.AssertEqual(t, "", r.l.T.Filter())
	testza.AssertEqual(t, 0, len(r.offered()))

	// A value by the keys: Tab and Enter take one, the arrows go round.
	r.types("ns")
	testza.AssertEqual(t, []string{"namespace:"}, r.offered())
	r.press(gui.KeyTab)
	r.box("", "namespace:")
	r.until("the namespaces", func() bool { return len(r.offered()) == 3 })
	last := r.offered()[2]
	r.press(gui.KeyDown, gui.KeyUp, gui.KeyUp)
	testza.AssertEqual(t, 2, r.l.box.At)
	r.press(gui.KeyEnter)
	r.box("ns:"+last, "")
	r.until("its pods", func() bool { return r.l.T.Total() == 20 })

	// Escape: first the suggestions, then the filter, then the box.
	testza.AssertEqual(t, 5, len(r.offered()))
	r.press(gui.KeyEscape)
	testza.AssertEqual(t, 0, len(r.offered()))
	r.box("ns:"+last, "")
	r.press(gui.KeyEscape)
	r.box("", "")
	testza.AssertTrue(t, r.w.IsFocus("list:filter"))
	r.press(gui.KeyEscape)
	testza.AssertTrue(t, r.w.IsFocus("list:rows"))
	r.until("all rows", func() bool { return r.l.T.Total() == 60 })

	// By the mouse.
	r.types("la")
	testza.AssertNoError(t, r.w.TestClick("list:offer-0"))
	testza.AssertTrue(t, r.w.IsFocus("list:filter"))
	r.until("the labels", func() bool { return len(r.offered()) > 0 })
	key := r.offered()[0]
	testza.AssertNoError(t, r.w.TestClick("list:offer-0"))
	r.box("", "label:"+key+"=")
	r.until("its values", func() bool { return len(r.offered()) > 0 })
	value := r.offered()[0]
	testza.AssertNoError(t, r.w.TestClick("list:offer-0"))
	r.box("l:"+key+"="+value, "")
	r.types("-a b")
	r.box("l:"+key+"="+value+" -a", "b")
	testza.AssertNoError(t, r.w.TestClick("list:drop-0"))
	r.box("-a", "b")
	r.press(gui.KeyBackspace)
	testza.AssertTrue(t, r.l.WordBefore())
	r.l.DropWord(r.w)
	r.box("", "")

	// What cannot be asked for leaves the rows.
	r.types("(")
	r.until("the reason", func() bool { return r.l.T.Refused() != "" })
	r.w.TestRender(nil)
	testza.AssertTrue(t, r.shows("Parentheses are not supported"))
	testza.AssertEqual(t, 60, r.l.T.Total())
	testza.AssertNoError(t, r.w.TestClick("list:clear"))
	r.until("no reason", func() bool { return r.l.T.Refused() == "" })
}

// Escape takes suggestions away also when they are still on their way, and not
// the filter that the user just typed.
func TestTheFilterBox_EscapeBeforeTheSuggestions(t *testing.T) {
	r := openList(t, startEngine(t, "pods=60,namespaces=3,churn=0"), synthetic.GVRPods, 1000, 500)
	r.live(60)
	var answer func([]realtime.FacetResult)
	r.l.opt.Facets = func(_ []realtime.FacetRequest, fn func([]realtime.FacetResult)) { answer = fn }

	r.l.FocusFilter(r.w)
	r.types("web ns:n")
	r.box("web", "ns:n")
	r.press(gui.KeyEscape)
	r.box("web", "ns:n")
	answer([]realtime.FacetResult{{Values: []realtime.FacetValue{{Value: "ns-001", Count: 1}}}})
	testza.AssertEqual(t, 0, len(r.offered()))
	r.press(gui.KeyEscape)
	r.box("", "")
}

// Keys that come faster than frames are drawn go into the box as they are.
func TestTheFilterBox_KeysOfOneFrame(t *testing.T) {
	r := openList(t, startEngine(t, "pods=5,churn=0"), synthetic.GVRPods, 1000, 400)
	r.l.FocusFilter(r.w)
	r.w.FrameFn()
	for _, c := range `a l:b "c d" e` {
		r.w.EventFn(&gui.Event{Type: gui.EventChar, CharCode: uint32(c)})
	}
	r.w.FrameFn()
	r.box("a l:b c d", "e")
	testza.AssertEqual(t, `a l:b "c d" e`, r.l.T.Filter())
}

// The hint in the empty box is cut where there is no room for it, and does not
// push the box over what stands beside it.
func TestTheFilterBox_InANarrowList(t *testing.T) {
	r := openList(t, startEngine(t, "pods=60,namespaces=3,churn=0"), synthetic.GVRPods, 505, 420)
	r.live(60)
	box, status := r.shape("list:box"), r.shape("list:status")
	testza.AssertLessOrEqual(t, box.X+box.Width, status.X)
}
