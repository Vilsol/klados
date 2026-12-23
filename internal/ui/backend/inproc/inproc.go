// Package inproc is the native client's backend over the services of this
// process (internal/ui/boot).
package inproc

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/json"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin/ui/panel"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/server"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/boot"
)

// Backend implements backend.Backend. Everything that may take time runs on
// goroutines of its own, each of which ends with the ctx it was started for
// and lets go of what it held; Close waits for them.
type Backend struct {
	post backend.Post
	// Ends with Close; carries the logger.
	ctx    context.Context
	cancel context.CancelFunc

	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup

	app         *services.AppService
	resource    *services.ResourceService
	plugin      *services.PluginService
	hub         *server.Hub
	rt          *server.Realtime
	views       realtime.Views
	objects     realtime.Objects
	panels      *panel.Local
	session     *session.Session
	settings    *config.Config
	bulk        *services.Bulk
	exec        *services.ExecService
	volumes     *services.VolumeBrowserService
	metrics     *services.MetricsService
	schema      *services.SchemaService
	writes      bool
	plugins     bool
	saved       backend.Saved
	filters     map[string]map[string][]config.SavedFilter // of the session
	connections *connections
	saves       saves
}

var _ backend.Backend = (*Backend)(nil)

// New is the backend over running services. Close ends it, before the
// services are closed.
func New(svc *boot.Services, post backend.Post) *Backend {
	b := &Backend{
		post: post, app: svc.App, resource: svc.Resource, plugin: svc.Plugin, hub: svc.Hub, rt: svc.Realtime, session: svc.Session, settings: svc.Settings,
		bulk: services.NewBulkForApp(svc.App), writes: svc.AllowsWrites, plugins: svc.LoadsPlugins,
		views: svc.Realtime.Views, objects: svc.Realtime.Objects,
		saves: saves{wake: newPoker()}, exec: svc.Exec, volumes: svc.VolumeBrowser, metrics: svc.Metrics, schema: svc.Schema,
	}
	b.ctx, b.cancel = context.WithCancel(svc.App.Ctx())
	b.panels = panel.NewLocal(b.ctx, svc.Panels, post)
	b.saved = backend.Saved{Namespaces: map[cluster.ContextID][]string{}, Left: map[cluster.ContextID]backend.Left{}, Recent: map[cluster.ContextID][]string{}}
	var columns map[string]map[string]*config.GVRColumnPrefs
	var compact map[string]bool
	var favorites map[string][]string
	b.filters = map[string]map[string][]config.SavedFilter{}
	b.session.Read(func(s *session.Session) {
		b.saved.Active = cluster.ContextID(s.LastActiveContext)
		columns, compact = maps.Clone(s.Columns), maps.Clone(s.CompactRows)
		favorites = maps.Clone(s.FavoriteNamespaces)
		for id, kinds := range s.Filters {
			b.filters[id] = maps.Clone(kinds)
		}
		for id, namespaces := range s.RecentNamespaces {
			b.saved.Recent[cluster.ContextID(id)] = namespaces
		}
		for _, t := range s.OpenTabs {
			left := backend.Left{GVR: t.GVR, Filter: t.Filter, Top: t.ScrollPosition}
			if o := t.Object; o != nil {
				left.Object, left.Tab, left.Full = realtime.ObjectRef{GVR: o.GVR, Namespace: o.Namespace, Name: o.Name}, o.Tab, o.Full
			}
			b.saved.Left[cluster.ContextID(t.ClusterContext)] = left
		}
	})
	for id, namespaces := range b.session.NamespaceSelections() {
		b.saved.Namespaces[cluster.ContextID(id)] = namespaces
	}
	for id, kinds := range columns {
		for gvr, prefs := range kinds {
			setColumns(b.settings, id, gvr, prefs)
		}
	}
	for id, on := range compact {
		setCompactRows(b.settings, id, on)
	}
	for id, namespaces := range favorites {
		setFavorites(b.settings, id, namespaces)
	}
	b.connections = newConnections(b, svc.Cluster)
	b.spawn(b.connections.run)
	b.spawn(func() { b.saves.run(b.ctx) })
	return b
}

// Close ends everything that was started here, whatever its ctx, and returns
// once nothing of it uses the services any more and what was to be saved is
// in the session. No function runs after it. Call it on the UI goroutine, or
// once that is gone.
func (b *Backend) Close() {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.panels.Close()
	b.cancel()
	b.wg.Wait()
}

