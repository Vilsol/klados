package session_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// N1. A window on a slow link (its credit holds one big model) with a busy
// panel of one plugin and a panel of another: the second must get its states.
func TestReviewABusyPanelDoesNotStarveAnother(t *testing.T) {
	panels := realtimetest.NewPanels()
	cfg := testConfig()
	cfg.MinCredit = 1
	c := dialWS(t, realtime.Backend{Panels: panels}, cfg)
	c.hello(20_000)
	c.send(openPanel(1, "busy", "t"))
	c.send(openPanel(2, "quiet", "t"))
	seen := map[uint32]int{}
	recv := func() *kladosv1.ServerMessage {
		select {
		case m := <-c.msgs:
			return m
		case <-time.After(5 * time.Second):
			t.Fatal("nothing arrived for 5 s")
			return nil
		}
	}
	ack := func(m *kladosv1.ServerMessage) {
		c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Ack{Ack: &kladosv1.Ack{AppliedSeq: m.GetSeq()}}})
	}
	for range 2 {
		m := recv()
		testza.AssertNotNil(t, m.GetPanelState())
		ack(m)
	}
	big := []byte(`"` + strings.Repeat("x", 18_000) + `"`)
	// busy changes before every ack, as a panel over a fast rollout does;
	// quiet changes once.
	panels.Publish(panelKey("busy", "t"), realtime.PanelLive, "", big)
	panels.Publish(panelKey("quiet", "t"), realtime.PanelLive, "", big)
	const rounds = 200
	for range rounds {
		m := recv()
		if p := m.GetPanelState(); p != nil {
			seen[p.GetPanelId()]++
		}
		if seen[2] > 0 {
			break
		}
		panels.Publish(panelKey("busy", "t"), realtime.PanelLive, "", big)
		time.Sleep(2 * time.Millisecond)
		ack(m)
	}
	t.Logf("states sent: busy %d, quiet %d", seen[1], seen[2])
	testza.AssertTrue(t, seen[2] > 0, "the other plugin's panel got nothing in 200 acks")
}

// N4. The class that goes first rotates by one per flush. With six classes (it
// was five before panels) a window that settles into two flushes per ack, one
// for the change and one for the ack, starts its ack flushes at every second
// class only.
func TestReviewABusyPanelDoesNotStarveViews(t *testing.T) {
	for _, extra := range []int{0, 1} {
		t.Run([]string{"even start", "odd start"}[extra], func(t *testing.T) {
			panels := realtimetest.NewPanels()
			views := realtimetest.NewViews()
			c := dialWS(t, realtime.Backend{Panels: panels, Views: views}, testConfig())
			c.hello(20_000)
			c.send(openPanel(1, "busy", "t"))
			c.send(openView(7, "g", 0, 100))
			recv := func() *kladosv1.ServerMessage {
				select {
				case m := <-c.msgs:
					return m
				case err := <-c.err:
					t.Fatalf("session ended: %v", err)
				case <-time.After(5 * time.Second):
					t.Fatal("nothing arrived for 5 s")
				}
				return nil
			}
			ack := func(seq uint64) {
				c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Ack{Ack: &kladosv1.Ack{AppliedSeq: seq}}})
			}
			var seq uint64
			for quiet := false; !quiet; {
				select {
				case m := <-c.msgs:
					seq = m.GetSeq()
					ack(seq)
				case <-time.After(200 * time.Millisecond):
					quiet = true
				}
			}
			for range extra {
				ack(seq)
				time.Sleep(20 * time.Millisecond)
			}
			big := []byte(`"` + strings.Repeat("x", 18_000) + `"`)
			publish := func() { panels.Publish(panelKey("busy", "t"), realtime.PanelLive, "", big) }
			publish()
			first := recv()
			// 100 rows changed: about 5 KB, more than the credit left.
			recs := make([]*realtime.Record, 100)
			for i := range recs {
				recs[i] = realtimetest.Rec(fmt.Sprintf("uid-%04d", i), strings.Repeat("n", 40), int64(i), uint64(i+1))
			}
			views.View("g").Set(recs...)
			time.Sleep(20 * time.Millisecond)
			busy, window := 0, 0
			next := first
			const rounds = 120
			for range rounds {
				publish()
				time.Sleep(12 * time.Millisecond) // past the tick, so the change is a flush of its own
				ack(next.GetSeq())
				next = recv()
				if next.GetPanelState() != nil {
					busy++
				}
				if next.GetWindowState() != nil {
					window++
					break
				}
			}
			t.Logf("the panel was sent %d times before the view's rows (sent: %d)", busy, window)
			testza.AssertTrue(t, window > 0, "the view's changed rows never went out in 120 acks")
		})
	}
}

