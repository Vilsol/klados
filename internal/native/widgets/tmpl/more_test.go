package tmpl

import (
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
)

// entries are n of total in a list of some kind, whose window may ask for next.
func entries(kind string, n, total, next int) string {
	var items []string
	for i := range n {
		items = append(items, map[string]string{
			"repeat":   fmt.Sprintf(`{"k":"%d","blocks":[{"t":"fields","k":"0[%d]","items":[{"label":"Entry","value":{"t":"text","text":"entry %d","copy":"c"}}]}]}`, i, i, i),
			"list":     fmt.Sprintf(`{"k":"%d","title":"entry %d","ref":{"kind":"Pod","name":"p%d","gvr":"core.v1.pods"}}`, i, i, i),
			"timeline": fmt.Sprintf(`{"k":"%d","title":"entry %d","time":"2026-12-20T11:00:00Z","ref":{"kind":"Pod","name":"p%d","gvr":"core.v1.pods"}}`, i, i, i),
			"table":    fmt.Sprintf(`{"k":"%d","cells":[{"t":"text","text":"entry %d"}]}`, i, i),
			"chips":    fmt.Sprintf(`{"text":"entry %d","ref":{"kind":"Pod","name":"p%d","gvr":"core.v1.pods"}}`, i, i),
			"labels":   fmt.Sprintf(`{"key":"entry%d","value":"x"}`, i),
		}[kind])
	}
	more := ""
	if total > n {
		more = fmt.Sprintf(`,"more":%d`, total-n)
	}
	if next > 0 {
		more += fmt.Sprintf(`,"next":%d`, next)
	}
	all := strings.Join(items, ",")
	switch kind {
	case "chips", "labels":
		return page(fieldsOf("0", "Things", fmt.Sprintf(`{"t":%q,"k":"0.0","items":[%s]%s}`, kind, all, more)))
	case "table":
		return page(fmt.Sprintf(`{"t":"table","k":"0","total":%d,"columns":[{"label":"Name"}],"rows":[%s]%s}`, total, all, more))
	}
	return page(fmt.Sprintf(`{"t":%q,"k":"0","total":%d,"items":[%s]%s}`, kind, total, all, more))
}

// The entries that a user asks for come below those that are there, once, and
// the keyboard goes on from the first of them.
func TestShowMore(t *testing.T) {
	for _, c := range []struct{ kind, id, k, first, of string }{
		{"repeat", "panel:0", "0", "Show 2 more", "of 3"}, {"list", "panel:0", "0", "Show 2 more", "of 3"}, {"timeline", "panel:0", "0", "Show 2 more", "of 3"},
		{"table", "panel:0", "0", "Show 2 more", "of 3. Sorting and search see only the 2 rows here."},
		{"chips", "panel:0:f-Things", "0.0", "+3 more", ""}, {"labels", "panel:0:f-Things", "0.0", "+3 more", ""},
	} {
		t.Run(c.kind, func(t *testing.T) {
			r := newRig(t, 600, 600, entries(c.kind, 2, 5, 4))
			testza.AssertTrue(t, r.hears(gui.AccessRoleButton, c.first) != nil && (c.of == "" || r.reads(c.of)))
			r.w.SetFocus(c.id + ":more")
			r.key(c.id+":more", gui.KeyEnter)
			r.key(c.id+":more", gui.KeyEnter)
			testza.AssertEqual(t, []string{"tab " + c.k + " 4"}, r.done, "asked once")

			lands := func(from string) {
				t.Helper()
				if c.kind == "table" { // which scrolls by itself, so the button stays
					testza.AssertEqual(t, c.id+":more", r.w.FocusID())
					return
				}
				testza.AssertEqual(t, c.id+":seam", r.w.FocusID())
				testza.AssertTrue(t, r.hears(gui.AccessRoleGroup, from) != nil)
				testza.AssertNoError(t, r.w.TestKey(c.id+":seam", gui.KeyTab, gui.ModNone))
				r.frames(2)
				testza.AssertNotEqual(t, c.id+":seam", r.w.FocusID())
				testza.AssertNotEqual(t, c.id+":more", r.w.FocusID(), "into the entry")
				testza.AssertTrue(t, r.hears(gui.AccessRoleGroup, from) == nil)
			}
			r.set(entries(c.kind, 4, 5, 5))
			r.frames(3)
			lands("2 more, from here on")

			r.done = nil
			r.w.SetFocus(c.id + ":more")
			r.key(c.id+":more", gui.KeyEnter)
			testza.AssertEqual(t, []string{"tab " + c.k + " 5"}, r.done)
			r.set(entries(c.kind, 5, 5, 0))
			r.frames(3)
			testza.AssertTrue(t, r.hears(gui.AccessRoleButton, "Show 1 more") == nil)
			if c.of != "" {
				testza.AssertTrue(t, r.reads("All 5 are shown"))
			}
			lands("1 more, from here on")
		})
	}
}

