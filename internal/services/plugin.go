package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// PluginService owns the plugin lifecycle. Lifecycle operations (load,
// reload, enable, disable, install, uninstall) serialise on lc and are
// always a full unload then load, never a partial swap; mu guards the maps
// below for the RPCs that read them concurrently.
type PluginService struct {
	appService  *AppService
	resourceSvc *ResourceService
	loader      *plugin.Loader
	registry    *plugin.Registry
	enrichment  *plugin.Enrichment
	watcher     *plugin.PluginWatcher
	pluginsDir  string
	off         bool
	ctx         context.Context
	pullFn      func(ref, destDir string, opts plugin.RemoteOpts) error

	lc sync.Mutex

	mu          sync.RWMutex
	runtimes    map[string]*plugin.WasmRuntime
	storages    map[string]*plugin.PluginStorage
	pluginPerms map[string]plugin.PermissionSet
	pluginDirs  map[string]string // pluginName → pluginDir
	rtStores    realtime.Stores
	invalidate  func(gvrs ...string)
}

func NewPluginService(appSvc *AppService, resourceSvc *ResourceService) *PluginService {
	return &PluginService{
		appService:  appSvc,
		resourceSvc: resourceSvc,
		enrichment:  plugin.NewEnrichment(context.Background()),
		runtimes:    map[string]*plugin.WasmRuntime{},
		storages:    map[string]*plugin.PluginStorage{},
		pluginPerms: map[string]plugin.PermissionSet{},
		pluginDirs:  map[string]string{},
	}
}

// Disable must be called before Startup: no plugin is loaded, and nothing in
// the plugins directory, the plugins' storage and data or the Wasm compilation
// cache is read, written, pruned or watched. For a second klados beside one
// that uses them: storage is saved whole, so the last to save would win.
func (s *PluginService) Disable() { s.off = true }

// Enrichment runs plugin enrichers on the realtime path. Whoever builds the
// realtime engine wraps its Projector and Stores with it (WrapProjector,
// WrapStores) and then calls SetRealtime.
func (s *PluginService) Enrichment() *plugin.Enrichment { return s.enrichment }

// SetRealtime connects plugins to the realtime engine: stores (the wrapped
// ones) serve Wasm k8s.watch, and invalidate (Projector.Invalidate) is called
// with the GVRs whose plugin columns change on load and unload. Plugins
// loaded before the call get k8s.watch only after a reload.
func (s *PluginService) SetRealtime(stores realtime.Stores, invalidate func(gvrs ...string)) {
	s.mu.Lock()
	s.rtStores = stores
	s.invalidate = invalidate
	s.mu.Unlock()
	if invalidate != nil {
		invalidate()
	}
}

// OpenObjectStream serves a frontend plugin's ctx.k8s.watch over the
// Session (feature "object_stream"): a snapshot then changes of key, capped
// at plugin.ObjectStreamLimit objects. The plugin must hold watch on
// key.GVR; notify is called whenever Next has more.
func (s *PluginService) OpenObjectStream(ctx context.Context, pluginName string, key realtime.SourceKey, notify func()) (*plugin.ObjectStream, error) {
	s.mu.RLock()
	perms, ok := s.pluginPerms[pluginName]
	stores := s.rtStores
	s.mu.RUnlock()
	if !ok || !perms.AllowsResource(key.GVR, "watch") {
		return nil, realtime.Errorf(realtime.CodePermissionDenied, "plugin %q may not watch %s", pluginName, key.GVR)
	}
	if stores == nil {
		return nil, realtime.Errorf(realtime.CodeUnimplemented, "object streams require the realtime list engine")
	}
	// The context comes from the app's frontend, not from the plugin: an id.
	if _, ok := s.contexts().Resolve(key.Context); !ok {
		return nil, realtime.Errorf(realtime.CodeNotFound, "unknown cluster context %q", key.Context)
	}
	return plugin.OpenObjectStream(ctx, stores, key, plugin.ObjectStreamLimit, notify)
}

// MergeDescriptor is the descriptor the realtime Projector should use for
// gvr: builtin with plugin descriptors and list columns merged in.
func (s *PluginService) MergeDescriptor(gvr string, builtin *resource.Descriptor) *resource.Descriptor {
	if s.registry == nil {
		return builtin
	}
	return s.registry.MergeDescriptor(gvr, builtin)
}

