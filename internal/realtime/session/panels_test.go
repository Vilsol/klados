package session_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/session"
	"github.com/Vilsol/klados/internal/realtime/transport"
)

// dialWS opens a Session over the WebSocket transport the browser uses.
func dialWS(t *testing.T, backend realtime.Backend, cfg session.Config) *client {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	server := connect.NewServer()
	kladosv1connect.RegisterRealtimeServiceHandler(server, session.NewHandler(ctx, backend, cfg))
	mux := http.NewServeMux()
	transport.Mount(mux, server, nil)
	srv := httptest.NewServer(mux)
	t.Cleanup(func() {
		cancel()
		srv.Close()
	})
	return dialURL(t, "ws"+strings.TrimPrefix(srv.URL, "http")+transport.Path)
}

func dialURL(t *testing.T, url string) *client {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	stream, err := kladosv1connect.NewRealtimeServiceClient(connect.NewClient(transport.NewClientTransport(url, nil, nil))).Session(ctx)
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = stream.Close() })
	c := &client{t: t, stream: stream, msgs: make(chan *kladosv1.ServerMessage, 1024), err: make(chan error, 1)}
	go func() {
		for {
			msg, err := stream.Receive()
			if err != nil {
				c.err <- err
				return
			}
			c.msgs <- msg
		}
	}()
	return c
}

// panelConfig never flushes on the tick: anything that arrives without a
// client message to cause it was sent at once.
func panelConfig() session.Config {
	cfg := testConfig()
	cfg.Tick = time.Hour
	return cfg
}

func openPanel(id uint32, plugin, template string) *kladosv1.ClientMessage {
	return &kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_OpenPanel{OpenPanel: &kladosv1.OpenPanel{
		PanelId:    id,
		Plugin:     plugin,
		Slot:       "detailTab",
		TemplateId: template,
		Context:    "k0123456789",
		Target:     &kladosv1.PanelTarget{Gvr: "core.v1.nodes", Name: "worker-a"},
		Caps:       &kladosv1.RendererCaps{Model: "model/1.0"},
	}}}
}

func closePanel(id uint32) *kladosv1.ClientMessage {
	return &kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_ClosePanel{ClosePanel: &kladosv1.ClosePanel{PanelId: id}}}
}

// panelKey is the fake's key for openPanel(_, plugin, template).
func panelKey(plugin, template string) string {
	return realtimetest.PanelKey(realtime.PanelRequest{
		Plugin: plugin, Slot: "detailTab", TemplateID: template, Context: "k0123456789",
		Target: &realtime.PanelTarget{GVR: "core.v1.nodes", Name: "worker-a"},
	})
}

func TestWelcomeAnnouncesPanels(t *testing.T) {
	c := dialWS(t, realtime.Backend{Panels: realtimetest.NewPanels()}, testConfig())
	w := c.hello(0)
	for _, f := range []string{session.FeaturePanels, "model/1.0", "ui/1.0"} {
		testza.AssertContains(t, w.GetFeatures(), f)
	}
	testza.AssertEqual(t, uint32(128), w.GetLimits().GetMaxPanels())
	testza.AssertEqual(t, uint32(32), w.GetLimits().GetMaxPanelsPerPlugin())

	old := dialWS(t, realtime.Backend{}, testConfig())
	testza.AssertNotContains(t, old.hello(0).GetFeatures(), session.FeaturePanels)
	// A server without panels refuses one rather than ignoring it.
	old.send(openPanel(1, "p", "t"))
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_UNIMPLEMENTED, old.next().GetSubError().GetCode())
}

// A client that never opens a panel is never sent a panel message, however
// busy the panels of other windows are.
func TestPanelsReachOnlyTheWindowsThatOpenThem(t *testing.T) {
	panels := realtimetest.NewPanels()
	backend := realtime.Backend{Panels: panels}
	a := dialWS(t, backend, testConfig())
	b := dialWS(t, backend, testConfig())
	a.hello(0)
	b.hello(0)
	a.send(openPanel(1, "p", "t"))
	a.next()
	for range 5 {
		panels.Echo(panelKey("p", "t"))
	}
	testza.AssertNotNil(t, a.next().GetPanelState())
	b.quiet(30 * time.Millisecond)
}

