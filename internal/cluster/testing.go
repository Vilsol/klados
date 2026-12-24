//go:build !release

package cluster

import (
	"context"
	"net/http"
	"time"

	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
)

// NewTestConnection builds a Connection with a live connCtx for unit tests.
// disc may be nil when the test doesn't exercise discovery.
func NewTestConnection(dyn dynamic.Interface, disc discovery.DiscoveryInterface) *Connection {
	ctx, cancel := context.WithCancel(context.Background())
	return &Connection{Dynamic: dyn, Discovery: disc, connCtx: ctx, cancel: cancel}
}

// CloseForTest cancels the test connection's context (simulates Disconnect).
func (c *Connection) CloseForTest() {
	if c.cancel != nil {
		c.cancel()
	}
}

// SetConnectionForTest directly injects a Connection into the Manager for
// unit testing, under the id contextRef.
func (m *Manager) SetConnectionForTest(contextRef string, conn *Connection) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := ContextID(contextRef)
	if conn.ID == "" {
		conn.ID = id
	}
	m.connections[id] = conn
}

// SetDiscoveredResourcesForTest pre-populates the discoveredResources map for
// unit testing, as a discovery round that read every group would.
func (m *Manager) SetDiscoveredResourcesForTest(contextRef string, resources []APIResource) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := ContextID(contextRef)
	if m.discoveredResources == nil {
		m.discoveredResources = map[ContextID][]APIResource{}
	}
	m.discoveredResources[id] = resources
	if m.discoveryFailed == nil {
		m.discoveryFailed = map[ContextID]map[string]bool{}
	}
	m.discoveryFailed[id] = map[string]bool{}
}

// QuickMonitorForTest shortens every wait of the monitors of connections made
// from now on, for tests on real sockets, which wait for states and not for
// times. A failed credential plugin is not tried again by itself. Only silence
// takes seconds: a server in the test's own process on a busy machine is as
// silent for a while as one that is gone.
func (m *Manager) QuickMonitorForTest() {
	m.timing = monitorTiming{
		first: 3 * time.Second, silence: 3 * time.Second, confirm: 10 * time.Millisecond,
		attempt: 300 * time.Millisecond, patient: 6 * time.Second,
		interval: 100 * time.Millisecond, retryMin: 10 * time.Millisecond, retryMax: 100 * time.Millisecond,
		quiet: 50 * time.Millisecond, outage: time.Minute, spacing: 10 * time.Millisecond,
		credentials: 200 * time.Millisecond, pluginMin: time.Hour, pluginMax: time.Hour,
	}
}

// ObserveCallsForTest passes every call that the clients of a connected
// context send from now on to fn, and whether it carries the mark of a write
// that Serve runs. (An upgrade, a shell say, has a transport of its own.)
func (m *Manager) ObserveCallsForTest(id string, fn func(req *http.Request, served bool)) error {
	conn, err := m.GetConnection(id)
	if err != nil {
		return err
	}
	p := *conn.link.currentPool()
	p.rt = observer{p.rt, fn}
	conn.link.adopt(&p)
	return nil
}

type observer struct {
	http.RoundTripper
	fn func(req *http.Request, served bool)
}

func (o observer) RoundTrip(req *http.Request) (*http.Response, error) {
	if probeOf(req.Context()) == nil {
		o.fn(req, mannerOf(req.Context()).op != nil)
	}
	return o.RoundTripper.RoundTrip(req)
}
