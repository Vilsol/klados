// Package podstream connects to a pod for what needs both directions at once: a
// shell or a port-forward. An API server takes that over SPDY and, since Kubernetes
// 1.30 (a port-forward since 1.31), over a WebSocket, which more proxies let pass.
// As kubectl does, klados tries the WebSocket first, and SPDY if that is refused.
//
// client-go has a fallback of its own (remotecommand.NewFallbackExecutor,
// portforward.NewFallbackDialer), which takes whatever answer is no upgrade for a
// proof that nothing began. But where a proxy passes the request on and fails at the
// answer, a shell may run. So the other protocol is tried at once only if it is
// certain that nothing began. Else the caller gets the error, and the other protocol
// comes first when it asks again (cluster.Connection.SPDYFirst).
//
// Each try is a request of its own that passes the connection's gate
// (cluster/link.go), which asks again whether klados may write.
package podstream

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"

	"github.com/gorilla/websocket"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/portforward"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/transport/spdy"

	"github.com/Vilsol/klados/internal/cluster"
)

// WebSocket says how streams go through one.
type WebSocket struct {
	// Protocol is the subprotocol to ask for.
	Protocol string
	// Streams makes the connection that streams are created on.
	Streams func(*websocket.Conn) (httpstream.Connection, error)
}

// RoundTripperFor is client-go's spdy.RoundTripperFor with a WebSocket besides. What
// it returns is good for one connection.
func RoundTripperFor(conn *cluster.Connection, ws WebSocket) (http.RoundTripper, spdy.Upgrader, error) {
	overSPDY, upgrader, err := spdy.RoundTripperFor(conn.Config)
	if err != nil {
		return nil, nil, err
	}
	d := &dialer{protocol: ws.Protocol, proxy: conn.Config.Proxy}
	if d.proxy == nil {
		d.proxy = http.ProxyFromEnvironment
	}
	if d.tls, err = rest.TLSConfigFor(conn.Config); err != nil {
		return nil, nil, err
	}
	overWebSocket, err := rest.HTTPWrappersForConfig(conn.Config, d)
	if err != nil {
		return nil, nil, err
	}
	u := &upgrade{conn: conn, spdy: overSPDY, upgrader: upgrader, webSocket: overWebSocket, dialer: d, streams: ws.Streams}
	return u, u, nil
}

type upgrade struct {
	conn      *cluster.Connection
	spdy      http.RoundTripper
	upgrader  spdy.Upgrader
	webSocket http.RoundTripper
	dialer    *dialer
	streams   func(*websocket.Conn) (httpstream.Connection, error)
}

// verdict is what is known of a try.
type verdict int

const (
	// final: it is open, or the gate let nothing out.
	final verdict = iota
	// refused: nothing began, for certain.
	refused
	// uncertain: nothing is open, and something may have begun.
	uncertain
)

// RoundTrip takes the request of a SPDY client.
func (u *upgrade) RoundTrip(req *http.Request) (*http.Response, error) {
	first, second := u.overWebSocket, u.overSPDY
	spdyFirst := u.conn.SPDYFirst.Load()
	if spdyFirst {
		first, second = second, first
	}
	resp, v, err := first(req)
	if v == uncertain {
		u.conn.SPDYFirst.Store(!spdyFirst)
	}
	if v != refused {
		return resp, err
	}
	other, _, err := second(req)
	if resp == nil {
		return other, err
	}
	// Who may "create" and not "get" pods/exec gets a shell over SPDY alone. If a
	// proxy does not pass that, the right that is missing says more than its answer.
	if err == nil && other.StatusCode != http.StatusSwitchingProtocols && other.StatusCode != http.StatusForbidden &&
		resp.StatusCode == http.StatusForbidden && fromAPIServer(resp) {
		_ = other.Body.Close()
		return resp, nil
	}
	_ = resp.Body.Close()
	return other, err
}

