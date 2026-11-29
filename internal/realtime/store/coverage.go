package store

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/realtime"
)

// discoveryPending is the SYNCING message of a scope whose kind
// discovery has not reached yet.
const discoveryPending = "Waiting for API discovery"

// resolution is the answer of resolveScope.
type resolution struct {
	keys    []realtime.SourceKey
	filter  []string
	partial string
	status  realtime.Status
	// Which rule of the policy decided, for the debug log; not compared.
	why string
}

func (r resolution) equal(o resolution) bool {
	return slices.Equal(r.keys, o.keys) && slices.Equal(r.filter, o.filter) && r.partial == o.partial &&
		r.status.State == o.status.State && r.status.Message == o.status.Message
}

// resolveScope applies the policy documented on realtime.Stores.AcquireScope,
// plus what the Stores learned from 403s since the last permissions refresh:
// a cluster-wide 403 makes the scope namespace-only, and a namespace whose
// own list was refused is left out.
func (s *Stores) resolveScope(sc realtime.Scope) resolution {
	key := func(ns string) realtime.SourceKey {
		return realtime.SourceKey{Context: sc.Context, GVR: sc.GVR, Namespace: ns, FieldSelector: sc.FieldSelector}
	}
	namespaced, known := s.cfg.Info.Namespaced(sc.Context, sc.GVR)
	if !known {
		if !s.cfg.Info.Discovered(sc.Context, sc.GVR) {
			return resolution{status: realtime.Status{State: realtime.StateSyncing, Message: discoveryPending}, why: "discovery_pending"}
		}
		return resolution{status: realtime.Status{State: realtime.StateUnsupported, Message: "unknown resource " + sc.GVR}, why: "not_in_discovery"}
	}
	if !namespaced {
		return resolution{keys: []realtime.SourceKey{key("")}, why: "cluster_scoped"}
	}
	access := s.cfg.Info.ListAccess(sc.Context, sc.GVR)
	cg := contextGVR{sc.Context, sc.GVR}
	s.mu.Lock()
	clusterDenied := s.denied[cg] || access.ClusterWideDenied
	nsDenied := maps.Clone(s.deniedNS[cg])
	s.mu.Unlock()
	clusterWide := !clusterDenied && (!access.Known || access.ClusterWide)
	// Only a known ListAccess names every namespace the user may list; after
	// a cluster-wide 403 under unknown access, an explicitly selected
	// namespace is tried and reports its own 403.
	permitted := func(ns string) bool {
		if nsDenied[ns] {
			return false
		}
		return clusterWide || !access.Known || slices.Contains(access.Namespaces, ns)
	}

	if len(sc.Namespaces) > 0 && sc.FieldSelector == "" && clusterWide && s.Lookup(key("")) != nil {
		return resolution{keys: []realtime.SourceKey{key("")}, filter: sc.Namespaces, why: "warm_cluster_wide_store"}
	}
	if len(sc.Namespaces) == 0 {
		if clusterWide {
			why := "all_namespaces_cluster_wide"
			if !access.Known {
				why = "all_namespaces_access_unknown"
			}
			return resolution{keys: []realtime.SourceKey{key("")}, why: why}
		}
		var allowed []string
		for _, ns := range access.Namespaces {
			if !nsDenied[ns] {
				allowed = append(allowed, ns)
			}
		}
		slices.Sort(allowed)
		allowed = slices.Compact(allowed)
		if len(allowed) == 0 {
			return resolution{status: realtime.Status{State: realtime.StateForbidden, Message: "No permission to list " + sc.GVR + " cluster-wide or in any known namespace"}, why: "no_permitted_namespace"}
		}
		r := resolution{partial: fmt.Sprintf("Showing %d namespaces (no cluster-wide list permission)", len(allowed)), why: "all_namespaces_one_by_one"}
		if len(allowed) > realtime.MaxNamespacedStores {
			r.partial = fmt.Sprintf("Showing %d of the %d namespaces you may list (no cluster-wide list permission; at most %d are listed one by one)",
				realtime.MaxNamespacedStores, len(allowed), realtime.MaxNamespacedStores)
			allowed = allowed[:realtime.MaxNamespacedStores]
		}
		for _, ns := range allowed {
			r.keys = append(r.keys, key(ns))
		}
		return r
	}
	r := resolution{why: "selected_namespaces"}
	var allowed []string
	for _, ns := range sc.Namespaces {
		if permitted(ns) {
			allowed = append(allowed, ns)
		}
	}
	if len(allowed) < len(sc.Namespaces) {
		r.partial = fmt.Sprintf("Showing %d of %d selected namespaces (no list permission for the others)", len(allowed), len(sc.Namespaces))
	}
	if len(allowed) == 0 {
		return resolution{status: realtime.Status{State: realtime.StateForbidden, Message: "No permission to list " + sc.GVR + " in the selected namespaces"}, why: "no_permitted_namespace"}
	}
	if len(allowed) > realtime.NamespacedSourceLimit && clusterWide {
		r.keys, r.filter, r.why = []realtime.SourceKey{key("")}, allowed, "namespaces_over_limit_cluster_wide"
		return r
	}
	if len(allowed) > realtime.MaxNamespacedStores {
		// Namespaces the permissions name come first: they are known to list.
		named := make(map[string]bool, len(access.Namespaces))
		for _, ns := range access.Namespaces {
			named[ns] = true
		}
		var first, rest []string
		for _, ns := range allowed {
			if named[ns] {
				first = append(first, ns)
			} else {
				rest = append(rest, ns)
			}
		}
		allowed = append(first, rest...)[:realtime.MaxNamespacedStores]
		slices.Sort(allowed)
		r.partial = fmt.Sprintf("Showing %d of %d selected namespaces (no cluster-wide list permission; at most %d are listed one by one)",
			len(allowed), len(sc.Namespaces), realtime.MaxNamespacedStores)
	}
	for _, ns := range allowed {
		r.keys = append(r.keys, key(ns))
	}
	return r
}