func (s *PluginService) runtime(name string) (*plugin.WasmRuntime, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rt, ok := s.runtimes[name]
	return rt, ok
}

func (s *PluginService) storage(name string) (*plugin.PluginStorage, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st, ok := s.storages[name]
	return st, ok
}

func (s *PluginService) dir(name string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.pluginDirs[name]
	return d, ok
}

func (s *PluginService) columnsChanged(gvrs []string) {
	s.mu.RLock()
	invalidate := s.invalidate
	s.mu.RUnlock()
	if invalidate != nil && len(gvrs) > 0 {
		invalidate(gvrs...)
	}
}

func (s *PluginService) Startup(ctx context.Context) error {
	s.lc.Lock()
	defer s.lc.Unlock()
	s.ctx = ctx
	if s.off {
		s.registry = plugin.NewRegistry(ctx)
		return nil
	}

	pluginsDir := filepath.Join(xdg.DataHome, "klados", "plugins")
	s.pluginsDir = pluginsDir

	loader, err := plugin.NewLoader(pluginsDir)
	if err != nil {
		slox.Warn(ctx, "plugin loader init failed", "error", err)
		s.loader = nil
		s.registry = plugin.NewRegistry(ctx)
		return nil
	}
	s.loader = loader

	loaded, errs := loader.Load()

	var disabled []string
	s.appService.Config().Read(func(c *config.Config) { disabled = slices.Clone(c.DisabledPlugins) })

	reg := plugin.NewRegistry(ctx)
	descReg := s.resourceSvc.Registry()
	var registered []*plugin.LoadedPlugin
	for _, p := range loaded {
		if err := reg.Register(p, descReg); err != nil {
			s.listFailed(reg, p.Dir, err)
			continue
		}
		s.mu.Lock()
		s.pluginDirs[p.Manifest.Name] = p.Dir
		s.mu.Unlock()
		registered = append(registered, p)
	}
	for _, e := range errs {
		var le *plugin.LoadError
		if errors.As(e, &le) {
			s.listFailed(reg, le.Dir, le.Err)
			continue
		}
		slox.Warn(ctx, "plugin load error", "error", e)
	}
	s.registry = reg

	if err := plugin.SetCompilationCacheDir(filepath.Join(xdg.CacheHome, "klados", "wasm")); err != nil {
		slox.Warn(ctx, "plugin compilation cache unavailable, compiling in memory", "error", err)
	}

	// Disabled plugins never run any guest code (audit H2).
	for _, p := range registered {
		if slices.Contains(disabled, p.Manifest.Name) {
			continue
		}
		s.initPluginRuntime(p)
	}
	if err := plugin.PruneCompilationCache(); err != nil {
		slox.Warn(ctx, "pruning the plugin compilation cache failed", "error", err)
	}

	watcher, err := plugin.NewPluginWatcher(ctx, func(name string) {
		if err := s.ReloadPlugin(name); err != nil {
			slox.Warn(ctx, "plugin auto-reload failed", "plugin", name, "error", err)
		}
	})
	if err != nil {
		slox.Warn(ctx, "plugin watcher init failed", "error", err)
	} else {
		s.watcher = watcher
		s.mu.RLock()
		dirs := cloneDirs(s.pluginDirs)
		s.mu.RUnlock()
		for name, dir := range dirs {
			if err := watcher.Watch(name, dir); err != nil {
				slox.Warn(ctx, "plugin watcher add failed", "plugin", name, "error", err)
			}
		}
		watcher.Start()
	}

	for _, name := range disabled {
		reg.Deactivate(name)
		reg.SetStatus(name, plugin.StatusDisabled, "")
	}

	s.appService.RegisterPluginsDir(pluginsDir)
	s.columnsChanged(allColumnGVRs(reg))
	s.appService.Emit("plugins:loaded", len(reg.GetPlugins()))
	return nil
}

