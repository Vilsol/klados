package session_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/session"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

const wait = 30 * time.Second

type client struct {
	t      *testing.T
	stream kladosv1connect.RealtimeServiceSessionClientStream
	msgs   chan *kladosv1.ServerMessage
	err    chan error
	seq    uint64
}

func testConfig() session.Config {
	cfg := session.DefaultConfig()
	cfg.HeartbeatInterval = time.Hour
	cfg.HeartbeatTimeout = 4 * time.Hour
	cfg.Tick = 5 * time.Millisecond
	cfg.MinCredit = 1
	return cfg
}

func dial(t *testing.T, backend realtime.Backend, cfg session.Config) *client {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	server := connect.NewServer()
	kladosv1connect.RegisterRealtimeServiceHandler(server, session.NewHandler(ctx, backend, cfg))
	rt := kladosv1connect.NewRealtimeServiceClient(connect.NewClient(connectinprocess.New(server)))
	stream, err := rt.Session(ctx)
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

func (c *client) send(msg *kladosv1.ClientMessage) {
	c.t.Helper()
	testza.AssertNoError(c.t, c.stream.Send(msg))
}

// next returns the next message that is not a Ping, checking seq contiguity.
func (c *client) next() *kladosv1.ServerMessage {
	c.t.Helper()
	for {
		select {
		case msg := <-c.msgs:
			testza.AssertEqual(c.t, c.seq+1, msg.GetSeq())
			c.seq = msg.GetSeq()
			if msg.GetPing() != nil {
				continue
			}
			return msg
		case err := <-c.err:
			c.t.Fatalf("session ended: %v", err)
		case <-time.After(wait):
			c.t.Fatal("no message")
		}
	}
}

// quiet asserts that nothing but Pings arrives for d.
func (c *client) quiet(d time.Duration) {
	c.t.Helper()
	deadline := time.After(d)
	for {
		select {
		case msg := <-c.msgs:
			c.seq = msg.GetSeq()
			if msg.GetPing() == nil {
				c.t.Fatalf("unexpected message %v", msg)
			}
		case <-deadline:
			return
		}
	}
}

func (c *client) ended() error {
	c.t.Helper()
	for {
		select {
		case <-c.msgs:
		case err := <-c.err:
			return err
		case <-time.After(wait):
			c.t.Fatal("session did not end")
		}
	}
}

func (c *client) hello(credit uint64) *kladosv1.Welcome {
	c.t.Helper()
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1, CreditBytes: credit}}})
	welcome := c.next().GetWelcome()
	testza.AssertNotNil(c.t, welcome)
	return welcome
}

func (c *client) ack() {
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Ack{Ack: &kladosv1.Ack{AppliedSeq: c.seq}}})
}

func openView(id uint32, gvr string, offset, limit uint32) *kladosv1.ClientMessage {
	return &kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_OpenView{OpenView: &kladosv1.OpenView{
		ViewId:   id,
		QueryRev: 1,
		Query:    &kladosv1.ViewQuery{Context: "c", Gvr: gvr, ColumnIds: []string{"name", "n", "missing"}},
		Window:   &kladosv1.Window{Offset: offset, Limit: limit},
	}}}
}

func code(err error) connect.Code {
	if cerr, ok := errors.AsType[*connect.Error](err); ok {
		return cerr.Code()
	}
	return connect.CodeUnknown
}

func recs(n int, version uint64) []*realtime.Record {
	out := make([]*realtime.Record, n)
	for i := range out {
		out[i] = realtimetest.Rec(fmt.Sprintf("uid-%03d", i), fmt.Sprintf("pod-%03d", i), int64(i), version)
	}
	return out
}

func TestHelloWelcome(t *testing.T) {
	c := dial(t, realtime.Backend{}, testConfig())
	w := c.hello(0)
	testza.AssertEqual(t, uint32(1), w.GetProtocolVersion())
	testza.AssertEqual(t, uint64(1<<20), w.GetCreditBytes())
	testza.AssertEqual(t, uint32(500), w.GetLimits().GetMaxWindowRows())
	testza.AssertEqual(t, uint32(realtime.MaxClientMessageBytes), w.GetLimits().GetMaxClientMessageBytes())
	testza.AssertNotEqual(t, "", w.GetSessionId())
}

