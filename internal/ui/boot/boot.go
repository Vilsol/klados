// Package boot starts klados' services in this process for the native client:
// the same services as the desktop app, without its HTTP server.
//
// The desktop app may be running on the same machine with the same settings.
// What the two would share, and why this one does no harm there:
//
//   - The clusters. Every cluster is read-only here, whatever the settings
//     say, unless the client was started to change them (Options.AllowWrites).
//     server.Capabilities.ReadOnly is the one switch: AppService refuses each
//     write by name, and the gate of every connection refuses whatever is not a
//     read, so nothing that forgets to ask gets through either; that holds for
//     what plugins do, too. With AllowWrites a cluster that config.json has as read-only stays so, as the
//     file was at the start.
//   - config.json is read once and never written (config.LoadDetached): each
//     process saves the whole file, so the older one would undo the other's
//     changes. What is changed here is in the session, as an overlay over
//     config.json value by value (Services.Layers, config.Overlay): a value that
//     nobody changed here is that of config.json, as the file was at the start,
//     and what protects can only be made stricter. What the user decided here of
//     settings that config.json keeps under a context name is in the session too,
//     and done again at each start (session.ParkedChoice). Once this client is the one
//     that owns config.json, writing Layers' values into it and taking them out of
//     the session is all it takes to end that.
//   - session.json is not used; the state of this client is in
//     session-native.json (session.LoadNative). So the clusters it connects
//     to by itself at start are those it was left with, not the desktop app's.
//   - Port-forwards: those of config.json are shown and never started, as they
//     would fight for the local ports. This client has its own, in its session,
//     which run only from when the user starts them until the cluster is
//     disconnected (portforward.Manager.OnlyWhenAsked). None without AllowWrites:
//     a tunnel changes no object, but the gate of the connections lets nothing out
//     then that is not a read.
//   - Plugins: none is loaded without Options.Plugins. With it both run those in
//     the one folder, by a rule that holds for every klados, also for two servers
//     (plugin.Owner): the first that loads a plugin owns it until it ends, by a
//     lock that ends with the process. Another one runs it, too, but there it
//     reads what the owner stored, stores nothing, has its data directory
//     read-only, and changes no cluster by itself; its page says so, and it takes
//     over within seconds of the owner's end. What a user says of a plugin
//     (consent, enabled or not) is in plugins.json, which is read each time and
//     changed under a lock, and every klados follows it and the folder: a plugin
//     that one installs, upgrades, disables or uninstalls changes in the other
//     one at once. A start prunes of the compilation cache only what nobody used
//     for a day. A klados from before this rule knows none of it: beside one
//     that has plugins with storage open, the last to save wins. That is why
//     Plugins is off by default. Once no such version is around, turn the
//     flag --plugins of internal/native/main.go to true (or drop it), and
//     Capabilities.NoPlugins with it.
//   - Volume browser pods: each klados holds a lock on a file in
//     $XDG_STATE_HOME/klados/volume-browsers while it lives, so neither takes
//     the pods of the other for leftovers (internal/volumebrowser). The window
//     looks for leftovers by itself, if it may change clusters
//     (Backend.Leftovers), so that no answer comes before there is a window.
//   - The schema cache ($XDG_CACHE_HOME/klados/schemas) is shared: a file has
//     the same content whoever writes it, and one cut short is fetched again.
//   - The kubeconfigs are only read, but for client-go's own legacy OIDC
//     provider, which keeps a rotated token in the file as kubectl does. Those
//     that are added here are listed in the session, and what is imported is in a
//     folder of this client, so the desktop app's list and files stay as they are.
package boot

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/server"
	"github.com/Vilsol/klados/internal/session"
)