// coverage is the live realtime.Coverage of one AcquireScope.
type coverage struct {
	parent *Stores
	scope  realtime.Scope
	subs   fanout[struct{}]
	id     uint64

	// resolveMu serialises resolutions so an older answer never replaces a
	// newer one.
	resolveMu sync.Mutex

	mu       sync.Mutex
	resolved bool
	closed   bool
	res      resolution
	state    realtime.CoverageState
	releases []func()
}

var _ realtime.Coverage = (*coverage)(nil)

// resolve applies the policy again; ctx carries the logger, trigger says
// why for the debug log.
func (c *coverage) resolve(ctx context.Context, trigger string) {
	c.resolveMu.Lock()
	var t time.Time
	if c.parent.dbg {
		t = time.Now()
	}
	r := c.parent.resolveScope(c.scope)
	c.mu.Lock()
	unchanged := c.closed || (c.resolved && r.equal(c.res))
	c.mu.Unlock()
	if c.parent.dbg {
		keys := make([]string, len(r.keys))
		for i, k := range r.keys {
			keys[i] = realtime.LogKey(k)
		}
		slox.Debug(ctx, "rt.scope.resolve", "cov", c.id, "trigger", trigger, "context", c.scope.Context, "gvr", c.scope.GVR,
			"namespaces", c.scope.Namespaces, "field_selector", c.scope.FieldSelector, "why", r.why, "stores", keys,
			"filter", r.filter, "partial", r.partial, "state", realtime.StateName(r.status.State), "message", r.status.Message,
			"changed", !unchanged, "resolve_ms", realtime.Ms(time.Since(t)))
	}
	if unchanged {
		c.resolveMu.Unlock()
		return
	}
	// Make before break: the new Stores are referenced before the old ones
	// are released, so a Store both answers use keeps running.
	stores := make([]realtime.Store, 0, len(r.keys))
	releases := make([]func(), 0, len(r.keys))
	for _, k := range r.keys {
		st, release, err := c.parent.Acquire(context.Background(), k)
		if err != nil {
			continue
		}
		stores = append(stores, st)
		releases = append(releases, release)
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		c.resolveMu.Unlock()
		for _, rel := range releases {
			rel()
		}
		return
	}
	announce := c.resolved
	old := c.releases
	c.resolved, c.res, c.releases = true, r, releases
	c.state = realtime.CoverageState{Scope: c.scope, Stores: stores, Filter: r.filter, Partial: r.partial, Status: r.status}
	c.mu.Unlock()
	c.resolveMu.Unlock()
	for _, rel := range old {
		rel()
	}
	if announce {
		c.subs.Publish(struct{}{})
	}
}

func (c *coverage) uses(key realtime.SourceKey) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Contains(c.res.keys, key)
}

func (c *coverage) close() {
	c.mu.Lock()
	c.closed = true
	releases := c.releases
	c.releases = nil
	c.mu.Unlock()
	for _, rel := range releases {
		rel()
	}
}

func (c *coverage) Current() realtime.CoverageState {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.state
	st.Stores = slices.Clone(st.Stores)
	st.Filter = slices.Clone(st.Filter)
	return st
}

func (c *coverage) Subscribe(fn func()) func() {
	return c.subs.Subscribe(func(struct{}) { fn() })
}
