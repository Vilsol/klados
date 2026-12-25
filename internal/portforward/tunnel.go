package portforward

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/gorilla/websocket"
	"k8s.io/apimachinery/pkg/util/httpstream"
	httpstreamspdy "k8s.io/apimachinery/pkg/util/httpstream/spdy"
	protocols "k8s.io/apimachinery/pkg/util/portforward"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/podstream"
)

// spdyInWebSocket is how a port-forward goes through a WebSocket: SPDY as without one.
var spdyInWebSocket = podstream.WebSocket{
	Protocol: protocols.WebsocketsSPDYTunnelingPortForwardV1,
	Streams: func(ws *websocket.Conn) (httpstream.Connection, error) {
		return httpstreamspdy.NewClientConnectionWithPings(portforward.NewTunnelingConnection("klados", ws), portforward.PingPeriod)
	},
}

// defaultRunTunnel is the tunnel layer: one port-forward to podName.
func defaultRunTunnel(ctx context.Context, conn *cluster.Connection, namespace, podName string, local endpoint, remotePort int, onReady func(uint16)) error {
	url := conn.Clientset.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(namespace).
		Name(podName).
		SubResource("portforward").
		URL()

	transport, upgrader, err := podstream.RoundTripperFor(conn, spdyInWebSocket)
	if err != nil {
		return fmt.Errorf("creating the tunnel's transport: %w", err)
	}
	dialer := &ctxDialer{ctx: ctx, conn: conn, upgrader: upgrader, client: &http.Client{Transport: transport}, url: url.String()}

	ports := []string{fmt.Sprintf("%d:%d", local.port, remotePort)}

	stopCh := make(chan struct{})
	readyCh := make(chan struct{})
	done := make(chan struct{})
	defer close(done)

	go func() {
		select {
		case <-ctx.Done():
			close(stopCh)
		case <-done:
		}
	}()

	fw, err := portforward.NewOnAddresses(dialer, []string{cmp.Or(local.address, "localhost")}, ports, stopCh, readyCh, io.Discard, io.Discard)
	if err != nil {
		return fmt.Errorf("creating port-forwarder: %w", err)
	}

	go func() {
		defer caught.Panic(ctx, "opening a port-forward", nil)
		select {
		case <-readyCh:
		case <-done:
			return
		}
		if fwPorts, err := fw.GetPorts(); err == nil && len(fwPorts) > 0 {
			onReady(fwPorts[0].Local)
		}
	}()

	return fw.ForwardPorts()
}

// ctxDialer is spdy.NewDialer with the request bound to ctx: client-go's
// dialer builds a context-less request, so a stop could not interrupt a
// dial or TLS handshake hanging on a dead network.
type ctxDialer struct {
	ctx      context.Context
	conn     *cluster.Connection
	upgrader spdy.Upgrader
	client   *http.Client
	url      string
}

func (d *ctxDialer) Dial(protocols ...string) (httpstream.Connection, string, error) {
	req, err := http.NewRequestWithContext(d.ctx, http.MethodPost, d.url, nil)
	if err != nil {
		return nil, "", fmt.Errorf("creating request: %w", err)
	}
	c, protocol, err := spdy.Negotiate(d.upgrader, d.client, req, protocols...)
	if err != nil {
		return nil, "", err
	}
	return heardConnection{c, d.conn}, protocol, nil
}

// heardConnection tells the cluster connection that what the tunnel receives
// comes from a cluster that is alive: the tunnel has a TCP connection of its
// own that nothing else watches.
type heardConnection struct {
	httpstream.Connection
	conn *cluster.Connection
}

func (c heardConnection) CreateStream(headers http.Header) (httpstream.Stream, error) {
	s, err := c.Connection.CreateStream(headers)
	if err != nil {
		return nil, err
	}
	return heardStream{s, c.conn}, nil
}

func (c heardConnection) RemoveStreams(streams ...httpstream.Stream) {
	for i, s := range streams {
		if h, ok := s.(heardStream); ok {
			streams[i] = h.Stream
		}
	}
	c.Connection.RemoveStreams(streams...)
}

type heardStream struct {
	httpstream.Stream
	conn *cluster.Connection
}

func (s heardStream) Read(p []byte) (int, error) {
	n, err := s.Stream.Read(p)
	if n > 0 {
		s.conn.Heard()
	}
	return n, err
}
