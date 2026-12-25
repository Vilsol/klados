package transport

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"
	"github.com/coder/websocket"
	"github.com/sudorandom/connect-bidi-web/connectwebsocket"
	"google.golang.org/protobuf/proto"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/session"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

type fixture struct {
	url   string
	views *realtimetest.Views
}

func serve(t *testing.T, cfg session.Config, origins []string) fixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	views := realtimetest.NewViews()
	server := connect.NewServer()
	kladosv1connect.RegisterRealtimeServiceHandler(server, session.NewHandler(ctx, realtime.Backend{Views: views}, cfg))
	mux := http.NewServeMux()
	Mount(mux, server, origins)
	srv := httptest.NewServer(mux)
	t.Cleanup(func() {
		cancel()
		srv.Close()
	})
	return fixture{url: "ws" + strings.TrimPrefix(srv.URL, "http") + Path, views: views}
}

func open(t *testing.T, tr connect.Transport) kladosv1connect.RealtimeServiceSessionClientStream {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	stream, err := kladosv1connect.NewRealtimeServiceClient(connect.NewClient(tr)).Session(ctx)
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = stream.Close() })
	return stream
}

func hello(t *testing.T, stream kladosv1connect.RealtimeServiceSessionClientStream) *kladosv1.Welcome {
	t.Helper()
	testza.AssertNoError(t, stream.Send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}}))
	msg, err := stream.Receive()
	testza.AssertNoError(t, err)
	testza.AssertNotNil(t, msg.GetWelcome())
	return msg.GetWelcome()
}

func receiveError(stream kladosv1connect.RealtimeServiceSessionClientStream) error {
	for {
		if _, err := stream.Receive(); err != nil {
			return err
		}
	}
}

func codeOf(err error) connect.Code {
	if cerr, ok := errors.AsType[*connect.Error](err); ok {
		return cerr.Code()
	}
	return connect.CodeUnknown
}

func TestSessionOverWebSocket(t *testing.T) {
	f := serve(t, session.DefaultConfig(), nil)
	f.views.View("pods").Set(realtimetest.Rec("u1", "a", 1, 1), realtimetest.Rec("u2", "b", 2, 1))
	stream := open(t, NewClientTransport(f.url, nil, nil))
	testza.AssertEqual(t, uint64(1<<20), hello(t, stream).GetCreditBytes())

	testza.AssertNoError(t, stream.Send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_OpenView{OpenView: &kladosv1.OpenView{
		ViewId: 1, QueryRev: 1, Query: &kladosv1.ViewQuery{Gvr: "pods", ColumnIds: []string{"name"}}, Window: &kladosv1.Window{Limit: 10},
	}}}))
	for {
		msg, err := stream.Receive()
		testza.AssertNoError(t, err)
		if ws := msg.GetWindowState(); ws != nil {
			testza.AssertEqual(t, uint32(2), ws.GetTotal())
			testza.AssertEqual(t, "b", ws.GetRows()[1].GetCells()[0].GetS())
			break
		}
	}
}

func TestOversizedMessageIsRejected(t *testing.T) {
	topics := func(size int) *kladosv1.ClientMessage {
		return &kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_SubscribeTopics{SubscribeTopics: &kladosv1.SubscribeTopics{
			Topics: []string{strings.Repeat("x", size)},
		}}}
	}

	t.Run("over the read limit", func(t *testing.T) {
		f := serve(t, session.DefaultConfig(), nil)
		stream := open(t, NewClientTransport(f.url, nil, nil))
		hello(t, stream)
		testza.AssertNoError(t, stream.Send(topics(realtime.MaxClientMessageBytes+1024)))
		testza.AssertEqual(t, connect.CodeResourceExhausted, codeOf(receiveError(stream)))
	})

	t.Run("over the frame guard", func(t *testing.T) {
		f := serve(t, session.DefaultConfig(), nil)
		stream := open(t, NewClientTransport(f.url, nil, nil))
		hello(t, stream)
		_ = stream.Send(topics(realtime.MaxClientMessageBytes + 2*frameGuardSlack))
		err := receiveError(stream)
		testza.AssertNotEqual(t, connect.CodeResourceExhausted, codeOf(err))
		testza.AssertNotNil(t, err)
	})

	t.Run("compressed past the limit", func(t *testing.T) {
		f := serve(t, session.DefaultConfig(), nil)
		stream := open(t, connectwebsocket.NewTransport(f.url, connectwebsocket.WithSendCompressor("gzip")))
		hello(t, stream)
		testza.AssertNoError(t, stream.Send(topics(4*realtime.MaxClientMessageBytes)))
		err := receiveError(stream)
		testza.AssertEqual(t, connect.CodeInternal, codeOf(err))
	})
}