// Where no more fit there is no button; the host says why.
func TestNoMore(t *testing.T) {
	r := newRig(t, 600, 600, strings.Replace(entries("repeat", 2, 5000, 0), `]}`, `],"notices":["No more than 2 entries of a list fit in this view."]}`, 1))
	testza.AssertTrue(t, r.reads("4,998 more not shown"))
	r = newRig(t, 600, 600, entries("list", 2, 5, 0))
	testza.AssertTrue(t, r.reads("3 more not shown") && r.hears(gui.AccessRoleButton, "Show 2 more") == nil)
}

// Of a long list what is far from the screen is room, and nobody can tell.
func TestLongList(t *testing.T) {
	const tabs = 199 // from the first
	for _, kind := range []string{"repeat", "list", "timeline"} {
		t.Run(kind, func(t *testing.T) {
			r := newRig(t, 600, 400, entries(kind, 1000, 1000, 0))
			size := func() float32 {
				l, ok := r.w.TestRender(nil).FindByID("page")
				testza.AssertTrue(t, ok)
				return l.Children[0].Shape.Height
			}
			text := func(i int) bool { return strings.Contains(r.outline(), fmt.Sprintf("entry %d\n", i)) }
			high := size()
			testza.AssertTrue(t, text(0) && !text(500) && len(r.desk.nodes) < 500, len(r.desk.nodes))

			// A jump shows what is there in its first frame.
			r.w.ScrollVerticalTo("page", -high/2)
			r.w.InvalidateLayout()
			testza.AssertTrue(t, r.w.FrameFn())
			testza.AssertTrue(t, text(500) && !text(0) && !text(999))
			testza.AssertEqual(t, high, size())

			// The keyboard goes through all of them.
			r.w.ScrollVerticalTo("page", 0)
			r.w.InvalidateLayout()
			r.frames(2)
			seen := map[string]bool{}
			for range tabs + 1 {
				r.w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: gui.KeyTab})
				r.frames(1)
				seen[r.w.FocusID()] = true
			}
			testza.AssertTrue(t, len(seen) > tabs, len(seen))
			testza.AssertTrue(t, text(tabs), r.w.FocusID())
			r.frames(2)
			to, _ := r.w.TestRender(nil).FindByID(r.w.FocusID())
			testza.AssertInRange(t, to.Shape.Y, 0, 400-to.Shape.Height, "on the screen")
		})
	}
}

// The arrows go from title to title of a list, and End to the last, drawn or not.
func TestLongListKeys(t *testing.T) {
	r := newRig(t, 600, 400, entries("list", 1000, 1000, 0))
	r.key("panel:0:0:title:open", gui.KeyEnd)
	r.frames(3)
	testza.AssertEqual(t, "panel:0:999:title:open", r.w.FocusID())
	testza.AssertTrue(t, strings.Contains(r.outline(), "entry 999\n"))
	to, ok := r.w.TestRender(nil).FindByID("panel:0:999:title:open")
	testza.AssertTrue(t, ok && to.Shape.Y > 0 && to.Shape.Y < 400)
	r.key("panel:0:999:title:open", gui.KeyHome)
	r.frames(3)
	testza.AssertInRange(t, r.w.ScrollVerticalOffset("page"), -20, 0)
}

// outline is all that a screen reader is told, by line.
func (r *rig) outline() string {
	var b strings.Builder
	for _, n := range r.desk.nodes {
		b.WriteString(n.Label + "\n")
	}
	return b.String()
}