func cloneDirs(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func allColumnGVRs(reg *plugin.Registry) []string {
	var out []string
	for _, info := range reg.GetPlugins() {
		out = append(out, reg.ColumnGVRs(info.Name)...)
	}
	return out
}

func (s *PluginService) initPluginRuntime(p *plugin.LoadedPlugin) {
	name := p.Manifest.Name
	perms := plugin.NewPermissionSet(p.Manifest.Permissions)
	s.mu.Lock()
	s.pluginPerms[name] = perms
	stores := s.rtStores
	s.mu.Unlock()

	var stor *plugin.PluginStorage
	if perms.AllowsStorage() {
		st, err := plugin.NewPluginStorage(name)
		if err != nil {
			slox.Warn(s.ctx, "plugin storage init failed", "plugin", name, "error", err)
		} else {
			stor = st
			s.mu.Lock()
			s.storages[name] = st
			s.mu.Unlock()
		}
	}

	// The Wasm path lives in the enricher config, so a Wasm command-only
	// plugin still declares one.
	if p.Manifest.Extensions == nil || p.Manifest.Extensions.Enrichers == nil {
		return
	}
	ec := p.Manifest.Extensions.Enrichers
	wasmBytes, err := os.ReadFile(filepath.Join(p.Dir, ec.Wasm))
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		s.failPlugin(name, fmt.Errorf("cannot read its Wasm module %s (%w); build or reinstall the plugin, then reload it", ec.Wasm, err))
		return
	}

	deps := plugin.HostAPIDeps{
		K8s:              k8sAPI(s.resourceSvc.Engine()),
		LogStreamer:      s.appService.LogStreamer(),
		ExecManager:      s.appService.ExecManager(),
		TemplateRegistry: s.resourceSvc.TemplateRegistry(),
		Stores:           stores,
		Contexts:         s.contexts(),
	}
	rt, err := plugin.NewWasmRuntime(s.ctx, wasmBytes, name, perms, stor, deps)
	if err != nil {
		if !errors.Is(err, plugin.ErrABI) {
			err = fmt.Errorf("its Wasm module failed to start: %w; the plugin's own log lines may say why. Update or rebuild the plugin, then reload it", err)
		}
		s.failPlugin(name, err)
		return
	}
	s.mu.Lock()
	s.runtimes[name] = rt
	s.mu.Unlock()
	rt.OnDegrade(func(reason string) {
		s.registry.SetStatus(name, plugin.StatusErrored, reason)
		s.appService.Emit("plugin:error", map[string]string{"name": name, "error": reason})
	})

	for _, gvr := range s.enrichment.SetPlugin(name, rt, ec.Gvrs, perms) {
		p.ConflictWarnings = append(p.ConflictWarnings, fmt.Sprintf("enricher for %s refused: the plugin lacks get permission on it", gvr))
	}
}

// k8sAPI keeps a missing engine a nil interface, so the host API leaves the
// k8s methods out instead of calling a nil engine.
func k8sAPI(e *resource.ResourceEngine) plugin.K8sAPI {
	if e == nil {
		return nil
	}
	return pluginEngine{e}
}

// pluginEngine is the engine for guest calls. A read is refused at once
// while its cluster is down: a guest runs one call at a time, for every
// cluster. A write may be a step of a command and waits, within the time the
// host gives the command.
type pluginEngine struct{ *resource.ResourceEngine }

func (e pluginEngine) ListRaw(ctx context.Context, contextName, gvr, namespace string) ([]map[string]any, error) {
	return e.ResourceEngine.ListRaw(cluster.FailFast(ctx), contextName, gvr, namespace)
}

func (e pluginEngine) GetRaw(ctx context.Context, contextName, gvr, namespace, name string) (map[string]any, error) {
	return e.ResourceEngine.GetRaw(cluster.FailFast(ctx), contextName, gvr, namespace, name)
}

// failPlugin auto-disables a plugin whose Wasm module cannot run: it keeps
// its entry, errored with err as the one message the plugin page shows, and
// contributes nothing (no descriptors, columns, tabs or enrichers), so a
// plugin built for an older ABI never half-works. It stays that way until
// it is reloaded.
func (s *PluginService) failPlugin(name string, err error) {
	dir, _ := s.dir(name)
	slox.Error(s.ctx, "plugin failed to load", "plugin", name, "dir", dir, "error", err.Error())
	s.registry.Deactivate(name)
	s.registry.SetStatus(name, plugin.StatusErrored, err.Error())
}