func TestPanelFirstStateIsSentWithoutWaitingForTheTick(t *testing.T) {
	panels := realtimetest.NewPanels()
	c := dialWS(t, realtime.Backend{Panels: panels}, panelConfig())
	c.hello(0)
	key := panelKey("node-annotator", "info")

	c.send(openPanel(4, "node-annotator", "info"))
	st := c.next().GetPanelState()
	testza.AssertEqual(t, uint32(4), st.GetPanelId())
	testza.AssertEqual(t, kladosv1.PanelStatus_PANEL_STATUS_LOADING, st.GetStatus())
	testza.AssertEqual(t, 0, len(st.GetModelJson()))

	// Still loading: a pending model goes out at once too.
	panels.Publish(key, realtime.PanelLoading, "", []byte(`{"model":"model/1.0","slot":"detailTab","template":"info"}`))
	testza.AssertEqual(t, uint64(2), c.next().GetPanelState().GetRevision())

	// The first model: with an hour-long tick, it arrives only if it is sent
	// at once.
	panels.Echo(key)
	st = c.next().GetPanelState()
	testza.AssertEqual(t, kladosv1.PanelStatus_PANEL_STATUS_LIVE, st.GetStatus())
	testza.AssertEqual(t, uint64(3), st.GetRevision())
	var model map[string]any
	testza.AssertNoError(t, json.Unmarshal(st.GetModelJson(), &model))
	testza.AssertEqual(t, "model/1.0", model["model"])

	// Later changes wait for the tick (or, here, for the next client
	// message), and only the newest goes out.
	panels.Echo(key)
	panels.Echo(key)
	c.quiet(50 * time.Millisecond)
	c.ack()
	testza.AssertEqual(t, uint64(5), c.next().GetPanelState().GetRevision())
	c.quiet(30 * time.Millisecond)
}

// A second window on a panel another window keeps warm gets its model in
// the first message, with no evaluation of its own.
func TestSecondWindowGetsTheCurrentModelAtOnce(t *testing.T) {
	panels := realtimetest.NewPanels()
	backend := realtime.Backend{Panels: panels}
	key := panelKey("p", "t")
	a := dialWS(t, backend, panelConfig())
	a.hello(0)
	a.send(openPanel(1, "p", "t"))
	a.next()
	panels.Echo(key)
	live := a.next().GetPanelState()

	b := dialWS(t, backend, panelConfig())
	b.hello(0)
	b.send(openPanel(9, "p", "t"))
	st := b.next().GetPanelState()
	testza.AssertEqual(t, kladosv1.PanelStatus_PANEL_STATUS_LIVE, st.GetStatus())
	testza.AssertEqual(t, live.GetRevision(), st.GetRevision())
	testza.AssertEqual(t, string(live.GetModelJson()), string(st.GetModelJson()))
	testza.AssertEqual(t, 2, panels.Holders(key))
}

// An urgent flush is an ordinary flush: a view's LIVE still follows the rows
// it vouches for when a panel's first model triggers the flush.
func TestPanelFlushKeepsViewOrdering(t *testing.T) {
	views := realtimetest.NewViews()
	view := views.View("pods")
	view.SetStatus(realtime.Status{State: realtime.StateSyncing})
	panels := realtimetest.NewPanels()
	c := dialWS(t, realtime.Backend{Views: views, Panels: panels}, panelConfig())
	c.hello(0)
	c.send(openView(1, "pods", 0, 10))
	c.next()
	c.next()
	c.send(openPanel(2, "p", "t"))
	c.next()

	view.Set(recs(3, 1)...)
	view.SetStatus(realtime.Status{State: realtime.StateLive})
	panels.Echo(panelKey("p", "t"))
	rows, panel, live := false, false, false
	for !rows || !panel || !live {
		msg := c.next()
		switch {
		case msg.GetViewStatus() != nil:
			testza.AssertTrue(t, rows, "LIVE before the rows")
			live = msg.GetViewStatus().GetState() == kladosv1.SourceState_SOURCE_STATE_LIVE
		case msg.GetWindowState() != nil:
			rows = true
		case msg.GetPanelState() != nil:
			panel = true
		}
	}
}

