package cmd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// FakeContext is the only context klados sees with --fake-cluster.
const FakeContext = "FAKE-synthetic-cluster"

// fakeClusterSpec is --fake-cluster. It is a flag only, never read from
// config or the environment, and needs an explicit size, so it cannot be on
// by accident.
var fakeClusterSpec string

const fakeClusterUsage = `serve a synthetic cluster instead of your kubeconfigs, e.g. "pods=100000,churn=1000" ` +
	`(keys: pods, deployments, configmaps, events, nodes, namespaces, churn per second, history). ` +
	`Config and state go to a temporary directory and no real cluster is reachable`

// startFakeCluster runs a synthetic API server on loopback and points this
// process at it alone: KUBECONFIG names only its context, and config and
// session state move to a fresh temporary directory, so the user's
// kubeconfigs, extra kubeconfig paths and settings are never read or
// written. It must run before config.Load.
func startFakeCluster(ctx context.Context) (stop func(), err error) {
	spec, err := synthetic.ParseSpec(fakeClusterSpec)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "klados-fake-cluster-")
	if err != nil {
		return nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	for key, sub := range map[string]string{
		"XDG_CONFIG_HOME": "config", "XDG_STATE_HOME": "state", "XDG_DATA_HOME": "data", "XDG_CACHE_HOME": "cache",
	} {
		if err := os.Setenv(key, filepath.Join(dir, sub)); err != nil {
			cleanup()
			return nil, err
		}
	}
	_ = os.Unsetenv("KUBERNETES_SERVICE_HOST")
	xdg.Reload()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		cleanup()
		return nil, err
	}
	c := synthetic.New(spec)
	srv := &http.Server{Handler: c.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slox.Error(ctx, "fake cluster API server failed", "error", err)
		}
	}()
	churnCtx, cancelChurn := context.WithCancel(ctx)
	c.Start(churnCtx)
	stop = func() {
		cancelChurn()
		_ = srv.Close()
		cleanup()
	}

	kubeconfig := filepath.Join(dir, "kubeconfig")
	if err := synthetic.WriteKubeconfig(kubeconfig, FakeContext, "http://"+ln.Addr().String()); err != nil {
		stop()
		return nil, err
	}
	if err := os.Setenv("KUBECONFIG", kubeconfig); err != nil {
		stop()
		return nil, err
	}
	cfg, err := config.Load()
	if err == nil {
		err = cfg.SetNewListEngine(true)
	}
	if err != nil {
		stop()
		return nil, fmt.Errorf("fake cluster config: %w", err)
	}
	slox.Warn(ctx, "FAKE CLUSTER: serving synthetic objects; your kubeconfigs and settings are not used",
		"context", FakeContext, "objects", spec.String(), "api", "http://"+ln.Addr().String(), "tempdir", dir)
	return stop, nil
}
