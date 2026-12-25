package services

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"github.com/sasha-s/go-deadlock"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"sync"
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
	ctx                  context.Context
	emit                 func(string, any)
	on                   func(string, func([]byte)) func()
	noPortForwarding     bool
	askedForwards        bool
	imports              string // the name of importsDir, "" for the usual one
	forcedReadOnly       bool
	// servedBy has, for a servedBy, whether the cluster's own API server serves
	// it (keepsDryRuns).
	servedBy sync.Map
	// forForwards has the ids of the contexts that Startup connects for their
	// port-forwards alone, until a user opens, connects or disconnects them.
	forForwards sync.Map
	// parkMu serialises the changes of parked context state (parked.go).
	parkMu deadlock.Mutex
	// merged are the parked entries merged or discarded by themselves in this
	// run, for the issues panel.
	merged   []MergeSummary
	mergedMu deadlock.Mutex
	// tlsMu has the settings of TLS verification read and followed one at a time
	// (FollowTLSVerify).
	tlsMu deadlock.Mutex
	// unfollow ends followState.
	unfollow func()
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

// ForwardOnlyWhenAsked is portforward.Manager.OnlyWhenAsked, and must be called
// before Startup too.
func (a *AppService) ForwardOnlyWhenAsked() { a.askedForwards = true }

// ImportInto has kubeconfigs imported into another folder of klados: of those in it
// an import replaces the older copies, and a removal deletes the file.
func (a *AppService) ImportInto(folder string) { a.imports = folder }

// Imported says whether a kubeconfig is one that was imported into that folder.
func (a *AppService) Imported(path string) bool { return filepath.Dir(path) == a.importsDir() }

func (a *AppService) importsDir() string {
	return filepath.Join(xdg.ConfigHome, "klados", cmp.Or(a.imports, "kubeconfigs"))
}

// ForceReadOnly makes every cluster read-only for the whole run, whatever the
// settings say, in the two places every write passes: ReadOnly, so each is
// refused with its ReadOnlyError, and the gate of every connection
// (cluster.Manager.RefuseWrites), for code that never asks. It must be called
// before Startup.
func (a *AppService) ForceReadOnly() {
	a.forcedReadOnly = true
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
	if a.forcedReadOnly {
		a.clusterMgr.RefuseWrites()
	}
	a.logStreamer = logs.NewStreamer(a.clusterMgr, a.ctx)
	a.execManager = exec.NewManager(a.clusterMgr, a.ctx)
	a.execManager.SetGuard(a.execGuard)
	if !a.noPortForwarding {
		a.portForwardManager = portforward.NewManager(a.clusterMgr, a.config, a.Emit, a.ctx)
		if a.askedForwards {
			a.portForwardManager.OnlyWhenAsked()
		}
		a.clusterMgr.OnConnect(a.portForwardManager.ConnectContext)
		a.clusterMgr.OnDisconnect(a.portForwardManager.DisconnectContext)
		a.clusterMgr.OnRecovery(a.portForwardManager.KickContext)
	}
	a.volumeBrowserManager = volumebrowser.NewManager(a.ctx, a.clusterMgr, uuid.NewString(), filepath.Join(xdg.StateHome, "klados", "volume-browsers"))

	// The config's lock is held while the event is emitted.
	a.On("config:updated", func([]byte) { go a.clusterMgr.RefreshNames() })

	extraPaths := func() []string {
		var p []string
		a.config.Read(func(c *config.Config) { p = append(p, c.KubeconfigPaths...) })
		return p
	}
	a.wireContextState(extraPaths())
	a.beginAsConfigured()

	if err := a.clusterMgr.WatchKubeconfigs(a.ctx, a.importsDir(), extraPaths, a.reconnectChangedContexts); err != nil {
		slox.Warn(a.ctx, "kubeconfig file watching unavailable", "error", err)
	}

	if a.config.Owner() != nil {
		following, cancel := context.WithCancel(a.ctx)
		var done sync.WaitGroup
		done.Go(func() { a.followState(following) })
		a.unfollow = func() { cancel(); done.Wait() }
	}

	var opens string
	a.session.Read(func(s *session.Session) {
		if slices.Contains(s.ConnectedClusters, s.LastActiveContext) {
			opens = s.LastActiveContext
		}
	})
	a.connectClusters(opens)

	return nil
}

