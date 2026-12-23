package session_test

import (
	"context"
	"encoding/json"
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
	return dialURL(t, serveWS(t, context.Background(), backend, cfg))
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
	for _, f := range []string{session.FeaturePanels, session.FeaturePanelInput, "model/1.0", "ui/1.0"} {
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
	rev := st.GetRevision()
	newer := func(st *kladosv1.PanelState) bool {
		ok := st.GetRevision() > rev
		rev = st.GetRevision()
		return ok
	}

	// Still loading: a pending model goes out at once too.
	panels.Publish(key, realtime.PanelLoading, "", []byte(`{"model":"model/1.0","slot":"detailTab","template":"info"}`))
	testza.AssertTrue(t, newer(c.next().GetPanelState()))

	// The first model: with an hour-long tick, it arrives only if it is sent
	// at once.
	panels.Echo(key)
	st = c.next().GetPanelState()
	testza.AssertEqual(t, kladosv1.PanelStatus_PANEL_STATUS_LIVE, st.GetStatus())
	testza.AssertTrue(t, newer(st))
	var model map[string]any
	testza.AssertNoError(t, json.Unmarshal(st.GetModelJson(), &model))
	testza.AssertEqual(t, "model/1.0", model["model"])

	// Later changes wait for the tick (or, here, for the next client
	// message), and only the newest goes out.
	panels.Echo(key)
	panels.Echo(key)
	c.quiet(50 * time.Millisecond)
	c.ack()
	testza.AssertContains(t, string(c.next().GetPanelState().GetModelJson()), "#5")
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
	testza.AssertTrue(t, strings.Contains(string(st.GetModelJson()), "#51"))
	c.quiet(30 * time.Millisecond)
}

func TestPanelClose(t *testing.T) {
	panels := realtimetest.NewPanels()
	c := dialWS(t, realtime.Backend{Panels: panels}, panelConfig())
	c.hello(0)
	key := panelKey("p", "t")
	c.send(openPanel(1, "p", "t"))
	first := c.next().GetPanelState()
	c.send(closePanel(1))
	c.send(closePanel(77))
	realtimetest.Eventually(t, "the panel closed", func() bool { return panels.Holders(key) == 0 })
	testza.AssertFalse(t, panels.Echo(key))
	c.quiet(30 * time.Millisecond)

	// The id is free again. The panel is another one, and no revision of the
	// first names a state of it.
	c.send(openPanel(1, "p", "t"))
	again := c.next().GetPanelState()
	testza.AssertEqual(t, kladosv1.PanelStatus_PANEL_STATUS_LOADING, again.GetStatus())
	testza.AssertTrue(t, again.GetRevision() > first.GetRevision())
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
	opens, _ := panels.Counts()
	testza.AssertEqual(t, 0, opens)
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
	seen := first.next().GetPanelState()
	testza.AssertContains(t, string(seen.GetModelJson()), "#2")
	testza.AssertNoError(t, first.stream.Close())
	realtimetest.Eventually(t, "the first Session's panel closed", func() bool { return panels.Holders(key) == 1 })

	panels.Echo(key)
	again := dialWS(t, backend, panelConfig())
	again.hello(0)
	again.send(openPanel(3, "p", "t"))
	st := again.next().GetPanelState()
	testza.AssertTrue(t, st.GetRevision() > seen.GetRevision())
	testza.AssertContains(t, string(st.GetModelJson()), "#3")
}

func updateHost(id uint32, host *kladosv1.PanelHost) *kladosv1.ClientMessage {
	return &kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_UpdatePanelHost{UpdatePanelHost: &kladosv1.UpdatePanelHost{PanelId: id, Host: host}}}
}