// Services is klados' service graph, running. The adapter of
// internal/ui/backend is the one that calls it.
type Services struct {
	server.Deps
	// Hub has the UI topics (Hub.On): kubeconfigs:updated, status:<id>:…, ….
	// A handler runs on the goroutine that emits, maybe under its lock
	// (config:updated is emitted under the config's), once per event: it must
	// not call a service, only pass the news on.
	Hub *server.Hub
	// Settings is config.json as it was at the start (detached).
	Settings *config.Config
	// Layers is what this client has over Settings, value by value.
	Layers *config.Layered
	// TheirForwards are the port-forwards of config.json, by context id. Those of
	// this client are in Settings instead, and in its session.
	TheirForwards map[string][]config.SavedPortForward
	// TheirPaths are the kubeconfigs that config.json lists.
	TheirPaths []string
	// Session is session-native.json.
	Session *session.Session
	// AllowsWrites is Options.AllowWrites.
	AllowsWrites bool
	// LoadsPlugins is Options.Plugins.
	LoadsPlugins bool

	cancel context.CancelFunc
}

// Options of Start.
type Options struct {
	// AllowWrites lets the user change clusters that are not read-only in
	// their settings.
	AllowWrites bool
	// Plugins loads them, beside a desktop app that may have them open, too.
	Plugins bool
}

// Start boots the services. Close stops them.
func Start(ctx context.Context, opt Options) (*Services, error) {
	cfg, err := config.LoadDetached()
	if err != nil {
		return nil, fmt.Errorf("loading config: %w", err)
	}
	sess, err := session.LoadNative()
	if err != nil {
		return nil, fmt.Errorf("loading session: %w", err)
	}
	beginWith(cfg, sess)
	var theirPaths []string
	sess.Read(func(s *session.Session) {
		_ = cfg.Update(func(c *config.Config) {
			theirPaths = c.KubeconfigPaths
			c.KubeconfigPaths = slices.Concat(theirPaths, s.KubeconfigPaths)
		})
	})
	ctx, cancel := context.WithCancel(ctx)
	hub := server.NewHub(ctx)
	deps, err := server.Bootstrap(ctx, hub, cfg, sess, server.Capabilities{
		Mode:           "desktop",
		PortForwarding: true,
		AskedForwards:  true,
		Imports:        "kubeconfigs-native",
		ReadOnly:       !opt.AllowWrites,
		NoPlugins:      !opt.Plugins,
		NoOrphanScan:   true,
	})
	if err != nil {
		cancel()
		return nil, err
	}
	// Now that what config.json has of a context is under its id.
	var own config.Overlay
	forwards := map[string][]config.SavedPortForward{}
	sess.Read(func(s *session.Session) {
		own = maps.Clone(s.Settings)
		for id, of := range s.PortForwards {
			forwards[id] = slices.Clone(of)
		}
	})
	layers, err := config.Layer(cfg, own)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("reading the settings: %w", err)
	}
	var theirs map[string][]config.SavedPortForward
	_ = cfg.Update(func(c *config.Config) { theirs, c.PortForwards = c.PortForwards, forwards })
	return &Services{Deps: deps, Hub: hub, Settings: cfg, Layers: layers, TheirForwards: theirs, TheirPaths: theirPaths, Session: sess, AllowsWrites: opt.AllowWrites, LoadsPlugins: opt.Plugins, cancel: cancel}, nil
}

// beginWith has the client begin as the settings say, if that is not where the last
// run ended.
func beginWith(cfg *config.Config, sess *session.Session) {
	sess.Update(func(s *session.Session) {
		set := func(path, value string) string {
			_ = json.Unmarshal(s.Settings[""][path], &value)
			return value
		}
		switch set("startupBehavior", cfg.StartupBehavior) {
		case "chooser":
			s.LastActiveContext = ""
		case "specific":
			s.LastActiveContext = set("startupCluster", cfg.StartupCluster)
			if !slices.Contains(s.ConnectedClusters, s.LastActiveContext) {
				s.ConnectedClusters = append(s.ConnectedClusters, s.LastActiveContext)
			}
		}
	})
}

// Close stops the services in reverse start order, which disconnects every
// cluster and saves the session, then what still runs on their context. The
// caller must have stopped using them.
func (s *Services) Close() {
	s.Shutdown()
	s.cancel()
}
