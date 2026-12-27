package app

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/events"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// minuteAgo is set by happened: the tests before may have taken minutes.
var minuteAgo time.Time

// happened are events of the 50 minutes before minuteAgo.
func happened() (out []uitest.Event) {
	minuteAgo = time.Now().Add(-time.Minute)
	reasons := []string{"Pulled", "Created", "Started", "Scheduled"}
	for i := range 100 {
		e := uitest.Event{
			Name: fmt.Sprintf("event-%03d", i), Namespace: fmt.Sprintf("ns-%03d", i%3), Reason: reasons[i%4], Object: fmt.Sprintf("Pod/pod-%07d", i%30),
			Message: "Container image already present on machine", Last: minuteAgo.Add(-time.Duration(i) * 30 * time.Second),
		}
		if i%10 == 0 {
			e.Type, e.Reason, e.Count, e.First = "Warning", "BackOff", int32(i+3), e.Last.Add(-10*time.Minute)
			e.Message = "Back-off restarting failed container app in pod " + e.Object + ", which was tried so often that klados has to say it in more words than there is room for in a column"
		}
		if i%25 == 3 {
			e.Object, e.Type, e.Reason, e.Message = "Node/node-0000", "Warning", "NodeNotReady", "Node node-0000 status is now: NodeNotReady"
		}
		out = append(out, e)
	}
	return out
}

func atEvents(t testing.TB, events ...uitest.Event) (*user, *uitest.Events) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(30)})
	e := m.Clusters["prod"].WriteEvents(events...)
	u := start(t, m)
	u.client.sh.OpenCluster(u.client.id("prod"))
	u.reads("grid", "Pods", "30 items, Live")
	return u, e
}

// stream opens the page of the events, which has n of them.
func stream(t testing.TB, n int, events ...uitest.Event) (*user, *uitest.Events) {
	u, e := atEvents(t, events...)
	u.click("treeitem", "Event Stream")
	u.reads("grid", "Event Stream", fmt.Sprintf("%d items, Live", n))
	return u, e
}

func eventNames(from, to int) (out []string) {
	for i := from; i < to; i++ {
		out = append(out, fmt.Sprintf("event-%03d", i))
	}
	return out
}

// lists waits for the first rows in view to be these.
func (u *user) lists(names ...string) {
	u.Helper()
	u.until(fmt.Sprint(names), func() bool {
		rows := u.items()
		return len(rows) >= len(names) && slices.Equal(rows[:len(names)], names)
	})
}

func TestEvents_FromTheSidebarThePaletteAndBack(t *testing.T) {
	u, _ := stream(t, 100, happened()...)
	u.lists(eventNames(0, 10)...)
	u.sees("group", "100 events, 14 warnings")
	u.sees("group", "Live")
	u.reads("item", "event-000", "Type Warning, Namespace ns-000, Reason BackOff, Object Pod/pod-0000000, Message Back-off restarting")
	u.isAt("grid", "Event Stream")

	u.press("Alt+Left")
	u.reads("grid", "Pods", "30 items")
	u.press("Alt+Right")
	u.lists(eventNames(0, 10)...)
	u.press("Alt+Left", "Ctrl+K")
	u.types("event stream")
	u.press("Enter")
	u.lists(eventNames(0, 10)...)
	u.isAt("grid", "Event Stream")

	// Those of the selected namespaces.
	u.press("Alt+N")
	u.types("ns-001")
	u.press("Shift+Enter")
	u.lists("event-001", "event-004", "event-007", "event-010")
	u.sees("group", "33 events, 4 warnings")
}