func (u *upgrade) overWebSocket(req *http.Request) (*http.Response, verdict, error) {
	req = req.Clone(req.Context())
	req.Method = http.MethodGet
	resp, err := u.webSocket.RoundTrip(req)
	switch {
	case err == nil && u.dialer.ws != nil:
		resp.Header.Set(httpstream.HeaderProtocolVersion, strings.TrimPrefix(u.dialer.protocol, portforward.WebsocketsSPDYTunnelingPrefix))
		return resp, final, nil
	case err == nil:
		return resp, judge(resp), nil
	case !u.dialer.dialed:
		return nil, final, err
	case !u.dialer.connected:
		return nil, refused, err
	}
	return nil, uncertain, err
}

func (u *upgrade) overSPDY(req *http.Request) (*http.Response, verdict, error) {
	resp, err := u.spdy.RoundTrip(req)
	if err != nil {
		return nil, uncertain, err
	}
	return resp, judge(resp), nil
}

func judge(resp *http.Response) verdict {
	switch {
	case resp.StatusCode == http.StatusSwitchingProtocols:
		return final
	case resp.StatusCode == http.StatusUnauthorized:
		// A credential plugin was started for new credentials by now. A second
		// answer like this would start it once more.
		return uncertain
	case resp.StatusCode < http.StatusInternalServerError, fromAPIServer(resp):
		return refused
	}
	// A proxy may have failed at the answer of an API server that opened a shell.
	return uncertain
}

// fromAPIServer: the answer is a Status, and not what a proxy or a kubelet says.
func fromAPIServer(resp *http.Response) bool {
	const status = `{"kind":"Status"`
	start := make([]byte, len(status))
	n, _ := io.ReadFull(resp.Body, start)
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(strings.NewReader(string(start[:n])), resp.Body), resp.Body}
	return string(start[:n]) == status
}

func (u *upgrade) NewConnection(resp *http.Response) (httpstream.Connection, error) {
	switch {
	case resp.StatusCode != http.StatusSwitchingProtocols:
		return nil, refusal(resp)
	case u.dialer.ws != nil:
		return u.streams(u.dialer.ws)
	}
	return u.upgrader.NewConnection(resp)
}

// refusal is what a server says that opens nothing: the API server with a Status,
// the kubelet in plain words.
func refusal(resp *http.Response) error {
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var status metav1.Status
	if json.Unmarshal(body, &status) == nil && status.Kind == "Status" && status.Message != "" {
		return &apierrors.StatusError{ErrStatus: status}
	}
	return errors.New(cmp.Or(strings.TrimSpace(string(body)), "the server answered "+resp.Status))
}

// dialer opens a WebSocket. client-go's keeps the server's answer to itself, by which
// the gate and judge go.
type dialer struct {
	protocol string
	proxy    func(*http.Request) (*url.URL, error)
	tls      *tls.Config

	// dialed: the gate let the request pass. connected: a byte of it may have been sent.
	dialed, connected bool
	ws                *websocket.Conn
}

const bufferSize = 32<<10 + 1<<10 // what is copied at once, and what is in front of it

func (d *dialer) RoundTrip(req *http.Request) (*http.Response, error) {
	d.dialed = true
	answered := func() bool { return true }
	defer func() { answered() }()
	ctx := httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotConn: func(got httptrace.GotConnInfo) {
		d.connected = true
		// The library waits for an answer whatever becomes of ctx.
		answered = context.AfterFunc(req.Context(), func() { _ = got.Conn.Close() })
	}})
	header := req.Header.Clone()
	header.Del(httpstream.HeaderProtocolVersion)
	at := *req.URL
	at.Scheme = strings.Replace(at.Scheme, "http", "ws", 1)
	ws, resp, err := (&websocket.Dialer{
		Proxy: d.proxy, TLSClientConfig: d.tls, Subprotocols: []string{d.protocol}, ReadBufferSize: bufferSize, WriteBufferSize: bufferSize,
	}).DialContext(ctx, at.String(), header)
	switch {
	case errors.Is(err, websocket.ErrBadHandshake) && resp.StatusCode != http.StatusSwitchingProtocols:
		return resp, nil
	case err != nil:
		return nil, err
	case ws.Subprotocol() != d.protocol:
		_ = ws.Close()
		return nil, fmt.Errorf("the server speaks %q over the WebSocket", ws.Subprotocol())
	}
	d.ws = ws
	return resp, nil
}
