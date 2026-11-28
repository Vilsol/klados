package portforward

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"

	"github.com/Vilsol/klados/internal/cluster"
)

// defaultRunTunnel is the tunnel layer: one SPDY port-forward to podName.
func defaultRunTunnel(ctx context.Context, conn *cluster.Connection, namespace, podName string, localPort, remotePort int, onReady func(uint16)) error {
	url := conn.Clientset.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(namespace).
		Name(podName).
		SubResource("portforward").
		URL()

	transport, upgrader, err := spdy.RoundTripperFor(conn.Config)
	if err != nil {
		return fmt.Errorf("creating SPDY transport: %w", err)
	}
	dialer := &ctxDialer{ctx: ctx, upgrader: upgrader, client: &http.Client{Transport: transport}, url: url.String()}

	ports := []string{fmt.Sprintf("%d:%d", localPort, remotePort)}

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

	fw, err := portforward.New(dialer, ports, stopCh, readyCh, io.Discard, io.Discard)
	if err != nil {
		return fmt.Errorf("creating port-forwarder: %w", err)
	}

	go func() {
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
	upgrader spdy.Upgrader
	client   *http.Client
	url      string
}

func (d *ctxDialer) Dial(protocols ...string) (httpstream.Connection, string, error) {
	req, err := http.NewRequestWithContext(d.ctx, http.MethodPost, d.url, nil)
	if err != nil {
		return nil, "", fmt.Errorf("creating request: %w", err)
	}
	return spdy.Negotiate(d.upgrader, d.client, req, protocols...)
}
