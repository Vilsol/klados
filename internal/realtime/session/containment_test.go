package session_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/session"
	"github.com/Vilsol/klados/internal/realtime/transport"
)

// panicking is a provider whose panels of plugin "bad" panic in one method.
// The panic's value quotes an object, as fmt.Sprint(obj) in a provider does.
type panicking struct {
	realtime.Panels
	in string
}

const objectData = "hunter2-from-a-secret"

func (p panicking) Open(ctx context.Context, req realtime.PanelRequest, notify func()) (realtime.Panel, error) {
	if req.Plugin != "bad" {
		return p.Panels.Open(ctx, req, notify)
	}
	if p.in == "open" {
		panic(objectData)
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
		panic(objectData)
	}
	return p.Panel.Current()
}

func (p panickingPanel) Close() {
	p.Panel.Close()
	if p.in == "close" {
		var m map[string]int
		m["x"] = 1
	}
}

// logText collects what is logged.
type logText struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logText) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logText) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func withLog() (context.Context, *logText) {
	l := &logText{}
	return slox.Into(context.Background(), slog.New(slog.NewTextHandler(l, nil))), l
}

// A bug in the provider costs the panel it hit: the window's other panels,
// its views and other windows go on. The log says where, and quotes nothing.
func TestAPanicInAPanelEndsThatPanel(t *testing.T) {
	for _, in := range []string{"open", "current", "close"} {
		t.Run(in, func(t *testing.T) {
			caught.Expect(t)
			ctx, log := withLog()
			panels := realtimetest.NewPanels()
			c := dialURL(t, serveWS(t, ctx, realtime.Backend{Panels: panicking{panels, in}}, testConfig()))
			c.hello(0)
			c.send(openPanel(1, "good", "t"))
			testza.AssertNotNil(t, c.next().GetPanelState())
			c.send(openPanel(2, "bad", "t"))
			if in == "close" {
				testza.AssertNotNil(t, c.next().GetPanelState())
				c.send(closePanel(2))
			} else {
				e := c.next().GetSubError()
				testza.AssertEqual(t, kladosv1.SubKind_SUB_KIND_PANEL, e.GetKind())
				testza.AssertEqual(t, uint32(2), e.GetId())
				testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_INTERNAL, e.GetCode())
			}
			panels.Echo(panelKey("good", "t"))
			testza.AssertEqual(t, uint32(1), c.next().GetPanelState().GetPanelId())
			realtimetest.Eventually(t, "the bad panel closed", func() bool { return panels.Holders(panelKey("bad", "t")) == 0 })
			realtimetest.Eventually(t, "logged", func() bool { return strings.Contains(log.String(), "a realtime session") })
			testza.AssertContains(t, log.String(), "containment_test.go")
			testza.AssertNotContains(t, log.String(), objectData)
			if in == "close" {
				testza.AssertContains(t, log.String(), "assignment to entry in nil map")
			}
		})
	}
}

type panickingViews struct{ realtime.Views }

func (panickingViews) Acquire(context.Context, realtime.Query) (realtime.View, func(), error) {
	panic(objectData)
}

// A panic elsewhere ends the Session it happened in, which closes everything
// it holds; other Sessions go on, and the client may come back.
func TestAPanicEndsOnlyItsSession(t *testing.T) {
	caught.Expect(t)
	ctx, log := withLog()
	panels := realtimetest.NewPanels()
	cfg := testConfig()
	cfg.MaxSessionsPerPeer = 2
	backend := realtime.Backend{Panels: panels, Views: panickingViews{}}
	url := serveWS(t, ctx, backend, cfg)
	other := dialURL(t, url)
	other.hello(0)
	other.send(openPanel(1, "p", "t"))
	other.next()

	for range 3 {
		c := dialURL(t, url)
		c.hello(0)
		c.send(openPanel(1, "p", "t"))
		c.next()
		c.send(openView(2, "g", 0, 10))
		err := c.ended()
		testza.AssertEqual(t, connect.CodeInternal, connect.CodeOf(err))
		testza.AssertNotContains(t, err.Error(), objectData)
		// Its place is free again, or the next round would be refused.
		realtimetest.Eventually(t, "its panel closed", func() bool { return panels.Holders(panelKey("p", "t")) == 1 })
	}
	panels.Echo(panelKey("p", "t"))
	testza.AssertNotNil(t, other.next().GetPanelState())
	testza.AssertContains(t, log.String(), `in="a realtime session, session"`)
	testza.AssertNotContains(t, log.String(), objectData)
}

func serveWS(t *testing.T, ctx context.Context, backend realtime.Backend, cfg session.Config) string {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	server := connect.NewServer()
	kladosv1connect.RegisterRealtimeServiceHandler(server, session.NewHandler(ctx, backend, cfg))
	mux := http.NewServeMux()
	transport.Mount(mux, server, nil)
	srv := httptest.NewServer(mux)
	t.Cleanup(func() {
		cancel()
		srv.Close()
	})
	return "ws" + strings.TrimPrefix(srv.URL, "http") + transport.Path
}

// Opened, closed, reopened under one id and hammered from the provider's
// goroutines: no state of a closed panel arrives after its close was handled,
// and everything opened is closed.
func TestPanelOpenCloseChurn(t *testing.T) {
	panels := realtimetest.NewPanels()
	c := dialWS(t, realtime.Backend{Panels: panels}, testConfig())
	// Little credit, so the test never works off a backlog.
	c.hello(2000)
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
	for i := uint32(1); i <= 300; i++ {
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
			case <-time.After(30 * time.Second):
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
}