func TestProtocolViolationsEndSession(t *testing.T) {
	cases := []struct {
		name string
		msgs []*kladosv1.ClientMessage
		code connect.Code
	}{
		{"first message not hello", []*kladosv1.ClientMessage{openView(1, "g", 0, 1)}, connect.CodeInvalidArgument},
		{"unsupported version", []*kladosv1.ClientMessage{{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 2}}}}, connect.CodeFailedPrecondition},
		{"second hello", []*kladosv1.ClientMessage{
			{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}},
			{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}},
		}, connect.CodeInvalidArgument},
		{"ack beyond sent", []*kladosv1.ClientMessage{
			{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}},
			{Msg: &kladosv1.ClientMessage_Ack{Ack: &kladosv1.Ack{AppliedSeq: 99}}},
		}, connect.CodeInvalidArgument},
		{"oversized message", []*kladosv1.ClientMessage{
			{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}},
			{Msg: &kladosv1.ClientMessage_SubscribeTopics{SubscribeTopics: &kladosv1.SubscribeTopics{Topics: []string{strings.Repeat("x", realtime.MaxClientMessageBytes)}}}},
		}, connect.CodeResourceExhausted},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := dial(t, realtime.Backend{}, testConfig())
			for _, m := range tc.msgs {
				c.send(m)
			}
			testza.AssertEqual(t, tc.code, code(c.ended()))
		})
	}
}

func TestHeartbeat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.HeartbeatInterval = 20 * time.Millisecond
		cfg.HeartbeatTimeout = 200 * time.Millisecond
		c := dial(t, realtime.Backend{}, cfg)
		c.hello(0)

		pings := 0
		deadline := time.After(wait)
		// Longer than the timeout: the answers are what keeps it alive.
		for pings < 15 {
			select {
			case msg := <-c.msgs:
				if msg.GetPing() != nil {
					pings++
					c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Pong{Pong: &kladosv1.Pong{PingSeq: msg.GetSeq()}}})
				}
			case <-deadline:
				t.Fatalf("only %d pings", pings)
			}
		}

		// Answering pings kept it alive; going silent ends it.
		start := time.Now()
		testza.AssertEqual(t, connect.CodeDeadlineExceeded, code(c.ended()))
		testza.AssertEqual(t, cfg.HeartbeatTimeout, time.Since(start))
	})
}

func TestNoHelloTimesOut(t *testing.T) {
	cfg := testConfig()
	cfg.HeartbeatTimeout = 50 * time.Millisecond
	c := dial(t, realtime.Backend{}, cfg)
	testza.AssertEqual(t, connect.CodeDeadlineExceeded, code(c.ended()))
}

func TestViewWindowState(t *testing.T) {
	views := realtimetest.NewViews()
	views.View("pods").Set(recs(10, 1)...)
	c := dial(t, realtime.Backend{Views: views}, testConfig())
	c.hello(0)

	c.send(openView(7, "pods", 2, 3))
	// LIVE follows the rows it vouches for.
	ws := c.next().GetWindowState()
	st := c.next().GetViewStatus()
	testza.AssertEqual(t, uint32(7), st.GetViewId())
	testza.AssertEqual(t, kladosv1.SourceState_SOURCE_STATE_LIVE, st.GetState())

	testza.AssertEqual(t, uint32(10), ws.GetTotal())
	testza.AssertEqual(t, uint32(2), ws.GetOffset())
	testza.AssertEqual(t, []uint32{1, 2, 3}, ws.GetRowIds())
	testza.AssertEqual(t, 3, len(ws.GetRows()))
	row := ws.GetRows()[0]
	testza.AssertEqual(t, "uid-002", row.GetUid())
	testza.AssertEqual(t, "pod-002", row.GetCells()[0].GetS())
	testza.AssertEqual(t, int64(2), row.GetCells()[1].GetI())
	testza.AssertEqual(t, kladosv1.CellState_CELL_STATE_UNAVAILABLE, row.GetCells()[2].GetState())
	c.ack()

	// One row changes: only it is resent.
	next := recs(10, 1)
	next[3] = realtimetest.Rec("uid-003", "pod-003", 33, 2)
	views.View("pods").Set(next...)
	ws = c.next().GetWindowState()
	testza.AssertEqual(t, []uint32{1, 2, 3}, ws.GetRowIds())
	testza.AssertEqual(t, 1, len(ws.GetRows()))
	testza.AssertEqual(t, int64(33), ws.GetRows()[0].GetCells()[1].GetI())

	// A change nobody can see sends nothing.
	views.View("pods").Set(next...)
	c.quiet(50 * time.Millisecond)

	// Scrolling forgets rows that left the window and sends the new ones.
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_SetWindow{SetWindow: &kladosv1.SetWindow{ViewId: 7, Window: &kladosv1.Window{Offset: 3, Limit: 3}}}})
	ws = c.next().GetWindowState()
	testza.AssertEqual(t, []uint32{2, 3, 4}, ws.GetRowIds())
	testza.AssertEqual(t, []uint32{1}, ws.GetForgetRowIds())
	testza.AssertEqual(t, "uid-005", ws.GetRows()[0].GetUid())

	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_CloseView{CloseView: &kladosv1.CloseView{ViewId: 7}}})
	c.quiet(30 * time.Millisecond)
	testza.AssertEqual(t, 0, views.Acquired("pods"))
	testza.AssertEqual(t, 0, views.View("pods").Subscribers())
}

