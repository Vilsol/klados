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
//     changes. A change made here lasts until exit, but for the columns, the
//     saved filters, the favourites, the colours and the text size, which are in
//     the session, and one made in the desktop app shows after a restart.
//   - session.json is not used; the state of this client is in
//     session-native.json (session.LoadNative). So the clusters it connects
//     to by itself at start are those it was left with, not the desktop app's.
//   - Port-forwards: none is made (they start by themselves on connect, and
//     would fight for the local ports).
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
//     provider, which keeps a rotated token in the file as kubectl does.
package boot

import (
	"context"
	"fmt"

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
	ctx, cancel := context.WithCancel(ctx)
	hub := server.NewHub(ctx)
	deps, err := server.Bootstrap(ctx, hub, cfg, sess, server.Capabilities{
		Mode:           "desktop",
		PortForwarding: false,
		ReadOnly:       !opt.AllowWrites,
		NoPlugins:      !opt.Plugins,
		NoOrphanScan:   true,
	})
	if err != nil {
		cancel()
		return nil, err
	}
	return &Services{Deps: deps, Hub: hub, Settings: cfg, Session: sess, AllowsWrites: opt.AllowWrites, LoadsPlugins: opt.Plugins, cancel: cancel}, nil
}

// Close stops the services in reverse start order, which disconnects every
// cluster and saves the session, then what still runs on their context. The
// caller must have stopped using them.
func (s *Services) Close() {
	s.Shutdown()
	s.cancel()
}