// connectClusters connects the context that klados opens, if any, and those that
// have a port-forward to run, when it starts and when it takes over from another
// klados, which had their ports until then.
func (a *AppService) connectClusters(opens string) {
	forwards := a.forwardContexts(opens)
	for _, id := range forwards {
		a.forForwards.Store(id, true)
	}
	if len(forwards) > 0 {
		a.Emit("app:forwards", forwards)
	}
	go a.connectAtStart(opens, forwards, func(d time.Duration) bool {
		select {
		case <-a.ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	})
}

// forwardContexts lists the contexts that are not connected, but for the one klados
// opens, with a saved port-forward that was left running, whatever the startup
// behavior: that says what is on screen. A context that is not listed now is left
// out, and a second klados has no such forwards.
func (a *AppService) forwardContexts(opens string) []string {
	if a.noPortForwarding || a.askedForwards || a.Second() {
		return nil
	}
	var ids []string
	contexts := a.clusterMgr.ListContexts()
	a.config.Read(func(c *config.Config) {
		for _, kc := range contexts {
			id := string(kc.ID)
			if id != opens && kc.Status == cluster.StatusDisconnected && slices.ContainsFunc(c.PortForwards[id], func(f config.SavedPortForward) bool { return f.Enabled }) {
				ids = append(ids, id)
			}
		}
	})
	return ids
}

// beginAsConfigured has klados begin as the settings say, if that is not where
// the last run ended. The native client keeps its own settings in its session.
func (a *AppService) beginAsConfigured() {
	var behavior, chosen string
	a.config.Read(func(c *config.Config) { behavior, chosen = c.StartupBehavior, c.StartupCluster })
	a.session.Update(func(s *session.Session) {
		_ = json.Unmarshal(s.Settings[""]["startupBehavior"], &behavior)
		_ = json.Unmarshal(s.Settings[""]["startupCluster"], &chosen)
		switch behavior {
		case "chooser":
			s.LastActiveContext = ""
		case "specific":
			s.LastActiveContext = chosen
			if chosen != "" {
				s.ConnectedClusters = appendUnique(s.ConnectedClusters, chosen)
			}
		}
	})
}

// connectAtStart connects the context that klados opens, if any, and then those of
// forwardContexts, by their ids, which a kubeconfig reload between two attempts
// never makes mean another context. In this order their forwards get a local port
// that several want. None waits for another: Connect does not wait for its
// cluster, and one that fails is tried again on its own. wait sleeps between
// attempts and says whether to go on.
func (a *AppService) connectAtStart(opens string, forwards []string, wait func(time.Duration) bool) {
	done := func(id string, attempt int) bool {
		if _, still := a.forForwards.Load(id); id != opens && !still {
			return true // the user has decided about it
		}
		if err := a.clusterMgr.Connect(a.ctx, id); err != nil {
			slox.Warn(a.ctx, "startup connect failed", "context", id, "attempt", attempt, "error", err)
			return false
		}
		if id == opens {
			a.openAtStart(id)
		}
		return true
	}
	var retries sync.WaitGroup
	for _, id := range append([]string{opens}, forwards...) {
		if id == "" || done(id, 1) {
			continue
		}
		retries.Go(func() {
			backoff := 2 * time.Second
			for attempt := 2; attempt <= 5 && wait(backoff) && !done(id, attempt); attempt++ {
				backoff *= 2
			}
		})
	}
	retries.Wait()
}

func (a *AppService) openAtStart(id string) {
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
	if a.unfollow != nil {
		a.unfollow()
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

func (a *AppService) SaveUIState(sidebarCollapsed bool, terminalFontSize int, sidebarWidth int) {
	a.session.Update(func(s *session.Session) {
		s.SidebarCollapsed = sidebarCollapsed
		s.TerminalFontSize = terminalFontSize
		s.SidebarWidth = sidebarWidth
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
	// CheckHealth has no error to return: a cluster that takes no calls would
	// read as one with every component degraded. While that is not known yet
	// the caller does not wait either: cluster:<id>:health follows.
	if err := conn.Usable(); err != nil {
		return cluster.ClusterHealth{}, err
	}
	return cluster.CheckHealth(ctx, conn), nil
}

const kubeconfigChanged = "The kubeconfig of its cluster changed."

// endForwards is for before klados connects a context anew (portforward.Manager.EndContext).
func (a *AppService) endForwards(id, why string) {
	if a.portForwardManager != nil {
		a.portForwardManager.EndContext(id, why+" Start it again when you need it.")
	}
}

// reconnectChangedContexts refreshes live connections whose kubeconfig entry
// changed on disk (cert rotation, server change), or whose TLS verification did. Disconnect and Connect
// signal the realtime Sources, which relist on the new connection.
func (a *AppService) reconnectChangedContexts(names []string) {
	for _, name := range names {
		conn, err := a.clusterMgr.GetConnection(name)
		if err != nil {
			continue // not connected — nothing to refresh
		}
		activated := a.clusterMgr.IsActivated(name)
		was, now := conn.Unverified != "", a.clusterMgr.Unverified(name) != ""
		slox.Info(a.ctx, "reconnecting with what is configured now", "context", name)
		state := map[bool]string{true: "off", false: "on"}[now]
		if was != now {
			a.endForwards(name, fmt.Sprintf("TLS verification was turned %s for its cluster.", state))
		} else {
			a.endForwards(name, kubeconfigChanged)
		}
		if err := a.clusterMgr.Disconnect(name); err != nil {
			slox.Warn(a.ctx, "reconnect: disconnect failed", "context", name, "error", err)
			continue
		}
		// A shell has a connection of its own, which outlives new credentials.
		if was != now {
			a.execManager.EndContext(name, fmt.Sprintf("shell closed: TLS verification was turned %s for cluster %q", state, a.clusterMgr.DisplayName(name)))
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
