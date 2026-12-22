package panel

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
)

const twoTabs = `blocks:
  - tabs:
      - {id: one, label: One, blocks: [{text: "first of ${metadata.name}"}]}
      - {id: two, label: Two, blocks: [{text: "second of ${metadata.name}"}]}
`

// choose makes id the chosen tab of the only tabs block.
func (win *window) choose(id string) {
	win.t.Helper()
	win.Update(realtime.PanelHost{Locale: "en", Tabs: map[string]string{win.tabsKey(): id}})
	synctest.Wait()
}

func (win *window) model() string {
	synctest.Wait()
	return string(win.Current().Model)
}

func (win *window) tabsKey() string {
	win.t.Helper()
	synctest.Wait()
	_, rest, ok := strings.Cut(string(win.Current().Model), `"t":"tabs","k":"`)
	testza.AssertTrue(win.t, ok, "the model has no tabs")
	k, _, _ := strings.Cut(rest, `"`)
	return k
}

// The chosen tab is the window's own: the others keep theirs, what the panel
// reads stays shared, and nothing goes back to loading.
func TestTabsAreTheWindowsOwn(t *testing.T) {
	scene(t, map[string]string{"t": twoTabs}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", phase("Running"))
		a, b := w.open(tab("t", "web")), w.open(tab("t", "web"))
		testza.AssertContains(t, a.model(), "first of web")
		before, watched := b.Current(), w.watched
		a.take()

		time.Sleep(Interval)
		a.choose("two")
		testza.AssertContains(t, a.model(), "second of web")
		testza.AssertNotContains(t, a.model(), "first of web")
		testza.AssertEqual(t, before, b.Current())
		testza.AssertEqual(t, watched, w.watched, "nothing is opened again")
		for _, st := range a.take() {
			testza.AssertEqual(t, realtime.PanelLive, st.Status, "nothing is loaded again")
		}

		// The action of a tab is looked for among what its window shows.
		shown, ok := w.m.Shown(a.Current().Revision)
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, "two", shown.Then.Tabs[a.tabsKey()])

		// What the window types stays, and so does the tab.
		key := a.tabsKey()
		a.input(1, typed("x"))
		time.Sleep(Interval)
		a.Update(realtime.PanelHost{Locale: "de", Tabs: map[string]string{key: "two"}})
		time.Sleep(Interval)
		synctest.Wait()
		testza.AssertContains(t, string(a.Current().Model), "second of web")
		shown, ok = w.m.Shown(a.Current().Revision)
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, uint32(1), shown.Then.Forms["f"].Rev)

		// A window opened with a choice has it from the first state on.
		req := tab("t", "web")
		req.Host.Tabs = map[string]string{key: "two"}
		c := w.open(req)
		testza.AssertContains(t, c.model(), "second of web")

		// Only hiding it is no other choice.
		time.Sleep(Interval)
		testza.AssertEqual(t, 0, w.evaluations(func() {
			c.Update(realtime.PanelHost{Locale: "en", Hidden: true, Tabs: map[string]string{key: "two"}})
			time.Sleep(time.Second)
		}))
	})
}