func TestOriginCheckedOnUpgrade(t *testing.T) {
	dialWith := func(f fixture, origin string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		conn, resp, err := websocket.Dial(ctx, f.url, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {origin}}})
		if conn != nil {
			_ = conn.CloseNow()
		}
		if resp != nil && resp.StatusCode == http.StatusForbidden {
			return errors.New("forbidden")
		}
		return err
	}
	f := serve(t, session.DefaultConfig(), []string{"http://localhost:5173"})
	testza.AssertNoError(t, dialWith(f, "http://localhost:5173"))
	testza.AssertNotNil(t, dialWith(f, "http://evil.example"))

	open := serve(t, session.DefaultConfig(), []string{"*"})
	testza.AssertNoError(t, dialWith(open, "http://evil.example"))
}

func TestHeartbeatTimeoutAndReconnect(t *testing.T) {
	cfg := session.DefaultConfig()
	cfg.HeartbeatInterval = 20 * time.Millisecond
	cfg.HeartbeatTimeout = 100 * time.Millisecond
	f := serve(t, cfg, nil)
	tr := NewClientTransport(f.url, nil, nil)

	// A machine slow enough to miss the timeout before the Welcome gets
	// another try.
	welcomed := func() (stream kladosv1connect.RealtimeServiceSessionClientStream, id string) {
		realtimetest.Eventually(t, "a Welcome", func() bool {
			stream = open(t, tr)
			_ = stream.Send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}})
			msg, err := stream.Receive()
			id = msg.GetWelcome().GetSessionId()
			return err == nil && id != ""
		})
		return stream, id
	}
	stream, first := welcomed()
	testza.AssertEqual(t, connect.CodeDeadlineExceeded, codeOf(receiveError(stream)))

	_, second := welcomed()
	testza.AssertNotEqual(t, first, second)
}

func TestFrameGuardCountsFragmentedMessages(t *testing.T) {
	frame := func(opcode byte, fin bool, length int) []byte {
		b0 := opcode
		if fin {
			b0 |= 0x80
		}
		head := []byte{b0, 0x80 | 126, byte(length >> 8), byte(length), 1, 2, 3, 4}
		return append(head, make([]byte, length)...)
	}
	c := &guardedConn{limit: 100_000}
	testza.AssertNoError(t, c.scan(frame(0x2, false, 60_000)))
	testza.AssertNoError(t, c.scan(frame(0x9, true, 0)))
	testza.AssertEqual(t, errMessageTooLarge, c.scan(frame(0x0, true, 60_000)))

	c = &guardedConn{limit: 100_000}
	whole := append(frame(0x2, true, 60_000), frame(0x2, true, 60_000)...)
	for len(whole) > 0 {
		n := min(len(whole), 7)
		testza.AssertNoError(t, c.scan(whole[:n]))
		whole = whole[n:]
	}
}

// connect-bidi-web starts an RPC for every new stream id on a socket, with no
// limit; the seam allows one.
func TestSecondStreamOnASocketIsRefused(t *testing.T) {
	f := serve(t, session.DefaultConfig(), nil)
	shared := connectwebsocket.NewTransport(f.url)
	first := open(t, shared)
	hello(t, first)
	second := open(t, shared)
	_ = second.Send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}})
	msg, err := second.Receive()
	testza.AssertNil(t, msg.GetWelcome(), "a second stream got a Session")
	testza.AssertNotNil(t, err)
	_, err = first.Receive()
	testza.AssertNotNil(t, err)
}

// A Session blocked writing to a peer that stopped reading cannot run its
// heartbeat check; the write deadline ends it instead.
func TestWritesToAStalledPeerTimeOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		old := writeTimeout
		writeTimeout = 50 * time.Millisecond
		defer func() { writeTimeout = old }()
		server, client := net.Pipe()
		defer client.Close()
		c := &guardedConn{Conn: server}
		start := time.Now()
		_, err := c.Write([]byte("nobody reads this"))
		testza.AssertNotNil(t, err)
		testza.AssertEqual(t, writeTimeout, time.Since(start))
	})
}

// A ping frame in the middle of a fragmented message must not feed the
// stream-id probe: otherwise it can show the guard the first stream's id
// while the library reads a new one from the continuation.
func TestFrameGuardIgnoresInterleavedControlFrames(t *testing.T) {
	key := [4]byte{9, 8, 7, 6}
	frame := func(b0 byte, payload []byte) []byte {
		out := []byte{b0, 0x80 | byte(len(payload)), key[0], key[1], key[2], key[3]}
		for i, v := range payload {
			out = append(out, v^key[i%4])
		}
		return out
	}
	c := &guardedConn{limit: 1 << 20}
	testza.AssertNoError(t, c.scan(frame(0x82, []byte{0, 0, 0, 1, 6, 0, 0, 0, 0})))
	var attack []byte
	attack = append(attack, frame(0x02, []byte{0})...)
	attack = append(attack, frame(0x89, []byte{0, 0, 1, 6})...)
	attack = append(attack, frame(0x80, []byte{0, 0, 2, 6, 0, 0, 0, 0})...)
	testza.AssertEqual(t, errSecondStream, c.scan(attack))
}