func TestEvents_Filters(t *testing.T) {
	u, _ := stream(t, 100, happened()...)
	u.click("switch", "Normal")
	u.lists("event-000", "event-003", "event-010", "event-020", "event-028", "event-030")
	u.sees("group", "14 of 100 events, 14 warnings")
	u.click("switch", "Normal")

	u.click("button", "Show All kinds")
	u.sees("dialog", "Choose the kinds of objects")
	u.sees("item", "Node, 4 events")
	u.types("nod")
	u.press("Enter")
	u.lists("event-003", "event-028", "event-053", "event-078")
	u.sees("group", "4 of 100 events, 4 warnings")
	u.click("button", "Show Node")
	u.press("Down", "Down", "Space", "Escape") // and those about pods
	u.sees("group", "100 of 100 events, 14 warnings")
	u.click("button", "Show 2 kinds")
	u.press("Enter")

	u.click("button", "Show All reasons")
	u.types("BACK")
	u.press("Enter")
	u.lists("event-000", "event-010", "event-020")
	u.sees("group", "10 of 100 events, 10 warnings")

	u.types("/")
	u.types("pod-0000010")
	u.lists("event-010", "event-040", "event-070")
	u.press("Escape", "Escape")
	u.isAt("grid", "Event Stream")
	u.sees("group", "10 of 100 events, 10 warnings")

	u.types("/")
	u.types("nobody has that")
	u.sees("group", "No events match what you filter by…")
	u.client.shot("events-no-match", 1)
	u.click("button", "Show all events")
	u.sees("group", "100 events, 14 warnings")
	u.isAt("grid", "Event Stream")

	u.click("button", "One row for the events of a reason…")
	u.until("a row for each", func() bool { return u.client.list.T.Total() < 100 })
	u.client.shot("events-grouped", 1)
	u.sees("group", "100 events, 14 warnings")
	u.press("Ctrl+K")
	u.types("show every event by itself")
	u.press("Enter")
	u.reads("grid", "Event Stream", "100 items")
	u.press("Ctrl+K")
	u.types("only warnings")
	u.press("Enter")
	u.sees("group", "14 of 100 events, 14 warnings")
}

func TestEvents_FollowsTheNewestAndHoldsWhatIsRead(t *testing.T) {
	u, e := stream(t, 100, happened()...)
	second := 0
	put := func(event uitest.Event) {
		second++
		event.Last = minuteAgo.Add(time.Duration(second) * time.Second)
		e.Put(event)
	}
	u.point("item", "event-003") // the pointer lies there, as it does
	put(uitest.Event{Name: "new-1"})
	u.lists("new-1", "event-000")
	u.misses("group", "Paused…")

	u.press("Down", "Down", "Down")
	at := u.wait("item", "event-001", "that is selected", func(h thing) bool { return h.State.Has(gui.AccessStateSelected) }).Y
	for i := range 5 {
		put(uitest.Event{Name: fmt.Sprint("newer-", i), Type: "Warning"})
	}
	u.sees("group", "Paused, 5 above")
	testza.AssertEqual(t, at, u.wait("item", "event-001", "", func(thing) bool { return true }).Y)
	u.sees("group", "106 events, 19 warnings")
	u.client.shot("events-paused", 1)
	u.press("Alt+E")
	u.lists("newer-4", "newer-3", "newer-2", "newer-1", "newer-0", "new-1", "event-000")
	u.misses("group", "Paused…")

	u.wheel("grid", "Event Stream", 3)
	u.sees("group", "Paused, …")
	put(uitest.Event{Name: "newest"})
	u.sees("group", "107 events, 19 warnings")
	u.click("button", "Jump to the latest events")
	u.lists("newest", "newer-4")
	u.isAt("grid", "Event Stream")

	// One that happens again is new again.
	put(uitest.Event{Name: "event-050", Count: 9})
	u.lists("event-050", "newest")
	u.reads("item", "event-050", "Count 9")
}