// panicking is a provider whose Current panics once asked to.
type panicking struct {
	realtime.Panels
	in string
}

func (p panicking) Open(ctx context.Context, req realtime.PanelRequest, notify func()) (realtime.Panel, error) {
	if p.in == "open" {
		panic("provider bug in Open")
	}
	panel, err := p.Panels.Open(ctx, req, notify)
	return panickingPanel{panel, p.in}, err
}

type panickingPanel struct {
	realtime.Panel
	in string
}

func (p panickingPanel) Current() realtime.PanelState {
	if p.in == "current" {
		panic("provider bug in Current")
	}
	return p.Panel.Current()
}

// N2. A provider bug costs at most the Session that hit it, not the process,
// and the Session's other panels are closed.
func TestReviewProviderPanicEndsOnlyTheSession(t *testing.T) {
	if os.Getenv("KLADOS_REVIEW_PANIC") == "" {
		t.Skip("takes the test process down: set KLADOS_REVIEW_PANIC=1")
	}
	for _, in := range []string{"open", "current"} {
		t.Run(in, func(t *testing.T) {
			panels := realtimetest.NewPanels()
			c := dialWS(t, realtime.Backend{Panels: panicking{panels, in}}, testConfig())
			c.hello(0)
			c.send(openPanel(1, "p", "t"))
			select {
			case err := <-c.err:
				t.Logf("session ended: %v", err)
			case m := <-c.msgs:
				t.Logf("got %v", m)
			case <-time.After(5 * time.Second):
				t.Fatal("the session hangs")
			}
			realtimetest.Eventually(t, "panels closed", func() bool { return len(panels.Keys()) == 0 })
		})
	}
}

// N3. Opened, closed, reopened under one id and hammered from the provider's
// goroutines: no state of a closed panel arrives after its close was handled,
// and everything opened is closed.
func TestReviewOpenCloseChurn(t *testing.T) {
	panels := realtimetest.NewPanels()
	c := dialWS(t, realtime.Backend{Panels: panels}, testConfig())
	c.hello(0)
	stop := make(chan struct{})
	for range 3 {
		go func() {
			for {
				select {
				case <-stop:
					return
				default:
					for _, n := range []string{"a", "b"} {
						panels.Echo(panelKey(n, "t"))
					}
					time.Sleep(50 * time.Microsecond)
				}
			}
		}()
	}
	last := map[uint32]uint64{}
	open := uint32(0)
	deadline := time.Now().Add(5 * time.Second)
	for i := uint32(1); time.Now().Before(deadline); i++ {
		name := []string{"a", "b"}[i%2]
		c.send(openPanel(i, name, "t"))
		open = i
		for got := false; !got; {
			select {
			case m := <-c.msgs:
				if e := m.GetSubError(); e != nil {
					t.Fatalf("sub error %v", e)
				}
				if p := m.GetPanelState(); p != nil {
					if p.GetRevision() <= last[p.GetPanelId()] {
						t.Fatalf("panel %d: revision %d after %d", p.GetPanelId(), p.GetRevision(), last[p.GetPanelId()])
					}
					last[p.GetPanelId()] = p.GetRevision()
					if p.GetPanelId() > open {
						t.Fatalf("panel %d is not open", p.GetPanelId())
					}
					if model := string(p.GetModelJson()); model != "" && p.GetPanelId() == i && !strings.Contains(model, name+" t") {
						t.Fatalf("panel %d shows another panel's model %s", i, model)
					}
					got = p.GetPanelId() == i
				}
				c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Ack{Ack: &kladosv1.Ack{AppliedSeq: m.GetSeq()}}})
			case err := <-c.err:
				t.Fatalf("session ended: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatalf("panel %d got no state", i)
			}
		}
		c.send(closePanel(i))
	}
	close(stop)
	realtimetest.Eventually(t, "all closed", func() bool {
		o, cl := panels.Counts()
		return o == cl && len(panels.Keys()) == 0
	})
	t.Logf("%d panels", open)
}
