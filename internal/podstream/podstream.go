// Package podstream connects to a pod for what needs both directions at once: a
// shell or a port-forward. API servers take that over SPDY, which some proxies do not
// pass, and since Kubernetes 1.30 (a port-forward since 1.31) over a WebSocket.
//
// klados asks for SPDY and, if that is refused, for a WebSocket. kubectl does it the
// other way round. But over SPDY the right to "create" is enough, for which a WebSocket
// gets a 403 that the cluster's audit log keeps, and an API server up to 1.35 says of a
// shell in a WebSocket that it ended well when its kubelet was lost. So for whom SPDY
// works, all stays as it is.
//
// client-go's own fallback (remotecommand.NewFallbackExecutor,
// portforward.NewFallbackDialer) takes whatever answer is no upgrade for a proof that
// nothing began. But where a proxy passes the request on and fails at the answer, a
// shell may run. So the other protocol is tried at once only after an answer that
// refuses the first. If something may have begun, the caller gets the error, and the
// other protocol comes first when it asks again (cluster.Connection.WebSocketFirst).
//
// What may have begun and broke says little of SPDY: the cluster or the network may
// have gone away just then. So it comes first once more after a while. Behind a proxy
// that fails at it, this costs the user one more error for each connection, and no
// more: the second one settles it.
//
// Each try is a request of its own that passes the connection's gate
// (cluster/link.go), which asks again whether klados may write.
package podstream

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strings"
	"time"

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

// RoundTripperFor is client-go's spdy.RoundTripperFor with a WebSocket to fall back on. What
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

// pardon is how long after it broke SPDY is tried first again.
const pardon = 5 * time.Minute

func (u *upgrade) pardoned() bool {
	broke := u.conn.SPDYBroke.Load()
	return broke > 0 && time.Since(time.Unix(0, broke)) >= pardon
}

// broke is what is made of a SPDY that failed: again is whether it was pardoned before.
func (u *upgrade) broke(again bool) {
	if again {
		u.conn.SPDYBroke.Store(-1)
	} else {
		u.conn.SPDYBroke.CompareAndSwap(0, time.Now().UnixNano())
	}
	u.conn.WebSocketFirst.Store(true)
}

// settled: one of the two opened, where SPDY did or was refused.
func (u *upgrade) settled(webSocketFirst bool) {
	u.conn.SPDYBroke.Store(0)
	u.conn.WebSocketFirst.Store(webSocketFirst)
}

// verdict is what is known of a try.
type verdict int

const (
	opened verdict = iota
	// final: it did not open, and the other protocol would do no better: the cluster
	// says no, or nothing was sent.
	final
	// refused: the protocol is, and nothing began.
	refused
	// uncertain: something may have begun.
	uncertain
)

// RoundTrip takes the request of a SPDY client.
func (u *upgrade) RoundTrip(req *http.Request) (*http.Response, error) {
	first, second := u.overSPDY, u.overWebSocket
	marked := u.conn.WebSocketFirst.Load()
	webSocketFirst := marked && !u.pardoned()
	if webSocketFirst {
		first, second = second, first
	}
	resp, v, err := first(req)
	switch {
	case v == uncertain && webSocketFirst:
		u.conn.WebSocketFirst.Store(false)
	case v == uncertain:
		u.broke(marked)
	case v == opened && !webSocketFirst:
		u.settled(false)
	}
	if v != refused {
		return resp, err
	}
	other, v, err := second(req)
	if v == opened {
		u.settled(!webSocketFirst)
	}
	if v == opened || err != nil {
		_ = resp.Body.Close()
		return other, err
	}
	spdy, webSocket := resp, other
	if webSocketFirst {
		spdy, webSocket = other, resp
	}
	// Where only a WebSocket passes, the right to "get" is what is missing, and says
	// more than the proxy.
	if forbidden(webSocket) && !forbidden(spdy) {
		_ = spdy.Body.Close()
		return webSocket, nil
	}
	_ = webSocket.Body.Close()
	return spdy, nil
}

func (u *upgrade) overSPDY(req *http.Request) (*http.Response, verdict, error) {
	resp, v, err := try(u.spdy, req)
	if v == refused && forbidden(resp) {
		return resp, final, nil // API servers up to 1.34 want no more than "get" for a WebSocket
	}
	return resp, v, err
}

func (u *upgrade) overWebSocket(req *http.Request) (*http.Response, verdict, error) {
	req = req.Clone(req.Context())
	req.Method = http.MethodGet
	resp, v, err := try(u.webSocket, req)
	if v == opened {
		resp.Header.Set(httpstream.HeaderProtocolVersion, strings.TrimPrefix(u.dialer.protocol, portforward.WebsocketsSPDYTunnelingPrefix))
	}
	return resp, v, err
}

