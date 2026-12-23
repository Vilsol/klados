package shell

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/events"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

func withEvents(n int) map[string]synthetic.Config {
	cfg := uitest.Pods(30)
	cfg.Count[synthetic.GVREvents] = n
	return map[string]synthetic.Config{"a": cfg}
}

func TestEvents_ThePageKeepsWhatItShowedAndHoldsNoViewWhileItIsHidden(t *testing.T) {
	w := open(t, uitest.New(t, withEvents(60)))
	w.OpenCluster(w.id("a"))
	w.rows(30)
	testza.AssertNil(t, w.List().Events)
	w.OpenKind(events.GVR)
	testza.AssertEqual(t, "Event Stream", w.Label(events.GVR))
	w.rows(60)
	l := w.List()
	testza.AssertEqual(t, events.Newest, l.Table.Sort())

	l.FilterEvents(events.Filter{HideNormal: true})
	w.until("the warnings", func() bool { return l.Table.Total() < 60 && !l.Events.Pending() })
	warnings := l.Table.Total()
	testza.AssertEqual(t, l.Events.Answer().Warnings, warnings)
	testza.AssertEqual(t, 60, l.Events.Answer().All)

	w.OpenKind(synthetic.GVRPods)
	w.ShowEvents(true)
	w.rows(30)
	testza.AssertTrue(t, l.Events.Pending(), "it holds no View")
	w.Back()
	testza.AssertTrue(t, w.List() == l)
	testza.AssertEqual(t, warnings, l.Table.Total(), "the rows of before")
	w.ShowEvents(true)
	w.until("an answer", func() bool { return !l.Events.Pending() })
	testza.AssertEqual(t, warnings, l.Table.Total())

	w.SelectNamespaces("ns-001")
	w.until("those of the namespace", func() bool { return l.Events.Answer().All == 20 && l.Table.Total() == l.Events.Answer().Total })
	testza.AssertTrue(t, l.Events.Filter().HideNormal)
}

func TestEvents_OpenedForAText(t *testing.T) {
	w := open(t, uitest.New(t, withEvents(60)))
	w.OpenCluster(w.id("a"))
	w.rows(30)
	w.OpenFiltered(events.GVR, "backoff")
	w.until("those with it", func() bool {
		l := w.List()
		return l.Table != nil && l.Events.Answer().All == 60 && l.Table.Total() > 0 && l.Table.Total() < 60
	})
	testza.AssertEqual(t, "backoff", w.List().Events.Filter().Text)
}

func TestEvents_InThePalette(t *testing.T) {
	w := open(t, uitest.New(t, withEvents(3)))
	w.OpenCluster(w.id("a"))
	w.rows(30)
	p := w.OpenPalette(nil)
	p.SetQuery("event stream")
	found := w.Found(p)
	testza.AssertEqual(t, "Event Stream", found[0].Title)
	found[0].Do()
	w.rows(3)
	testza.AssertEqual(t, events.GVR, w.Place().GVR)
}