// Windows share an evaluation while they agree on namespaces and locale. One
// that changes them gets the state for its new inputs, and never one for the
// old ones after it.
func TestPanelHostInputs(t *testing.T) {
	panels := realtimetest.NewPanels()
	backend := realtime.Backend{Panels: panels}
	key := panelKey("p", "t")
	open := func(host *kladosv1.PanelHost) *client {
		c := dialWS(t, backend, testConfig())
		c.hello(0)
		m := openPanel(1, "p", "t")
		m.GetOpenPanel().Host = host
		c.send(m)
		testza.AssertEqual(t, kladosv1.PanelStatus_PANEL_STATUS_LOADING, c.next().GetPanelState().GetStatus())
		return c
	}
	a := open(&kladosv1.PanelHost{Namespaces: []string{"a", "b"}, Locale: "de-CH", Tabs: map[string]string{"b0": "two"}, Tables: map[string]*kladosv1.PanelTable{"b1": {Offset: 100, Count: 50, Sort: "-age", Search: "web", Expanded: []string{"a"}, Again: 1}}})
	b := open(&kladosv1.PanelHost{Namespaces: []string{"a", "b"}, Locale: "de-CH", Hidden: true})
	reqs := panels.Requests(key)
	testza.AssertEqual(t, 1, len(reqs), "two windows with equal inputs share one evaluation")
	testza.AssertEqual(t, []string{"a", "b"}, reqs[0].Host.Namespaces)
	testza.AssertEqual(t, "de-CH", reqs[0].Host.Locale)
	testza.AssertEqual(t, map[string]string{"b0": "two"}, reqs[0].Host.Tabs)
	testza.AssertEqual(t, map[string]realtime.PanelTable{"b1": {Offset: 100, Count: 50, Sort: "-age", Search: "web", Expanded: []string{"a"}, Again: 1}}, reqs[0].Host.Tables)
	testza.AssertFalse(t, panels.Hidden(key))

	panels.Echo(key)
	live := a.next().GetPanelState()
	testza.AssertEqual(t, live.GetRevision(), b.next().GetPanelState().GetRevision())

	// Hidden everywhere: nothing about the evaluation or the state changes.
	a.send(updateHost(1, &kladosv1.PanelHost{Namespaces: []string{"a", "b"}, Locale: "de-CH", Hidden: true}))
	realtimetest.Eventually(t, "hidden in every window", func() bool { return panels.Hidden(key) })
	testza.AssertEqual(t, 1, len(panels.Requests(key)))
	a.quiet(30 * time.Millisecond)

	// Other namespaces: another evaluation, from LOADING.
	a.send(updateHost(1, nil))
	st := a.next().GetPanelState()
	testza.AssertEqual(t, kladosv1.PanelStatus_PANEL_STATUS_LOADING, st.GetStatus())
	testza.AssertNotEqual(t, live.GetRevision(), st.GetRevision())
	testza.AssertEqual(t, 2, len(panels.Requests(key)))

	// Back again: the state b holds, under the revision a saw before.
	a.send(updateHost(1, &kladosv1.PanelHost{Namespaces: []string{"a", "b"}, Locale: "de-CH"}))
	testza.AssertEqual(t, live.GetRevision(), a.next().GetPanelState().GetRevision())
	testza.AssertEqual(t, 1, len(panels.Requests(key)))

	// An id the server does not hold is ignored.
	a.send(updateHost(9, nil))
	a.quiet(30 * time.Millisecond)
}

// A panel follows its target's name; the state says which object it is
// about, so one created again under the name is told from the first.
func TestPanelStateNamesItsObject(t *testing.T) {
	panels := realtimetest.NewPanels()
	c := dialWS(t, realtime.Backend{Panels: panels}, testConfig())
	c.hello(0)
	key := panelKey("p", "t")
	c.send(openPanel(1, "p", "t"))
	loading := c.next().GetPanelState()
	testza.AssertEqual(t, "", loading.GetTargetUid())
	panels.SetTarget(key, "uid-1")
	first := c.next().GetPanelState()
	testza.AssertEqual(t, "uid-1", first.GetTargetUid())
	panels.SetTarget(key, "uid-2")
	second := c.next().GetPanelState()
	testza.AssertEqual(t, "uid-2", second.GetTargetUid())
	testza.AssertTrue(t, loading.GetRevision() < first.GetRevision() && first.GetRevision() < second.GetRevision())
}

