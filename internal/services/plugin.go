package services

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/builtin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/statefile"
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
	functions   *plugin.DataFunctions
	watcher     *plugin.PluginWatcher
	pluginsDir  string
	// consents has what the user agreed that each plugin may do.
	consents *plugin.Consents
	off      bool
	// installs: nothing is loaded (NewPluginInstaller).
	installs    bool
	ctx         context.Context
	pullFn      func(ref, destDir string, opts plugin.RemoteOpts) error
	loadFn      func(dir string) (*plugin.LoadedPlugin, error)
	startupWait time.Duration
	loadWait    time.Duration

	lc sync.Mutex
	// closed, guarded by lc: Shutdown ran, so a plugin that is still loading
	// does not start.
	closed bool
	// unadopted, guarded by lc, are the directories klados started with that
	// adopt has not come to. One that was uninstalled meanwhile is not in it.
	unadopted map[string]bool
	// starts, guarded by lc, are the plugins whose Wasm module is starting.
	starts map[string]*pluginStart
	// owners, guarded by lc, are the plugins this klados has the storage of, and
	// waits those that it takes over once another klados lets go of them.
	owners map[string]*plugin.Owner
	waits  map[string]context.CancelFunc
	// questions, guarded by lc, wait for the user (plugin_consent.go).
	questions []*pluginQuestion
	// quitting ends when Shutdown is called: whoever holds lc and waits for a
	// plugin stops waiting.
	quitting context.Context
	quit     context.CancelFunc

	// settingsMu is held from reading the settings to writing them back.
	settingsMu sync.Mutex

	mu sync.RWMutex
	// announcing: Startup has told how many plugins there are, so whoever
	// changes that from now on tells it.
	announcing  bool
	runtimes    map[string]*plugin.WasmRuntime
	storages    map[string]*plugin.PluginStorage
	pluginPerms map[string]plugin.PermissionSet
	pluginDirs  map[string]string // pluginName → pluginDir
	rtStores    realtime.Stores
	invalidate  func(gvrs ...string)
	uiPanels    ActionPanels
	app         appTemplates

	actions *invocations
	// operations are the actions that go on.
	operations operations
	// drain is what the Drain tab shows and starts (SetDrain).
	drain *DrainService
	// helm is what the tabs of a Helm release show and start (SetHelm).
	helm *HelmService
}

func NewPluginService(appSvc *AppService, resourceSvc *ResourceService) *PluginService {
	quitting, quit := context.WithCancel(context.Background())
	s := &PluginService{
		quitting:    quitting,
		quit:        quit,
		starts:      map[string]*pluginStart{},
		owners:      map[string]*plugin.Owner{},
		waits:       map[string]context.CancelFunc{},
		appService:  appSvc,
		resourceSvc: resourceSvc,
		enrichment:  plugin.NewEnrichment(context.Background()),
		functions:   plugin.NewDataFunctions(context.Background()),
		startupWait: startupWait,
		loadWait:    loadWait,
		runtimes:    map[string]*plugin.WasmRuntime{},
		storages:    map[string]*plugin.PluginStorage{},
		pluginPerms: map[string]plugin.PermissionSet{},
		pluginDirs:  map[string]string{},
		actions:     newInvocations(time.Now),
		operations:  operations{engine: plugin.NewOperations()},
		app:         appTemplates{ui: builtin.Set(), allows: builtin.Allows, opens: builtin.Opens},
	}
	s.functions.Warn = s.WarnPlugin
	return s
}

// Disable must be called before Startup: no plugin is loaded, and nothing in
// the plugins directory, the plugins' storage and data or the Wasm compilation
// cache is read, written, pruned or watched.
func (s *PluginService) Disable() { s.off = true }

// Enrichment runs plugin enrichers on the realtime path. Whoever builds the
// realtime engine wraps its Projector and Stores with it (WrapProjector,
// WrapStores) and then calls SetRealtime.
func (s *PluginService) Enrichment() *plugin.Enrichment { return s.enrichment }

// Functions has the results of the plugins' data functions, for the panels.
func (s *PluginService) Functions() *plugin.DataFunctions { return s.functions }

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
// gvr: builtin with plugin descriptors and list columns merged in. Without a
// builtin, own is what discovery says of the kind, nil if nothing.
func (s *PluginService) MergeDescriptor(gvr string, builtin, own *resource.Descriptor) *resource.Descriptor {
	if s.registry == nil {
		return cmp.Or(builtin, own)
	}
	return s.registry.MergeDescriptorOver(gvr, builtin, own)
}