// A window that does not ack is sent nothing more, and the server keeps
// nothing for it: once it acks it gets the newest state only.
func TestSlowWindowGetsOnlyTheNewestState(t *testing.T) {
	panels := realtimetest.NewPanels()
	c := dialWS(t, realtime.Backend{Panels: panels}, panelConfig())
	c.hello(1)
	key := panelKey("p", "t")
	c.send(openPanel(1, "p", "t"))
	testza.AssertEqual(t, kladosv1.PanelStatus_PANEL_STATUS_LOADING, c.next().GetPanelState().GetStatus())

	// Out of credit: even the first model waits, and so does every later one.
	for range 50 {
		panels.Echo(key)
	}
	c.quiet(50 * time.Millisecond)
	c.ack()
	st := c.next().GetPanelState()
	testza.AssertEqual(t, uint64(51), st.GetRevision())
	testza.AssertTrue(t, strings.Contains(string(st.GetModelJson()), "#51"))
	c.quiet(30 * time.Millisecond)
}

func TestPanelClose(t *testing.T) {
	panels := realtimetest.NewPanels()
	c := dialWS(t, realtime.Backend{Panels: panels}, panelConfig())
	c.hello(0)
	key := panelKey("p", "t")
	c.send(openPanel(1, "p", "t"))
	c.next()
	c.send(closePanel(1))
	c.send(closePanel(77))
	realtimetest.Eventually(t, "the panel closed", func() bool { return panels.Holders(key) == 0 })
	testza.AssertFalse(t, panels.Echo(key))
	c.quiet(30 * time.Millisecond)

	// The id is free again.
	c.send(openPanel(1, "p", "t"))
	testza.AssertEqual(t, uint64(1), c.next().GetPanelState().GetRevision())
}

func TestPanelLimits(t *testing.T) {
	cfg := panelConfig()
	cfg.Limits.MaxPanels = 3
	cfg.Limits.MaxPanelsPerPlugin = 2
	panels := realtimetest.NewPanels()
	c := dialWS(t, realtime.Backend{Panels: panels}, cfg)
	c.hello(0)
	exhausted := func(id uint32, plugin string) {
		t.Helper()
		c.send(openPanel(id, plugin, "t"))
		e := c.next().GetSubError()
		testza.AssertEqual(t, kladosv1.SubKind_SUB_KIND_PANEL, e.GetKind())
		testza.AssertEqual(t, id, e.GetId())
		testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, e.GetCode())
	}
	c.send(openPanel(1, "a", "t"))
	c.next()
	c.send(openPanel(2, "a", "t"))
	c.next()
	exhausted(3, "a")
	c.send(openPanel(4, "b", "t"))
	c.next()
	exhausted(5, "c")

	// A duplicate id closes the panel it names too.
	c.send(openPanel(4, "b", "t"))
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_ALREADY_EXISTS, c.next().GetSubError().GetCode())
	realtimetest.Eventually(t, "the duplicate's panel closed", func() bool { return panels.Holders(panelKey("b", "t")) == 0 })
	c.send(openPanel(5, "c", "t"))
	testza.AssertNotNil(t, c.next().GetPanelState())
}