func TestUpdateViewResendsRows(t *testing.T) {
	views := realtimetest.NewViews()
	views.View("pods").Set(recs(3, 1)...)
	views.View("nodes").Set(recs(2, 1)...)
	c := dial(t, realtime.Backend{Views: views}, testConfig())
	c.hello(0)
	c.send(openView(1, "pods", 0, 10))
	testza.AssertEqual(t, []uint32{1, 2, 3}, c.next().GetWindowState().GetRowIds())
	c.next()

	update := func(rev uint32) {
		c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_UpdateView{UpdateView: &kladosv1.UpdateView{
			ViewId: 1, QueryRev: rev, Query: &kladosv1.ViewQuery{Gvr: "nodes", ColumnIds: []string{"n"}},
		}}})
	}
	update(2)
	ws := c.next().GetWindowState()
	st := c.next().GetViewStatus()
	testza.AssertEqual(t, uint32(2), st.GetQueryRev())
	testza.AssertEqual(t, uint32(2), ws.GetQueryRev())
	testza.AssertEqual(t, []uint32{4, 5}, ws.GetRowIds())
	testza.AssertEqual(t, 2, len(ws.GetRows()))
	testza.AssertEqual(t, 1, len(ws.GetRows()[0].GetCells()))
	testza.AssertEqual(t, 0, views.Acquired("pods"))

	update(2)
	sub := c.next().GetSubError()
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, sub.GetCode())
	testza.AssertEqual(t, 0, views.Acquired("nodes"))
}

func TestAnchoredWindowFollowsRow(t *testing.T) {
	views := realtimetest.NewViews()
	all := recs(20, 1)
	views.View("pods").Set(all...)
	c := dial(t, realtime.Backend{Views: views}, testConfig())
	c.hello(0)
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_OpenView{OpenView: &kladosv1.OpenView{
		ViewId: 1, QueryRev: 1, Query: &kladosv1.ViewQuery{Gvr: "pods"},
		Window: &kladosv1.Window{Offset: 8, Limit: 5, AnchorUid: "uid-010", AnchorIndex: 10},
	}}})
	ws := c.next().GetWindowState()
	c.next()
	testza.AssertEqual(t, uint32(8), ws.GetOffset())
	anchor := ws.GetAnchorRowId()
	testza.AssertEqual(t, "uid-010", ws.GetRows()[2].GetUid())
	testza.AssertEqual(t, ws.GetRows()[2].GetRowId(), anchor)
	c.ack()

	// Three rows inserted above: the window moves down with the anchor.
	inserted := append(recs(3, 1), all...)
	for i := range 3 {
		inserted[i] = realtimetest.Rec(fmt.Sprintf("new-%d", i), "new", 0, 1)
	}
	views.View("pods").Set(inserted...)
	ws = c.next().GetWindowState()
	testza.AssertEqual(t, uint32(11), ws.GetOffset())
	testza.AssertEqual(t, anchor, ws.GetAnchorRowId())
	testza.AssertEqual(t, anchor, ws.GetRowIds()[2])
	c.ack()

	// The anchor is deleted: its next neighbour keeps its own place.
	without := append(append([]*realtime.Record{}, inserted[:13]...), inserted[14:]...)
	views.View("pods").Set(without...)
	ws = c.next().GetWindowState()
	testza.AssertEqual(t, ws.GetRowIds()[3], ws.GetAnchorRowId())
	testza.AssertEqual(t, uint32(10), ws.GetOffset())
}