// UseKladosColumns has the lists of a kind show klados' own columns, whatever
// the descriptor of a plugin says, or the plugin's again.
func (s *PluginService) UseKladosColumns(gvr string, on bool) error {
	if s.registry == nil {
		return errors.New("plugin registry not initialized")
	}
	var gvrs []string
	err := s.appService.Config().Update(func(c *config.Config) {
		c.KladosColumns = slices.DeleteFunc(c.KladosColumns, func(o string) bool { return o == gvr })
		if on {
			c.KladosColumns = append(c.KladosColumns, gvr)
		}
		gvrs = slices.Clone(c.KladosColumns)
	})
	s.registry.SetKladosColumns(gvrs)
	s.columnsChanged([]string{gvr})
	s.announce()
	return err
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

// dropStorage has nobody read what the plugin that had the name before stored.
func (s *PluginService) dropStorage(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.storages, name)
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
	s.ctx = ctx
	if s.off {
		s.registry = plugin.NewRegistry(ctx)
		return nil
	}

	pluginsDir := pluginsFolder()
	s.pluginsDir = pluginsDir

	loader, err := plugin.NewLoader(pluginsDir)
	if err != nil {
		slox.Warn(ctx, "plugin loader init failed", "error", err)
		s.loader = nil
		s.registry = plugin.NewRegistry(ctx)
		return nil
	}
	s.loader = loader

	reg := plugin.NewRegistry(ctx)
	s.registry = reg
	s.appService.Config().Read(func(c *config.Config) { reg.SetKladosColumns(c.KladosColumns) })

	if err := plugin.SetCompilationCacheDir(filepath.Join(xdg.CacheHome, "klados", "wasm")); err != nil {
		slox.Warn(ctx, "plugin compilation cache unavailable, compiling in memory", "error", err)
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
	}
	dirs, err := loader.Dirs()
	if err != nil {
		slox.Warn(ctx, "plugin load error", "error", err)
	}
	plugin.RemoveAbandoned(pluginsDir)
	if err := s.adoptConsents(); err != nil {
		slox.Error(ctx, "reading or writing the consents to plugins failed", "error", err)
	}
	if s.watcher != nil {
		watcher.OnStorage(func(name string) {
			if st, ok := s.storage(name); ok {
				st.Reread()
			}
		})
		err := errors.Join(os.MkdirAll(pluginsDir, 0o750), watcher.WatchFolder(pluginsDir, s.consents.Path(), s.sync))
		if err != nil {
			slox.Warn(ctx, "what other klados do to the plugins shows after a restart only", "error", err)
		}
		watcher.Start()
	}

	// Plugins load beside the rest of klados, which does not wait longer than
	// startupWait for them: what is ready by then is there when the window
	// opens, and a slow one follows.
	s.lc.Lock()
	s.unadopted = map[string]bool{}
	for _, dir := range dirs {
		s.unadopted[dir] = true
	}
	s.lc.Unlock()
	ready := make(chan struct{})
	go func() {
		defer caught.Panic(s.ctx, "loading the plugins", nil)
		s.loadAll(dirs, ready)
	}()
	wait := time.NewTimer(s.startupWait)
	defer wait.Stop()
	select {
	case <-ready:
	case <-wait.C:
		slox.Warn(ctx, "plugins are still loading; starting without them", "waited", s.startupWait)
	}

	s.mu.Lock()
	s.announcing = true
	s.mu.Unlock()
	s.announce()
	return nil
}

// announce tells the frontend that the plugins changed. Until Startup has
// told of the first ones there is nothing to tell: it counts them itself.
func (s *PluginService) announce() {
	s.mu.RLock()
	announcing := s.announcing
	s.mu.RUnlock()
	if announcing {
		s.appService.Emit("plugins:loaded", len(s.registry.GetPlugins()))
	}
}

const (
	// startupWait is how long klados' start waits for plugins, and loadWait
	// how long one plugin may take before the others go ahead of it.
	startupWait = 5 * time.Second
	loadWait    = 2 * time.Second
	// maxLoadTime is how long a reload, an install or an enable waits for a
	// plugin's files.
	maxLoadTime = time.Minute
)

type loadResult struct {
	dir string
	p   *plugin.LoadedPlugin
	err error
}