func TestEvents_AnEventBesideTheList(t *testing.T) {
	u, e := stream(t, 100, happened()...)
	u.press("Down", "Enter")
	u.sees("group", "Event event-000")
	u.sees("group", "Details of Event event-000")
	u.client.see("11m ago")
	u.sees("link", "Pod/pod-0000000")
	u.sees("text", "ReplicaSet/…")
	u.sees("text", "Back-off restarting failed container app in pod Pod/pod-0000000, which was tried so often that klados has to say it in more words than there is room for in a column")

	// The keyboard stays with the rows, and goes to the event with Enter.
	u.isAt("grid", "Event Stream")
	u.press("Down", "Enter")
	u.sees("group", "Event event-001")
	u.press("Enter")
	u.isAt("group", "Details of Event event-001")
	u.press("Escape")
	u.misses("group", "Event event-001")
	u.isAt("grid", "Event Stream")

	// To the pod that it is about, and back.
	u.press("Enter")
	u.click("link", "Pod/pod-0000001")
	u.sees("group", "Pod pod-0000001")
	u.reads("grid", "Event Stream", "100 items")
	u.press("Alt+Left")
	u.sees("group", "Event event-001")

	// The whole page is the event's: that of the events holds nothing.
	u.press("Alt+Enter")
	u.misses("grid", "Event Stream")
	testza.AssertTrue(t, u.client.stream().Pending())
	u.press("Alt+Enter")
	u.until("the events again", func() bool { return !u.client.stream().Pending() })

	e.Forget("event-001")
	u.sees("group", "This object no longer exists in the cluster…")
	u.reads("grid", "Event Stream", "99 items")
	u.sees("link", "Pod/pod-0000001")
}

const when = "When the events were"

func TestEvents_ATimeWithTheKeyboard(t *testing.T) {
	u, _ := stream(t, 100, happened()...)
	oldest := minuteAgo.Add(-99 * 30 * time.Second)
	u.reads("slider", when, "Back to "+events.Moment(oldest.Truncate(time.Second), time.Now())+", the oldest event that there is")
	u.press("Shift+F6")
	u.isAt("slider", when)
	u.press("Left")
	chosen := func() events.Range { return u.client.stream().Filter().Range }
	step := u.client.stream().Answer().Timeline.Step
	testza.AssertTrue(t, chosen().To.After(minuteAgo), "the first is what happens now")
	u.press("Left", "Left", "Left", "Left", "Left")
	u.press("Shift+Left", "Shift+Left", "Shift+Left")
	testza.AssertEqual(t, 4*step, chosen().To.Sub(chosen().From))
	u.reads("slider", when, chosen().Words(time.Now())+": ")
	u.sees("button", "From "+chosen().Words(time.Now())+". Show the events of all times")
	u.sees("group", "8 of 100 events, …") // two a minute
	u.until("those alone", func() bool { return len(u.items()) == 8 })
	u.press("Shift+Right", "Shift+Right")
	testza.AssertEqual(t, 2*step, chosen().To.Sub(chosen().From))
	u.press("Home", "Shift+End")
	u.sees("group", "100 of 100 events, …")
	u.press("Home")
	u.press("Enter")
	u.isAt("grid", "Event Stream")

	// Escape has all of the time again, from the rows too.
	u.press("Escape")
	testza.AssertTrue(t, chosen().IsZero())
	u.sees("group", "100 events, 14 warnings")
	u.press("Shift+F6", "Right", "Escape")
	testza.AssertTrue(t, chosen().IsZero())
	u.isAt("slider", when)
	u.press("F6")
	u.isAt("grid", "Event Stream")
}

func TestEvents_ATimeWithTheMouse(t *testing.T) {
	u, _ := stream(t, 100, happened()...)
	chosen := func() events.Range { return u.client.stream().Filter().Range }
	steps := func() int { return int(chosen().To.Sub(chosen().From) / u.client.stream().Answer().Timeline.Step) }
	n := float32(len(u.client.stream().Answer().Timeline.Bins))
	at := func(step float32) spot { return spot{step / n, 0.6} }

	u.point("slider", when)
	u.reads("slider", when, " normal")
	u.drag("slider", when, at(30.5), at(20.5))
	u.until("eleven steps", func() bool { return steps() == 11 })
	u.sees("group", "22 of 100 events, …")
	first := chosen()
	u.drag("slider", when, at(20.05), at(15.5)) // by its end
	testza.AssertEqual(t, 16, steps())
	testza.AssertEqual(t, first.To, chosen().To)
	u.drag("slider", when, at(25.5), at(28.5)) // as a whole
	testza.AssertEqual(t, 16, steps())
	testza.AssertTrue(t, chosen().To.After(first.To))
	u.drag("slider", when, at(25.5), at(25.5)) // a click takes one
	testza.AssertEqual(t, 1, steps())
	u.click("button", "From "+chosen().Words(time.Now())+". Show the events of all times")
	testza.AssertTrue(t, chosen().IsZero())
	u.isAt("grid", "Event Stream")
}