// listFailed keeps a plugin whose manifest or descriptors are refused in
// the plugin list, errored with err as its message, so it never vanishes
// without a trace, and logs it the way failPlugin does. It returns the name
// it is listed under: the manifest's, or the directory's when another
// plugin holds that name ("" when both are taken).
func (s *PluginService) listFailed(reg *plugin.Registry, dir string, err error) string {
	fp := plugin.Failed(dir, err)
	if reg.RegisterFailed(fp) != nil {
		fp.Manifest.Name = filepath.Base(dir)
		if reg.RegisterFailed(fp) != nil {
			fp.Manifest.Name = ""
		}
	}
	name := fp.Manifest.Name
	if name != "" {
		s.mu.Lock()
		s.pluginDirs[name] = dir
		s.mu.Unlock()
	}
	slox.Error(s.ctx, "plugin failed to load", "plugin", name, "dir", dir, "error", err.Error())
	return name
}

// registerDir loads and registers the plugin in dir. One that fails stays
// listed (listFailed) and its directory stays watched, so fixing it reloads
// it.
func (s *PluginService) registerDir(dir string) (*plugin.LoadedPlugin, error) {
	p, err := s.loader.LoadPlugin(dir)
	if err == nil {
		err = s.registry.Register(p, s.resourceSvc.Registry())
	}
	if err != nil {
		if name := s.listFailed(s.registry, dir, err); name != "" && s.watcher != nil {
			_ = s.watcher.Watch(name, dir)
		}
		s.appService.Emit("plugins:loaded", len(s.registry.GetPlugins()))
		return nil, err
	}
	s.mu.Lock()
	s.pluginDirs[p.Manifest.Name] = dir
	s.mu.Unlock()
	return p, nil
}

// ErrNoCommandContext refuses a command without a target cluster: the
// caller names it (the frontend pins the cluster on screen), the host never
// guesses one.
var ErrNoCommandContext = errors.New("a plugin command needs the cluster it acts on")

// InvokeCommand dispatches a plugin command on the cluster contextID
// asynchronously. Returns immediately; failures are logged and may degrade
// the plugin. A command runs on a read-only cluster too: the host API
// refuses each of its writes there (docs/PLUGIN_ARCHITECTURE.md, "Read-only
// clusters").
func (s *PluginService) InvokeCommand(contextID, pluginName, commandID string) error {
	if contextID == "" {
		return ErrNoCommandContext
	}
	rt, ok := s.runtime(pluginName)
	if !ok {
		return fmt.Errorf("no runtime for plugin %q", pluginName)
	}
	return rt.Command(contextID, commandID)
}

// contexts is the plugin host's view of the kubeconfig contexts.
func (s *PluginService) contexts() pluginContexts { return pluginContexts{app: s.appService} }

// pluginContexts implements plugin.Contexts over the cluster manager and
// the config, read the way the rest of the app reads them.
type pluginContexts struct{ app *AppService }

func (c pluginContexts) Resolve(ref string) (string, bool) {
	mgr := c.app.ClusterManager()
	if mgr == nil || ref == "" {
		return ref, false
	}
	id, ok := mgr.Resolve(ref)
	return string(id), ok
}

func (c pluginContexts) ByName(name string) []string {
	mgr := c.app.ClusterManager()
	if mgr == nil {
		return nil
	}
	var ids []string
	for _, kc := range mgr.ListContexts() {
		if kc.Name == name {
			ids = append(ids, string(kc.ID))
		}
	}
	return ids
}

func (c pluginContexts) Name(id string) string {
	mgr := c.app.ClusterManager()
	if mgr == nil {
		return ""
	}
	if kc, ok := mgr.LookupContext(cluster.ContextID(id)); ok {
		return kc.Name
	}
	// Connected, but its kubeconfig entry is gone.
	if conn, err := mgr.GetConnection(id); err == nil {
		return conn.Name
	}
	return ""
}

// ReadOnly is AppService.ReadOnly, so a held name's read-only flag is
// honoured (docs/KUBECONFIG_IDENTITY.md, "Parked state and held names").
func (c pluginContexts) ReadOnly(id string) bool {
	return c.app.ReadOnly(id)
}

