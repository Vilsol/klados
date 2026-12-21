package server

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/realtime/transport"
)

func realtimeHello(t *testing.T, tr connect.Transport) (*kladosv1.Welcome, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stream, err := kladosv1connect.NewRealtimeServiceClient(connect.NewClient(tr)).Session(ctx)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	if err := stream.Send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}}); err != nil {
		return nil, err
	}
	msg, err := stream.Receive()
	if err != nil {
		return nil, err
	}
	return msg.GetWelcome(), nil
}

// The Session through the real middleware chain over the WebSocket the
// browser uses; plain HTTP (h2c) does not serve it, because it would read
// messages without the WebSocket's size bound.
func TestRealtimeSessionBehindMiddleware(t *testing.T) {
	srv := bootstrapServer(t)
	testza.AssertNoError(t, srv.Start(srv.ctx))
	t.Cleanup(func() { _ = srv.Stop() })
	wsURL := fmt.Sprintf("ws://127.0.0.1:%d%s", srv.Port(), transport.Path)
	allowed := http.Header{"Cookie": {tokenCookie(srv)}, "Origin": {devOrigin}}

	welcome, err := realtimeHello(t, transport.NewClientTransport(wsURL, nil, allowed))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, uint32(1), welcome.GetProtocolVersion())

	h2c := new(http.Protocols)
	h2c.SetUnencryptedHTTP2(true)
	httpClient := &http.Client{Transport: headerTransport{&http.Transport{Protocols: h2c}, allowed}}
	_, err = realtimeHello(t, connecthttp.NewTransport(httpClient, fmt.Sprintf("http://127.0.0.1:%d", srv.Port())))
	testza.AssertNotNil(t, err, "the Session is reachable over h2c")
	_, err = kladosv1connect.NewAppServiceClient(connect.NewClient(connecthttp.NewTransport(httpClient, fmt.Sprintf("http://127.0.0.1:%d", srv.Port())))).
		GetCapabilities(context.Background(), &kladosv1.EmptyRequest{})
	testza.AssertNoError(t, err, "other RPCs still work over h2c")

	for name, header := range map[string]http.Header{
		"no token":       {"Origin": {devOrigin}},
		"foreign origin": {"Cookie": {tokenCookie(srv)}, "Origin": {"http://evil.example"}},
	} {
		_, err := realtimeHello(t, transport.NewClientTransport(wsURL, nil, header))
		testza.AssertNotNil(t, err, name)
	}
	rebinding := &http.Client{Transport: hostTransport{base: http.DefaultTransport, host: foreignHost(srv)}}
	_, err = realtimeHello(t, transport.NewClientTransport(wsURL, rebinding, allowed))
	testza.AssertNotNil(t, err)
}

type hostTransport struct {
	base http.RoundTripper
	host string
}

func (h hostTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = h.host
	return h.base.RoundTrip(r)
}