// loadAll loads the plugins in dirs and registers them in order, except that
// one that is not loaded within loadWait is registered when it is. Their Wasm
// modules start beside each other. ready is closed once the plugins that
// loaded in time run; every one that comes later is announced. A plugin whose
// load never ends keeps a goroutine and its place in the list, and nothing
// else waits for it.
func (s *PluginService) loadAll(dirs []string, ready chan<- struct{}) {
	results := make(chan loadResult, len(dirs))
	pending := map[string]bool{}
	loaded := map[string]loadResult{}
	for _, dir := range slices.Clone(dirs) {
		// Nothing but the manifest of a plugin that does not run is read: no
		// template is compiled and no guest code runs (audit H2).
		if d := s.offEntry(dir); d != nil {
			loaded[dir] = loadResult{dir: dir, p: d}
			if d.Status == plugin.StatusAsks {
				// Last, so that it takes no name from one that runs.
				dirs = append(slices.DeleteFunc(slices.Clone(dirs), func(o string) bool { return o == dir }), dir)
			}
			continue
		}
		pending[dir] = true
		go func() {
			p, err := s.loadPlugin(dir)
			results <- loadResult{dir, p, err}
		}()
	}
	slow := time.NewTimer(s.loadWait)
	defer slow.Stop()
collect:
	for len(pending) > 0 {
		select {
		case r := <-results:
			loaded[r.dir] = r
			delete(pending, r.dir)
		case <-slow.C:
			break collect
		}
	}
	var first, late sync.WaitGroup
	adopt := func(r loadResult, starting *sync.WaitGroup) {
		if started := s.adopt(r); started != nil {
			starting.Go(func() {
				defer caught.Panic(s.ctx, "starting a plugin", nil)
				started()
				s.announce()
			})
		}
	}
	for _, dir := range dirs {
		if r, ok := loaded[dir]; ok {
			adopt(r, &first)
		} else {
			s.adoptPending(dir)
		}
	}
	s.announce()
	if len(pending) == 0 {
		first.Wait()
		s.pruneCache()
		close(ready)
		return
	}
	go func() {
		first.Wait()
		close(ready)
	}()
	for range len(pending) {
		adopt(<-results, &late)
		s.announce()
	}
	first.Wait()
	late.Wait()
	s.pruneCache()
}

// pruneCache drops the compiled modules no plugin uses, once every plugin
// is loaded.
func (s *PluginService) pruneCache() {
	s.lc.Lock()
	defer s.lc.Unlock()
	if s.closed {
		return
	}
	if err := plugin.PruneCompilationCache(); err != nil {
		slox.Warn(s.ctx, "pruning the plugin compilation cache failed", "error", err)
	}
}

func (s *PluginService) disabledPlugins() []string {
	if s.consents == nil {
		return nil
	}
	return s.consents.Disabled()
}

func (s *PluginService) setDisabled(name string, off bool) {
	if err := s.consents.SetDisabled(name, off); err != nil {
		slox.Error(s.ctx, "that a plugin is enabled or disabled could not be saved; it holds until klados ends", "plugin", name, "error", err)
	}
}

// sync takes over what another klados, the command line or the user did to the
// plugins folder, and what was said of the plugins in it (Consents).
func (s *PluginService) sync() {
	s.lc.Lock()
	defer s.lc.Unlock()
	if s.closed {
		return
	}
	dirs, err := s.loader.Dirs()
	if err != nil {
		slox.Warn(s.ctx, "reading the plugins folder failed", "error", err)
		return
	}
	s.mu.RLock()
	known := maps.Clone(s.pluginDirs)
	s.mu.RUnlock()
	for name, dir := range known {
		if !slices.Contains(dirs, dir) {
			s.forget(name)
		}
	}
	for _, dir := range dirs {
		if s.unadopted[dir] {
			continue // klados is still starting
		}
		name, ok := s.nameOf(dir)
		if ok && !s.differs(dir, name) {
			continue
		}
		if ok {
			s.unlist(name)
		}
		if err := s.bringUp(dir); err != nil {
			slox.Warn(s.ctx, "loading a plugin failed", "dir", dir, "error", err)
		}
	}
	s.announce()
}

// differs tells whether a listed plugin runs, or does not, otherwise than the
// user said by now.
func (s *PluginService) differs(dir, name string) bool {
	p := s.registry.GetLoadedPlugin(name)
	if p == nil {
		return false
	}
	c, _ := s.consent(name)
	switch off := slices.Contains(s.disabledPlugins(), name); {
	case off || p.Status == plugin.StatusDisabled:
		return !off || p.Status != plugin.StatusDisabled
	case p.Status == plugin.StatusAsks || s.asks(dir, p.Manifest) != "":
		return p.Status != plugin.StatusAsks || s.asks(dir, p.Manifest) == ""
	}
	return p.Components() > 0 && (c.Components != "") != (!p.NoComponents || p.ComponentsChanged)
}

