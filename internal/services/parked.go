package services

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session"
)

// Parked state is state a file keeps under a context name, not an id: from
// before context ids, or written by an older build. It applies to no
// context and causes no action: no connection, port-forward, tab, startup
// cluster or setting of any context comes from it. One exception only
// protects: while a held name's parked settings resolve to read-only, every
// loaded context of that name is read-only (ReadOnly).
//
// A name is held when a listed kubeconfig that did not load comes before
// its first definer: that file may define it, so which context the state
// belonged to is in doubt. Parked state leaves the park in three ways only:
// it merges into a context conservatively (config.Config.MergeParked) when
// the doubt is gone (settleContextState), or into the context the user
// picks (ApplyParked); or it is discarded, by the user (DiscardParked) or
// when the user removes the file known to have defined it
// (heldDefinedBy).

// wireContextState is the context-id part of Startup: the id memory before
// the first kubeconfig load, then the migration of files from before ids,
// and after every later load the settling of parked state.
func (a *AppService) wireContextState(extraPaths []string) {
	a.clusterMgr.SetContextMemory(configMemory{cfg: a.config, sess: a.session})
	if err := a.clusterMgr.LoadKubeconfigs(extraPaths); err != nil {
		slox.Warn(a.ctx, "failed to load kubeconfigs", "error", err)
	}
	a.migrateContextState()
	a.clusterMgr.OnLoad(func() { a.settleContextState(false) })
}

// migrateContextState moves the state of files from before context ids
// from names to ids, after the first kubeconfig load. A name meant the
// first context of that name in load order, so it moves to that context,
// unless a listed file that did not load, or loaded empty mid-rewrite,
// comes before it (Manager.Blockers): that file may define the name, and
// may be the context the name meant. Such a name is held, and its state
// parked. A name no loaded context has is parked too. config.json lists the
// held names in the write that migrates it; they hold the session's parked
// state too, whenever that file migrates.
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
		slox.Warn(a.ctx, "kubeconfig files that did not load come before these contexts: their settings are parked until those files load or are no longer listed", "contexts", held)
	}
	if err := cfg.MigrateContextKeys(ids, held); err != nil {
		slox.Error(a.ctx, "config: moving settings to context ids failed; using them in memory, the file is unchanged", "error", err)
	}
	// config.json may have migrated in an earlier start that stopped before
	// the session did: the session's held names join its list.
	if err := cfg.Park(held); err != nil {
		slox.Error(a.ctx, "config: recording held context names failed", "error", err)
	}
	if err := sess.MigrateContextKeys(ids); err != nil {
		slox.Error(a.ctx, "session: moving state to context ids failed; using it in memory, the file is unchanged", "error", err)
	}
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

// settleContextState runs after every kubeconfig load. State a migrated
// file keeps under a key that is no context id is parked and held, so that
// it never applies to a context by name. Then every parked name that
// nothing blocks any more merges: a held name into its first context in
// load order (the doubt is gone), any other only while exactly one loaded
// context has the name (decision 4). A held name no file defines stays
// parked, no longer held. Tabs reopen only at a start, before the frontend
// reads the session.
func (a *AppService) settleContextState(withTabs bool) {
	a.parkMu.Lock()
	defer a.parkMu.Unlock()
	mgr, cfg, sess := a.clusterMgr, a.config, a.session
	// Beside a config.json of a newer version nothing can be held: the
	// strays are left alone.
	if cfg.CanHold() {
		var strays []string
		for _, k := range slices.Concat(cfg.ContextKeys(), sess.ContextKeys()) {
			if !a.isStateKey(k) && !slices.Contains(strays, k) {
				strays = append(strays, k)
			}
		}
		if len(strays) > 0 {
			slox.Warn(a.ctx, "context state stored under names, not context ids: parked until its context is known", "contexts", strays)
			if err := cfg.Park(strays); err != nil {
				slox.Warn(a.ctx, "config: parking context settings failed", "error", err)
			}
		}
		// The held names too: open tabs of one (an earlier build kept them
		// in openTabs) are parked, not reopened.
		if err := sess.Park(slices.Concat(strays, cfg.HeldNames())); err != nil {
			slox.Warn(a.ctx, "session: parking context state failed", "error", err)
		}
	}
	if withTabs {
		sess.RestorePendingTabs()
	}
	held := cfg.HeldNames()
	for _, name := range a.parkedNames() {
		if len(mgr.Blockers(name)) > 0 {
			continue
		}
		id, match := mgr.ResolveName(name)
		switch {
		case match == cluster.NameUnknown:
			if slices.Contains(held, name) {
				if err := cfg.Unhold(name); err != nil {
					slox.Warn(a.ctx, "config: ending a hold failed", "context", name, "error", err)
				}
			}
		case slices.Contains(held, name) || match == cluster.NameUnique:
			_ = a.mergeParked(name, string(id), withTabs)
		}
	}
}

