// Package state is what every screen of the native client shares: the
// contexts, which one is on screen, its namespaces and those selected, and the
// kinds of the sidebar. It is fed by internal/ui/backend alone.
package state

import (
	"context"
	"maps"
	"slices"
	"sync/atomic"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// Snapshot is the state at one moment. It never changes, and nobody may change
// it: a view function takes one per frame (Store.Snapshot) and reads it as it
// likes.
type Snapshot struct {
	// Loaded is false until the contexts are known, for a moment at the start.
	Loaded bool
	// Contexts of the kubeconfigs in load order, each with the state of its
	// connection (Status, Problem) and its DisplayName.
	Contexts []cluster.KubeContext
	// Issues is what in the kubeconfigs could not be loaded, and what is kept for
	// contexts and applies to none.
	Issues services.KubeconfigIssues

	// Active is the context on screen, "" for none. It is always one of
	// Contexts, connected or not.
	Active cluster.ContextID
	// Scope ends when another context becomes the active one, or none does. A
	// screen that shows something of the active context makes its ctx from it,
	// so that nothing it asked for outlives the switch, or arrives after it.
	// It belongs to the Scope it was opened with: when the Snapshot has
	// another, it is over, also if Active is the same (the user went away and
	// came back between two frames).
	Scope context.Context
	// The rest is about Active, and empty without one.

	// Namespaces are those of its cluster, with how well they are known.
	Namespaces backend.Namespaces
	// Selected namespaces; none means all. One may be gone from Namespaces.
	Selected []string

	// Groups and Custom are the sidebar: the fixed groups, there also without
	// an active context, then "Custom Resources", as a tree, if there are any.
	// KindsKnown is false until discovery found out what the cluster serves.
	// Kinds is all it serves, in its order.
	KindsKnown bool
	Kinds      []backend.Kind
	Groups     []Group
	Custom     []Node
}

// Context is the listed context with that id.
func (s *Snapshot) Context(id cluster.ContextID) (kc cluster.KubeContext, ok bool) {
	i := slices.IndexFunc(s.Contexts, func(c cluster.KubeContext) bool { return c.ID == id })
	if i < 0 {
		return cluster.KubeContext{}, false
	}
	return s.Contexts[i], true
}

// Store holds the state and changes it. Its methods belong to the UI goroutine,
// but for Snapshot, which any goroutine may call; they return at once, and the
// snapshot already shows what they did, except that a connection takes its
// time.
type Store struct {
	ctx     context.Context
	backend backend.Backend
	post    backend.Post
	changed func()
	told    bool

	snapshot atomic.Pointer[Snapshot]
	// selected has the selection of every context, also of those that are not
	// listed now.
	selected map[cluster.ContextID][]string
	// restore is the context to put on screen once the contexts are known.
	restore cluster.ContextID

	// endScope ends the Snapshot's Scope.
	endScope context.CancelFunc
}

// New starts the state with what the last run left: the context on screen, if
// it is still there, and the selected namespaces. It ends with ctx. changed
// runs on the UI goroutine after changes, once for all that came together.
func New(ctx context.Context, b backend.Backend, post backend.Post, changed func()) *Store {
	saved := b.Saved()
	s := &Store{ctx: ctx, backend: b, post: post, changed: changed, restore: saved.Active, selected: map[cluster.ContextID][]string{}}
	maps.Copy(s.selected, saved.Namespaces)
	scope, end := context.WithCancel(ctx)
	s.endScope = end
	s.snapshot.Store(&Snapshot{Scope: scope, Groups: groups(nil)})
	b.WatchContexts(ctx, s.setContexts)
	b.WatchIssues(ctx, func(issues services.KubeconfigIssues) {
		s.update(func(n *Snapshot) { n.Issues = issues })
	})
	return s
}

// Snapshot is the state now.
func (s *Store) Snapshot() *Snapshot { return s.snapshot.Load() }

// Connect connects a context or, if it has a connection, tries again now.
// Whether it is on screen does not matter.
func (s *Store) Connect(id cluster.ContextID) { s.backend.Connect(id) }

// Visit connects it because the user goes to a place in it (Backend.Visit).
func (s *Store) Visit(id cluster.ContextID) { s.backend.Visit(id) }

// Cancel ends the context's connection and leaves it on screen.
func (s *Store) Cancel(id cluster.ContextID) { s.backend.Disconnect(id) }

// Disconnect ends the context's connection. If it is on screen, none is
// afterwards: klados never goes on to another cluster by itself.
func (s *Store) Disconnect(id cluster.ContextID) {
	s.backend.Disconnect(id)
	if s.Snapshot().Active == id {
		s.SetActive("")
	}
}

// SetActive puts the context on screen, "" for none, and does not connect it.
// An id that is not listed counts as none.
func (s *Store) SetActive(id cluster.ContextID) {
	now := s.Snapshot()
	if _, ok := now.Context(id); !ok {
		id = ""
	}
	// The user's choice, or that of a removal, comes before the last run's.
	s.restore = ""
	if id == now.Active {
		return
	}
	s.show(id)
	s.backend.SaveActive(id)
}

func (s *Store) show(id cluster.ContextID) {
	s.endScope()
	scope, end := context.WithCancel(s.ctx)
	s.endScope = end
	s.update(func(n *Snapshot) {
		n.Active, n.Scope, n.Selected = id, scope, s.selected[id]
		n.Namespaces = backend.Namespaces{}
		n.KindsKnown, n.Kinds, n.Groups, n.Custom = false, nil, groups(nil), nil
	})
	s.backend.Activate(id)
	if id == "" {
		return
	}
	s.backend.WatchNamespaces(scope, id, func(ns backend.Namespaces) {
		s.update(func(n *Snapshot) { n.Namespaces = ns })
	})
	s.backend.WatchKinds(scope, id, func(kinds []backend.Kind) {
		s.update(func(n *Snapshot) {
			n.KindsKnown, n.Kinds, n.Groups, n.Custom = len(kinds) > 0, kinds, groups(kinds), customResources(kinds)
		})
	})
}

// SelectNamespaces selects namespaces of the active context, none for all.
func (s *Store) SelectNamespaces(namespaces ...string) {
	now := s.Snapshot()
	namespaces = slices.Compact(slices.Sorted(slices.Values(namespaces)))
	if now.Active == "" || slices.Equal(namespaces, now.Selected) {
		return
	}
	s.selected[now.Active] = namespaces
	s.update(func(n *Snapshot) { n.Selected = namespaces })
	s.backend.SaveNamespaces(now.Active, namespaces)
}

func (s *Store) setContexts(list []cluster.KubeContext) {
	s.update(func(n *Snapshot) { n.Loaded, n.Contexts = true, list })
	now := s.Snapshot()
	if _, ok := now.Context(now.Active); now.Active != "" && !ok {
		// Its kubeconfig entry is gone.
		s.SetActive("")
	}
	if _, ok := now.Context(s.restore); ok {
		s.show(s.restore)
	}
	s.restore = ""
}

func (s *Store) update(fn func(*Snapshot)) {
	next := *s.snapshot.Load()
	fn(&next)
	s.snapshot.Store(&next)
	if s.told {
		return
	}
	s.told = true
	s.post(func() {
		s.told = false
		if s.ctx.Err() == nil {
			s.changed()
		}
	})
}