// A status that says the rows are complete never overtakes them: while the
// client is out of credit LIVE waits with the rows, other states go at once.
func TestCompleteStatusFollowsTheRowsItVouchesFor(t *testing.T) {
	views := realtimetest.NewViews()
	view := views.View("pods")
	view.SetStatus(realtime.Status{State: realtime.StateSyncing})
	c := dial(t, realtime.Backend{Views: views}, testConfig())
	c.hello(1)
	c.send(openView(1, "pods", 0, 10))
	testza.AssertEqual(t, kladosv1.SourceState_SOURCE_STATE_SYNCING, c.next().GetViewStatus().GetState())
	testza.AssertEqual(t, uint32(0), c.next().GetWindowState().GetTotal())

	// Out of credit now. A status that is not about completeness goes out.
	view.SetStatus(realtime.Status{State: realtime.StateError, Message: "retrying"})
	testza.AssertEqual(t, kladosv1.SourceState_SOURCE_STATE_ERROR, c.next().GetViewStatus().GetState())

	view.Set(recs(3, 1)...)
	view.SetStatus(realtime.Status{State: realtime.StateLive})
	c.quiet(50 * time.Millisecond)
	c.ack()
	ws := c.next().GetWindowState()
	testza.AssertEqual(t, uint32(3), ws.GetTotal())
	testza.AssertEqual(t, kladosv1.SourceState_SOURCE_STATE_LIVE, c.next().GetViewStatus().GetState())
	c.ack()

	// With credit, in the same flush: the rows first.
	view.SetStatus(realtime.Status{State: realtime.StateSyncing})
	testza.AssertEqual(t, kladosv1.SourceState_SOURCE_STATE_SYNCING, c.next().GetViewStatus().GetState())
	view.Set(recs(5, 1)...)
	view.SetStatus(realtime.Status{State: realtime.StateLive})
	for {
		msg := c.next()
		if st := msg.GetViewStatus(); st != nil {
			t.Fatalf("status %v before the rows", st.GetState())
		}
		if msg.GetWindowState().GetTotal() == 5 {
			break
		}
	}
	testza.AssertEqual(t, kladosv1.SourceState_SOURCE_STATE_LIVE, c.next().GetViewStatus().GetState())
}

func TestProvisionalOrderAndProgressReachTheClient(t *testing.T) {
	views := realtimetest.NewViews()
	view := views.View("pods")
	view.Set(recs(3, 1)...)
	view.SetProvisional(true)
	view.SetStatus(realtime.Status{State: realtime.StateSyncing, Synced: 3, Loaded: 3, Expected: 1159})
	c := dial(t, realtime.Backend{Views: views}, testConfig())
	c.hello(0)
	c.send(openView(1, "pods", 0, 10))
	st := c.next().GetViewStatus()
	testza.AssertEqual(t, uint32(3), st.GetLoaded())
	testza.AssertEqual(t, uint32(1159), st.GetExpected())
	ws := c.next().GetWindowState()
	testza.AssertTrue(t, ws.GetProvisionalOrder())
	c.ack()

	// Progress alone waits out its interval.
	view.SetStatus(realtime.Status{State: realtime.StateSyncing, Synced: 3, Loaded: 4, Expected: 1159})
	c.quiet(50 * time.Millisecond)

	// The flag alone is a visible change: same rows, nothing resent.
	view.SetProvisional(false)
	ws = c.next().GetWindowState()
	testza.AssertFalse(t, ws.GetProvisionalOrder())
	testza.AssertEqual(t, 0, len(ws.GetRows()))
	testza.AssertEqual(t, []uint32{1, 2, 3}, ws.GetRowIds())
}