// parkedNames lists every name with parked state in either file, or held.
func (a *AppService) parkedNames() []string {
	names := a.config.ParkedNames()
	if a.session != nil {
		names = append(names, a.session.LegacyNames()...)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// mergeParked merges name's parked state into id: session.json first, and
// config.json, which holds the name, last. A crash or a failed write in
// between leaves the name held with its settings parked, and the next
// settling completes it.
func (a *AppService) mergeParked(name, id string, withTabs bool) error {
	slox.Info(a.ctx, "merging parked context state", "context", name, "into", a.clusterMgr.DisplayName(id))
	if err := a.session.MergeParked(name, id, withTabs); err != nil {
		slox.Warn(a.ctx, "session: merging parked context state failed", "context", name, "error", err)
		return err
	}
	if err := a.config.MergeParked(name, id); err != nil {
		slox.Warn(a.ctx, "config: merging parked context settings failed", "context", name, "error", err)
		return err
	}
	return nil
}

// ApplyParked merges what is parked under name into ref, a loaded context
// of that name the user picked, as the end of a hold would (rule 3b).
func (a *AppService) ApplyParked(name, ref string) error {
	id, ok := a.clusterMgr.Resolve(ref)
	if !ok {
		return &UnknownContextError{Ref: ref}
	}
	if a.clusterMgr.NameOf(string(id)) != name {
		return fmt.Errorf("settings kept for %q cannot be applied to %s, a context of another name", name, a.clusterMgr.DisplayName(string(id)))
	}
	a.parkMu.Lock()
	defer a.parkMu.Unlock()
	if !slices.Contains(a.parkedNames(), name) {
		return fmt.Errorf("no settings are kept for %q", name)
	}
	return a.mergeParked(name, string(id), false)
}

// DiscardParked deletes what is parked under name, in both files, and ends
// its hold.
func (a *AppService) DiscardParked(name string) error {
	a.parkMu.Lock()
	defer a.parkMu.Unlock()
	if !slices.Contains(a.parkedNames(), name) {
		return fmt.Errorf("no settings are kept for %q", name)
	}
	slox.Info(a.ctx, "discarding parked context state", "context", name)
	if err := a.session.DiscardParked(name); err != nil {
		return err
	}
	return a.config.DiscardParked(name)
}

// heldDefinedBy lists the held names whose first listed file known to
// define them (Manager.FirstKnownDefiner) is path: removing that path in
// the app discards their parked state, as removing a file deleted its
// contexts' settings before context ids (rule 3c). Call before the path
// leaves the list.
func (a *AppService) heldDefinedBy(path string) []string {
	var out []string
	for _, name := range a.config.HeldNames() {
		if src, ok := a.clusterMgr.FirstKnownDefiner(name); ok && cluster.SameSource(path, src) {
			out = append(out, name)
		}
	}
	return out
}

// ParkedContext is a parked name as the kubeconfig issues panel shows it.
type ParkedContext struct {
	Name string `json:"name"`
	// Held: a listed file that did not load comes before the name's first
	// definer (BlockedBy).
	Held bool `json:"held"`
	// ReadOnly: held, and every loaded context of the name is read-only
	// for it.
	ReadOnly  bool     `json:"readOnly"`
	BlockedBy []string `json:"blockedBy,omitempty"`
	// Reason says why the state is parked.
	Reason   string                `json:"reason"`
	Settings config.ParkedSettings `json:"settings"`
	Session  session.ParkedState   `json:"session"`
	// Contexts are the loaded contexts of the name, where Apply can put it.
	Contexts []ParkedTarget `json:"contexts"`
}

type ParkedTarget struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

// parked describes every parked name for the issues panel.
func (a *AppService) parked() []ParkedContext {
	mgr := a.clusterMgr
	held := a.config.HeldNames()
	contexts := mgr.ListContexts()
	var out []ParkedContext
	for _, name := range a.parkedNames() {
		p := ParkedContext{
			Name:     name,
			Held:     slices.Contains(held, name),
			ReadOnly: a.config.HeldReadOnly(name),
			Settings: a.config.Parked(name),
			Contexts: []ParkedTarget{},
		}
		if a.session != nil {
			p.Session = a.session.Parked(name)
		}
		for _, f := range mgr.Blockers(name) {
			p.BlockedBy = append(p.BlockedBy, f.Path)
		}
		for _, kc := range contexts {
			if kc.Name == name {
				p.Contexts = append(p.Contexts, ParkedTarget{ID: string(kc.ID), DisplayName: kc.DisplayName})
			}
		}
		switch {
		case p.Held:
			p.Reason = fmt.Sprintf("A kubeconfig file listed before the first one defining %q did not load (%s). It may define %q too, so it is not known which context these settings belong to.", name, strings.Join(p.BlockedBy, ", "), name)
		case len(p.Contexts) == 0:
			p.Reason = fmt.Sprintf("No loaded kubeconfig file defines %q.", name)
		case len(p.Contexts) > 1:
			p.Reason = fmt.Sprintf("%d loaded kubeconfig files define %q.", len(p.Contexts), name)
		default:
			p.Reason = fmt.Sprintf("A kubeconfig file listed before the one defining %q did not load (%s).", name, strings.Join(p.BlockedBy, ", "))
		}
		out = append(out, p)
	}
	return out
}
