package server

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/transport"
	"github.com/Vilsol/klados/internal/session"
)

// The server registers a real Backend: views get a status from the engine
// instead of UNIMPLEMENTED, and topics come from the Hub.
func TestRealtimeBackendServesViewsAndTopics(t *testing.T) {
	srv := bootstrapServer(t)
	testza.AssertNoError(t, srv.Start(srv.ctx))
	t.Cleanup(func() { _ = srv.Stop() })
	wsURL := fmt.Sprintf("ws://127.0.0.1:%d%s", srv.Port(), transport.Path)
	tr := transport.NewClientTransport(wsURL, nil, http.Header{"Cookie": {tokenCookie(srv)}, "Origin": {devOrigin}})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stream, err := kladosv1connect.NewRealtimeServiceClient(connect.NewClient(tr)).Session(ctx)
	testza.AssertNoError(t, err)
	defer stream.Close()
	send := func(m *kladosv1.ClientMessage) { testza.AssertNoError(t, stream.Send(m)) }
	next := func(match func(*kladosv1.ServerMessage) bool) *kladosv1.ServerMessage {
		for {
			msg, err := stream.Receive()
			testza.AssertNoError(t, err)
			if err != nil {
				t.FailNow()
			}
			if msg.GetSubError() != nil {
				t.Fatalf("sub error %v", msg.GetSubError())
			}
			if match(msg) {
				return msg
			}
		}
	}

	send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}})
	next(func(m *kladosv1.ServerMessage) bool { return m.GetWelcome() != nil })

	send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_OpenView{OpenView: &kladosv1.OpenView{
		ViewId: 1, QueryRev: 1,
		Query:  &kladosv1.ViewQuery{Context: "nowhere", Gvr: "core.v1.pods"},
		Window: &kladosv1.Window{Limit: 10},
	}}})
	first := next(func(m *kladosv1.ServerMessage) bool { return m.GetViewStatus() != nil }).GetViewStatus()
	testza.AssertNotEqual(t, kladosv1.SourceState_SOURCE_STATE_UNSPECIFIED, first.GetState())
	next(func(m *kladosv1.ServerMessage) bool {
		return m.GetViewStatus().GetState() == kladosv1.SourceState_SOURCE_STATE_UNSUPPORTED
	})

	send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_SubscribeTopics{SubscribeTopics: &kladosv1.SubscribeTopics{SubId: 1, Topics: []string{"test:topic"}}}})
	next(func(m *kladosv1.ServerMessage) bool { return m.GetTopicsSubscribed() != nil })
	srv.hub.Emit("test:topic", map[string]int{"n": 1})
	ev := next(func(m *kladosv1.ServerMessage) bool { return m.GetTopicEvents() != nil }).GetTopicEvents()
	testza.AssertEqual(t, `{"n":1}`, string(ev.GetEvents()[0].GetPayloadJson()))
}

// User columns and the budget follow config; drain changes reproject nodes.
func TestRealtimeFollowsConfig(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	sess, err := session.Load()
	testza.AssertNoError(t, err)
	hub := NewHub(ctx)
	deps, err := Bootstrap(ctx, hub, cfg, sess, Capabilities{Mode: "server"})
	testza.AssertNoError(t, err)
	defer deps.Shutdown()
	proj := deps.Realtime.Projector

	gvr := "core.v1.pods"
	testza.AssertFalse(t, slices.Contains(proj.Columns(gvr).IDs, "Mine"))
	testza.AssertNoError(t, cfg.Update(func(c *config.Config) {
		c.Realtime.UserColumns = map[string][]config.UserColumn{gvr: {{Name: "Mine", Expr: "metadata.uid"}}}
		c.Realtime.CacheBudgetBytes = 12345
	}))
	realtimetest.Eventually(t, "user column in the set", func() bool { return slices.Contains(proj.Columns(gvr).IDs, "Mine") })
	realtimetest.Eventually(t, "budget applied", func() bool { return deps.Realtime.Stores.Stats().Budget == 12345 })

	reprojected := make(chan realtime.ObjectKey, 1)
	cancelReproject := proj.OnReproject(func(contextName, g string, keys []realtime.ObjectKey) {
		if contextName == "c" && g == "core.v1.nodes" && len(keys) == 1 {
			reprojected <- keys[0]
		}
	})
	defer cancelReproject()
	_ = deps.Drain.StartDrain("c", "n1")
	select {
	case key := <-reprojected:
		testza.AssertEqual(t, "n1", key.Name)
	case <-time.After(5 * time.Second):
		t.Fatal("drain change did not reproject the node")
	}
}