// A client that stops acking stops getting view data, but keeps getting
// heartbeats; one Ack brings exactly the current state, not a backlog.
func TestCreditExhaustion(t *testing.T) {
	cfg := testConfig()
	cfg.HeartbeatInterval = 20 * time.Millisecond
	views := realtimetest.NewViews()
	view := views.View("pods")
	view.Set(recs(50, 1)...)
	c := dial(t, realtime.Backend{Views: views}, cfg)
	c.hello(1)

	c.send(openView(1, "pods", 0, 50))
	first := c.next().GetWindowState()
	testza.AssertEqual(t, 50, len(first.GetRows()))
	testza.AssertNotNil(t, c.next().GetViewStatus())

	for v := range uint64(5) {
		view.Set(recs(50, v+2)...)
	}
	pings := 0
	deadline := time.After(wait)
	for pings < 3 {
		select {
		case msg := <-c.msgs:
			c.seq = msg.GetSeq()
			testza.AssertNotNil(t, msg.GetPing(), "data sent without credit")
			pings++
		case <-deadline:
			t.Fatalf("heartbeats stopped while out of credit (%d)", pings)
		}
	}

	c.ack()
	var ws *kladosv1.WindowState
	for ws == nil {
		ws = c.next().GetWindowState()
	}
	testza.AssertEqual(t, uint64(6), ws.GetRows()[0].GetVersion())
	testza.AssertEqual(t, view.Version(), ws.GetViewVersion())
	c.quiet(50 * time.Millisecond)
}

func TestViewLimitsAndErrors(t *testing.T) {
	cfg := testConfig()
	cfg.Limits.MaxViews = 2
	views := realtimetest.NewViews()
	c := dial(t, realtime.Backend{Views: views}, cfg)
	c.hello(0)

	c.send(openView(1, "a", 0, 1))
	c.send(openView(2, "b", 0, 1))
	c.send(openView(3, "c", 0, 1))
	var sub *kladosv1.SubError
	for sub == nil {
		sub = c.next().GetSubError()
	}
	testza.AssertEqual(t, uint32(3), sub.GetId())
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, sub.GetCode())

	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_SetWindow{SetWindow: &kladosv1.SetWindow{ViewId: 9, Window: &kladosv1.Window{}}}})
	sub = nil
	for sub == nil {
		sub = c.next().GetSubError()
	}
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_NOT_FOUND, sub.GetCode())

	c.send(openView(1, "a", 0, 1))
	sub = nil
	for sub == nil {
		sub = c.next().GetSubError()
	}
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_ALREADY_EXISTS, sub.GetCode())
	testza.AssertEqual(t, 0, views.Acquired("a"))

	// The Session survives all of it.
	c.send(openView(4, "d", 0, 1))
	for c.next().GetWindowState() == nil {
	}
}

func TestBackendErrors(t *testing.T) {
	views := realtimetest.NewViews()
	views.Err = realtime.Errorf(realtime.CodePermissionDenied, "no list permission")
	c := dial(t, realtime.Backend{Views: views}, testConfig())
	c.hello(0)
	c.send(openView(1, "a", 0, 1))
	sub := c.next().GetSubError()
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_PERMISSION_DENIED, sub.GetCode())
	testza.AssertEqual(t, "no list permission", sub.GetMessage())

	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{WatchId: 1}}})
	sub = c.next().GetSubError()
	testza.AssertEqual(t, kladosv1.SubKind_SUB_KIND_OBJECT_WATCH, sub.GetKind())
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_UNIMPLEMENTED, sub.GetCode())
}

