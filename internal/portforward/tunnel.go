package portforward

import (
	"context"
	"fmt"
	"io"
	"net/http"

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
	dialer := spdy.NewDialer(upgrader, &http.Client{Transport: transport}, "POST", url)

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
