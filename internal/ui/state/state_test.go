package state

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// fake is a backend that says what the test tells it to, under the rules of
// package backend. A method the state does not need panics.
type fake struct {
	backend.Backend
	loop     *uitest.Loop
	saved    backend.Saved
	contexts func([]cluster.KubeContext)
	calls    []string
	// The functions to give namespaces and kinds of a context to, one for each
	// time it was watched.
	namespaces map[cluster.ContextID][]func(backend.Namespaces)
	kinds      map[cluster.ContextID][]func([]backend.Kind)
}

func deliver[T any](f *fake, ctx context.Context, fn func(T)) func(T) {
	return func(v T) {
		f.loop.Post(func() {
			if ctx.Err() == nil {
				fn(v)
			}
		})
	}
}

func (f *fake) call(what string, id cluster.ContextID) {
	f.calls = append(f.calls, what+" "+string(id))
}

func (f *fake) Saved() backend.Saved                                         { return f.saved }
func (f *fake) Connect(id cluster.ContextID)                                 { f.call("connect", id) }
func (f *fake) Visit(id cluster.ContextID)                                   { f.call("visit", id) }
func (f *fake) Disconnect(id cluster.ContextID)                              { f.call("disconnect", id) }
func (f *fake) Activate(id cluster.ContextID)                                { f.call("activate", id) }
func (f *fake) WatchIssues(context.Context, func(services.KubeconfigIssues)) {}
func (f *fake) SaveActive(id cluster.ContextID)                              { f.call("save", id) }
func (f *fake) SaveNamespaces(id cluster.ContextID, ns []string) {
	f.call("namespaces", id)
	f.saved.Namespaces[id] = ns
}
func (f *fake) WatchContexts(ctx context.Context, fn func([]cluster.KubeContext)) {
	f.contexts = deliver(f, ctx, fn)
}
func (f *fake) WatchNamespaces(ctx context.Context, id cluster.ContextID, fn func(backend.Namespaces)) {
	f.namespaces[id] = append(f.namespaces[id], deliver(f, ctx, fn))
}
func (f *fake) WatchKinds(ctx context.Context, id cluster.ContextID, fn func([]backend.Kind)) {
	f.kinds[id] = append(f.kinds[id], deliver(f, ctx, fn))
}

func (f *fake) took() []string {
	out := f.calls
	f.calls = nil
	return out
}

func newFake(saved backend.Saved) *fake {
	if saved.Namespaces == nil {
		saved.Namespaces = map[cluster.ContextID][]string{}
	}
	return &fake{loop: uitest.NewLoop(), saved: saved, namespaces: map[cluster.ContextID][]func(backend.Namespaces){}, kinds: map[cluster.ContextID][]func([]backend.Kind){}}
}

func contexts(ids ...cluster.ContextID) []cluster.KubeContext {
	var out []cluster.KubeContext
	for _, id := range ids {
		out = append(out, cluster.KubeContext{ID: id, DisplayName: "name of " + string(id)})
	}
	return out
}

func TestStore_RestoresTheLastRun(t *testing.T) {
	f := newFake(backend.Saved{Active: "b", Namespaces: map[cluster.ContextID][]string{"b": {"x", "y"}, "gone": {"z"}}})
	s := New(t.Context(), f, f.loop.Post, func() {})
	testza.AssertFalse(t, s.Snapshot().Loaded)
	testza.AssertLen(t, s.Snapshot().Groups, 6)
	f.contexts(contexts("a", "b"))
	f.loop.Drain()
	now := s.Snapshot()
	testza.AssertTrue(t, now.Loaded)
	testza.AssertEqual(t, cluster.ContextID("b"), now.Active)
	testza.AssertEqual(t, []string{"x", "y"}, now.Selected)
	// Nothing to save, and nothing connected that klados did not.
	testza.AssertEqual(t, []string{"activate b"}, f.took())
}

// A context of the last run that is not there now is not put on screen when it
// comes back, and neither is one the user chose against.
func TestStore_RestoresOnlyAtTheStart(t *testing.T) {
	f := newFake(backend.Saved{Active: "b"})
	s := New(t.Context(), f, f.loop.Post, func() {})
	f.contexts(contexts("a"))
	f.loop.Drain()
	f.contexts(contexts("a", "b"))
	f.loop.Drain()
	testza.AssertEqual(t, cluster.ContextID(""), s.Snapshot().Active)
	testza.AssertLen(t, f.took(), 0)
}

