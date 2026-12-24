package server

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/engine"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/services"
)

// viewGrace keeps an unused View's index for list, detail, back.
const viewGrace = 30 * time.Second

// Realtime is the realtime list engine of one server process, shared by the
// desktop shell and klados serve and by every window.
type Realtime struct {
	*engine.Engine
	// The Stores' load plans, refreshed on config:updated, plugins:loaded
	// and every kubeconfig load.
	Plans *engine.Plans
	// Info is what discovery found on each cluster, from memory.
	Info *cluster.RealtimeInfo
	// Descriptor is the descriptor a kind's columns are computed from: the
	// built-in one, or the one derived from discovery, with plugin columns;
	// nil while no cluster is known to have the kind. Shared: never modify it.
	Descriptor func(gvr string) *resource.Descriptor
	// UserColumns are those that the user added to a kind (config.json).
	UserColumns func(gvr string) []resource.Column
	stop        func()
}

// Close stops the engine; Sessions still open see their Stores go away.
func (r *Realtime) Close() {
	r.stop()
	r.Engine.Close()
}

// newRealtime builds the engine over the cluster Manager and keeps it in step
// with the services that feed its columns: descriptors with plugin columns
// merged in, plugin enrichment over the Projector and Stores (the plugin
// service invalidates on load and unload), user columns and the cache budget
// in config, and node drain state (Reproject).
func newRealtime(ctx context.Context, hub *Hub, cfg *config.Config, deps Deps) *Realtime {
	mgr := deps.App.ClusterManager()
	virtual := map[string]cluster.VirtualResource{
		helm.VirtualGVR: {Namespaced: true, Backing: "core.v1.secrets"},
	}
	info := mgr.RealtimeInfo(virtual)
	conn := mgr.RealtimeConnector()
	settings := cfg.RealtimeSettings()
	// config.json keeps per-cluster loading settings by context id, and
	// views reach the plans by id.
	loading := cfg.LoadingSettings
	opts := source.DefaultOptions()
	opts.WatchList = settings.WatchList
	sources := source.NewFactory(conn, opts, map[string]realtime.SourceFactory{
		helm.VirtualGVR: helm.SourceFactory(conn, opts),
	})
	reg := deps.Resource.Registry()
	enrichment := deps.Plugin.Enrichment()
	// A kind with neither a built-in nor a plugin descriptor (CRDs) gets
	// the one the frontend generates from discovery, under the same column
	// ids (resource.DiscoveryDescriptors: one per GVR, the first context's).
	derived := resource.NewDiscoveryDescriptors(projection.CheckExpr)
	descriptor := func(gvr string) *resource.Descriptor {
		d, ok := reg.Get(gvr)
		if ok {
			return deps.Plugin.MergeDescriptor(gvr, d, nil)
		}
		d = derived.Get(gvr)
		own := resource.FallbackColumns
		if d != nil {
			own = d.Columns
		}
		if slices.ContainsFunc(deps.Plugin.GetPluginDescriptors(), func(p *resource.Descriptor) bool { return p.GVR() == gvr }) {
			d = nil
		}
		return deps.Plugin.MergeDescriptor(gvr, d, own)
	}
	plans := engine.NewPlans(ctx, descriptor, func(gvr string) bool {
		_, ok := virtual[gvr]
		return ok
	}, loading())
	added := func(gvr string) []resource.Column { return userColumns(cfg.RealtimeSettings().UserColumns[gvr]) }
	eng := engine.New(ctx, engine.Config{
		Info:          info,
		Sources:       sources,
		Descriptor:    descriptor,
		Plans:         plans,
		WrapProjector: enrichment.WrapProjector,
		WrapStores:    enrichment.WrapStores,
		WrapObjects:   enrichment.WrapObjects,
		UserColumns:   added,
		Enrichers:     deps.Resource.EnricherRegistry(),
		Budget:        settings.CacheBudgetBytes,
		Grace:         time.Duration(settings.GraceSeconds) * time.Second,
		ViewGrace:     viewGrace,
	})

	// Every discovery result (connect, recovery, and the CRD watch's
	// rediscovery after a CRD is installed, changed or deleted) updates the
	// derived descriptors; the kinds in use whose derived descriptor changed
	// get new columns. Kinds with a built-in or plugin descriptor never do.
	cancelDiscovery := info.OnChange(func(context string) {
		if gvrs := derived.Update(context, info.Resources(context)); len(gvrs) > 0 {
			slox.Debug(ctx, "rt.descriptors.derived", "context", context, "gvrs", gvrs)
			eng.Projector.Invalidate(gvrs...)
		}
	})

	deps.Plugin.SetRealtime(eng.Stores, eng.Projector.Invalidate)
	rememberConnected(mgr, enrichment)
	functions := deps.Plugin.Functions()
	mgr.OnDisconnect(func(id string) { functions.ContextChanged(id, true) })
	mgr.OnRecovery(func(id string) { functions.ContextChanged(id, false) })
	deps.Drain.OnChange(func(contextName, node string) {
		eng.Projector.Reproject(contextName, "core.v1.nodes", []realtime.ObjectKey{{Name: node}})
	})

	// config:updated is emitted while the config lock is held, and the
	// Projector reads user columns from config under its own lock, so the
	// refresh runs on a goroutine of its own, coalesced.
	refresh := make(chan struct{}, 1)
	done := make(chan struct{})
	poke := func([]byte) {
		select {
		case refresh <- struct{}{}:
		default:
		}
	}
	cancels := []func(){cancelDiscovery, hub.On("config:updated", poke), hub.On("plugins:loaded", poke)}
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-done:
				return
			case <-refresh:
			}
			eng.Cache.SetBudget(cfg.RealtimeSettings().CacheBudgetBytes)
			eng.Projector.Invalidate()
			plans.Refresh(loading())
		}
	})
	stop := sync.OnceFunc(func() {
		for _, c := range cancels {
			c()
		}
		close(done)
		wg.Wait()
	})
	return &Realtime{Engine: eng, Plans: plans, Info: info, Descriptor: descriptor, UserColumns: added, stop: stop}
}