// spawn runs fn on a goroutine that Close waits for; after Close it does
// nothing and returns false.
func (b *Backend) spawn(fn func()) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	b.wg.Go(fn)
	return true
}

// watch runs fn like spawn, with a ctx that ends with the given one and with
// Close, or when fn returns: what fn delivers must be taken before that, so fn
// lasts until ctx ends.
func (b *Backend) watch(ctx context.Context, fn func(ctx context.Context)) {
	ctx, end := b.owned(ctx)
	if !b.spawn(func() { defer end(); fn(ctx) }) {
		end()
	}
}

func (b *Backend) owned(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(b.ctx, cancel)
	return ctx, func() { stop(); cancel() }
}

// alive is what keeps late results out: it is asked on the UI goroutine, where
// ctx is cancelled too, right before a function of the caller runs. (b.ctx on
// its own, because owned passes its end on a moment later.)
func (b *Backend) alive(ctx context.Context) bool { return ctx.Err() == nil && b.ctx.Err() == nil }

func (b *Backend) deliver(ctx context.Context, fn func()) {
	b.post(func() {
		if b.alive(ctx) {
			fn()
		}
	})
}

// poker says that something changed, once for any number of pokes nobody
// looked at yet. poke may run under any lock.
type poker chan struct{}

func newPoker() poker { return make(poker, 1) }

func (p poker) poke() {
	select {
	case p <- struct{}{}:
	default:
	}
}

// follow gives fn, on the UI goroutine, what read returns after each poke if
// it is not the same as the last time, until ctx ends.
func follow[T any](ctx context.Context, b *Backend, p poker, read func() T, same func(a, b T) bool, fn func(T)) {
	var last *T
	out := newest[T]{b: b, ctx: ctx, fn: fn}
	for {
		select {
		case <-ctx.Done():
			return
		case <-p:
		}
		if v := read(); last == nil || !same(*last, v) {
			last = &v
			out.give(v)
		}
	}
}

func deepEqual[T any](a, b T) bool { return reflect.DeepEqual(a, b) }

// newest delivers values, skipping those that the next one overtakes.
type newest[T any] struct {
	b   *Backend
	ctx context.Context
	fn  func(T)

	mu      sync.Mutex
	v       T
	waiting bool
}

func (n *newest[T]) give(v T) {
	n.mu.Lock()
	n.v = v
	posted := n.waiting
	n.waiting = true
	n.mu.Unlock()
	if posted {
		return
	}
	n.b.deliver(n.ctx, func() {
		n.mu.Lock()
		v := n.v
		n.waiting = false
		n.mu.Unlock()
		n.fn(v)
	})
}

// once runs fn off the UI goroutine and gives then its result, unless ctx
// ended meanwhile.
func once[T any](ctx context.Context, b *Backend, fn func(ctx context.Context) T, then func(T)) {
	ctx, end := b.owned(ctx)
	if !b.spawn(func() {
		v := fn(ctx)
		b.post(func() {
			defer end()
			if b.alive(ctx) {
				then(v)
			}
		})
	}) {
		end()
	}
}

// read asks the context's cluster for something on behalf of the user and
// gives then the answer. It is the way to a cluster for all that is not a
// write: under cluster.ReadsOnly the gate of the connection refuses whatever
// changes the cluster, on every cluster, so that a write that comes through
// here fails wherever it is tried first. fn must use the ctx and id it gets.
func read[T any](ctx context.Context, b *Backend, id string, fn func(ctx context.Context, id string) (T, error), then func(T, error)) {
	type answer struct {
		v   T
		err error
	}
	once(ctx, b, func(ctx context.Context) answer {
		v, err := services.Ask(cluster.ReadsOnly(ctx), b.app, cluster.Request{Context: id}, fn)
		return answer{v, err}
	}, func(a answer) { then(a.v, a.err) })
}

func (b *Backend) ReadYAML(ctx context.Context, ref realtime.ObjectRef, managedFields bool, fn func(backend.YAML, error)) {
	read(ctx, b, ref.Context, func(ctx context.Context, id string) (backend.YAML, error) {
		obj, err := b.resource.For(ctx).GetResourceRaw(id, ref.GVR, ref.Namespace, ref.Name)
		if err != nil {
			return backend.YAML{}, err
		}
		return toYAML(obj, managedFields)
	}, fn)
}