func TestTopics(t *testing.T) {
	cfg := testConfig()
	cfg.Limits.MaxTopicQueueBytes = 4 << 10
	topics := realtimetest.NewTopics()
	c := dial(t, realtime.Backend{Topics: topics}, cfg)
	c.hello(1)

	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_SubscribeTopics{SubscribeTopics: &kladosv1.SubscribeTopics{SubId: 5, Topics: []string{"a", "b"}}}})
	testza.AssertEqual(t, uint32(5), c.next().GetTopicsSubscribed().GetSubId())
	topics.Publish("a", []byte(`1`))
	topics.Publish("c", []byte(`ignored`))
	ev := c.next().GetTopicEvents()
	testza.AssertEqual(t, "a", ev.GetEvents()[0].GetName())
	testza.AssertEqual(t, `1`, string(ev.GetEvents()[0].GetPayloadJson()))

	// Without acks the queue fills and overflows, once.
	for range 100 {
		topics.Publish("b", make([]byte, 100))
	}
	testza.AssertEqual(t, uint32(5), c.next().GetTopicOverflow().GetSubId())
	c.ack()
	topics.Publish("b", []byte(`dropped`))
	c.quiet(30 * time.Millisecond)

	// Re-subscribing clears the overflow.
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_SubscribeTopics{SubscribeTopics: &kladosv1.SubscribeTopics{SubId: 5, Topics: []string{"b"}}}})
	testza.AssertNotNil(t, c.next().GetTopicsSubscribed())
	topics.Publish("b", []byte(`2`))
	testza.AssertEqual(t, `2`, string(c.next().GetTopicEvents().GetEvents()[0].GetPayloadJson()))
}

func TestRequests(t *testing.T) {
	views := realtimetest.NewViews()
	views.View("pods").Set(recs(2500, 1)...)
	c := dial(t, realtime.Backend{Views: views}, testConfig())
	c.hello(0)
	c.send(openView(1, "pods", 0, 2))
	ws := c.next().GetWindowState()
	c.next()

	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_ResolveKeys{ResolveKeys: &kladosv1.ResolveKeys{RequestId: 1, ViewId: 1, QueryRev: 1}}})
	keys := 0
	for {
		page := c.next().GetKeysPage()
		keys += len(page.GetKeys())
		c.ack()
		if page.GetLast() {
			break
		}
	}
	testza.AssertEqual(t, 2500, keys)

	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_ResolveKeys{ResolveKeys: &kladosv1.ResolveKeys{RequestId: 2, ViewId: 1, QueryRev: 9}}})
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, c.next().GetSubError().GetCode())

	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_FetchObjects{FetchObjects: &kladosv1.FetchObjects{RequestId: 3, ViewId: 1, RowIds: ws.GetRowIds()}}})
	objs := c.next().GetObjectsPage()
	testza.AssertTrue(t, objs.GetLast())
	testza.AssertEqual(t, `{"metadata":{"name":"pod-000","uid":"uid-000"}}`, string(objs.GetObjects()[0].GetObjectJson()))

	// A row the server already forgot (the client has not applied the newer
	// WindowState yet) is unavailable, not an error.
	c.ack()
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_SetWindow{SetWindow: &kladosv1.SetWindow{ViewId: 1, Window: &kladosv1.Window{Offset: 100, Limit: 2}}}})
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_FetchObjects{FetchObjects: &kladosv1.FetchObjects{RequestId: 4, ViewId: 1, RowIds: []uint32{ws.GetRowIds()[0], 999}}}})
	var page *kladosv1.ObjectsPage
	for page == nil {
		page = c.next().GetObjectsPage()
	}
	testza.AssertEqual(t, 2, len(page.GetObjects()))
	testza.AssertTrue(t, page.GetObjects()[0].GetUnavailable())
	testza.AssertTrue(t, page.GetObjects()[1].GetUnavailable())

	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_GetFacets{GetFacets: &kladosv1.GetFacets{RequestId: 5, ViewId: 1, Facets: []*kladosv1.FacetRequest{{Kind: kladosv1.FacetRequest_KIND_NAMESPACE}}}}})
	facets := c.next().GetFacets()
	testza.AssertEqual(t, uint32(2500), facets.GetResults()[0].GetValues()[0].GetCount())

	c.ack()
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_GetFacets{GetFacets: &kladosv1.GetFacets{RequestId: 6, ViewId: 1, Facets: []*kladosv1.FacetRequest{
		{Kind: kladosv1.FacetRequest_KIND_CELL, Key: "name", Limit: 1}, {Kind: kladosv1.FacetRequest_KIND_CELL, Key: "nowhere"},
	}}}})
	facets = c.next().GetFacets()
	name, nowhere := facets.GetResults()[0], facets.GetResults()[1]
	testza.AssertEqual(t, "name", name.GetKey())
	testza.AssertLen(t, name.GetValues(), 1)
	testza.AssertTrue(t, name.GetTruncated())
	testza.AssertEqual(t, uint32(2500), name.GetRows())
	testza.AssertNil(t, name.GetRest())
	testza.AssertEqual(t, uint32(2500), nowhere.GetRest().GetUnavailable())
}

