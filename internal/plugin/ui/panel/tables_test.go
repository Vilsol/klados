package panel

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
)

const inventory = `blocks:
  - table:
      rows: "status.items"
      paged: true
      rowKey: row
      columns: [{label: Name, value: {text: row}}]
      rowActions: [{label: Copy, copy: row}]
      expand: {blocks: [{text: "more of ${row}"}]}
`

func items(from, to int) map[string]any {
	var out []any
	for i := from; i < to; i++ {
		out = append(out, fmt.Sprintf("item-%d", i))
	}
	return map[string]any{"status": map[string]any{"items": out}}
}

func (win *window) turn(at realtime.PanelTable) {
	win.t.Helper()
	win.Update(realtime.PanelHost{Locale: "en", Tables: map[string]realtime.PanelTable{"0": at}})
	time.Sleep(Interval)
	synctest.Wait()
}

// page is the window of the only table, and its first and last row.
func (win *window) page() string {
	win.t.Helper()
	synctest.Wait()
	var m struct {
		Blocks []struct {
			Window ui.Window
			Rows   []struct {
				K        string
				Expanded []struct{ Text string }
			}
		}
	}
	testza.AssertNoError(win.t, json.Unmarshal(win.Current().Model, &m))
	b := m.Blocks[0]
	out := fmt.Sprintf("%d+%d of %d", b.Window.Offset, b.Window.Count, b.Window.Found)
	if n := len(b.Rows); n > 0 {
		out += ": " + strings.TrimPrefix(b.Rows[0].K, "item-") + " to " + strings.TrimPrefix(b.Rows[n-1].K, "item-")
	}
	for _, r := range b.Rows {
		for _, x := range r.Expanded {
			out += ", " + x.Text
		}
	}
	return out
}

func TestPagedTableOfAWindow(t *testing.T) {
	scene(t, map[string]string{"t": inventory}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", items(0, 1000))
		a, b, c := w.open(tab("t", "web")), w.open(tab("t", "web")), w.open(tab("t", "web"))
		testza.AssertEqual(t, "0+100 of 1000: 0 to 99", a.page())
		before, panels := b.Current(), w.m.Stats().Panels

		a.turn(realtime.PanelTable{Offset: 300, Count: 50})
		testza.AssertEqual(t, "300+50 of 1000: 300 to 349", a.page())
		testza.AssertEqual(t, before, b.Current(), "another window keeps its page")

		// What two windows ask for alike is worked out once.
		testza.AssertEqual(t, 0, w.evaluations(func() { c.turn(realtime.PanelTable{Offset: 300, Count: 50}) }))
		testza.AssertEqual(t, a.Current(), c.Current())
		testza.AssertEqual(t, panels+1, w.m.Stats().Panels)
		c.turn(realtime.PanelTable{Sort: "-name", Search: "7", Count: 2})
		testza.AssertEqual(t, "0+2 of 271: 997 to 987", c.page())
		testza.AssertEqual(t, "300+50 of 1000: 300 to 349", a.page())
		c.turn(realtime.PanelTable{Expanded: []string{"item-3"}})
		testza.AssertEqual(t, "0+100 of 1000: 0 to 99, more of item-3", c.page())

		// Rows that come before the page do not move it, again and again.
		for i := range 3 {
			w.put(pod("web"), "u1", items(-10*(i+1), 1000))
			time.Sleep(time.Second)
			testza.AssertEqual(t, fmt.Sprintf("%d+50 of %d: 300 to 349", 300+10*(i+1), 1000+10*(i+1)), a.page())
			testza.AssertEqual(t, fmt.Sprintf("0+100 of %d: %d to %d", 1000+10*(i+1), -10*(i+1), 99-10*(i+1)), b.page())
		}
		// Nor what the window does elsewhere; another page is where it says.
		a.Update(realtime.PanelHost{Locale: "en", Tabs: map[string]string{"x": "y"}, Tables: map[string]realtime.PanelTable{"0": {Offset: 300, Count: 50}}})
		time.Sleep(Interval)
		testza.AssertEqual(t, "330+50 of 1030: 300 to 349", a.page())

		// Unless it is asked for anew.
		a.turn(realtime.PanelTable{Offset: 300, Count: 50, Again: 1})
		testza.AssertEqual(t, "300+50 of 1030: 270 to 319", a.page())

		// The action of a row is found on the page that the window shows.
		shown, ok := w.m.Shown(a.Current().Revision)
		testza.AssertTrue(t, ok)
		r, err := ui.ResolveAction(t.Context(), shown.Template, "", shown.Then, "0[item-300]:copy", nil)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, "item-300", r.Effect.Text)

		a.turn(realtime.PanelTable{Offset: 380, Count: 50})
		testza.AssertEqual(t, "380+50 of 1030: 350 to 399", a.page())
	})
}

// Sorted as they were, the rows are the same model. What the window shows is known all
// the same for as long as it does, whoever drew it first.
func TestShownOutlivesAnAdditionThatChangesNothing(t *testing.T) {
	scene(t, map[string]string{"t": inventory}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", items(0, 9))
		a, b := w.open(tab("t", "web")), w.open(tab("t", "web"))
		time.Sleep(Interval)
		was := a.Current()
		for i, win := range []*window{a, b} {
			win.turn(realtime.PanelTable{Sort: "name", Count: 50 + i})
			testza.AssertEqual(t, string(was.Model), string(win.Current().Model))
		}
		time.Sleep(2 * remembered)
		for _, win := range []*window{a, b} {
			_, ok := w.m.Shown(win.Current().Revision)
			testza.AssertTrue(t, ok)
		}
	})
}