func (s *PluginService) Shutdown() error {
	s.lc.Lock()
	defer s.lc.Unlock()
	if s.watcher != nil {
		s.watcher.Stop()
	}
	s.mu.Lock()
	storages, runtimes := s.storages, s.runtimes
	s.storages, s.runtimes = map[string]*plugin.PluginStorage{}, map[string]*plugin.WasmRuntime{}
	s.mu.Unlock()
	for name, st := range storages {
		if err := st.Flush(); err != nil {
			slox.Warn(s.ctx, "plugin storage flush failed", "plugin", name, "error", err)
		}
	}
	// Quitting never waits on a guest: calls in progress are stopped at once,
	// and every plugin's plugin_destroy runs in parallel under one deadline.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), pluginShutdownTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for name, rt := range runtimes {
		s.enrichment.RemovePlugin(name)
		wg.Go(func() {
			if err := rt.Abort(ctx); err != nil {
				slox.Warn(s.ctx, "plugin wasm close failed", "plugin", name, "error", err)
			}
		})
	}
	wg.Wait()
	// Again for what plugin_destroy wrote.
	for name, st := range storages {
		if err := st.Flush(); err != nil {
			slox.Warn(s.ctx, "plugin storage flush failed", "plugin", name, "error", err)
		}
	}
	s.enrichment.Close()
	return nil
}

// pluginShutdownTimeout bounds how long quitting waits for plugin_destroy of
// all plugins together.
const pluginShutdownTimeout = 2 * time.Second

// ReloadPlugin performs a full unload-then-reload cycle for the named plugin.
// Called by the PluginWatcher on file changes.
func (s *PluginService) ReloadPlugin(name string) error {
	s.lc.Lock()
	defer s.lc.Unlock()
	return s.reloadLocked(name)
}

func (s *PluginService) reloadLocked(name string) error {
	s.appService.Emit("plugin:reloading", map[string]string{"name": name})

	dir, ok := s.dir(name)
	if !ok {
		return fmt.Errorf("plugin dir not found for %q", name)
	}

	if err := s.unloadPlugin(name, false); err != nil {
		slox.Warn(s.ctx, "plugin unload failed during reload", "plugin", name, "error", err)
	}

	p, err := s.registerDir(dir)
	if err != nil {
		s.appService.Emit("plugin:error", map[string]string{"name": name, "error": err.Error()})
		return err
	}
	s.initPluginRuntime(p)

	if s.watcher != nil {
		_ = s.watcher.Watch(p.Manifest.Name, dir)
	}

	s.columnsChanged(s.registry.ColumnGVRs(p.Manifest.Name))
	s.appService.Emit("plugin:loaded", map[string]string{"name": name})
	s.appService.Emit("plugins:loaded", len(s.registry.GetPlugins()))
	return nil
}

// unloadPlugin removes a plugin's runtime and extension points.
// If keepEntry is false (for reload), it removes the registry entry too.
func (s *PluginService) unloadPlugin(name string, keepEntry bool) error {
	columnGVRs := s.registry.ColumnGVRs(name)
	s.enrichment.RemovePlugin(name)

	s.mu.Lock()
	rt, hasRT := s.runtimes[name]
	delete(s.runtimes, name)
	st, hasST := s.storages[name]
	dir, hasDir := s.pluginDirs[name]
	s.mu.Unlock()

	if hasRT {
		if err := rt.Close(); err != nil {
			slox.Warn(s.ctx, "plugin wasm close failed", "plugin", name, "error", err)
		}
	}
	if hasST {
		if err := st.Flush(); err != nil {
			slox.Warn(s.ctx, "plugin storage flush failed", "plugin", name, "error", err)
		}
	}
	if s.watcher != nil && hasDir {
		s.watcher.Unwatch(dir)
	}

	if tr := s.resourceSvc.TemplateRegistry(); tr != nil {
		tr.UnregisterPlugin(name)
	}

	s.registry.Deactivate(name)
	if !keepEntry {
		s.registry.Remove(name)
		s.mu.Lock()
		delete(s.pluginDirs, name)
		s.mu.Unlock()
	}
	s.columnsChanged(columnGVRs)
	return nil
}

// DisablePlugin deactivates a plugin without removing its registry entry.
func (s *PluginService) DisablePlugin(name string) error {
	s.lc.Lock()
	defer s.lc.Unlock()
	if s.registry == nil {
		return fmt.Errorf("plugin registry not initialized")
	}
	if err := s.unloadPlugin(name, true); err != nil {
		return err
	}
	s.registry.SetStatus(name, plugin.StatusDisabled, "")

	_ = s.appService.Config().Update(func(c *config.Config) {
		for _, n := range c.DisabledPlugins {
			if n == name {
				return
			}
		}
		c.DisabledPlugins = append(c.DisabledPlugins, name)
	})

	s.appService.Emit("plugins:loaded", len(s.registry.GetPlugins()))
	return nil
}

