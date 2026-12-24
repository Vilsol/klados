package services

import (
	"fmt"
	"maps"
	"slices"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session"
)

// config.json and session.json key per-context state by context id, always.
// State a file keeps under a context name (from before context ids, or
// written by an older build) is parked (parked.go) and applies to no
// context.

// UnknownContextError is a per-context write for a reference that is neither
// a loaded context nor a remembered id; nothing was stored. Handlers answer
// it with CodeNotFound.
type UnknownContextError struct{ Ref string }

func (e *UnknownContextError) Error() string {
	return fmt.Sprintf("context %q is not loaded", e.Ref)
}

// writeState runs write with ref, the key a context's state is stored
// under: a loaded context's id, or a remembered id (state the frontend got
// from GetConfig for a context that is not loaded right now). Anything
// else, such as a context name, is an UnknownContextError: stored under
// it, it would never be read again.
func (a *AppService) writeState(ref string, write func(key string) error) error {
	if a != nil && a.clusterMgr != nil && !a.isContextKey(ref) {
		return &UnknownContextError{Ref: ref}
	}
	return write(ref)
}

func (a *AppService) isContextKey(ref string) bool {
	_, ok := a.clusterMgr.Resolve(ref)
	return ok || a.clusterMgr.Remembers(cluster.ContextID(ref))
}

// configMemory keeps the cluster Manager's id memory in config.json; the ids
// state is stored under are those of config.json and session.json.
type configMemory struct {
	cfg  *config.Config
	sess *session.Session
}

func (m configMemory) LoadKnownContexts() []cluster.KnownContext {
	var out []cluster.KnownContext
	m.cfg.Read(func(c *config.Config) {
		for _, k := range c.KnownContexts {
			out = append(out, cluster.KnownContext{ID: cluster.ContextID(k.ID), Source: k.Source, Name: k.Name, Server: k.Server, User: k.User, Retired: k.Retired, Emptied: k.Emptied})
		}
	})
	return out
}

func (m configMemory) SaveKnownContexts(known []cluster.KnownContext) error {
	stored := make([]config.KnownContext, len(known))
	for i, k := range known {
		stored[i] = config.KnownContext{ID: string(k.ID), Source: k.Source, Name: k.Name, Server: k.Server, User: k.User, Retired: k.Retired, Emptied: k.Emptied}
	}
	return m.cfg.Update(func(c *config.Config) { c.KnownContexts = stored })
}

func (m configMemory) StoredIDs() map[cluster.ContextID]bool {
	out := map[cluster.ContextID]bool{}
	add := func(keys ...string) {
		for _, k := range keys {
			if k != "" {
				out[cluster.ContextID(k)] = true
			}
		}
	}
	m.cfg.Read(func(c *config.Config) {
		add(slices.Collect(maps.Keys(c.Clusters))...)
		add(slices.Collect(maps.Keys(c.Metrics))...)
		add(slices.Collect(maps.Keys(c.PortForwards))...)
		add(c.StartupCluster)
		// The memory keeps every context of a held name, a missing file's
		// included, so that removing the file that defined it ends the
		// hold (Manager.FirstKnownDefiner).
		for _, k := range c.KnownContexts {
			// And while the one switch for TLS verification is on, it is a
			// setting of each of them (splitSkipTLSVerify).
			if c.InsecureSkipTLSVerify || slices.Contains(c.HeldContextNames, k.Name) {
				add(k.ID)
			}
		}
	})
	if m.sess != nil {
		m.sess.Read(func(s *session.Session) {
			add(s.ConnectedClusters...)
			add(s.LastActiveContext)
			add(slices.Collect(maps.Keys(s.ActiveNamespaces))...)
			for _, t := range slices.Concat(s.OpenTabs, s.PendingTabs) {
				add(t.ClusterContext)
			}
		})
	}
	return out
}