func panelInput(id uint32, form string, rev uint32, values string, more bool) *kladosv1.ClientMessage {
	return &kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_UpdatePanelInput{UpdatePanelInput: &kladosv1.UpdatePanelInput{
		PanelId: id, Form: form, InputRev: rev, ValuesJson: []byte(values), More: more,
	}}}
}

// What a window puts into a form reaches the provider as it was sent, in parts
// or in one piece.
func TestPanelInput(t *testing.T) {
	panels := realtimetest.NewPanels()
	c := dialWS(t, realtime.Backend{Panels: panels}, testConfig())
	c.hello(0)
	c.send(openPanel(1, "p", "t"))
	testza.AssertEqual(t, kladosv1.PanelStatus_PANEL_STATUS_LOADING, c.next().GetPanelState().GetStatus())

	file := strings.Repeat("x", 3<<20)
	c.send(panelInput(1, "f", 1, `{"n":5,"d":1.5,"on":true,"none":null}`, false))
	whole := `{"file":"` + file + `"}`
	for len(whole) > 1<<19 {
		c.send(panelInput(1, "f", 2, whole[:1<<19], true))
		whole = whole[1<<19:]
	}
	c.send(panelInput(1, "f", 2, whole, false))
	c.send(panelInput(9, "f", 1, `{}`, false)) // not open
	c.send(panelInput(1, "", 3, "", false))
	realtimetest.Eventually(t, "the inputs arrive", func() bool { return len(panels.Inputs()) == 3 })
	testza.AssertEqual(t, []realtime.PanelInput{
		{Form: "f", Rev: 1, Values: map[string]any{"n": int64(5), "d": 1.5, "on": true, "none": nil}},
		{Form: "f", Rev: 2, Values: map[string]any{"file": file}},
		{Rev: 3},
	}, panels.Inputs())
	c.quiet(30 * time.Millisecond)
}

// A client that sends no values, or too many, loses that panel and no other;
// what it sent is not repeated.
func TestPanelInputRefusals(t *testing.T) {
	panels := realtimetest.NewPanels()
	c := dialWS(t, realtime.Backend{Panels: panels}, testConfig())
	c.hello(0)
	part := strings.Repeat("h", 1<<19)
	for i, send := range []func(id uint32){
		func(id uint32) { c.send(panelInput(id, "f", 1, `{"pw":"hunter2"`, false)) },
		func(id uint32) { c.send(panelInput(id, "f", 1, `["hunter2"]`, false)) },
		func(id uint32) { c.send(panelInput(id, "f", 1, `null`, false)) },
		func(id uint32) {
			for range realtime.MaxPanelInputBytes/len(part) + 1 {
				c.send(panelInput(id, "f", 1, part, true))
			}
		},
	} {
		id := uint32(i + 1)
		c.send(openPanel(id, "p", "t"))
		testza.AssertNotNil(t, c.next().GetPanelState())
		send(id)
		e := c.next().GetSubError()
		testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, e.GetCode())
		testza.AssertEqual(t, id, e.GetId())
		testza.AssertNotContains(t, e.GetMessage(), "hunter2")
	}
	testza.AssertEqual(t, 0, panels.Holders(panelKey("p", "t")))
	testza.AssertEqual(t, 0, len(panels.Inputs()))

	// A part that was left over belongs to nobody.
	c.send(openPanel(7, "p", "t"))
	testza.AssertNotNil(t, c.next().GetPanelState())
	c.send(panelInput(7, "f", 1, `{"a":`, true))
	c.send(closePanel(7))
	c.send(openPanel(7, "p", "t"))
	testza.AssertNotNil(t, c.next().GetPanelState())
	c.send(panelInput(7, "f", 1, `{"b":1}`, false))
	realtimetest.Eventually(t, "the input arrives", func() bool { return len(panels.Inputs()) == 1 })
	testza.AssertEqual(t, map[string]any{"b": int64(1)}, panels.Inputs()[0].Values)
}
