package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/exec"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/volumebrowser"

	"github.com/google/uuid"
)

type AppService struct {
	clusterMgr           *cluster.Manager
	logStreamer          *logs.Streamer
	execManager          *exec.Manager
	portForwardManager   *portforward.Manager
	volumeBrowserManager *volumebrowser.Manager
	session              *session.Session
	config               *config.Config
	pluginSvc            *PluginService
	volumeBrowserSvc     *VolumeBrowserService
	pluginsDir           string
	ctx                  context.Context
	emit                 func(string, any)
	on                   func(string, func([]byte)) func()
	noPortForwarding     bool
	// held is the set of context names whose state is still keyed by name
	// (refreshHeld).
	held atomic.Pointer[map[string]bool]
	// heldFor is, per held name, the context its state is in effect for
	// (placeHeld), decided after every load.
	heldFor atomic.Pointer[map[string]cluster.ContextID]
	// heldPin is, per held name, the loaded context it is pinned to
	// (placeHeld), placed there or not: its read-only flag guards it.
	heldPin atomic.Pointer[map[string]cluster.ContextID]
	// clusterSvc, when set, disconnects a context whose guard a kubeconfig
	// reload lowered (settleContextState).
	clusterSvc *ClusterService
	// afterRelease, when set (tests), runs inside ChangeHeldState between
	// the release of held state and the refresh of the held set.
	afterRelease func()
}

func NewAppService(cfg *config.Config, sess *session.Session, ctx context.Context, emit func(string, any), on func(string, func([]byte)) func()) *AppService {
	return &AppService{
		config:  cfg,
		session: sess,
		ctx:     ctx,
		emit:    emit,
		on:      on,
	}
}

// DisablePortForwarding must be called before Startup: no port-forward
// manager is created, so saved forwards never start on cluster connect.
func (a *AppService) DisablePortForwarding() {
	a.noPortForwarding = true
}

// Emit publishes an event on the hub this service graph is wired to.
func (a *AppService) Emit(name string, data any) {
	if a.emit != nil {
		a.emit(name, data)
	}
}

// On registers an in-process event handler; the callback receives the
// JSON-encoded payload. Returns an unsubscribe func.
func (a *AppService) On(name string, cb func(payloadJSON []byte)) func() {
	if a.on == nil {
		return func() {}
	}
	return a.on(name, cb)
}

func (a *AppService) Startup(ctx context.Context) error {
	a.ctx = slox.Into(ctx, slog.Default())

	a.clusterMgr = cluster.NewManager(a.Emit, a.config, a.ctx)
	a.logStreamer = logs.NewStreamer(a.clusterMgr, a.ctx)
	a.execManager = exec.NewManager(a.clusterMgr, a.ctx)
	a.execManager.SetGuard(a.execGuard)
	if !a.noPortForwarding {
		a.portForwardManager = portforward.NewManager(a.clusterMgr, a.config, a.Emit, a.ctx)
		a.clusterMgr.OnConnect(a.portForwardManager.ConnectContext)
		a.clusterMgr.OnDisconnect(a.portForwardManager.DisconnectContext)
		a.clusterMgr.OnRecovery(a.portForwardManager.KickContext)
	}
	a.volumeBrowserManager = volumebrowser.NewManager(a.ctx, a.clusterMgr, uuid.NewString())

	extraPaths := func() []string {
		var p []string
		a.config.Read(func(c *config.Config) { p = append(p, c.KubeconfigPaths...) })
		return p
	}
	a.wireContextState(extraPaths())

	importsDir := filepath.Join(xdg.ConfigHome, "klados", "kubeconfigs")
	if err := a.clusterMgr.WatchKubeconfigs(a.ctx, importsDir, extraPaths, a.reconnectChangedContexts); err != nil {
		slox.Warn(a.ctx, "kubeconfig file watching unavailable", "error", err)
	}

	var last string
	var known bool
	a.session.Read(func(s *session.Session) {
		last = s.LastActiveContext
		known = slices.Contains(s.ConnectedClusters, last)
	})
	if last != "" && known {
		go a.reconnectLast(last, func(d time.Duration) bool {
			select {
			case <-a.ctx.Done():
				return false
			case <-time.After(d):
				return true
			}
		})
	}

	return nil
}

// reconnectLast connects the context that was active when klados last ran,
// by its stored key: an id, which a kubeconfig reload between two attempts
// never makes mean another context, or a held name, which means the first
// context of the name, as before ids. wait sleeps between attempts and says
// whether to go on.
func (a *AppService) reconnectLast(key string, wait func(time.Duration) bool) {
	backoff := 2 * time.Second
	var id string
	for attempt := 1; ; attempt++ {
		id = key
		if cid, ok := a.clusterMgr.ContextOfStateKey(key); ok {
			id = string(cid)
		}
		err := a.clusterMgr.Connect(a.ctx, id)
		if err == nil {
			break
		}
		slox.Warn(a.ctx, "startup reconnect failed", "context", key, "attempt", attempt, "error", err)
		if attempt >= 5 || !wait(backoff) {
			return
		}
		backoff *= 2
	}
	if err := a.clusterMgr.Activate(a.ctx, id); err != nil {
		slox.Warn(a.ctx, "failed to activate cluster on startup", "id", id, "error", err)
	}
	if a.volumeBrowserSvc != nil {
		a.volumeBrowserSvc.OnClusterConnected(id)
	}
}

