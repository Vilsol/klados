package cluster

import (
	"maps"
	"slices"
	"strings"
)

// Unverified says who exempts a context from the check of its API server's
// certificate.
type Unverified string

const (
	// UnverifiedByKubeconfig: its cluster has insecure-skip-tls-verify, as for
	// kubectl.
	UnverifiedByKubeconfig Unverified = "kubeconfig"
	// UnverifiedBySettings: klados' own setting of the context (SetSkipTLSVerify).
	UnverifiedBySettings Unverified = "settings"
)

func (m *Manager) unverifiedLocked(id ContextID) Unverified {
	switch e := m.byID[id]; {
	case e != nil && e.skipsTLSVerify():
		return UnverifiedByKubeconfig
	case m.skipTLS[string(id)]:
		return UnverifiedBySettings
	}
	return ""
}

func (e *contextEntry) skipsTLSVerify() bool {
	c := e.config.Clusters[e.context().Cluster]
	return c != nil && c.InsecureSkipTLSVerify
}

// SetSkipTLSVerify has klados check the certificate of every API server but those
// of ids, and says whether that is a change. It holds for connections made from
// now on; stale are the contexts whose connection was made otherwise.
func (m *Manager) SetSkipTLSVerify(ids map[string]bool) (stale []string, changed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	changed = !maps.Equal(m.skipTLS, ids)
	m.skipTLS = maps.Clone(ids)
	for id, conn := range m.connections {
		if conn.Unverified != m.unverifiedLocked(id) {
			stale = append(stale, string(id))
		}
	}
	slices.Sort(stale)
	return stale, changed
}

// Unverified says by whose word nobody checks the certificate of the context's API
// server; empty when it is checked.
func (m *Manager) Unverified(contextRef string) Unverified {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.unverifiedLocked(ContextID(contextRef))
}

// VerifiedContexts are the contexts there are now whose API server's certificate
// is checked unless a setting says otherwise: the loaded ones, without those of a
// server without TLS and those that their kubeconfig exempts, and those
// remembered of a listed kubeconfig that did not load. unread are the kubeconfigs
// that did not load and that nothing is remembered of.
func (m *Manager) VerifiedContexts() (ids, unread []string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, kc := range m.contexts {
		if e := m.byID[kc.ID]; e == nil || !e.skipsTLSVerify() && !withoutTLS(e.server()) {
			ids = append(ids, string(kc.ID))
		}
	}
	for _, s := range m.order {
		if slices.ContainsFunc(m.entries, func(e *contextEntry) bool { return e.canonical == s.canonical }) {
			continue
		}
		known := false
		for _, k := range m.known {
			// Emptied: the file has loaded without it.
			if k.Source != s.canonical || k.Retired || k.Emptied && s.failed == nil {
				continue
			}
			if known = true; !withoutTLS(k.Server) {
				ids = append(ids, string(k.ID))
			}
		}
		if s.failed != nil && !known {
			unread = append(unread, s.failed.Path)
		}
	}
	return ids, unread
}

func withoutTLS(server string) bool { return strings.HasPrefix(strings.ToLower(server), "http://") }