func TestPanelRefusals(t *testing.T) {
	panels := realtimetest.NewPanels()
	panels.Refuse("disabled", realtime.Errorf(realtime.CodePermissionDenied, "plugin %q is disabled", "disabled"))
	c := dialWS(t, realtime.Backend{Panels: panels}, panelConfig())
	c.hello(0)
	refused := func(msg *kladosv1.ClientMessage, code kladosv1.ErrorCode, text string) {
		t.Helper()
		c.send(msg)
		e := c.next().GetSubError()
		testza.AssertEqual(t, code, e.GetCode())
		testza.AssertContains(t, e.GetMessage(), text)
	}
	refused(openPanel(1, "disabled", "t"), kladosv1.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "disabled")

	noCaps := openPanel(2, "p", "t")
	noCaps.GetOpenPanel().Caps = nil
	refused(noCaps, kladosv1.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "model/1.N")
	newer := openPanel(3, "p", "t")
	newer.GetOpenPanel().Caps.Model = "model/2.0"
	refused(newer, kladosv1.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "this klados produces model/1.0")
	noContext := openPanel(4, "p", "t")
	noContext.GetOpenPanel().Context = ""
	refused(noContext, kladosv1.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, "context")

	// A later minor is fine: the host substitutes what it lacks.
	later := openPanel(5, "p", "t")
	later.GetOpenPanel().Caps.Model = "model/1.7"
	c.send(later)
	testza.AssertNotNil(t, c.next().GetPanelState())
	opens, _ := panels.Counts()
	testza.AssertEqual(t, 1, opens)
}

// The gate ends a panel whose context goes away; the window learns it at
// once, out of credit too, and the evaluation is released.
func TestEndedPanelIsClosedAtOnce(t *testing.T) {
	panels := realtimetest.NewPanels()
	c := dialWS(t, realtime.Backend{Panels: panels}, panelConfig())
	c.hello(1)
	key := panelKey("p", "t")
	c.send(openPanel(1, "p", "t"))
	c.next()
	panels.End(key, realtime.Errorf(realtime.CodeNotFound, "cluster context %q is no longer in the kubeconfig files", "prod"))
	e := c.next().GetSubError()
	testza.AssertEqual(t, kladosv1.SubKind_SUB_KIND_PANEL, e.GetKind())
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_NOT_FOUND, e.GetCode())
	testza.AssertContains(t, e.GetMessage(), "kubeconfig")
	realtimetest.Eventually(t, "the panel released", func() bool { return panels.Holders(key) == 0 })
	c.ack()
	c.quiet(30 * time.Millisecond)
}

func TestSessionEndClosesPanels(t *testing.T) {
	panels := realtimetest.NewPanels()
	c := dialWS(t, realtime.Backend{Panels: panels}, panelConfig())
	c.hello(0)
	c.send(openPanel(1, "a", "t"))
	c.next()
	c.send(openPanel(2, "b", "t"))
	c.next()
	testza.AssertNoError(t, c.stream.Close())
	realtimetest.Eventually(t, "every panel closed", func() bool { return len(panels.Keys()) == 0 })
	_, closes := panels.Counts()
	testza.AssertEqual(t, 2, closes)
}

// A reconnecting window opens its panels again under the same ids and gets
// a full state; nothing depends on the Session that ended.
func TestReconnectReopensWithAFullState(t *testing.T) {
	panels := realtimetest.NewPanels()
	backend := realtime.Backend{Panels: panels}
	other := dialWS(t, backend, panelConfig())
	other.hello(0)
	other.send(openPanel(1, "p", "t"))
	other.next()
	key := panelKey("p", "t")
	panels.Echo(key)
	other.next()

	first := dialWS(t, backend, panelConfig())
	first.hello(0)
	first.send(openPanel(3, "p", "t"))
	testza.AssertEqual(t, uint64(2), first.next().GetPanelState().GetRevision())
	testza.AssertNoError(t, first.stream.Close())
	realtimetest.Eventually(t, "the first Session's panel closed", func() bool { return panels.Holders(key) == 1 })

	panels.Echo(key)
	again := dialWS(t, backend, panelConfig())
	again.hello(0)
	again.send(openPanel(3, "p", "t"))
	st := again.next().GetPanelState()
	testza.AssertEqual(t, uint64(3), st.GetRevision())
	testza.AssertTrue(t, strings.Contains(string(st.GetModelJson()), "#3"))
}
