// Package live wires templates to klados' real engine in process: the
// synthetic cluster plus a small in-memory server for custom resources,
// klados booted as `klados serve` boots it (server.Bootstrap), the
// cert-manager-ui plugin loaded by the real plugin loader with its Wasm
// guest, a detail tab fed by the realtime object watch, and actions run
// through the real plugin command path.
package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/server"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/spikes/pluginui/plugins"
)

// FakeContext matches cmd.FakeContext.
const FakeContext = "FAKE-synthetic-cluster"

// Certificates is the custom resource the CRD server serves.
var Certificates = CRDKind{Group: "cert-manager.io", Version: "v1", Resource: "certificates", Kind: "Certificate"}

// Engine is klados over the fake cluster, with the plugin loaded.
type Engine struct {
	Context string
	Views   realtime.Views
	Objects realtime.Objects
	CRD     *CRDServer
	Deps    server.Deps
	ctx     context.Context
	stop    []func()
}

// Options for Start.
type Options struct {
	// Synthetic cluster spec (klados --fake-cluster).
	Spec string
	// The cert-manager-ui guest (built by BuildGuest).
	Guest string
	// Objects stored in the CRD server before klados starts.
	Certificates []map[string]any
}

// srcDir is this package's directory.
func srcDir() string {
	return filepath.Join(plugins.Spike(), "live")
}

// BuildGuest compiles guest/ for wasip1 into out with the go on PATH.
func BuildGuest(out string) error {
	cmd := exec.Command("go", "build", "-p", "6", "-buildmode=c-shared", "-o", out, ".")
	cmd.Dir = filepath.Join(srcDir(), "guest")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "GOWORK=off")
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("building the guest: %v\n%s", err, b)
	}
	return nil
}

// installPlugin writes the cert-manager-ui plugin as the real loader reads
// it: its manifest without extensions.templates (manifest.v1.json refuses
// that key; the spike loads the template itself) and the guest.
func installPlugin(guest string) error {
	raw, err := os.ReadFile(filepath.Join(srcDir(), "..", "plugins", "cert-manager-ui", "manifest.json"))
	if err != nil {
		return err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	delete(m["extensions"].(map[string]any), "templates")
	dir := filepath.Join(xdg.DataHome, "klados", "plugins", "cert-manager-ui")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	out, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), out, 0o644); err != nil {
		return err
	}
	wasm, err := os.ReadFile(guest)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "plugin.wasm"), wasm, 0o644)
}

// Start runs the fake cluster on loopback and boots klados against it, as
// spikes/nativeui/core.Start does (config, state, data and the kubeconfig in
// a fresh temporary directory; KUBECONFIG names only the fake context), with
// the CRD server in front of the synthetic one and the plugin installed
// before the plugin service starts. It changes this process's environment.
func Start(ctx context.Context, opts Options) (*Engine, error) {
	cfgSpec, err := synthetic.ParseSpec(opts.Spec)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "klados-pluginui-")
	if err != nil {
		return nil, err
	}
	e := &Engine{Context: FakeContext, ctx: ctx}
	e.stop = append(e.stop, func() { _ = os.RemoveAll(dir) })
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
	if err := installPlugin(opts.Guest); err != nil {
		return fail(fmt.Errorf("installing the plugin: %w", err))
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fail(err)
	}
	c := synthetic.New(cfgSpec)
	e.CRD = NewCRDServer(c.Handler(), Certificates)
	for _, o := range opts.Certificates {
		if _, err := e.CRD.Put(Certificates.Resource, o); err != nil {
			return fail(err)
		}
	}
	srv := &http.Server{Handler: e.CRD, ReadHeaderTimeout: 10 * time.Second}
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
	if err := os.Setenv("KUBECONFIG", kubeconfig); err != nil {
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
	e.Deps = deps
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
	if err := deps.Cluster.Activate(e.Context); err != nil {
		return fail(fmt.Errorf("activating the fake cluster: %w", err))
	}
	e.Views = deps.Realtime.Views
	e.Objects = deps.Realtime.Objects
	return e, nil
}

// SetReadOnly turns the global read-only setting on or off.
func (e *Engine) SetReadOnly(on bool) error {
	return e.Deps.App.Config().Update(func(c *config.Config) { c.ReadOnly = on })
}

// ReadOnly is the setting as the plugin service resolves it for the cluster.
func (e *Engine) ReadOnly() bool {
	return e.Deps.App.Config().ResolveForCluster(e.Context).ReadOnly
}

// Close stops klados and the fake cluster, in reverse start order.
func (e *Engine) Close() {
	for i := len(e.stop) - 1; i >= 0; i-- {
		e.stop[i]()
	}
	e.stop = nil
}
