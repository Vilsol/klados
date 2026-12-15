package services

import (
	"fmt"
	"maps"
	"slices"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session"
)

// config.json and session.json key per-context state by context id, or by
// the name while the name is held. Every context id a caller sends goes
// through stateKey (reads) or writeKey (writes) before it touches stored
// state, which turn it into its held name while that name is held;
// GetConfig and GetSession go out as stored.

// stateKey is the stored-state key of a context id (cluster.Manager.StateKey);
// without a Manager, ref itself.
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

// writeKey is stateKey for a write: the key of a loaded context's state
// (its id, or its name while the name is held), a held name as it is, or a
// remembered id as it is (state the frontend got from GetConfig for a
// context that is not loaded right now). Anything else, such as a context
// name that is not held, is an UnknownContextError: stored under it, it
// would never be read again.
func (a *AppService) writeKey(ref string) (string, error) {
	if a == nil || a.clusterMgr == nil {
		return ref, nil
	}
	if _, ok := a.clusterMgr.Resolve(ref); ok {
		return a.clusterMgr.StateKey(ref), nil
	}
	if a.isHeld(ref) || a.clusterMgr.Remembers(cluster.ContextID(ref)) {
		return ref, nil
	}
	return "", &UnknownContextError{Ref: ref}
}

// writeState runs write with ref's writeKey, with no change of what is held
// in between (cluster.Manager.WriteState): the key is still the key when
// write stores under it.
func (a *AppService) writeState(ref string, write func(key string) error) error {
	if a == nil || a.clusterMgr == nil {
		return write(ref)
	}
	return a.clusterMgr.WriteState(func() error {
		key, err := a.writeKey(ref)
		if err != nil {
			return err
		}
		return write(key)
	})
}

// inState runs fn, which computes state keys (stateKey) and writes under
// them, with no change of what is held in between.
func (a *AppService) inState(fn func()) {
	if a == nil || a.clusterMgr == nil {
		fn()
		return
	}
	_ = a.clusterMgr.WriteState(func() error {
		fn()
		return nil
	})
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

// wireContextState is the context-id part of Startup: the id memory and the
// held names before the first kubeconfig load, then the migration of files
// from before ids, and after every later load the end of holds and legacy
// attachment.
func (a *AppService) wireContextState(extraPaths []string) {
	a.clusterMgr.SetContextMemory(configMemory{cfg: a.config, sess: a.session})
	a.refreshHeld()
	a.clusterMgr.SetHeldNames(a.isHeld)
	if err := a.clusterMgr.LoadKubeconfigs(extraPaths); err != nil {
		slox.Warn(a.ctx, "failed to load kubeconfigs", "error", err)
	}
	a.migrateContextState()
	a.clusterMgr.OnLoad(func() { a.settleContextState(false) })
}

// refreshHeld reads the held names (config.json lists them for both files)
// into the lock-free set the Manager's StateKey consults.
func (a *AppService) refreshHeld() {
	set := map[string]bool{}
	for _, n := range a.config.HeldNames() {
		set[n] = true
	}
	a.held.Store(&set)
}

func (a *AppService) isHeld(name string) bool {
	set := a.held.Load()
	return set != nil && (*set)[name]
}

func (a *AppService) heldNames() []string {
	set := a.held.Load()
	if set == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(*set))
}

// migrateContextState moves the state of files from before context ids from
// names to ids, after the first kubeconfig load. A name meant the first
// context of that name in load order, so it moves to that context, unless a
// listed file that did not load, or loaded empty mid-rewrite, comes before
// it (Manager.Blockers): that file may define the name, and may be the
// context the name meant. Such a name is held: its state stays under the
// name, in effect for the context the name resolves to, as before ids,
// until nothing blocks it (settleContextState). A name no loaded context has
// stays as legacy state. config.json migrates first and lists the held
// names in the same write; session.json migrates only once config.json has
// durably recorded them, so the session never runs ahead of the list.
func (a *AppService) migrateContextState() {
	mgr, cfg, sess := a.clusterMgr, a.config, a.session
	ids := map[string]string{}
	var held []string
	for _, key := range slices.Concat(cfg.PendingContextKeys(), sess.PendingContextKeys()) {
		if _, done := ids[key]; done || slices.Contains(held, key) {
			continue
		}
		if id, ok := mgr.Resolve(key); ok && string(id) == key {
			ids[key] = key
			continue
		}
		id, match := mgr.ResolveName(key)
		switch {
		case match == cluster.NameUnknown && cluster.LooksLikeID(key):
			// An id no context has now: an older build ran in between and
			// dropped the id memory, and the context's file is missing.
			// It stays, inert until the context is back (review D1).
			ids[key] = key
		case match == cluster.NameUnknown:
		case len(mgr.Blockers(key)) > 0:
			held = append(held, key)
		default:
			ids[key] = string(id)
		}
	}
	if len(held) > 0 {
		slox.Warn(a.ctx, "kubeconfig files that did not load come before these contexts: their settings stay keyed by name until those files load or are no longer listed", "contexts", held)
	}
	cfgErr := cfg.MigrateContextKeys(ids, held)
	if cfgErr != nil {
		slox.Error(a.ctx, "config: moving settings to context ids failed; using them in memory, the file is unchanged", "error", cfgErr)
	}
	if cfgErr == nil {
		// config.json may have migrated in an earlier start that stopped
		// before the session did: the session's held names join its list.
		cfgErr = cfg.HoldNames(held)
	}
	if cfgErr == nil && cfg.Writable() {
		if err := sess.MigrateContextKeys(ids, held); err != nil {
			slox.Error(a.ctx, "session: moving state to context ids failed; using it in memory, the file is unchanged", "error", err)
		}
	} else if len(sess.PendingContextKeys()) > 0 {
		slox.Warn(a.ctx, "session: not moved to context ids before config.json records it; it migrates at a later start")
	}
	a.refreshHeld()
	a.settleContextState(true)
}