// EnablePlugin reloads a disabled plugin's runtime and re-registers its extension points.
func (s *PluginService) EnablePlugin(name string) error {
	s.lc.Lock()
	defer s.lc.Unlock()
	if s.registry == nil {
		return fmt.Errorf("plugin registry not initialized")
	}
	dir, ok := s.dir(name)
	if !ok {
		return fmt.Errorf("plugin dir not found for %q", name)
	}

	_ = s.appService.Config().Update(func(c *config.Config) {
		filtered := c.DisabledPlugins[:0]
		for _, n := range c.DisabledPlugins {
			if n != name {
				filtered = append(filtered, n)
			}
		}
		c.DisabledPlugins = filtered
	})

	// Remove the disabled entry so Register won't see a duplicate.
	s.registry.Remove(name)
	s.mu.Lock()
	delete(s.pluginDirs, name)
	s.mu.Unlock()

	p, err := s.registerDir(dir)
	if err != nil {
		return fmt.Errorf("loading plugin %q: %w", name, err)
	}

	s.initPluginRuntime(p)

	if s.watcher != nil {
		_ = s.watcher.Watch(p.Manifest.Name, dir)
	}

	s.columnsChanged(s.registry.ColumnGVRs(p.Manifest.Name))
	s.appService.Emit("plugins:loaded", len(s.registry.GetPlugins()))
	return nil
}

// ReloadPluginManual is the RPC-exposed alias of ReloadPlugin.
func (s *PluginService) ReloadPluginManual(name string) error {
	return s.ReloadPlugin(name)
}

// UninstallPlugin removes the plugin directory and all associated data.
func (s *PluginService) UninstallPlugin(name string) error {
	s.lc.Lock()
	defer s.lc.Unlock()
	if s.registry == nil {
		return fmt.Errorf("plugin registry not initialized")
	}
	dir, ok := s.dir(name)
	if !ok {
		return fmt.Errorf("plugin dir not found for %q", name)
	}

	if err := s.unloadPlugin(name, false); err != nil {
		slox.Warn(s.ctx, "plugin unload failed during uninstall", "plugin", name, "error", err)
	}

	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("removing plugin dir: %w", err)
	}
	if err := os.RemoveAll(plugin.DataDir(name)); err != nil {
		return fmt.Errorf("removing plugin data dir: %w", err)
	}

	s.appService.Emit("plugins:loaded", len(s.registry.GetPlugins()))
	return nil
}

// EmitClusterEvent notifies all active plugins with events permission about a cluster event.
// Also emits a Wails "plugin:event" event so frontend plugin components can subscribe.
func (s *PluginService) EmitClusterEvent(eventName string, payload []byte) {
	if s.registry == nil {
		return
	}
	payload = plugin.NormalizeEventPayload(s.contexts(), payload)

	// Notify frontend plugin components.
	var decoded interface{}
	_ = json.Unmarshal(payload, &decoded)
	s.appService.Emit("plugin:event", map[string]interface{}{
		"eventName": eventName,
		"payload":   decoded,
	})

	// Notify Wasm runtimes for plugins with events permission.
	for _, info := range s.registry.GetPlugins() {
		if info.Status != string(plugin.StatusActive) {
			continue
		}
		rt, ok := s.runtime(info.Name)
		if !ok {
			continue
		}
		s.mu.RLock()
		perms, ok := s.pluginPerms[info.Name]
		s.mu.RUnlock()
		if !ok || !perms.AllowsEvents() {
			continue
		}
		if err := rt.CallOnEvent(eventName, payload); err != nil {
			slox.Warn(s.ctx, "plugin event call failed", "plugin", info.Name, "event", eventName, "error", err)
		}
	}
}

// GetPluginStorageKey returns a storage value for the named plugin.
func (s *PluginService) GetPluginStorageKey(pluginName, key string) (string, error) {
	st, ok := s.storage(pluginName)
	if !ok {
		return "", fmt.Errorf("no storage for plugin %q", pluginName)
	}
	val, found := st.Get(key)
	if !found {
		return "", nil
	}
	return val, nil
}

