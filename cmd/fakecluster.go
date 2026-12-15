package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// FakeContext is the only context klados sees with --fake-cluster.
const FakeContext = "FAKE-synthetic-cluster"

// fakeClusterSpec is --fake-cluster. It is a flag only, never read from
// config or the environment, and needs an explicit size, so it cannot be on
// by accident.
var fakeClusterSpec string

// fakeClusterState is --fake-cluster-state: a directory that keeps config
// and state across runs, so tests can restart with the same settings.
var fakeClusterState string

const fakeClusterUsage = `serve a synthetic cluster instead of your kubeconfigs, e.g. "pods=100000,churn=1000" ` +
	`(keys: pods, deployments, configmaps, events, nodes, namespaces, churn per second, history; ` +
	`secrets (Opaque and TLS) and helm_secrets (Helm release Secrets) with helm_payload_kb (size of a release value, default 70); ` +
	`partial=false answers metadata requests with full objects; fail_full=<resource> fails its full lists and watches; ` +
	`twin_kubeconfig=true also lists work.yaml, which defines the same context again and ` + synthetic.TwinContext + `, both on a second fake API server with one pod more; ` +
	`hold_full=<resource> holds its full lists and watches until POST /klados-fake/release-full; ` +
	`ttfb_ms delays the first byte of requests that need a fresh read, bytes_per_s throttles every response, link_bytes_per_s is one link all responses share). ` +
	`Config and state go to a temporary directory and no real cluster is reachable`

const fakeClusterStateUsage = `with --fake-cluster: keep config, state, data and cache in this directory ` +
	`instead of a temporary one`

// startFakeCluster runs a synthetic API server on loopback and points this
// process at it alone: KUBECONFIG names only its context, and config and
// session state move to a fresh temporary directory, so the user's
// kubeconfigs, extra kubeconfig paths and settings are never read or
// written. With --fake-cluster-state that directory is used and kept
// instead. It must run before config.Load.
func startFakeCluster(ctx context.Context) (stop func(), err error) {
	spec, err := synthetic.ParseSpec(fakeClusterSpec)
	if err != nil {
		return nil, err
	}
	dir, cleanup := fakeClusterState, func() {}
	if dir == "" {
		if dir, err = os.MkdirTemp("", "klados-fake-cluster-"); err != nil {
			return nil, err
		}
		cleanup = func() { _ = os.RemoveAll(dir) }
	} else if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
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

	api, stopAPI, err := serveFakeAPI(ctx, spec)
	if err != nil {
		cleanup()
		return nil, err
	}
	stops := []func(){stopAPI}
	stop = func() {
		for _, s := range stops {
			s()
		}
		cleanup()
	}

	kubeconfig := filepath.Join(dir, "kubeconfig")
	if err := synthetic.WriteKubeconfig(kubeconfig, FakeContext, api); err != nil {
		stop()
		return nil, err
	}
	twinAPI := ""
	if spec.TwinKubeconfig {
		// The twin's contexts are a cluster of their own, one pod more, so a
		// view served from the wrong twin shows.
		var stopTwin func()
		twinAPI, stopTwin, err = serveFakeAPI(ctx, spec.Twin())
		if err != nil {
			stop()
			return nil, err
		}
		stops = append(stops, stopTwin)
		twin := filepath.Join(dir, "work.yaml")
		if err := synthetic.WriteTwinKubeconfig(twin, FakeContext, twinAPI); err != nil {
			stop()
			return nil, err
		}
		kubeconfig += string(os.PathListSeparator) + twin
	}
	if err := os.Setenv("KUBECONFIG", kubeconfig); err != nil {
		stop()
		return nil, err
	}
	slox.Warn(ctx, "FAKE CLUSTER: serving synthetic objects; your kubeconfigs and settings are not used",
		"context", FakeContext, "objects", spec.String(), "api", api, "twin_api", twinAPI, "dir", dir)
	return stop, nil
}

// serveFakeAPI serves a synthetic cluster of spec on loopback until stop.
func serveFakeAPI(ctx context.Context, spec synthetic.Config) (url string, stop func(), err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	c := synthetic.New(spec)
	srv := &http.Server{Handler: fakeClusterHandler(c), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slox.Error(ctx, "fake cluster API server failed", "error", err)
		}
	}()
	churnCtx, cancelChurn := context.WithCancel(ctx)
	c.Start(churnCtx)
	return "http://" + ln.Addr().String(), func() {
		cancelChurn()
		_ = srv.Close()
	}, nil
}

// fakeClusterHandler is the fake API server plus POST
// /klados-fake/{update,delete,delete-unseen,create}?gvr=&index=, which change the
// synthetic objects at the source for tests, POST /klados-fake/release-full,
// which ends hold_full, and GET /klados-fake/stats, what the server served by
// request kind (synthetic.RequestStats).
func fakeClusterHandler(c *synthetic.Cluster) http.Handler {
	ops := map[string]func(string, int) error{"update": c.Update, "delete": c.Delete, "delete-unseen": c.DeleteUnseen, "create": c.Create}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /klados-fake/stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(c.Stats())
	})
	mux.HandleFunc("POST /klados-fake/release-full", func(w http.ResponseWriter, _ *http.Request) {
		c.ReleaseFull()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /klados-fake/{op}", func(w http.ResponseWriter, r *http.Request) {
		op, ok := ops[r.PathValue("op")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		index, err := strconv.Atoi(r.URL.Query().Get("index"))
		if err == nil {
			err = op(r.URL.Query().Get("gvr"), index)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("/", c.Handler())
	return mux
}