func TestEvents_AtRestNothingIsDrawn(t *testing.T) {
	u, _ := stream(t, 100, happened()...)
	u.settle()
	time.Sleep(300 * time.Millisecond) // for what is on its way
	u.settle()
	drawn, answer := u.client.events.time.Draws, u.client.stream().Answer()
	for range 20 {
		u.client.w.InvalidateLayout()
		u.client.w.FrameFn()
	}
	if u.client.stream().Answer().Timeline == answer.Timeline {
		testza.AssertEqual(t, drawn, u.client.events.time.Draws)
	}
}

func TestEvents_HiddenItHoldsNoView(t *testing.T) {
	u, e := stream(t, 100, happened()...)
	u.click("switch", "Normal")
	u.sees("group", "14 of 100 events, 14 warnings")
	s := u.client.stream()
	u.click("treeitem", "Pods")
	u.reads("grid", "Pods", "30 items")
	testza.AssertTrue(t, s.Pending())
	e.Put(uitest.Event{Name: "meanwhile", Type: "Warning"})
	u.click("treeitem", "Event Stream")
	testza.AssertTrue(t, s == u.client.stream())
	u.lists("meanwhile", "event-000", "event-003")
	u.sees("group", "15 of 101 events, 15 warnings")
}

func TestEvents_InWordsWhenThereAreNone(t *testing.T) {
	t.Run("none", func(t *testing.T) {
		u, e := stream(t, 0)
		u.sees("group", "No events. A cluster forgets an event some time after it was last seen.")
		u.sees("group", "0 events, 0 warnings")
		u.isAt("grid", "Event Stream")
		u.press("Alt+N")
		u.types("ns-001")
		u.press("Shift+Enter")
		u.sees("group", "No events in ns-001…")
		e.Put(uitest.Event{Name: "first", Namespace: "ns-001"})
		u.lists("first")
		u.misses("group", "No events in ns-001…")
	})
	t.Run("forbidden", func(t *testing.T) {
		m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(30)})
		forbid(m.Clusters["prod"], "/events")
		u := start(t, m)
		u.client.sh.OpenCluster(u.client.id("prod"))
		u.reads("grid", "Pods", "30 items, Live")
		u.click("treeitem", "Event Stream")
		u.sees("group", "Forbidden. No permission to list…")
		u.misses("group", "0 events…")
		u.client.shot("events-forbidden", 1)
		u.misses("slider", when)
	})
	t.Run("on their way", func(t *testing.T) {
		u, _ := atEvents(t, happened()...)
		held, release := u.client.m.Clusters["prod"].Hold(func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/events") })
		defer release()
		u.click("treeitem", "Event Stream")
		<-held
		u.sees("group", "Syncing…")
		u.isAt("grid", "Event Stream")
		release()
		u.sees("group", "Live")
		u.lists("event-000")
	})
	t.Run("the cluster is gone", func(t *testing.T) {
		u, _ := stream(t, 100, happened()...)
		u.client.m.Clusters["prod"].Net.Refuse()
		u.sees("group", "Cluster unreachable")
		u.lists("event-000", "event-001")
		u.client.m.Clusters["prod"].Net.Restore()
		u.sees("group", "Live")
	})
}

func TestEvents_InANarrowWindow(t *testing.T) {
	u, _ := stream(t, 100, happened()...)
	u.client.resize(520, 640)
	u.client.w.SetTheme(look.ThemeLight)
	u.press("Shift+F6", "Left", "Left", "Left", "Left", "Left", "Left", "Shift+Left", "Shift+Left")
	u.sees("group", "6 of 100 events, …")
	u.sees("switch", "Warning")
	u.sees("button", "Show All reasons")
	u.sees("button", "Choose columns")
	u.client.shot("events-narrow", 1)
	u.press("Enter")
	u.reads("grid", "Event Stream", " 6 items, Live")
	u.press("Down", "Enter")
	u.sees("group", "Details of Event…")
	u.misses("grid", "Event Stream")
	u.press("Escape")
	u.sees("group", "6 of 100 events, …")
}
