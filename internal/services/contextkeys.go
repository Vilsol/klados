package services

import (
	"context"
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
// (identity task 6), every reference it sends goes through stateKey before it
// touches stored state, and the state it reads (GetConfig, GetSession) goes
// out through contextKey. Transitional: tasks 6 and 9 remove both.

// stateKey is the stored-state key for a context reference from a name-keyed
// caller (cluster.Manager.StateKey); without a Manager, ref itself.
func (a *AppService) stateKey(ref string) string {
	if a == nil || a.clusterMgr == nil {
		return ref
	}
	return a.clusterMgr.StateKey(ref)
}

// contextKey is the transitional key of a stored id (cluster.Manager.ContextKey).
func (a *AppService) contextKey(id string) string {
	if a == nil || a.clusterMgr == nil {
		return id
	}
	return a.clusterMgr.ContextKey(id)
}

func rekey[V any](m map[string]V, key func(string) string) map[string]V {
	if m == nil {
		return nil
	}
	out := make(map[string]V, len(m))
	for k, v := range m {
		out[key(k)] = v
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

// configMemory keeps the cluster Manager's id memory in config.json.
type configMemory struct{ cfg *config.Config }

func (m configMemory) LoadKnownContexts() []cluster.KnownContext {
	var out []cluster.KnownContext
	m.cfg.Read(func(c *config.Config) {
		for _, k := range c.KnownContexts {
			out = append(out, cluster.KnownContext{ID: cluster.ContextID(k.ID), Source: k.Source, Name: k.Name, Server: k.Server, User: k.User})
		}
	})
	return out
}

func (m configMemory) SaveKnownContexts(known []cluster.KnownContext) error {
	stored := make([]config.KnownContext, len(known))
	for i, k := range known {
		stored[i] = config.KnownContext{ID: string(k.ID), Source: k.Source, Name: k.Name, Server: k.Server, User: k.User}
	}
	return m.cfg.Update(func(c *config.Config) { c.KnownContexts = stored })
}

// migrateContextState moves the state of files from before context ids
// from names to ids, after the first kubeconfig load: a name moves to the
// context it resolves to (for a name several files define, the first in load
// order, the one it meant before ids); a name no loaded context has stays as
// legacy state. Then legacy state attaches where it can.
func migrateContextState(ctx context.Context, mgr *cluster.Manager, cfg *config.Config, sess *session.Session) {
	ids := map[string]string{}
	for _, key := range slices.Concat(cfg.PendingContextKeys(), sess.PendingContextKeys()) {
		if id, ok := mgr.Resolve(key); ok && string(id) == key {
			ids[key] = key
		} else if id, match := mgr.ResolveName(key); match != cluster.NameUnknown {
			ids[key] = string(id)
		}
	}
	if err := cfg.MigrateContextKeys(ids); err != nil {
		slox.Error(ctx, "config: moving settings to context ids failed; using them in memory, the file is unchanged", "error", err)
	}
	if err := sess.MigrateContextKeys(ids); err != nil {
		slox.Error(ctx, "session: moving state to context ids failed; using it in memory, the file is unchanged", "error", err)
	}
	attachLegacyState(ctx, mgr, cfg, sess, true)
}

// attachLegacyState gives the legacy state of a name to the context that
// name resolves to, only while exactly one loaded context has the name
// (decision 4). Tabs only at startup: a running frontend saves its own tabs.
func attachLegacyState(ctx context.Context, mgr *cluster.Manager, cfg *config.Config, sess *session.Session, withTabs bool) {
	names := map[string]bool{}
	for _, n := range slices.Concat(cfg.LegacyNames(), sess.LegacyNames()) {
		names[n] = true
	}
	ids := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if id, match := mgr.ResolveName(name); match == cluster.NameUnique {
			ids[name] = string(id)
		}
	}
	if len(ids) == 0 {
		return
	}
	if err := cfg.AttachLegacy(ids); err != nil {
		slox.Warn(ctx, "config: attaching legacy context settings failed", "error", err)
	}
	if err := sess.AttachLegacy(ids, withTabs); err != nil {
		slox.Warn(ctx, "session: attaching legacy context state failed", "error", err)
	}
}
