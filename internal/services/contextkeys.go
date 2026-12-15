package services

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session"
)

// config.json and session.json key per-context state by context id; the
// frontend still knows contexts by the Manager's transitional key (the name
// while it resolves to the context, else the id). Until it keys by id
// (identity task 6), every reference it sends goes through stateKey (reads)
// or writeKey (writes) before it touches stored state, and the state it
// reads (GetConfig, GetSession) goes out through contextKey. Transitional:
// tasks 6 and 9 remove them.

// stateKey is the stored-state key for a context reference from a name-keyed
// caller (cluster.Manager.StateKey); without a Manager, ref itself.
func (a *AppService) stateKey(ref string) string {
	if a == nil || a.clusterMgr == nil {
		return ref
	}
	return a.clusterMgr.StateKey(ref)
}

// UnknownContextError is a per-context write for a reference that is neither
// a loaded context nor a remembered id; nothing was stored. Handlers answer
// it with CodeNotFound.
type UnknownContextError struct{ Ref string }

func (e *UnknownContextError) Error() string {
	return fmt.Sprintf("context %q is not loaded", e.Ref)
}

// writeKey is stateKey for a write: the id of a loaded context, or a
// remembered id as it is (state the frontend got from GetConfig for a context
// that is not loaded right now). Anything else, such as the name of a context
// that is not loaded, is an UnknownContextError: stored under the name, it
// would never be read again.
func (a *AppService) writeKey(ref string) (string, error) {
	if a == nil || a.clusterMgr == nil {
		return ref, nil
	}
	if id, ok := a.clusterMgr.Resolve(ref); ok {
		return string(id), nil
	}
	if a.clusterMgr.Remembers(cluster.ContextID(ref)) {
		return ref, nil
	}
	return "", &UnknownContextError{Ref: ref}
}

// contextKey is the transitional key of a stored id (cluster.Manager.ContextKey).
func (a *AppService) contextKey(id string) string {
	if a == nil || a.clusterMgr == nil {
		return id
	}
	return a.clusterMgr.ContextKey(id)
}

// rekey is m under key(k) for each k. A key that passes through unchanged
// never shadows an id translated to the same key: the id's entry wins.
func rekey[V any](m map[string]V, key func(string) string) map[string]V {
	if m == nil {
		return nil
	}
	out := make(map[string]V, len(m))
	for k, v := range m {
		to := key(k)
		if _, set := out[to]; set && to == k {
			continue
		}
		out[to] = v
	}
	return out
}

// keyedConfig is snap, a copy, with its per-context state under the keys the
// frontend knows.
func (a *AppService) keyedConfig(snap *config.Snapshot) *config.Snapshot {
	snap.Clusters = rekey(snap.Clusters, a.contextKey)
	snap.Metrics = rekey(snap.Metrics, a.contextKey)
	snap.PortForwards = rekey(snap.PortForwards, a.contextKey)
	if snap.StartupCluster != "" {
		snap.StartupCluster = a.contextKey(snap.StartupCluster)
	}
	return snap
}

// keyedSession is snap, a copy, with its per-context state under the keys
// the frontend knows.
func (a *AppService) keyedSession(snap *session.Snapshot) *session.Snapshot {
	for i, id := range snap.ConnectedClusters {
		snap.ConnectedClusters[i] = a.contextKey(id)
	}
	if snap.LastActiveContext != "" {
		snap.LastActiveContext = a.contextKey(snap.LastActiveContext)
	}
	snap.ActiveNamespaces = rekey(snap.ActiveNamespaces, a.contextKey)
	for i := range snap.OpenTabs {
		if id := snap.OpenTabs[i].ClusterContext; id != "" {
			snap.OpenTabs[i].ClusterContext = a.contextKey(id)
		}
	}
	return snap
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
			out = append(out, cluster.KnownContext{ID: cluster.ContextID(k.ID), Source: k.Source, Name: k.Name, Server: k.Server, User: k.User, Retired: k.Retired})
		}
	})
	return out
}