// isStateKey reports whether key is a context id state can be stored under:
// a loaded or remembered context's, the in-cluster context's, or any key of
// an id's form (an id the memory lost, review D1).
func (a *AppService) isStateKey(key string) bool {
	if key == cluster.InClusterContextName || cluster.LooksLikeID(key) || a.clusterMgr.Remembers(cluster.ContextID(key)) {
		return true
	}
	id, ok := a.clusterMgr.Resolve(key)
	return ok && string(id) == key
}

// settleContextState runs after every kubeconfig load. First it reconciles:
// state stored in a migrated file under a key that is neither a context id
// nor a held name (left by an interrupted start, a file restored from a
// backup or an older copy, a write that failed) becomes held, so that it is
// never ignored; then the normal rule applies to it. A held name that
// nothing blocks any more moves by the migration's rule (to the first
// context of the name in load order; none: legacy state), config.json first
// and session.json only after it. Then legacy state attaches by decision 4:
// only to the one loaded context of its name, and only while no listed file
// that did not load comes before it. Tabs only at startup: a running
// frontend saves its own tabs.
func (a *AppService) settleContextState(withTabs bool) {
	mgr, cfg, sess := a.clusterMgr, a.config, a.session
	var lost []cluster.ContextID
	mgr.ChangeHeldState(func() {
		release := a.releaseHeld()
		lost = a.moveHeldOwners(release)
	})
	// A context that ran under a held name's state while that state now
	// means another context (or none) loses the guard it was used under:
	// disconnected, as the old build disconnected a context whose name moved
	// to another file (review X1). Outside the state lock: disconnect hooks
	// write state.
	for _, id := range lost {
		if _, err := mgr.GetConnection(string(id)); err != nil {
			continue
		}
		slox.Warn(a.ctx, "disconnecting context: the settings it ran under, held by name, now belong to another context", "context", mgr.DisplayName(string(id)), "id", id)
		if err := mgr.Disconnect(string(id)); err != nil {
			slox.Warn(a.ctx, "disconnecting context failed", "id", id, "error", err)
		}
	}

	names := map[string]bool{}
	for _, n := range slices.Concat(cfg.LegacyNames(), sess.LegacyNames()) {
		names[n] = true
	}
	ids := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if id, match := mgr.ResolveName(name); match == cluster.NameUnique && len(mgr.Blockers(name)) == 0 {
			ids[name] = string(id)
		}
	}
	if len(ids) == 0 {
		return
	}
	if err := cfg.AttachLegacy(ids); err != nil {
		slox.Warn(a.ctx, "config: attaching legacy context settings failed", "error", err)
	}
	if err := sess.AttachLegacy(ids, withTabs); err != nil {
		slox.Warn(a.ctx, "session: attaching legacy context state failed", "error", err)
	}
}

// moveHeldOwners records, per held name, the context its state is in effect
// for now, and returns the contexts it was in effect for after the last load
// that it no longer is: the name means another context, or its state moved
// by release to another context or to legacy state. Inside ChangeHeldState.
func (a *AppService) moveHeldOwners(release map[string]string) []cluster.ContextID {
	owners := map[string]cluster.ContextID{}
	for _, name := range a.heldNames() {
		if id, ok := a.clusterMgr.ContextOfStateKey(name); ok {
			owners[name] = id
		}
	}
	var lost []cluster.ContextID
	for name, prev := range a.heldOwners {
		now, ok := owners[name]
		if to, released := release[name]; released {
			now, ok = cluster.ContextID(to), true
		}
		if !ok || now != prev {
			lost = append(lost, prev)
		}
	}
	a.heldOwners = owners
	return lost
}

// releaseHeld is the first part of settleContextState, inside
// ChangeHeldState: strays become held, held names nothing blocks any more
// are released. It returns the released names and the ids they moved to.
func (a *AppService) releaseHeld() map[string]string {
	mgr, cfg, sess := a.clusterMgr, a.config, a.session
	// Beside a config.json of a newer version nothing can be held
	// (HoldNames records nothing there): the strays are left alone.
	var strays []string
	if cfg.CanHold() {
		for _, k := range slices.Concat(cfg.ContextKeys(), sess.ContextKeys()) {
			if !a.isHeld(k) && !a.isStateKey(k) && !slices.Contains(strays, k) {
				strays = append(strays, k)
			}
		}
	}
	if len(strays) > 0 {
		slox.Warn(a.ctx, "context state stored under names no list holds: holding it until its context is known", "contexts", strays)
		if err := cfg.HoldNames(strays); err != nil {
			slox.Warn(a.ctx, "config: recording held context names failed", "error", err)
		}
		a.refreshHeld()
	}

	release := map[string]string{}
	var toLegacy []string
	for _, name := range a.heldNames() {
		if len(mgr.Blockers(name)) > 0 {
			continue
		}
		if id, match := mgr.ResolveName(name); match != cluster.NameUnknown {
			release[name] = string(id)
		} else {
			toLegacy = append(toLegacy, name)
		}
	}
	if len(release) == 0 && len(toLegacy) == 0 {
		return release
	}
	// Both files move and the held set changes with no state write in
	// between: a write keyed by the name before, or by the id after.
	if err := cfg.ReleaseHeld(release, toLegacy); err != nil {
		slox.Warn(a.ctx, "config: moving held context settings failed", "error", err)
	} else if err := sess.ReleaseHeld(release, toLegacy); err != nil {
		slox.Warn(a.ctx, "session: moving held context state failed", "error", err)
	}
	if a.afterRelease != nil {
		a.afterRelease()
	}
	a.refreshHeld()
	return release
}