func TestServerShutdownEndsSessions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	server := connect.NewServer()
	kladosv1connect.RegisterRealtimeServiceHandler(server, session.NewHandler(ctx, realtime.Backend{}, testConfig()))
	rt := kladosv1connect.NewRealtimeServiceClient(connect.NewClient(connectinprocess.New(server)))
	stream, err := rt.Session(context.Background())
	testza.AssertNoError(t, err)
	defer stream.Close()
	testza.AssertNoError(t, stream.Send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}}))
	_, err = stream.Receive()
	testza.AssertNoError(t, err)
	cancel()
	_, err = stream.Receive()
	testza.AssertEqual(t, connect.CodeUnavailable, code(err))
}

// Reproduces review finding S3: with views churning and a client that acks
// at frame rate, topic events must still get their turn. The first class to
// get the credit an Ack frees rotates over six classes (views, watches,
// topics, requests, streams, panels), so with a credit of one message a
// pending topic event goes out before views send six more window states,
// however slowly the machine runs. The test counts messages, not time: each
// round churns every view, so views always have a window state to send.
func TestBusyViewsDoNotStarveTopics(t *testing.T) {
	const classes = 6
	views := realtimetest.NewViews()
	topics := realtimetest.NewTopics()
	c := dial(t, realtime.Backend{Views: views, Topics: topics}, testConfig())
	c.hello(1)
	version := uint64(1)
	churn := func() {
		version++
		for i := range 8 {
			views.View(fmt.Sprint(i)).Set(recs(50, version)...)
		}
	}
	for i := range 8 {
		views.View(fmt.Sprint(i)).Set(recs(50, 1)...)
		c.send(openView(uint32(i+1), fmt.Sprint(i), 0, 50))
	}
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_SubscribeTopics{SubscribeTopics: &kladosv1.SubscribeTopics{SubId: 99, Topics: []string{"t"}}}})
	for c.next().GetTopicsSubscribed() == nil {
		c.ack()
	}

	windows := 0
	for i := range 50 {
		churn()
		topics.Publish("t", []byte(fmt.Sprint(i)))
		waited := 0
		for {
			c.ack()
			msg := c.next()
			if ev := msg.GetTopicEvents(); ev != nil {
				testza.AssertEqual(t, fmt.Sprint(i), string(ev.GetEvents()[0].GetPayloadJson()))
				break
			}
			if msg.GetWindowState() != nil {
				windows++
				waited++
				if waited >= classes {
					t.Fatalf("topic event %d still waits after %d window states", i, waited)
				}
			}
			churn()
		}
	}
	testza.AssertTrue(t, windows > 8, windows)
}

// Reproduces review finding S4: a Session with no credit must not rebuild
// windows it cannot send.
func TestNoWindowWorkWithoutCredit(t *testing.T) {
	views := realtimetest.NewViews()
	view := views.View("pods")
	view.Set(recs(50, 1)...)
	c := dial(t, realtime.Backend{Views: views}, testConfig())
	c.hello(1)
	c.send(openView(1, "pods", 0, 50))
	c.next()
	c.next()
	calls := view.WindowCalls()
	stop := time.After(500 * time.Millisecond)
	for v := uint64(2); ; v++ {
		select {
		case <-stop:
			testza.AssertTrue(t, view.WindowCalls()-calls <= 2, view.WindowCalls()-calls)
			return
		case <-time.After(time.Millisecond):
			view.Set(recs(50, v)...)
		}
	}
}