// toYAML writes an object as the web app does: two spaces a level, also for
// the items of a list, and no line folded.
func toYAML(obj map[string]any, managedFields bool) (backend.YAML, error) {
	// Objects that klados makes itself hold more than what JSON has.
	data, err := json.Marshal(obj)
	if err != nil {
		return backend.YAML{}, err
	}
	u := unstructured.Unstructured{}
	if err := json.Unmarshal(data, &u.Object); err != nil {
		return backend.YAML{}, err
	}
	if !managedFields {
		unstructured.RemoveNestedField(u.Object, "metadata", "managedFields")
	}
	text, err := encode(u.Object)
	if err != nil {
		return backend.YAML{}, err
	}
	return backend.YAML{Text: text, UID: string(u.GetUID()), ResourceVersion: u.GetResourceVersion()}, nil
}

func encode(v any) (string, error) {
	var text strings.Builder
	enc := yaml.NewEncoder(&text)
	enc.SetIndent(2)
	err := errors.Join(enc.Encode(v), enc.Close())
	return text.String(), err
}

func (b *Backend) WatchNamespaces(ctx context.Context, id cluster.ContextID, fn func(backend.Namespaces)) {
	b.watch(ctx, func(ctx context.Context) {
		view, release, err := b.views.Acquire(b.ctx, realtime.Query{Scope: realtime.Scope{Context: string(id), GVR: "core.v1.namespaces"}})
		if err != nil {
			b.deliver(ctx, func() { fn(backend.Namespaces{Status: failed(err)}) })
			<-ctx.Done()
			return
		}
		defer release()
		p := newPoker()
		defer view.Subscribe(p.poke)()
		p.poke()
		follow(ctx, b, p, func() backend.Namespaces {
			// The status first: a view that is live has all its rows.
			out := backend.Namespaces{Status: view.Status()}
			keys, _, _ := view.Keys(0, 0)
			for _, k := range keys {
				out.Names = append(out.Names, k.Name)
			}
			slices.Sort(out.Names)
			return out
		}, deepEqual, fn)
	})
}

func (b *Backend) WatchKinds(ctx context.Context, id cluster.ContextID, fn func([]backend.Kind)) {
	b.watch(ctx, func(ctx context.Context) {
		p := newPoker()
		defer b.rt.Info.OnChange(func(changed string) {
			if changed == string(id) {
				p.poke()
			}
		})()
		p.poke()
		follow(ctx, b, p, func() []backend.Kind {
			var out []backend.Kind
			for _, r := range b.rt.Info.Resources(string(id)) {
				out = append(out, backend.Kind{GVR: r.GVR, Kind: r.Kind, Namespaced: r.Namespaced})
			}
			return out
		}, slices.Equal, fn)
	})
}

func (b *Backend) WatchObject(ctx context.Context, ref realtime.ObjectRef, fn func(backend.Object)) {
	b.watch(ctx, func(ctx context.Context) {
		watch, release, err := b.objects.Watch(b.ctx, ref, realtime.FidelityFull, nil)
		if err != nil {
			b.deliver(ctx, func() { fn(backend.Object{Status: failed(err)}) })
			<-ctx.Done()
			return
		}
		defer release()
		p := newPoker()
		defer watch.Subscribe(p.poke)()
		p.poke()
		follow(ctx, b, p, func() backend.Object {
			rec, status := watch.Current()
			return backend.Object{Record: rec, Status: status}
		}, func(a, b backend.Object) bool { return a == b }, fn)
	})
}

// failed is the status of what the realtime engine refused to begin: only
// something else to look at helps.
func failed(err error) realtime.Status {
	return realtime.Status{State: realtime.StateInvalidQuery, Message: err.Error()}
}

func (b *Backend) OnTopics(ctx context.Context, topics []string, fn func(realtime.TopicEvent)) {
	ctx, end := b.owned(ctx)
	var cancels []func()
	for _, name := range topics {
		cancels = append(cancels, b.hub.On(name, func(payload []byte) {
			b.deliver(ctx, func() { fn(realtime.TopicEvent{Name: name, Payload: payload}) })
		}))
	}
	stop := func() {
		for _, c := range cancels {
			c()
		}
		end()
	}
	if !b.spawn(func() { <-ctx.Done(); stop() }) {
		stop()
	}
}