// forget drops a plugin whose folder is gone.
func (s *PluginService) forget(name string) {
	s.unlist(name)
	s.mu.Lock()
	delete(s.storages, name)
	s.mu.Unlock()
	s.owners[name].Release()
	delete(s.owners, name)
}

func (s *PluginService) unlist(name string) {
	if err := s.unloadPlugin(name, false); err != nil {
		slox.Warn(s.ctx, "plugin unload failed", "plugin", name, "error", err)
	}
}

// own is what the plugin may do here: everything, or, when another klados has it
// open, nothing that both would do. Then this one takes over when that one ends.
// The caller holds lc.
func (s *PluginService) own(name string, perms plugin.PermissionSet) plugin.PermissionSet {
	if !perms.NeedsOwner() {
		return perms
	}
	if had := s.owners[name]; had != nil {
		if _, err := had.Check(); !errors.Is(err, statefile.ErrOwned) {
			return perms
		}
		delete(s.owners, name) // lostPlugin
	}
	owner, err := plugin.Own(name)
	if !errors.Is(err, plugin.ErrNotOwner) {
		if err != nil {
			slox.Warn(s.ctx, "klados cannot tell whether another klados has the plugin open; if one has, the last to save its storage wins", "plugin", name, "error", err)
		}
		s.owners[name] = owner
		return perms
	}
	s.WarnPlugin(name, secondText)
	ctx, cancel := context.WithCancel(s.quitting)
	s.waits[name] = cancel
	go func() {
		defer caught.Panic(s.ctx, "taking over a plugin", nil)
		if !plugin.AwaitOwnerless(ctx, name, ownerPoll) {
			return
		}
		s.lc.Lock()
		defer s.lc.Unlock()
		if ctx.Err() == nil {
			if err := s.reloadLocked(name); err != nil {
				slox.Warn(s.ctx, "taking over a plugin failed", "plugin", name, "error", err)
			}
		}
	}()
	return perms.Second()
}

// lostPlugin is for when a write of what the plugin keeps found that another klados has the
// plugin, as its lock file was removed: from now on this one is the second.
func (s *PluginService) lostPlugin(name string, had *plugin.Owner) {
	s.lc.Lock()
	defer s.lc.Unlock()
	if s.closed || s.owners[name] != had {
		return // unloaded since, or loaded anew
	}
	slox.Warn(s.ctx, "the lock file of a plugin was removed, and another klados has the plugin now; what it stored last here is not saved", "plugin", name)
	if err := s.reloadLocked(name); err != nil {
		slox.Warn(s.ctx, "plugin reload failed", "plugin", name, "error", err)
	}
}

const (
	secondText = "Another klados on this computer has this plugin open. Until that one closes, the plugin reads here what it stored there, stores nothing, and changes no cluster by itself."
	ownerPoll  = 2 * time.Second
)

// adoptPending lists a plugin that is still loading.
func (s *PluginService) adoptPending(dir string) {
	s.lc.Lock()
	defer s.lc.Unlock()
	if s.closed {
		return
	}
	slox.Warn(s.ctx, "a plugin is slow to load; the others go ahead of it", "dir", dir)
	p := plugin.Failed(dir, errStillLoading)
	if s.registry.RegisterFailed(p) != nil {
		return // its name is taken; what it comes to is told when it is loaded
	}
	s.mu.Lock()
	s.pluginDirs[p.Manifest.Name] = dir
	s.mu.Unlock()
}

var errStillLoading = errors.New("still loading; it starts when it is done. If this does not end, disable it: a disabled plugin is not loaded when klados starts")

