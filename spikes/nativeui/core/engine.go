// Package core is the toolkit-agnostic half of the native UI spikes: klados'
// realtime engine started in process against the built-in fake cluster, and
// the small models (table, object pane, selection, frame meter) each toolkit
// draws. Nothing here knows about a window.
package core

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/server"
	"github.com/Vilsol/klados/internal/session"
)

// FakeContext matches cmd.FakeContext.
const FakeContext = "FAKE-synthetic-cluster"

// Engine is klados' service graph (server.Bootstrap, as `klados serve`
// builds it) connected to a synthetic cluster, with the realtime engine
// reachable in process.
type Engine struct {
	Context string
	Views   realtime.Views
	Objects realtime.Objects
	// Cluster is the synthetic API server's state (the editor demo changes
	// objects at the source with it to provoke conflicts).
	Cluster *synthetic.Cluster
	ctx     context.Context
	deps    server.Deps
	cfg     *config.Config
	sess    *session.Session
	reg     *resource.Registry
	stop    []func()
}

// Start runs the fake cluster on loopback and boots klados against it. It
// repeats cmd/fakecluster.go's startFakeCluster (unexported, and package cmd
// links Wails): config, state and kubeconfig go to a fresh temporary
// directory, KUBECONFIG names only the fake context, so the user's
// kubeconfigs and settings are never read or written. It changes this
// process's environment and must run before anything reads XDG paths.
func Start(ctx context.Context, spec string) (*Engine, error) {
	return StartWith(ctx, spec, Options{})
}

// Options extend Start.
type Options struct {
	// Wrap, when set, wraps the fake cluster's HTTP handler (the terminal
	// spike adds exec and logs with podstreams.Wrap); home is a directory
	// in the engine's temporary tree.
	Wrap func(next http.Handler, home string) http.Handler
	// Kubeconfigs, when set, writes more kubeconfig files into dir (the
	// engine's temporary tree) and returns their paths; KUBECONFIG lists
	// them after the fake context's file. url is the fake cluster's API
	// server, so a second context can point at the same cluster.
	Kubeconfigs func(dir, url string) ([]string, error)
	// Dir, when set, is the engine's tree (config, state, kubeconfig)
	// instead of a fresh temporary directory, and is kept on Close, so a
	// second run sees the first run's config.json and session.json.
	Dir string
}

// StartWith is Start with Options.
func StartWith(ctx context.Context, spec string, opt Options) (*Engine, error) {
	cfgSpec, err := synthetic.ParseSpec(spec)
	if err != nil {
		return nil, err
	}
	dir := opt.Dir
	if dir == "" {
		if dir, err = os.MkdirTemp("", "klados-nativeui-"); err != nil {
			return nil, err
		}
	} else if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	e := &Engine{Context: FakeContext, ctx: ctx}
	if opt.Dir == "" {
		e.stop = append(e.stop, func() { _ = os.RemoveAll(dir) })
	}
	fail := func(err error) (*Engine, error) {
		e.Close()
		return nil, err
	}
	for key, sub := range map[string]string{
		"XDG_CONFIG_HOME": "config", "XDG_STATE_HOME": "state", "XDG_DATA_HOME": "data", "XDG_CACHE_HOME": "cache",
	} {
		if err := os.Setenv(key, filepath.Join(dir, sub)); err != nil {
			return fail(err)
		}
	}
	_ = os.Unsetenv("KUBERNETES_SERVICE_HOST")
	xdg.Reload()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fail(err)
	}
	c := synthetic.New(cfgSpec)
	e.Cluster = c
	handler := withOpenAPI(c.Handler())
	if opt.Wrap != nil {
		handler = opt.Wrap(handler, filepath.Join(dir, "home"))
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slox.Error(ctx, "fake cluster API server failed", "error", err)
		}
	}()
	churnCtx, cancelChurn := context.WithCancel(ctx)
	c.Start(churnCtx)
	e.stop = append(e.stop, func() { cancelChurn(); _ = srv.Close() })

	kubeconfig := filepath.Join(dir, "kubeconfig")
	if err := synthetic.WriteKubeconfig(kubeconfig, FakeContext, "http://"+ln.Addr().String()); err != nil {
		return fail(err)
	}
	paths := []string{kubeconfig}
	if opt.Kubeconfigs != nil {
		more, err := opt.Kubeconfigs(dir, "http://"+ln.Addr().String())
		if err != nil {
			return fail(err)
		}
		paths = append(paths, more...)
	}
	if err := os.Setenv("KUBECONFIG", strings.Join(paths, string(os.PathListSeparator))); err != nil {
		return fail(err)
	}

	cfg, err := config.Load()
	if err != nil {
		return fail(fmt.Errorf("loading config: %w", err))
	}
	sess, err := session.Load()
	if err != nil {
		return fail(fmt.Errorf("loading session: %w", err))
	}
	deps, err := server.Bootstrap(ctx, server.NewHub(ctx), cfg, sess, server.Capabilities{Mode: "server"})
	if err != nil {
		return fail(err)
	}
	e.deps, e.cfg, e.sess = deps, cfg, sess
	e.stop = append(e.stop, deps.Shutdown)
	// Contexts are addressed by id; the kubeconfig name is for display.
	for _, kc := range deps.Cluster.ListContexts() {
		if kc.Name == FakeContext {
			e.Context = string(kc.ID)
		}
	}
	if err := deps.Cluster.Connect(e.Context); err != nil {
		return fail(fmt.Errorf("connecting to the fake cluster: %w", err))
	}
	// Opening a cluster in the UI activates it, which starts discovery.
	if err := deps.Cluster.Activate(e.Context); err != nil {
		return fail(fmt.Errorf("activating the fake cluster: %w", err))
	}
	e.Views = deps.Realtime.Views
	e.Objects = deps.Realtime.Objects
	e.reg = deps.Resource.Registry()
	return e, nil
}

// Deps is klados' service graph, for calling services in process (the
// editor demo reads and saves objects and fetches schemas through it).
func (e *Engine) Deps() server.Deps { return e.deps }

// Config is klados' config.json (in the engine's temporary tree).
func (e *Engine) Config() *config.Config { return e.cfg }

// Session is klados' session.json (in the engine's temporary tree).
func (e *Engine) Session() *session.Session { return e.sess }

// Ctx is the engine's context.
func (e *Engine) Ctx() context.Context { return e.ctx }

// Close stops klados and the fake cluster, in reverse start order.
func (e *Engine) Close() {
	for i := len(e.stop) - 1; i >= 0; i-- {
		e.stop[i]()
	}
	e.stop = nil
}