func (b *Backend) WatchContexts(ctx context.Context, fn func([]cluster.KubeContext)) {
	b.watch(ctx, func(ctx context.Context) {
		p := newPoker()
		defer b.connections.subscribe(p)()
		follow(ctx, b, p, b.connections.current, deepEqual, fn)
	})
}

func (b *Backend) WatchKubeconfigErrors(ctx context.Context, fn func([]cluster.SourceError)) {
	b.watch(ctx, func(ctx context.Context) {
		p := newPoker()
		defer b.connections.subscribe(p)()
		follow(ctx, b, p, func() []cluster.SourceError { return b.app.ClusterManager().Issues().Errors }, deepEqual, fn)
	})
}

func (b *Backend) Connect(id cluster.ContextID)    { b.connections.ask(id, true) }
func (b *Backend) Disconnect(id cluster.ContextID) { b.connections.ask(id, false) }
func (b *Backend) Activate(id cluster.ContextID)   { b.connections.activate(id) }

func (b *Backend) Saved() backend.Saved { return b.saved }

func (b *Backend) SaveActive(id cluster.ContextID) {
	b.saves.add(func() {
		// It refuses an id no context ever had, which has no state.
		_ = b.app.SetLastActiveContext(string(id))
	})
}

func (b *Backend) SaveNamespaces(id cluster.ContextID, namespaces []string) {
	namespaces = slices.Clone(namespaces)
	b.saves.add(func() {
		if key, ok := b.app.StateContextID(string(id)); ok {
			b.session.SelectNamespaces(key, namespaces)
		}
	})
}

// SaveLeft keeps one tab for each context, its list.
func (b *Backend) SaveLeft(id cluster.ContextID, left backend.Left) {
	tab := session.TabState{GVR: left.GVR, Filter: left.Filter, ScrollPosition: left.Top}
	if o := left.Object; o.GVR != "" {
		tab.Object = &session.OpenObject{GVR: o.GVR, Namespace: o.Namespace, Name: o.Name, Tab: left.Tab, Full: left.Full}
	}
	b.saves.add(func() {
		key, ok := b.app.StateContextID(string(id))
		if !ok {
			return
		}
		b.session.Update(func(s *session.Session) {
			tab.ClusterContext = key
			s.OpenTabs = append(slices.DeleteFunc(s.OpenTabs, func(t session.TabState) bool { return t.ClusterContext == key }), tab)
		})
	})
}

// SaveColumns changes the settings of this process, which are not written
// (config.LoadDetached), and keeps the change in the session.
func (b *Backend) SaveColumns(id cluster.ContextID, gvr string, prefs *config.GVRColumnPrefs) {
	setColumns(b.settings, string(id), gvr, prefs)
	b.saves.add(func() {
		key, ok := b.app.StateContextID(string(id))
		if !ok {
			return
		}
		b.session.Update(func(s *session.Session) {
			if s.Columns == nil {
				s.Columns = map[string]map[string]*config.GVRColumnPrefs{}
			}
			if s.Columns[key] == nil {
				s.Columns[key] = map[string]*config.GVRColumnPrefs{}
			}
			s.Columns[key][gvr] = prefs
		})
	})
}

func (b *Backend) SaveCompactRows(id cluster.ContextID, compact bool) {
	key := ""
	b.settings.Read(func(c *config.Config) {
		if p := c.Clusters[string(id)]; p != nil && p.CompactRows != nil {
			key = string(id)
		}
	})
	setCompactRows(b.settings, key, compact)
	b.saves.add(func() {
		b.session.Update(func(s *session.Session) {
			if s.CompactRows == nil {
				s.CompactRows = map[string]bool{}
			}
			s.CompactRows[key] = compact
		})
	})
}

func setColumns(settings *config.Config, id, gvr string, prefs *config.GVRColumnPrefs) {
	change(settings, id, func(p *config.ClusterPrefs) {
		if p.ColumnPrefs == nil {
			p.ColumnPrefs = map[string]*config.GVRColumnPrefs{}
		}
		p.ColumnPrefs[gvr] = prefs
	})
}