// adopt registers a plugin that was loaded while klados starts. When it has a
// Wasm module, adopt returns what waits until that runs or failed.
func (s *PluginService) adopt(r loadResult) (started func()) {
	s.lc.Lock()
	defer s.lc.Unlock()
	if s.closed || !s.unadopted[r.dir] {
		return nil // klados quit, or the plugin was uninstalled
	}
	delete(s.unadopted, r.dir)
	reg := s.registry
	// The place adoptPending kept, unless the plugin was reloaded, disabled or
	// removed since: then that stands.
	if name, ok := s.nameOf(r.dir); ok {
		if lp := reg.GetLoadedPlugin(name); lp == nil || lp.ErrorMessage != errStillLoading.Error() {
			return nil
		}
		reg.Remove(name)
		s.mu.Lock()
		delete(s.pluginDirs, name)
		s.mu.Unlock()
	}
	if r.err == nil && s.settle(r.p) != nil {
		if r.p.Status != plugin.StatusDisabled {
			s.watch(r.p.Manifest.Name, r.dir)
		}
		return nil
	}
	err := r.err
	if err == nil {
		err = reg.Register(r.p, s.resourceSvc.Registry())
	}
	if err != nil {
		if name := s.listFailed(reg, r.dir, err); name != "" {
			s.watch(name, r.dir)
		}
		return nil
	}
	name := r.p.Manifest.Name
	s.mu.Lock()
	s.pluginDirs[name] = r.dir
	s.mu.Unlock()
	s.watch(name, r.dir)
	start := s.startRuntime(r.p)
	if start == nil {
		s.columnsChanged(reg.ColumnGVRs(name))
		return nil
	}
	return func() {
		res, ok := start.wait(s.quitting)
		s.lc.Lock()
		defer s.lc.Unlock()
		if !ok || s.closed || s.starts[name] != start {
			// Reloaded, disabled or uninstalled since: that stands.
			start.discard(res)
			if tr := s.resourceSvc.TemplateRegistry(); tr != nil && reg.GetLoadedPlugin(name) == nil {
				tr.UnregisterPlugin(name)
			}
			return
		}
		s.runtimeStarted(r.p, res)
		s.columnsChanged(reg.ColumnGVRs(name))
	}
}

// nameOf is the name the plugin in dir is listed under.
func (s *PluginService) nameOf(dir string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for name, d := range s.pluginDirs {
		if d == dir {
			return name, true
		}
	}
	return "", false
}

func (s *PluginService) watch(name, dir string) {
	if s.watcher == nil {
		return
	}
	if err := s.watcher.Watch(name, dir); err != nil {
		slox.Warn(s.ctx, "plugin watcher add failed", "plugin", name, "error", err)
	}
}

// loadPlugin loads the files of a plugin; tests replace it. It runs in
// goroutines of its own, where a panic would end klados.
func (s *PluginService) loadPlugin(dir string) (*plugin.LoadedPlugin, error) {
	return caught.Do(s.ctx, "loading a plugin", func() (*plugin.LoadedPlugin, error) {
		if s.loadFn != nil {
			return s.loadFn(dir)
		}
		return s.loader.LoadPlugin(dir)
	})
}

// loadWithin is loadPlugin for a caller that waits: one that does not end is
// given up on, so the plugins of the others can still be managed.
func (s *PluginService) loadWithin(dir string) (*plugin.LoadedPlugin, error) {
	done := make(chan loadResult, 1)
	go func() {
		p, err := s.loadPlugin(dir)
		done <- loadResult{dir, p, err}
	}()
	wait := time.NewTimer(maxLoadTime)
	defer wait.Stop()
	select {
	case r := <-done:
		return r.p, r.err
	case <-wait.C:
		return nil, fmt.Errorf("its files took longer than %s to load", maxLoadTime)
	case <-s.quitting.Done():
		return nil, errQuitting
	}
}

var errQuitting = errors.New("klados is quitting")

// pluginStart is a Wasm module that is starting: compiling and running the
// guest's own initialisation take up to several seconds.
type pluginStart struct {
	cancel context.CancelFunc
	done   chan startResult
}

type startResult struct {
	rt  *plugin.WasmRuntime
	err error
}

// wait is false when ctx ended first.
func (p *pluginStart) wait(ctx context.Context) (startResult, bool) {
	select {
	case res := <-p.done:
		return res, true
	case <-ctx.Done():
		return startResult{}, false
	}
}

// discard stops a start nobody waits for any more, or res, what it came to.
func (p *pluginStart) discard(res startResult) {
	p.cancel()
	go func() {
		if res == (startResult{}) {
			res = <-p.done
		}
		if res.rt != nil {
			ctx, cancel := context.WithTimeout(context.Background(), pluginShutdownTimeout)
			defer cancel()
			_ = res.rt.Abort(ctx)
		}
	}()
}

// initPluginRuntime starts a plugin's Wasm module, if it has one, and waits
// until it runs or failed, or klados quits.
func (s *PluginService) initPluginRuntime(p *plugin.LoadedPlugin) {
	start := s.startRuntime(p)
	if start == nil {
		return
	}
	res, ok := start.wait(s.quitting)
	if !ok {
		start.discard(res)
		return
	}
	s.runtimeStarted(p, res)
}