func try(over http.RoundTripper, req *http.Request) (*http.Response, verdict, error) {
	// What a proxy is asked for a connection with comes past here as well.
	var ours, sent bool
	ctx := httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		WroteHeaderField: func(key string, _ []string) { ours = ours || key == httpstream.HeaderUpgrade },
		WroteRequest:     func(end httptrace.WroteRequestInfo) { sent = sent || ours && end.Err == nil },
	})
	resp, err := over.RoundTrip(req.WithContext(ctx))
	switch {
	case err == nil:
		return resp, judge(resp), nil
	case sent && ctx.Err() == nil:
		return nil, uncertain, err
	}
	return nil, final, err
}

func judge(resp *http.Response) verdict {
	switch code := resp.StatusCode; {
	case code == http.StatusSwitchingProtocols:
		return opened
	case code == http.StatusForbidden, // of a proxy (Envoy), or of the API server for the one method or the other
		code == http.StatusMethodNotAllowed, code == http.StatusUpgradeRequired, code == http.StatusNotImplemented:
		return refused
	case fromAPIServer(resp):
		// Of a request without its Upgrade header, which a proxy took away (nginx), it
		// says that. Any other "no" is about the pod or the cluster.
		if code == http.StatusBadRequest && strings.Contains(strings.ToLower(said(resp)), "upgrade") {
			return refused
		}
		return final
	case code == http.StatusUnauthorized, // the credentials are the same, and a plugin would run once more
		code == http.StatusNotFound, code == http.StatusTooManyRequests, code == http.StatusInternalServerError: // a kubelet's words
		return final
	case code < http.StatusInternalServerError:
		return refused
	}
	// A proxy may have failed at the answer of an API server that opened a shell.
	return uncertain
}

func forbidden(resp *http.Response) bool {
	return resp.StatusCode == http.StatusForbidden && fromAPIServer(resp)
}

// fromAPIServer: the answer is a Status, and not what a proxy or a kubelet says.
func fromAPIServer(resp *http.Response) bool {
	return strings.HasPrefix(said(resp), `{"kind":"Status"`)
}

// said is the text of an answer that opened nothing, which can be read again.
func said(resp *http.Response) string {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return string(body)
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

// begun is a Status up to its message, or into it: of an answer to a WebSocket the
// library keeps the first 1024 bytes.
var begun = regexp.MustCompile(`^{"kind":"Status".*?"message":("(?:[^"\\]|\\[^u]|\\u[0-9a-fA-F]{4})*)("?)`)

// refusal is what a server says that opens nothing: the API server with a Status,
// the kubelet in plain words.
func refusal(resp *http.Response) error {
	text := said(resp)
	var status metav1.Status
	if json.Unmarshal([]byte(text), &status) == nil && status.Kind == "Status" && status.Message != "" {
		return &apierrors.StatusError{ErrStatus: status}
	}
	if m := begun.FindStringSubmatch(text); m != nil && json.Unmarshal([]byte(m[1]+`"`), &status.Message) == nil && status.Message != "" {
		if m[2] == "" {
			status.Message += "…"
		}
		status.Code = int32(resp.StatusCode)
		return &apierrors.StatusError{ErrStatus: status}
	}
	return errors.New(cmp.Or(strings.TrimSpace(text), "the server answered "+resp.Status))
}

// dialer opens a WebSocket. client-go's keeps to itself what the server answered, by
// which the gate and judge go.
type dialer struct {
	protocol string
	proxy    func(*http.Request) (*url.URL, error)
	tls      *tls.Config
	ws       *websocket.Conn
}

const bufferSize = 32<<10 + 1<<10 // what is copied at once, and what is in front of it

func (d *dialer) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	answered := func() bool { return true }
	defer func() { answered() }()
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err == nil {
			// The library waits for an answer, of a proxy too, whatever becomes of ctx.
			answered = context.AfterFunc(ctx, func() { _ = conn.Close() })
		}
		return conn, err
	}
	header := req.Header.Clone()
	header.Del(httpstream.HeaderProtocolVersion)
	at := *req.URL
	at.Scheme = strings.Replace(at.Scheme, "http", "ws", 1)
	ws, resp, err := (&websocket.Dialer{
		NetDialContext: dial, Proxy: d.proxy, TLSClientConfig: d.tls, Subprotocols: []string{d.protocol}, ReadBufferSize: bufferSize, WriteBufferSize: bufferSize,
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