func setCompactRows(settings *config.Config, id string, compact bool) {
	if id == "" {
		_ = settings.Update(func(c *config.Config) { c.CompactRows = compact })
		return
	}
	change(settings, id, func(p *config.ClusterPrefs) { p.CompactRows = &compact })
}

func setFavorites(settings *config.Config, id string, namespaces []string) {
	change(settings, id, func(p *config.ClusterPrefs) { p.FavoriteNS = namespaces })
}

func (b *Backend) SaveFavorites(id cluster.ContextID, namespaces []string) {
	setFavorites(b.settings, string(id), namespaces)
	b.keep(id, func(s *session.Session, key string) { put(&s.FavoriteNamespaces, key, namespaces) })
}

func (b *Backend) SaveRecent(id cluster.ContextID, namespaces []string) {
	b.keep(id, func(s *session.Session, key string) { put(&s.RecentNamespaces, key, namespaces) })
}

// keep changes what the session has of a context, "" for all.
func (b *Backend) keep(id cluster.ContextID, fn func(s *session.Session, key string)) {
	b.saves.add(func() {
		key, ok := "", true
		if id != "" {
			key, ok = b.app.StateContextID(string(id))
		}
		if ok {
			b.session.Update(func(s *session.Session) { fn(s, key) })
		}
	})
}

func put[V any](m *map[string]V, key string, v V) {
	if *m == nil {
		*m = map[string]V{}
	}
	(*m)[key] = v
}

func (b *Backend) Filters(id cluster.ContextID, gvr string) []backend.Filter {
	var out []backend.Filter
	add := func(filters []config.SavedFilter, own, everywhere bool) {
		for _, f := range filters {
			out = append(out, backend.Filter{SavedFilter: f, Own: own, Everywhere: everywhere})
		}
	}
	all := b.settings.ResolveForCluster("").SavedFilters[gvr]
	add(all, false, true)
	add(b.settings.ResolveForCluster(string(id)).SavedFilters[gvr][len(all):], false, false)
	add(b.filters[""][gvr], true, true)
	add(b.filters[string(id)][gvr], true, false)
	return out
}

func (b *Backend) FilteredKinds(id cluster.ContextID) []string {
	kinds := map[string]bool{}
	for _, filters := range []map[string][]config.SavedFilter{b.settings.ResolveForCluster(string(id)).SavedFilters, b.filters[""], b.filters[string(id)]} {
		for gvr, of := range filters {
			if len(of) > 0 {
				kinds[gvr] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(kinds))
}

func (b *Backend) SaveFilters(id cluster.ContextID, gvr string, filters []config.SavedFilter) {
	set := func(m *map[string]map[string][]config.SavedFilter, key string) {
		kinds := maps.Clone((*m)[key])
		put(&kinds, gvr, filters)
		put(m, key, kinds)
	}
	set(&b.filters, string(id))
	b.keep(id, func(s *session.Session, key string) { set(&s.Filters, key) })
}

// change changes the settings of one context. That cannot fail: they are not
// written.
func change(settings *config.Config, id string, fn func(*config.ClusterPrefs)) {
	_ = settings.Update(func(c *config.Config) {
		if c.Clusters == nil {
			c.Clusters = map[string]*config.ClusterPrefs{}
		}
		if c.Clusters[id] == nil {
			c.Clusters[id] = &config.ClusterPrefs{}
		}
		fn(c.Clusters[id])
	})
}

func (b *Backend) Settings(id cluster.ContextID) config.ResolvedPrefs {
	return b.settings.ResolveForCluster(string(id))
}

// saves changes the session in the order asked for, off the UI goroutine: the
// session's lock is held while its file is written.
type saves struct {
	wake poker

	mu   sync.Mutex
	todo []func()
}

func (s *saves) add(fn func()) {
	s.mu.Lock()
	s.todo = append(s.todo, fn)
	s.mu.Unlock()
	s.wake.poke()
}

// run ends with ctx, after what was added before.
func (s *saves) run(ctx context.Context) {
	for {
		var ended bool
		select {
		case <-ctx.Done():
			ended = true
		case <-s.wake:
		}
		s.mu.Lock()
		todo := s.todo
		s.todo = nil
		s.mu.Unlock()
		for _, fn := range todo {
			fn()
		}
		if ended {
			return
		}
	}
}
