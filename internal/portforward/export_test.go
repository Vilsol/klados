package portforward

import (
	"context"

	"github.com/Vilsol/klados/internal/cluster"
)

// UseLiveTestTunnel replaces the SPDY tunnel with one that is ready at once
// and stays up until stopped, for tests outside this package.
func UseLiveTestTunnel(m *Manager) {
	m.checkPort = func(endpoint) error { return nil }
	m.tunnel = func(ctx context.Context, _ *cluster.Connection, _, _ string, local endpoint, _ int, onReady func(uint16)) error {
		localPort := local.port
		if localPort == 0 {
			localPort = 40123
		}
		onReady(uint16(localPort))
		<-ctx.Done()
		return nil
	}
}