// startRuntime sets up what a plugin's Wasm module needs and starts it in the
// background; nil without a module. The caller holds lc.
func (s *PluginService) startRuntime(p *plugin.LoadedPlugin) *pluginStart {
	name := p.Manifest.Name
	c, _ := s.consent(name)
	perms := s.own(name, plugin.NewPermissionSet(p.Manifest.Permissions).For(c))
	s.mu.Lock()
	s.pluginPerms[name] = perms
	stores := s.rtStores
	s.mu.Unlock()

	owner := s.owners[name]
	lost := sync.OnceFunc(func() { go s.lostPlugin(name, owner) })
	var stor *plugin.PluginStorage
	if perms.AllowsStorage() {
		st, err := plugin.NewSecondStorage(name), error(nil)
		if !perms.IsSecond() {
			st, err = plugin.StorageOf(name, p.Dir, owner, lost)
		}
		if err != nil {
			slox.Warn(s.ctx, "plugin storage init failed", "plugin", name, "error", err)
		} else {
			stor = st
			// The user's change, and the plugin's own.
			st.OnSet(func(key string) {
				if key == "settings" {
					s.functions.SettingsChanged(name)
					s.appService.Emit("plugin:settings", map[string]string{"name": name})
				}
			})
			s.mu.Lock()
			s.storages[name] = st
			s.mu.Unlock()
		}
	} else {
		s.dropStorage(name) // of the one before it, which could
	}

	// The Wasm path lives in the enricher config, so a Wasm command-only
	// plugin still declares one.
	if p.Manifest.Extensions == nil || p.Manifest.Extensions.Enrichers == nil {
		return nil
	}
	deps := plugin.HostAPIDeps{
		K8s:              s.k8sAPI(name),
		LogStreamer:      s.appService.LogStreamer(),
		ExecManager:      s.appService.ExecManager(),
		TemplateRegistry: s.resourceSvc.TemplateRegistry(),
		Stores:           stores,
		Contexts:         s.contexts(),
		Invalidate: func(fn string, args json.RawMessage) error {
			return s.functions.Invalidate(name, fn, args)
		},
		Warn: func(text string) { s.WarnPlugin(name, text) },
		Mine: func() bool {
			_, err := owner.Check()
			if errors.Is(err, statefile.ErrOwned) {
				lost()
				return false
			}
			return true
		},
	}
	ctx, cancel := context.WithCancel(s.ctx)
	start := &pluginStart{cancel: cancel, done: make(chan startResult, 1)}
	s.starts[name] = start
	go func() {
		defer cancel()
		rt, err := caught.Do(ctx, "starting a plugin", func() (*plugin.WasmRuntime, error) { return newRuntime(ctx, p, perms, stor, deps) })
		start.done <- startResult{rt, err}
	}()
	return start
}

func newRuntime(ctx context.Context, p *plugin.LoadedPlugin, perms plugin.PermissionSet, stor *plugin.PluginStorage, deps plugin.HostAPIDeps) (*plugin.WasmRuntime, error) {
	wasm := p.Manifest.Extensions.Enrichers.Wasm
	wasmBytes, err := plugin.ReadFile(filepath.Join(p.Dir, wasm), plugin.MaxWasm)
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return nil, fmt.Errorf("cannot read its Wasm module %s (%w); build or reinstall the plugin, then reload it", wasm, err)
	}
	rt, err := plugin.NewWasmRuntime(ctx, wasmBytes, p.Manifest.Name, perms, stor, deps)
	if err != nil {
		if !errors.Is(err, plugin.ErrABI) {
			err = fmt.Errorf("its Wasm module failed to start: %w; the plugin's own log lines may say why. Update or rebuild the plugin, then reload it", err)
		}
		return nil, err
	}
	return rt, nil
}

// runtimeStarted takes over the runtime of a plugin that was starting. The
// caller holds lc.
func (s *PluginService) runtimeStarted(p *plugin.LoadedPlugin, res startResult) {
	name, ec := p.Manifest.Name, p.Manifest.Extensions.Enrichers
	delete(s.starts, name)
	if res.err != nil {
		s.failPlugin(name, res.err)
		return
	}
	rt := res.rt
	s.mu.RLock()
	perms := s.pluginPerms[name]
	s.mu.RUnlock()
	s.mu.Lock()
	s.runtimes[name] = rt
	s.mu.Unlock()
	rt.OnDegrade(func(reason string) { s.degraded(name, rt, reason) })

	s.functions.SetPlugin(name, rt, func() string {
		settings, _ := s.GetPluginSettings(name)
		return settings
	})
	for _, gvr := range s.enrichment.SetPlugin(name, rt, ec.Gvrs, perms) {
		s.registry.AddConflictWarning(name, fmt.Sprintf("enricher for %s refused: the plugin lacks get permission on it", gvr))
	}
}