// outputMemory is what rememberConnected needs of plugin.Enrichment.
type outputMemory interface {
	ForgetContext(id string)
	RememberContext(id string)
}

// rememberConnected has outputs retain what plugins computed for a context
// while its cluster is connected. The hooks of a connect and a disconnect at
// the same moment run in either order, so each goes by the connection there
// is now, one after the other: the last one sees the outcome.
func rememberConnected(mgr *cluster.Manager, outputs outputMemory) {
	var mu sync.Mutex
	follow := func(id string) {
		mu.Lock()
		defer mu.Unlock()
		if _, err := mgr.GetConnection(id); err != nil {
			outputs.ForgetContext(id)
			return
		}
		outputs.RememberContext(id)
	}
	mgr.OnDisconnect(follow)
	mgr.OnConnect(follow)
}

func userColumns(cols []config.UserColumn) []resource.Column {
	out := make([]resource.Column, len(cols))
	for i, c := range cols {
		out[i] = resource.Column{
			ID:         c.ID,
			Name:       c.Name,
			Expr:       c.Expr,
			RenderType: resource.RenderType(c.RenderType),
			Width:      c.Width,
			Align:      resource.AlignType(c.Align),
			Hidden:     c.Hidden,
			SortExpr:   c.SortExpr,
			Inputs:     c.Inputs,
		}
	}
	return out
}

// pluginStreams serves frontend plugins' object streams from the plugin
// service, which checks the plugin's permission and applies the cap.
type pluginStreams struct {
	svc *services.PluginService
}

func (p pluginStreams) Open(ctx context.Context, pluginName string, key realtime.SourceKey, notify func()) (realtime.ObjectStream, error) {
	st, err := p.svc.OpenObjectStream(ctx, pluginName, key, notify)
	if err != nil {
		return nil, err
	}
	return pluginStream{st}, nil
}

type pluginStream struct{ *plugin.ObjectStream }

func (s pluginStream) Next(max int) ([]realtime.ObjectEvent, bool, error) {
	events, end, err := s.ObjectStream.Next(max)
	out := make([]realtime.ObjectEvent, len(events))
	for i, ev := range events {
		out[i] = realtime.ObjectEvent{Type: ev.Type, UID: ev.UID, Namespace: ev.Namespace, Name: ev.Name, Object: ev.Object, Fidelity: ev.Fidelity}
	}
	return out, end, err
}

// hubTopics is the realtime.Topics of the app: the Hub's in-process bus.
// Delivery is serialised per subscription (package rule 4), since the Hub
// calls in-process handlers on each publisher's goroutine.
type hubTopics struct{ hub *Hub }

func (t hubTopics) Subscribe(names []string, fn func(realtime.TopicEvent)) func() {
	var mu sync.Mutex
	names = slices.Compact(slices.Sorted(slices.Values(names)))
	cancels := make([]func(), 0, len(names))
	for _, name := range names {
		cancels = append(cancels, t.hub.On(name, func(payload []byte) {
			mu.Lock()
			defer mu.Unlock()
			fn(realtime.TopicEvent{Name: name, Payload: payload})
		}))
	}
	return sync.OnceFunc(func() {
		for _, c := range cancels {
			c()
		}
	})
}