// SetPluginStorageKey sets a storage value for the named plugin.
func (s *PluginService) SetPluginStorageKey(pluginName, key, value string) error {
	st, ok := s.storage(pluginName)
	if !ok {
		return fmt.Errorf("no storage for plugin %q", pluginName)
	}
	st.Set(key, value)
	return nil
}

// DeletePluginStorageKey deletes a storage key for the named plugin.
func (s *PluginService) DeletePluginStorageKey(pluginName, key string) error {
	st, ok := s.storage(pluginName)
	if !ok {
		return fmt.Errorf("no storage for plugin %q", pluginName)
	}
	st.Delete(key)
	return nil
}

// ListPluginStorageKeys returns all storage keys for the named plugin.
func (s *PluginService) ListPluginStorageKeys(pluginName string) ([]string, error) {
	st, ok := s.storage(pluginName)
	if !ok {
		return nil, fmt.Errorf("no storage for plugin %q", pluginName)
	}
	return st.List(), nil
}

func (s *PluginService) ListPlugins() []plugin.PluginInfo {
	if s.registry == nil {
		return nil
	}
	return s.registry.GetPlugins()
}

func (s *PluginService) GetPluginDescriptors() []*resource.Descriptor {
	if s.registry == nil {
		return nil
	}
	return s.registry.GetDescriptors()
}

func (s *PluginService) GetPluginSidebarEntries() []plugin.SidebarEntry {
	if s.registry == nil {
		return nil
	}
	return s.registry.GetSidebarEntries()
}

func (s *PluginService) GetPluginDetailTabs() []plugin.DetailTabEntry {
	if s.registry == nil {
		return nil
	}
	return s.registry.GetDetailTabs()
}

func (s *PluginService) GetPluginCommands() []plugin.CommandEntry {
	if s.registry == nil {
		return nil
	}
	return s.registry.GetCommands()
}

func (s *PluginService) GetPluginOverviewFields(gvr string) []plugin.OverviewFieldEntry {
	if s.registry == nil {
		return nil
	}
	return s.registry.GetOverviewFields(gvr)
}

func (s *PluginService) GetPluginListColumns(gvr string) []plugin.ListColumnEntry {
	if s.registry == nil {
		return nil
	}
	return s.registry.GetListColumns(gvr)
}

func (s *PluginService) GetPluginContextMenuItems(gvr string) []plugin.ContextMenuEntry {
	if s.registry == nil {
		return nil
	}
	return s.registry.GetContextMenuItems(gvr)
}

func (s *PluginService) GetPluginHeaderWidgets() []plugin.HeaderWidgetEntry {
	if s.registry == nil {
		return nil
	}
	return s.registry.GetHeaderWidgets()
}

func (s *PluginService) GetPluginStatusBarWidgets() []plugin.StatusBarEntry {
	if s.registry == nil {
		return nil
	}
	return s.registry.GetStatusBarWidgets()
}

func (s *PluginService) GetPluginMetricQueries(gvr string) []plugin.MetricQueryEntry {
	if s.registry == nil {
		return nil
	}
	return s.registry.GetMetricQueries(gvr)
}

func (s *PluginService) GetPluginSettings(name string) (string, error) {
	st, ok := s.storage(name)
	if !ok {
		return "{}", nil
	}
	val, found := st.Get("settings")
	if !found {
		return "{}", nil
	}
	return val, nil
}

func (s *PluginService) SetPluginSettings(name string, settingsJSON string) error {
	st, ok := s.storage(name)
	if !ok {
		return fmt.Errorf("plugin %q not found", name)
	}

	// Validate against the plugin's settings schema if present
	if s.registry != nil {
		lp := s.registry.GetLoadedPlugin(name)
		if lp != nil && lp.Manifest != nil && lp.Manifest.Extensions != nil && lp.Manifest.Extensions.Settings != nil {
			var schemaDoc any
			schemaBytes, err := json.Marshal(lp.Manifest.Extensions.Settings.Schema)
			if err == nil {
				if err := json.Unmarshal(schemaBytes, &schemaDoc); err == nil {
					compiler := jsonschema.NewCompiler()
					if err := compiler.AddResource("settings.json", schemaDoc); err == nil {
						schema, err := compiler.Compile("settings.json")
						if err == nil {
							var value any
							if err := json.Unmarshal([]byte(settingsJSON), &value); err != nil {
								return fmt.Errorf("invalid JSON: %w", err)
							}
							if err := schema.Validate(value); err != nil {
								return fmt.Errorf("settings validation failed: %w", err)
							}
						}
					}
				}
			}
		}
	}

	st.Set("settings", settingsJSON)
	return nil
}