// degraded has the plugin's entry say that rt broke, unless the plugin was
// reloaded before this came: it runs again then.
func (s *PluginService) degraded(name string, rt *plugin.WasmRuntime, reason string) {
	s.mu.RLock()
	current := s.runtimes[name] == rt
	if current {
		s.registry.SetStatus(name, plugin.StatusErrored, reason)
	}
	s.mu.RUnlock()
	if current {
		s.appService.Emit("plugin:error", map[string]string{"name": name, "error": reason})
	}
}

// failPlugin auto-disables a plugin whose Wasm module cannot run: it keeps
// its entry, errored with err as the one message the plugin page shows, and
// contributes nothing (no descriptors, columns, tabs or enrichers), so a
// plugin built for an older ABI never half-works. It stays that way until
// it is reloaded.
func (s *PluginService) failPlugin(name string, err error) {
	dir, _ := s.dir(name)
	slox.Error(s.ctx, "plugin failed to load", "plugin", name, "dir", dir, "error", err.Error())
	if tr := s.resourceSvc.TemplateRegistry(); tr != nil {
		tr.UnregisterPlugin(name)
	}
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
	p := s.offEntry(dir)
	var err error
	if p == nil {
		p, err = s.loadWithin(dir)
	}
	if err == nil {
		// Again, of the manifest that was loaded.
		if off := s.settle(p); off != nil {
			s.watch(p.Manifest.Name, dir)
			s.appService.Emit("plugins:loaded", len(s.registry.GetPlugins()))
			return nil, off
		}
	}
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
	return rt.RunCommand(contextID, commandID, true, s.saysBusy(pluginName, commandID))
}

