package panel

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
)

// uiLoop is a UI goroutine that the test runs by hand.
type uiLoop chan func()

func (l uiLoop) post(fn func()) { l <- fn }

// run takes what was posted until everything has come to rest.
func (l uiLoop) run() {
	for {
		synctest.Wait()
		select {
		case fn := <-l:
			fn()
		default:
			return
		}
	}
}

func TestLocalWindow(t *testing.T) {
	scene(t, phaseTab, func(t *testing.T, w *world) {
		loop := make(uiLoop, 100)
		local := NewLocal(t.Context(), w.m, loop.post)
		w.put(pod("web"), "u1", phase("Pending"))
		ctx, cancel := context.WithCancel(t.Context())
		var got []string
		show := func(st realtime.PanelState) { got = append(got, describe(t, st)) }
		take := func() []string { loop.run(); g := got; got = nil; return g }

		p := local.Open(ctx, tab("t", "web"), show)
		testza.AssertEqual(t, 0, len(got), "nothing runs inside the call")
		testza.AssertEqual(t, []string{"live: Pending | web"}, take())
		// It shares with the windows of the Session.
		w.open(tab("t", "web")).expect("live: Pending | web")
		testza.AssertEqual(t, uint64(1), w.m.evaluations.Load())

		// What the next state overtakes is skipped.
		for _, ph := range []string{"a", "b", "c"} {
			time.Sleep(Interval)
			w.put(pod("web"), "u1", phase(ph))
			synctest.Wait()
		}
		testza.AssertEqual(t, []string{"live: c | web"}, take())
		p.SetHost(realtime.PanelHost{Locale: "de"})
		testza.AssertEqual(t, []string{"live: c | web"}, take())

		// Nothing comes after the cancel, not even what is on its way.
		time.Sleep(Interval)
		w.put(pod("web"), "u1", phase("late"))
		synctest.Wait()
		testza.AssertTrue(t, len(loop) > 0)
		cancel()
		p.SetHost(realtime.PanelHost{Locale: "en"})
		testza.AssertEqual(t, 0, len(take()))
		testza.AssertEqual(t, 0, len(local.open))
		local.Open(ctx, tab("t", "web"), show)
		testza.AssertEqual(t, 0, len(take()))

		// Close ends what is still open, and needs no UI goroutine.
		local.Open(t.Context(), tab("t", "web"), show)
		take()
		local.Close()
		time.Sleep(Interval)
		w.put(pod("web"), "u1", phase("later"))
		testza.AssertEqual(t, 0, len(take()))
	})
}

// Nothing runs once the panel's ctx was cancelled, or its window closed: also
// not a refusal that is on its way.
func TestLocalRefusalOnItsWay(t *testing.T) {
	gone := realtime.Errorf(realtime.CodeUnavailable, "cluster prod was disconnected")
	for name, end := range map[string]func(local *Local, cancel func()){
		"the panel":  func(_ *Local, cancel func()) { cancel() },
		"the window": func(local *Local, _ func()) { local.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				loop := make(uiLoop, 10)
				local := NewLocal(t.Context(), &brokenPanels{open: gone}, loop.post)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				local.Open(ctx, tab("t", "web"), func(realtime.PanelState) { t.Error("it was told") })
				testza.AssertEqual(t, 1, len(loop))
				end(local, cancel)
				local.Open(ctx, tab("t", "web"), func(realtime.PanelState) { t.Error("it was told") })
				loop.run()
			})
		})
	}
}

// brokenPanels ends or breaks as a test says.
type brokenPanels struct {
	open    error
	current func() realtime.PanelState
	update  func()
	notify  func()
	closed  int
}

func (b *brokenPanels) Versions() []string { return []string{"model/1.0"} }

func (b *brokenPanels) Open(_ context.Context, _ realtime.PanelRequest, notify func()) (realtime.Panel, error) {
	if b.open != nil {
		return nil, b.open
	}
	b.notify = notify
	return b, nil
}

func (b *brokenPanels) Current() realtime.PanelState { return b.current() }
func (b *brokenPanels) Update(realtime.PanelHost)    { b.update() }
func (b *brokenPanels) SetInput(realtime.PanelInput) { b.update() }
func (b *brokenPanels) Close()                       { b.closed++ }

// A panel that is refused, ends or breaks says so once, and is closed.
func TestLocalPanelThatEnds(t *testing.T) {
	gone := realtime.Errorf(realtime.CodeUnavailable, "cluster prod was disconnected")
	for name, c := range map[string]struct {
		panels *brokenPanels
		update bool
		want   error
	}{
		"refused":           {&brokenPanels{open: gone}, false, gone},
		"ended":             {&brokenPanels{current: func() realtime.PanelState { return realtime.PanelState{Ended: gone} }}, false, gone},
		"breaks":            {&brokenPanels{current: func() realtime.PanelState { panic("bug") }}, false, errPanicked},
		"breaks on updates": {&brokenPanels{current: func() realtime.PanelState { return realtime.PanelState{Revision: 1} }, update: func() { panic("bug") }}, true, errPanicked},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				loop := make(uiLoop, 100)
				var ends []error
				p := NewLocal(t.Context(), c.panels, loop.post).Open(t.Context(), tab("t", "web"), func(st realtime.PanelState) {
					if st.Ended != nil {
						ends = append(ends, st.Ended)
					}
				})
				loop.run()
				if c.update {
					testza.AssertEqual(t, 0, len(ends))
					p.SetHost(realtime.PanelHost{Hidden: true})
				}
				if c.panels.notify != nil {
					c.panels.notify()
				}
				loop.run()
				testza.AssertEqual(t, 1, len(ends))
				testza.AssertTrue(t, errors.Is(ends[0], c.want))
				testza.AssertTrue(t, c.panels.closed == 1 || c.panels.open != nil)
			})
		})
	}
}