func (m configMemory) SaveKnownContexts(known []cluster.KnownContext) error {
	stored := make([]config.KnownContext, len(known))
	for i, k := range known {
		stored[i] = config.KnownContext{ID: string(k.ID), Source: k.Source, Name: k.Name, Server: k.Server, User: k.User, Retired: k.Retired}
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
	})
	if m.sess != nil {
		m.sess.Read(func(s *session.Session) {
			add(s.ConnectedClusters...)
			add(s.LastActiveContext)
			add(slices.Collect(maps.Keys(s.ActiveNamespaces))...)
			for _, t := range s.OpenTabs {
				add(t.ClusterContext)
			}
		})
	}
	return out
}

// migrateContextState moves the state of files from before context ids
// from names to ids, after the first kubeconfig load: a name moves to the
// context it resolves to (for a name several files define, the first in load
// order, the one it meant before ids); a name no loaded context has stays as
// legacy state. While a listed kubeconfig did not load, no name is resolved:
// that file may define it, so the state of every name is held as legacy
// state, marked pending, until every listed file loads. Then legacy state
// attaches where it can.
func migrateContextState(ctx context.Context, mgr *cluster.Manager, cfg *config.Config, sess *session.Session) {
	failed := mgr.FailedSources()
	ids := map[string]string{}
	for _, key := range slices.Concat(cfg.PendingContextKeys(), sess.PendingContextKeys()) {
		if id, ok := mgr.Resolve(key); ok && string(id) == key {
			ids[key] = key
		} else if len(failed) > 0 {
			continue
		} else if id, match := mgr.ResolveName(key); match != cluster.NameUnknown {
			ids[key] = string(id)
		}
	}
	if len(failed) > 0 && (len(cfg.PendingContextKeys()) > 0 || len(sess.PendingContextKeys()) > 0) {
		slox.Warn(ctx, "kubeconfig files did not load: settings stored by context name are held until every listed file loads", "files", failed)
	}
	if err := cfg.MigrateContextKeys(ids, len(failed) > 0); err != nil {
		slox.Error(ctx, "config: moving settings to context ids failed; using them in memory, the file is unchanged", "error", err)
	}
	if err := sess.MigrateContextKeys(ids, len(failed) > 0); err != nil {
		slox.Error(ctx, "session: moving state to context ids failed; using it in memory, the file is unchanged", "error", err)
	}
	attachLegacyState(ctx, mgr, cfg, sess, true)
}

// attachLegacyState gives the legacy state of a name to the context that
// name resolves to, only while exactly one loaded context has the name
// (decision 4); state the migration held back moves as the migration would
// have moved it (the first in load order). Nothing attaches while a listed
// kubeconfig did not load, since it may define the name. Tabs only at
// startup: a running frontend saves its own tabs.
func attachLegacyState(ctx context.Context, mgr *cluster.Manager, cfg *config.Config, sess *session.Session, withTabs bool) {
	if len(mgr.FailedSources()) > 0 {
		return
	}
	pending := map[string]bool{}
	for _, n := range slices.Concat(cfg.PendingLegacyNames(), sess.PendingLegacyNames()) {
		pending[n] = true
	}
	names := map[string]bool{}
	for _, n := range slices.Concat(cfg.LegacyNames(), sess.LegacyNames()) {
		names[n] = true
	}
	ids := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if id, match := mgr.ResolveName(name); match == cluster.NameUnique || (match == cluster.NameAmbiguous && pending[name]) {
			ids[name] = string(id)
		}
	}
	if len(ids) > 0 {
		if err := cfg.AttachLegacy(ids); err != nil {
			slox.Warn(ctx, "config: attaching legacy context settings failed", "error", err)
		}
		if err := sess.AttachLegacy(ids, withTabs); err != nil {
			slox.Warn(ctx, "session: attaching legacy context state failed", "error", err)
		}
	}
	if len(pending) > 0 {
		if err := cfg.SettleLegacy(); err != nil {
			slox.Warn(ctx, "config: settling held context settings failed", "error", err)
		}
		if err := sess.SettleLegacy(); err != nil {
			slox.Warn(ctx, "session: settling held context state failed", "error", err)
		}
	}
}