// saysBusy tells the user of a command that did not run, which nobody waits for.
func (s *PluginService) saysBusy(pluginName, commandID string) func() {
	return func() {
		s.appService.Emit("plugin:error", map[string]string{"name": pluginName, "error": fmt.Sprintf("the plugin was busy, so the command %q did not run", plainLine(commandID, 100))})
	}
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
	// First, so that a reload that waits for a plugin lets go of lc.
	s.quit()
	s.lc.Lock()
	defer s.lc.Unlock()
	s.closed = true
	for _, q := range slices.Clone(s.questions) {
		s.close(q)
	}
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
	operationsEnded := s.operations.engine.Close()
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
	operationsEnded()
	// Again for what plugin_destroy wrote.
	for name, st := range storages {
		if err := st.Flush(); err != nil {
			slox.Warn(s.ctx, "plugin storage flush failed", "plugin", name, "error", err)
		}
	}
	for _, o := range s.owners {
		o.Release()
	}
	s.enrichment.Close()
	s.functions.Close()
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
	if slices.Contains(s.disabledPlugins(), name) {
		return fmt.Errorf("plugin %q is disabled; enable it instead", name)
	}
	s.appService.Emit("plugin:reloading", map[string]string{"name": name})

	dir, ok := s.dir(name)
	if !ok {
		return fmt.Errorf("plugin dir not found for %q", name)
	}

	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		s.forget(name)
		s.announce()
		return nil
	}
	reloaded := s.registry.Reloading(name)
	s.unlist(name)

	p, err := s.registerDir(dir)
	reloaded()
	if errors.Is(err, ErrAsks) {
		s.appService.Emit("plugin:asks", map[string]string{"name": name})
		return fmt.Errorf("plugin %q does not run: %w", name, err)
	}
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
	s.functions.RemovePlugin(name)
	if start := s.starts[name]; start != nil {
		// Whoever waits for it finds that it is no longer wanted.
		start.cancel()
		delete(s.starts, name)
	}
	if stop := s.waits[name]; stop != nil {
		stop()
		delete(s.waits, name)
	}

	s.mu.Lock()
	rt, hasRT := s.runtimes[name]
	delete(s.runtimes, name)
	delete(s.pluginPerms, name)
	st, hasST := s.storages[name]
	dir, hasDir := s.pluginDirs[name]
	s.mu.Unlock()

	if hasRT {
		ended := s.operations.engine.RemovePlugin(rt, errUnloaded)
		if err := rt.Close(); err != nil {
			slox.Warn(s.ctx, "plugin wasm close failed", "plugin", name, "error", err)
		}
		ended()
	}
	if hasST {
		if err := st.Flush(); err != nil {
			slox.Warn(s.ctx, "plugin storage flush failed", "plugin", name, "error", err)
		}
		if st.Gone() {
			s.dropStorage(name)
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
	if _, ok := s.dir(name); !ok {
		return fmt.Errorf("there is no plugin %q", name)
	}
	s.setDisabled(name, true)
	if err := s.unloadPlugin(name, true); err != nil {
		return err
	}
	s.registry.SetStatus(name, plugin.StatusDisabled, "")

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

	s.setDisabled(name, false)

	// The disabled entry, or what runs, if it was enabled already.
	s.unlist(name)

	if err := s.bringUp(dir); err != nil {
		return fmt.Errorf("loading plugin %q: %w", name, err)
	}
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
	// Whatever a name or a directory became: no more than a plugin's own two
	// folders are ever removed.
	data := plugin.DataDir(name)
	if filepath.Dir(dir) != filepath.Clean(s.pluginsDir) || filepath.Dir(data) != filepath.Dir(plugin.DataDir("name")) {
		return fmt.Errorf("plugin %q is not in the plugins folder: nothing was removed", name)
	}

	s.forget(name)
	delete(s.unadopted, dir)
	// Before the files, which may not go: another klados runs it still.
	if c, ok := s.consent(name); ok && c.Dir == filepath.Base(dir) {
		s.keep(func(all map[string]plugin.Consent) { delete(all, name) })
	}
	if err := plugin.Remove(dir); err != nil {
		return fmt.Errorf("removing plugin dir: %w", err)
	}
	if err := os.RemoveAll(data); err != nil {
		return fmt.Errorf("removing plugin data dir: %w", err)
	}

	if slices.Contains(s.disabledPlugins(), name) {
		s.setDisabled(name, false) // that was about the one that is gone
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

// SetPluginStorageKey sets a storage value for the named plugin. Like every
// change of what a plugin stored it waits while the plugin is reloaded, after
// which the storage is another one: that of the owner, if klados took over.
func (s *PluginService) SetPluginStorageKey(pluginName, key, value string) error {
	s.lc.Lock()
	defer s.lc.Unlock()
	st, ok := s.storage(pluginName)
	if !ok {
		return fmt.Errorf("no storage for plugin %q", pluginName)
	}
	return st.Set(key, value)
}

// DeletePluginStorageKey deletes a storage key for the named plugin.
func (s *PluginService) DeletePluginStorageKey(pluginName, key string) error {
	s.lc.Lock()
	defer s.lc.Unlock()
	st, ok := s.storage(pluginName)
	if !ok {
		return fmt.Errorf("no storage for plugin %q", pluginName)
	}
	return st.Delete(key)
}

func (s *PluginService) ListPlugins() []plugin.PluginInfo {
	if s.registry == nil {
		return nil
	}
	return s.registry.GetPlugins()
}

// DescribePlugins is ListPlugins with what each plugin may do, and what the user
// agreed to, for the plugins page.
func (s *PluginService) DescribePlugins() []plugin.PluginInfo {
	infos := s.ListPlugins()
	all := map[string]plugin.Consent{}
	if s.consents != nil {
		all = s.consents.All()
	}
	for i := range infos {
		info := &infos[i]
		info.Second = slices.Contains(info.ConflictWarnings, secondText)
		c, ok := all[info.Name]
		if ok = ok && c.Dir == filepath.Base(info.Dir); ok {
			info.Confirmed, info.Development = c.Confirmed, c.Development
		}
		if p := s.registry.GetLoadedPlugin(info.Name); p != nil {
			keys := plugin.PermissionKeys(p.Manifest.Permissions)
			if ok && slices.Contains(c.Permissions, plugin.KeyBackgroundWrites) && !slices.Contains(keys, plugin.KeyBackgroundWrites) {
				keys = append(keys, plugin.KeyBackgroundWrites)
			}
			info.Grants = plugin.Grants(p, keys, keys)
		}
	}
	return infos
}

// ActivePlugin is the manifest and the templates of an active plugin, for the
// panel manager.
func (s *PluginService) ActivePlugin(name string) (*types.ManifestV1Json, *ui.Set, bool) {
	if s.registry == nil {
		return nil, nil, false
	}
	return s.registry.Active(name)
}

// WarnPlugin shows text on the plugin's page until it is loaded anew.
func (s *PluginService) WarnPlugin(name, text string) {
	if s.registry != nil {
		s.registry.AddConflictWarning(name, text)
	}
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
	s.lc.Lock()
	defer s.lc.Unlock()
	st, ok := s.storage(name)
	if !ok {
		return fmt.Errorf("plugin %q keeps no settings: it lacks the permission for storage, or does not run", name)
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
					// A $ref reads no file.
					compiler.UseLoader(jsonschema.SchemeURLLoader{})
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

	return st.Set("settings", settingsJSON)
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