func TestSessionCapUsesTheRemoteAddress(t *testing.T) {
	cfg := session.DefaultConfig()
	cfg.MaxSessionsPerPeer = 1
	f := serve(t, cfg, nil)
	first := open(t, NewClientTransport(f.url, nil, nil))
	hello(t, first)
	second := open(t, NewClientTransport(f.url, nil, nil))
	_ = second.Send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}})
	testza.AssertEqual(t, connect.CodeResourceExhausted, codeOf(receiveError(second)))
}

// pipes is a listener whose connections never leave the process, so that a
// server and its clients run on fake time.
type pipes struct {
	conns chan net.Conn
	done  chan struct{}
}

func (p *pipes) Accept() (net.Conn, error) {
	select {
	case c := <-p.conns:
		return c, nil
	case <-p.done:
		return nil, net.ErrClosed
	}
}
func (p *pipes) Close() error   { close(p.done); return nil }
func (p *pipes) Addr() net.Addr { return &net.TCPAddr{} }

func (p *pipes) dial(context.Context, string, string) (net.Conn, error) {
	server, client := net.Pipe()
	p.conns <- server
	return client, nil
}

// A client that does not close its socket cannot make the server hold it: not
// before a Session, not after one, however that ended.
func TestASocketIsNotHeldWithoutASession(t *testing.T) {
	const flagHeaders, flagReset = 0x06, 0x07
	headers := `{"metadata":{":path":["` + kladosv1connect.RealtimeServiceSessionProcedure + `"],"Content-Type":["application/connect+proto"]%s}}`
	message := func(msg *kladosv1.ClientMessage) []byte {
		b, err := proto.Marshal(msg)
		testza.AssertNoError(t, err)
		return b
	}
	greeting := message(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}})
	pong := message(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Pong{Pong: &kladosv1.Pong{}}})

	for name, use := range map[string]func(send func(flag byte, payload []byte)){
		"none begins": func(func(byte, []byte)) {},
		"it is refused": func(send func(byte, []byte)) {
			send(flagHeaders, fmt.Appendf(nil, headers, ""))
			send(0, pong)
		},
		"the client resets it": func(send func(byte, []byte)) {
			send(flagHeaders, fmt.Appendf(nil, headers, ""))
			send(0, greeting)
			send(flagReset, nil)
		},
		"its time is up": func(send func(byte, []byte)) {
			send(flagHeaders, fmt.Appendf(nil, headers, `,"Connect-Timeout-Ms":["50"]`))
			send(0, greeting)
		},
		"another one after it": func(send func(byte, []byte)) {
			send(flagHeaders, fmt.Appendf(nil, headers, ""))
			send(0, pong)
			for range 20 {
				time.Sleep(5 * time.Second)
				send(flagHeaders, fmt.Appendf(nil, headers, ""))
				send(0, greeting)
			}
		},
		"it runs for long": func(send func(byte, []byte)) {
			send(flagHeaders, fmt.Appendf(nil, headers, ""))
			send(0, greeting)
			for range 20 {
				time.Sleep(10 * time.Second)
				send(0, pong)
			}
			send(flagReset, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := connect.NewServer()
				kladosv1connect.RegisterRealtimeServiceHandler(server, session.NewHandler(t.Context(), realtime.Backend{Views: realtimetest.NewViews()}, session.DefaultConfig()))
				mux := http.NewServeMux()
				Mount(mux, server, nil)
				left := make(chan time.Time, 1)
				ln := &pipes{conns: make(chan net.Conn), done: make(chan struct{})}
				srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					mux.ServeHTTP(w, r)
					left <- time.Now()
				})}
				go func() { _ = srv.Serve(ln) }()
				defer srv.Close()

				client := &http.Client{Transport: &http.Transport{DialContext: ln.dial}}
				conn, _, err := websocket.Dial(t.Context(), "ws://klados"+Path, &websocket.DialOptions{HTTPClient: client})
				testza.AssertNoError(t, err)
				defer conn.CloseNow()
				go func() {
					// Whatever it is told, it does not close its end.
					for err := error(nil); err == nil; {
						_, _, err = conn.Read(context.Background())
					}
				}()
				use(func(flag byte, payload []byte) {
					frame := append([]byte{0, 0, 0, 1, flag}, binary.BigEndian.AppendUint32(nil, uint32(len(payload)))...)
					_ = conn.Write(context.Background(), websocket.MessageBinary, append(frame, payload...))
				})
				used := time.Now()
				select {
				case at := <-left:
					switch name {
					case "it runs for long":
						testza.AssertTrue(t, at.After(used), "it was closed while its Session ran")
					case "another one after it":
						testza.AssertTrue(t, at.Before(used), "another Session kept it")
					}
				case <-time.After(time.Hour):
					t.Error("the server still has the socket after an hour")
				}
			})
		})
	}
}