func (s *PluginService) GetPluginSettingsSchema(name string) (string, error) {
	if s.registry == nil {
		return "", nil
	}
	lp := s.registry.GetLoadedPlugin(name)
	if lp == nil || lp.Manifest == nil || lp.Manifest.Extensions == nil || lp.Manifest.Extensions.Settings == nil {
		return "", nil
	}
	data, err := json.Marshal(lp.Manifest.Extensions.Settings.Schema)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// InstallPlugin installs a plugin from an OCI reference (oci://...), a directory path,
// or an OCI archive (.oci.tar / .oci.tar.gz). After installation, loads the plugin and
// emits plugins:loaded.
func (s *PluginService) InstallPlugin(path string) error {
	s.lc.Lock()
	defer s.lc.Unlock()
	if s.loader == nil {
		return fmt.Errorf("plugin loader not initialized")
	}

	var destDir string

	if strings.HasPrefix(path, "oci://") {
		host := strings.SplitN(strings.TrimPrefix(path, "oci://"), "/", 2)[0]
		var insecure bool
		s.appService.Config().Read(func(c *config.Config) { insecure = slices.Contains(c.InsecureRegistries, host) })
		pullFn := s.pullFn
		if pullFn == nil {
			pullFn = plugin.PullFromRegistry
		}
		if err := pullFn(path, s.pluginsDir, plugin.RemoteOpts{Insecure: insecure}); err != nil {
			return err
		}
		var err error
		destDir, err = s.findNewPluginDir()
		if err != nil {
			destDir = ""
		}
	} else {
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("accessing path: %w", err)
		}
		if info.IsDir() {
			destDir, err = plugin.CopyPluginDir(path, s.pluginsDir)
			if err != nil {
				return fmt.Errorf("copying plugin dir: %w", err)
			}
		} else if strings.HasSuffix(path, ".oci.tar.gz") || strings.HasSuffix(path, ".oci.tar") {
			if err := plugin.Unpack(path, s.pluginsDir); err != nil {
				return fmt.Errorf("unpacking plugin: %w", err)
			}
			destDir, err = s.findNewPluginDir()
			if err != nil {
				destDir = ""
			}
		} else {
			return fmt.Errorf("unsupported path: must be a directory or .oci.tar/.oci.tar.gz file")
		}
	}

	if destDir != "" {
		p, err := s.registerDir(destDir)
		if err != nil {
			return fmt.Errorf("loading plugin: %w", err)
		}
		s.initPluginRuntime(p)
		if s.watcher != nil {
			_ = s.watcher.Watch(p.Manifest.Name, destDir)
		}
	}

	s.appService.Emit("plugins:loaded", len(s.registry.GetPlugins()))
	return nil
}

// SaveRegistryCredentials persists credentials for an OCI registry host to ~/.docker/config.json.
func (s *PluginService) SaveRegistryCredentials(host, username, password string) error {
	return plugin.SaveDockerCredentials(host, username, password)
}

// AddInsecureRegistry appends host to the InsecureRegistries config list (no-op if already present).
func (s *PluginService) AddInsecureRegistry(host string) error {
	return s.appService.Config().Update(func(c *config.Config) {
		for _, h := range c.InsecureRegistries {
			if h == host {
				return
			}
		}
		c.InsecureRegistries = append(c.InsecureRegistries, host)
	})
}

// PackPlugin packs a plugin directory into an OCI tar.gz archive.
// Returns the path to the generated archive.
func (s *PluginService) PackPlugin(pluginDir string) (string, error) {
	return plugin.Pack(pluginDir, true)
}

// findNewPluginDir scans pluginsDir for a directory that has a manifest.json but is not
// yet registered in pluginDirs — i.e. a freshly installed plugin.
func (s *PluginService) findNewPluginDir() (string, error) {
	entries, err := os.ReadDir(s.pluginsDir)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(s.pluginsDir, e.Name())
		if _, ok := s.dir(e.Name()); !ok {
			if _, err := os.Stat(filepath.Join(dir, "manifest.json")); err == nil {
				return dir, nil
			}
		}
	}
	return "", fmt.Errorf("could not find newly installed plugin dir")
}