func TestUnknownClientMessageIsIgnored(t *testing.T) {
	views := realtimetest.NewViews()
	views.View("pods").Set(recs(1, 1)...)
	c := dial(t, realtime.Backend{Views: views}, testConfig())
	c.hello(0)
	c.send(&kladosv1.ClientMessage{})
	c.send(openView(1, "pods", 0, 1))
	testza.AssertNotNil(t, c.next().GetWindowState())
}

func TestSessionLimit(t *testing.T) {
	cfg := testConfig()
	cfg.MaxSessionsPerPeer = 1
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := connect.NewServer()
	kladosv1connect.RegisterRealtimeServiceHandler(server, session.NewHandler(ctx, realtime.Backend{}, cfg))
	rt := kladosv1connect.NewRealtimeServiceClient(connect.NewClient(connectinprocess.New(server)))
	hello := &kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}}

	first, err := rt.Session(ctx)
	testza.AssertNoError(t, err)
	defer first.Close()
	testza.AssertNoError(t, first.Send(hello))
	_, err = first.Receive()
	testza.AssertNoError(t, err)

	second, err := rt.Session(ctx)
	testza.AssertNoError(t, err)
	defer second.Close()
	_ = second.Send(hello)
	_, err = second.Receive()
	testza.AssertEqual(t, connect.CodeResourceExhausted, code(err))
}

func TestObjectWatch(t *testing.T) {
	f := realtimetest.NewStoresFixture(t, func(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
		s := realtimetest.NewRefStores(deps)
		t.Cleanup(s.Close)
		return s
	})
	objects := realtimetest.NewRefObjects(realtimetest.ObjectsDeps{Stores: f.Stores, Projector: f.Proj})
	f.Acquire(realtimetest.Key(""))
	f.Live(realtimetest.Key(""), [4]string{"u1", "a", "web", "1"})
	c := dial(t, realtime.Backend{Objects: objects}, testConfig())
	c.hello(0)
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{
		WatchId: 3, Context: "c", Gvr: "core.v1.pods", Namespace: "a", Name: "web", IncludeObject: true, CellIds: []string{"metadata.name", "nope"},
	}}})
	st := c.next().GetObjectState()
	testza.AssertEqual(t, uint32(3), st.GetWatchId())
	testza.AssertTrue(t, st.GetExists())
	testza.AssertEqual(t, "u1", st.GetUid())
	testza.AssertEqual(t, "web", st.GetCells()[0].GetS())
	testza.AssertEqual(t, kladosv1.CellState_CELL_STATE_UNAVAILABLE, st.GetCells()[1].GetState())
	testza.AssertTrue(t, len(st.GetObjectJson()) > 0)
	testza.AssertEqual(t, kladosv1.ObjectFidelity_OBJECT_FIDELITY_FULL, st.GetFidelity())
	testza.AssertEqual(t, 0, len(st.GetRedactedFields()))
	c.ack()

	f.Push(realtimetest.Key(""), func(s realtime.Sink) { s.Delete("u1", "") })
	st = c.next().GetObjectState()
	testza.AssertFalse(t, st.GetExists())
}

// A Secret's watch says which of its fields hold blanked values, so the
// drawer knows revealing them needs GetResource.
func TestObjectWatchNamesRedactedFields(t *testing.T) {
	f := realtimetest.NewStoresFixture(t, func(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
		s := realtimetest.NewRefStores(deps)
		t.Cleanup(s.Close)
		return s
	})
	objects := realtimetest.NewRefObjects(realtimetest.ObjectsDeps{Stores: f.Stores, Projector: f.Proj})
	key := realtime.SourceKey{Context: "c", GVR: "core.v1.secrets"}
	f.Acquire(key)
	f.Live(key, [4]string{"u1", "a", "db", "1"})
	c := dial(t, realtime.Backend{Objects: objects}, testConfig())
	c.hello(0)
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{
		WatchId: 1, Context: "c", Gvr: "core.v1.secrets", Namespace: "a", Name: "db", IncludeObject: true,
	}}})
	st := c.next().GetObjectState()
	testza.AssertTrue(t, st.GetExists())
	testza.AssertEqual(t, kladosv1.ObjectFidelity_OBJECT_FIDELITY_FULL, st.GetFidelity())
	testza.AssertEqual(t, []string{"data", "stringData"}, st.GetRedactedFields())
}