func TestStore_ChangesAreToldOnce(t *testing.T) {
	f := newFake(backend.Saved{})
	told := 0
	s := New(t.Context(), f, f.loop.Post, func() { told++ })
	f.contexts(contexts("a", "b"))
	f.loop.Drain()
	f.loop.Drain()
	testza.AssertEqual(t, 1, told)
	before := s.Snapshot()
	s.SetActive("a")
	s.SelectNamespaces("y", "x", "y")
	testza.AssertEqual(t, 1, told, "never inside the call")
	testza.AssertEqual(t, []string{"x", "y"}, s.Snapshot().Selected, "but there at once")
	testza.AssertEqual(t, cluster.ContextID(""), before.Active, "and a snapshot stays as it is")
	f.loop.Drain()
	testza.AssertEqual(t, 2, told)
	s.SetActive("a")
	s.SelectNamespaces("x", "y")
	f.loop.Drain()
	testza.AssertEqual(t, 2, told, "nothing changed")
	testza.AssertEqual(t, []string{"activate a", "save a", "namespaces a"}, f.took())
}

func TestStore_SelectionIsPerContext(t *testing.T) {
	f := newFake(backend.Saved{})
	s := New(t.Context(), f, f.loop.Post, func() {})
	f.contexts(contexts("a", "b"))
	f.loop.Drain()
	s.SelectNamespaces("nowhere")
	s.SetActive("a")
	s.SelectNamespaces("x")
	s.SetActive("b")
	testza.AssertLen(t, s.Snapshot().Selected, 0)
	s.SetActive("a")
	testza.AssertEqual(t, []string{"x"}, s.Snapshot().Selected)
	s.SelectNamespaces()
	testza.AssertLen(t, s.Snapshot().Selected, 0)
	testza.AssertEqual(t, map[cluster.ContextID][]string{"a": nil}, f.saved.Namespaces)
}

// Answers for a context that is not on screen any more, or is again but was
// not in between, change nothing.
func TestStore_LateAnswers(t *testing.T) {
	f := newFake(backend.Saved{})
	s := New(t.Context(), f, f.loop.Post, func() {})
	f.contexts(contexts("a", "b"))
	f.loop.Drain()
	s.SetActive("a")
	scope := s.Snapshot().Scope
	f.namespaces["a"][0](backend.Namespaces{Names: []string{"old"}})
	f.kinds["a"][0](kinds("example.com.v1.old=Old"))
	s.SetActive("b")
	testza.AssertNotNil(t, scope.Err(), "what a screen asked for ends too")
	s.SetActive("a")
	f.loop.Drain()
	testza.AssertLen(t, s.Snapshot().Namespaces.Names, 0)
	testza.AssertFalse(t, s.Snapshot().KindsKnown)

	f.namespaces["a"][1](backend.Namespaces{Names: []string{"new"}})
	f.kinds["a"][1](kinds("example.com.v1.new=New"))
	f.loop.Drain()
	testza.AssertEqual(t, []string{"new"}, s.Snapshot().Namespaces.Names)
	testza.AssertEqual(t, "New", s.Snapshot().Custom[0].Kinds[0].Label)
	testza.AssertNil(t, s.Snapshot().Scope.Err())
}

func TestStore_ActiveContextGoes(t *testing.T) {
	for how, end := range map[string]func(f *fake, s *Store){
		"removed":      func(f *fake, _ *Store) { f.contexts(contexts("b")) },
		"disconnected": func(_ *fake, s *Store) { s.Disconnect("a") },
	} {
		f := newFake(backend.Saved{})
		s := New(t.Context(), f, f.loop.Post, func() {})
		f.contexts(contexts("a", "b"))
		f.loop.Drain()
		s.SetActive("a")
		f.namespaces["a"][0](backend.Namespaces{Names: []string{"x"}})
		f.loop.Drain()
		scope := s.Snapshot().Scope
		f.took()
		end(f, s)
		f.loop.Drain()
		now := s.Snapshot()
		testza.AssertEqual(t, cluster.ContextID(""), now.Active, how)
		testza.AssertLen(t, now.Namespaces.Names, 0, how)
		testza.AssertNotNil(t, scope.Err(), how)
		got := f.took()
		testza.AssertEqual(t, []string{"activate ", "save "}, got[len(got)-2:], how)
	}
}

// An id that is not listed, a stale link say, is no context.
func TestStore_UnknownContext(t *testing.T) {
	f := newFake(backend.Saved{})
	s := New(t.Context(), f, f.loop.Post, func() {})
	f.contexts(contexts("a"))
	f.loop.Drain()
	s.SetActive("a")
	s.SetActive("x")
	testza.AssertEqual(t, cluster.ContextID(""), s.Snapshot().Active)
}

func TestStore_EndsWithItsContext(t *testing.T) {
	f := newFake(backend.Saved{})
	ctx, cancel := context.WithCancel(context.Background())
	told := 0
	s := New(ctx, f, f.loop.Post, func() { told++ })
	f.contexts(contexts("a"))
	f.loop.Drain()
	f.loop.Drain()
	s.SetActive("a")
	f.contexts(contexts("a", "b"))
	cancel()
	f.loop.Drain()
	testza.AssertEqual(t, 1, told)
	testza.AssertNotNil(t, s.Snapshot().Scope.Err())
}