func (a *AppService) Shutdown() error {
	if a.session != nil {
		_ = a.session.Close()
	}

	if a.clusterMgr != nil {
		if err := a.clusterMgr.DisconnectAll(); err != nil {
			slox.Error(a.ctx, "error disconnecting clusters", "error", err)
		}
	}

	return nil
}

func (a *AppService) ClusterManager() *cluster.Manager {
	return a.clusterMgr
}

func (a *AppService) Config() *config.Config {
	return a.config
}

func (a *AppService) LogStreamer() *logs.Streamer {
	return a.logStreamer
}

func (a *AppService) ExecManager() *exec.Manager {
	return a.execManager
}

func (a *AppService) PortForwardManager() *portforward.Manager {
	return a.portForwardManager
}

func (a *AppService) VolumeBrowserManager() *volumebrowser.Manager {
	return a.volumeBrowserManager
}

// RegisterPluginsDir records where plugin JS bundles live; the HTTP server
// serves them from /plugins/.
func (a *AppService) RegisterPluginsDir(dir string) {
	a.pluginsDir = dir
}

func (a *AppService) PluginsDir() string {
	return a.pluginsDir
}

func (a *AppService) Ctx() context.Context {
	return a.ctx
}

func (a *AppService) SetPluginService(svc *PluginService) {
	a.pluginSvc = svc
}

func (a *AppService) SetVolumeBrowserService(svc *VolumeBrowserService) {
	a.volumeBrowserSvc = svc
}

func (a *AppService) PluginService() *PluginService {
	return a.pluginSvc
}

func (a *AppService) GetSession() (*session.Snapshot, error) {
	snap, err := a.session.Snapshot()
	if err != nil {
		return nil, err
	}
	return snap, nil
}

func (a *AppService) SaveUIState(openTabs []session.TabState, activeTab int, sidebarCollapsed bool, terminalFontSize int, sidebarWidth int) {
	a.inState(func() {
		for i := range openTabs {
			if ref := openTabs[i].ClusterContext; ref != "" {
				openTabs[i].ClusterContext = a.stateKey(ref)
			}
		}
		a.session.Update(func(s *session.Session) {
			s.OpenTabs = openTabs
			s.ActiveTab = activeTab
			s.SidebarCollapsed = sidebarCollapsed
			s.TerminalFontSize = terminalFontSize
			s.SidebarWidth = sidebarWidth
		})
	})
}

func (a *AppService) LogFrontend(level, message, attrsJSON string) {
	args := []any{"source", "frontend"}
	if attrsJSON != "" {
		var attrs map[string]any
		if err := json.Unmarshal([]byte(attrsJSON), &attrs); err == nil {
			// Sorted, so a line's keys come in the same order every time.
			for _, k := range slices.Sorted(maps.Keys(attrs)) {
				args = append(args, k, attrs[k])
			}
		}
	}
	switch level {
	case "debug":
		slox.Debug(a.ctx, message, args...)
	case "warn":
		slox.Warn(a.ctx, message, args...)
	case "error":
		slox.Error(a.ctx, message, args...)
	default:
		slox.Info(a.ctx, message, args...)
	}
}

func (a *AppService) SetReadOnly(ctx context.Context, enabled bool) error {
	return a.config.Update(func(c *config.Config) {
		c.ReadOnly = enabled
	})
}

func (a *AppService) SetLastActiveContext(name string) error {
	if a.session == nil {
		return nil
	}
	if name == "" {
		a.session.Update(func(s *session.Session) { s.LastActiveContext = "" })
		return nil
	}
	return a.writeState(name, func(key string) error {
		a.session.Update(func(s *session.Session) { s.LastActiveContext = key })
		return nil
	})
}

func (a *AppService) GetClusterHealth(ctx context.Context, connCtx string) (cluster.ClusterHealth, error) {
	conn, err := a.clusterMgr.GetConnection(connCtx)
	if err != nil {
		return cluster.ClusterHealth{}, fmt.Errorf("not connected to %q", a.clusterMgr.DisplayName(connCtx))
	}
	return cluster.CheckHealth(ctx, conn), nil
}

// reconnectChangedContexts refreshes live connections whose kubeconfig entry
// changed on disk (cert rotation, server change). Disconnect and Connect
// signal the realtime Sources, which relist on the new connection.
func (a *AppService) reconnectChangedContexts(names []string) {
	for _, name := range names {
		if _, err := a.clusterMgr.GetConnection(name); err != nil {
			continue // not connected — nothing to refresh
		}
		activated := a.clusterMgr.IsActivated(name)
		slox.Info(a.ctx, "kubeconfig changed on disk, reconnecting", "context", name)
		if err := a.clusterMgr.Disconnect(name); err != nil {
			slox.Warn(a.ctx, "reconnect: disconnect failed", "context", name, "error", err)
			continue
		}
		if err := a.clusterMgr.Connect(a.ctx, name); err != nil {
			slox.Warn(a.ctx, "reconnect: connect failed", "context", name, "error", err)
			continue
		}
		if activated {
			if err := a.clusterMgr.Activate(a.ctx, name); err != nil {
				slox.Warn(a.ctx, "reconnect: activate failed", "context", name, "error", err)
			}
		}
	}
}
