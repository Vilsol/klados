//go:build !release

package cluster

import (
	"context"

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
// unit testing, under the id contextRef resolves to.
func (m *Manager) SetConnectionForTest(contextRef string, conn *Connection) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.resolveLocked(contextRef)
	if conn.ID == "" {
		conn.ID = id
	}
	if conn.key == "" {
		conn.key = m.contextKeyLocked(id)
	}
	m.connections[id] = conn
}

// SetDiscoveredResourcesForTest pre-populates the discoveredResources map for
// unit testing, as a discovery round that read every group would.
func (m *Manager) SetDiscoveredResourcesForTest(contextRef string, resources []APIResource) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.resolveLocked(contextRef)
	if m.discoveredResources == nil {
		m.discoveredResources = map[ContextID][]APIResource{}
	}
	m.discoveredResources[id] = resources
	if m.discoveryFailed == nil {
		m.discoveryFailed = map[ContextID]map[string]bool{}
	}
	m.discoveryFailed[id] = map[string]bool{}
}
