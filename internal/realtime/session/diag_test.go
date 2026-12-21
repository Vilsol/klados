package session_test

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/session"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) lines(msg string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for l := range strings.SplitSeq(b.buf.String(), "\n") {
		if strings.Contains(l, "msg="+msg+" ") {
			out = append(out, l)
		}
	}
	return out
}

// dialLogged is dial with a Handler whose logger writes debug lines to logs.
func dialLogged(t *testing.T, backend realtime.Backend, cfg session.Config, logs *lockedBuffer) (*client, context.CancelFunc) {
	t.Helper()
	ctx := slox.Into(context.Background(), slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	ctx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	server := connect.NewServer()
	kladosv1connect.RegisterRealtimeServiceHandler(server, session.NewHandler(ctx, backend, cfg))
	rt := kladosv1connect.NewRealtimeServiceClient(connect.NewClient(connectinprocess.New(server)))
	stream, err := rt.Session(ctx)
	testza.AssertNoError(t, err)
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
	return c, cancel
}

func TestDebugLogFollowsAView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := &lockedBuffer{}
		views := realtimetest.NewViews()
		view := views.View("pods")
		view.Set(recs(20, 1)...)
		c, closeSession := dialLogged(t, realtime.Backend{Views: views}, testConfig(), logs)
		welcome := c.hello(1)
		testza.AssertTrue(t, slices.Contains(welcome.GetFeatures(), session.FeatureDebugLog))

		c.send(openView(3, "pods", 0, 10))
		testza.AssertEqual(t, 10, len(c.next().GetWindowState().GetRows()))
		testza.AssertNotNil(t, c.next().GetViewStatus())
		// Out of credit: changes wait for the ack.
		view.Set(recs(20, 2)...)
		time.Sleep(30 * time.Millisecond)
		c.ack()
		for c.next().GetWindowState() == nil {
		}
		c.ack()
		c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_CloseView{CloseView: &kladosv1.CloseView{ViewId: 3}}})
		c.quiet(30 * time.Millisecond)
		closeSession()
		_ = c.ended()
		realtimetest.Eventually(t, "close line", func() bool { return len(logs.lines("rt.session.close")) == 1 })

		open := logs.lines("rt.session.view.open")
		testza.AssertLen(t, open, 1)
		testza.AssertContains(t, open[0], "view=3")
		testza.AssertContains(t, open[0], "gvr=pods")
		testza.AssertContains(t, logs.lines("rt.session.view.first_rows")[0], "total=20 rows=10")
		testza.AssertLen(t, logs.lines("rt.session.view.live"), 1)
		testza.AssertContains(t, logs.lines("rt.session.view.status")[0], "state=LIVE")
		closed := logs.lines("rt.session.view.close")
		testza.AssertLen(t, closed, 1)
		testza.AssertContains(t, closed[0], "windows=2")
		testza.AssertContains(t, logs.lines("rt.session.close")[0], "stalls=1")
	})
}
