// Package fakecluster is --fake-cluster: it points this process at a synthetic
// API server alone, for the web build, the desktop app and the native client.
package fakecluster

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"
	certutil "k8s.io/client-go/util/cert"

	"github.com/Vilsol/klados/internal/fakecluster/kubelet"
	"github.com/Vilsol/klados/internal/fakecluster/objects"
	"github.com/Vilsol/klados/internal/fakecluster/podexec"
	"github.com/Vilsol/klados/internal/fakecluster/podforward"
	"github.com/Vilsol/klados/internal/fakecluster/podlogs"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// Context is the only context klados sees with --fake-cluster.
const Context = "FAKE-synthetic-cluster"

// Brief is the help of --fake-cluster where it is not the point of the command.
const Brief = `a synthetic cluster instead of your kubeconfigs, e.g. "pods=1000,churn=10"; klados serve --help has the keys`

// Usage is the help of --fake-cluster, which sets Start's spec.
const Usage = `serve a synthetic cluster instead of your kubeconfigs, e.g. "pods=100000,churn=1000" ` +
	`(keys: pods, deployments, configmaps, events, nodes, namespaces, churn per second, history; ` +
	`secrets (Opaque and TLS) and helm_secrets (Helm release Secrets) with helm_payload_kb (size of a release value, default 70); ` +
	`partial=false answers metadata requests with full objects; fail_full=<resource> fails its full lists and watches; ` +
	`twin_kubeconfig=true also lists work.yaml, which defines the same context again and ` + synthetic.TwinContext + `, both on a second fake API server with one pod more; ` +
	`metrics=true serves metrics of pods and nodes as metrics-server does; ` +
	`tls=true serves over TLS with a certificate that nobody vouches for; ` +
	`bare_kinds=<count> also serves that many of each kind with a detail panel, empty but for metadata until a PUT (volume claims are bound); ` +
	`hold_full=<resource> holds its full lists and watches until POST /klados-fake/release-full; ` +
	`ttfb_ms delays the first byte of requests that need a fresh read, bytes_per_s throttles every response, link_bytes_per_s is one link all responses share). ` +
	`objects=<file or folder> also serves the objects there (YAML or JSON), of any kind, with the CustomResourceDefinitions among them, and takes changes to them. ` +
	`Config and state go to a temporary directory and no real cluster is reachable`

// StateUsage is the help of --fake-cluster-state, which sets Start's dir.
const StateUsage = `with --fake-cluster: keep config, state, data and cache in this directory ` +
	`instead of a temporary one`

// Start runs a synthetic API server on loopback and points this
// process at it alone: KUBECONFIG names only its context, and config and
// session state move to a fresh temporary directory, so the user's
// kubeconfigs, extra kubeconfig paths and settings are never read or
// written. With a dir (--fake-cluster-state) that directory is used and kept
// instead. It must run before config.Load. The spec comes from a flag only,
// never from config or the environment, and needs an explicit size, so a fake
// cluster cannot be on by accident.
func Start(ctx context.Context, specText, dir string) (stop func(), err error) {
	spec, err := synthetic.ParseSpec(specText)
	if err != nil {
		return nil, err
	}
	cleanup := func() {}
	if dir == "" {
		if dir, err = os.MkdirTemp("", "klados-fake-cluster-"); err != nil {
			return nil, err
		}
		cleanup = func() { _ = os.RemoveAll(dir) }
	} else if dir, err = filepath.Abs(dir); err != nil {
		return nil, err
	} else if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := Home(dir); err != nil {
		cleanup()
		return nil, err
	}
	_ = os.Unsetenv("KUBERNETES_SERVICE_HOST")

	api, stopAPI, err := serve(ctx, spec)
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
	if err := synthetic.WriteKubeconfig(kubeconfig, Context, api); err != nil {
		stop()
		return nil, err
	}
	twinAPI := ""
	if spec.TwinKubeconfig {
		// The twin's contexts are a cluster of their own, one pod more, so a
		// view served from the wrong twin shows.
		var stopTwin func()
		twinAPI, stopTwin, err = serve(ctx, spec.Twin())
		if err != nil {
			stop()
			return nil, err
		}
		stops = append(stops, stopTwin)
		twin := filepath.Join(dir, "work.yaml")
		if err := synthetic.WriteTwinKubeconfig(twin, Context, twinAPI); err != nil {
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
		"context", Context, "objects", spec.String(), "api", api, "twin_api", twinAPI, "dir", dir)
	return stop, nil
}

// Home has this process keep config, state, data and cache in dir, as Start does.
func Home(dir string) error {
	// Of a relative path the user's own folders would be taken instead.
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	for key, sub := range map[string]string{
		"XDG_CONFIG_HOME": "config", "XDG_STATE_HOME": "state", "XDG_DATA_HOME": "data", "XDG_CACHE_HOME": "cache",
	} {
		if err := os.Setenv(key, filepath.Join(dir, sub)); err != nil {
			return err
		}
	}
	xdg.Reload()
	return nil
}

// serve serves a synthetic cluster of spec on loopback until stop.
func serve(ctx context.Context, spec synthetic.Config) (url string, stop func(), err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	scheme := "http://"
	if spec.TLS {
		cert, key, err := certutil.GenerateSelfSignedCertKey("127.0.0.1", nil, nil)
		if err != nil {
			return "", nil, err
		}
		pair, err := tls.X509KeyPair(cert, key)
		if err != nil {
			return "", nil, err
		}
		scheme, ln = "https://", tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{pair}, NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12})
	}
	c := synthetic.New(spec)
	logs, shells := podlogs.New(), podexec.New()
	api := handler(c, logs, shells)
	if spec.Objects != "" {
		more, err := objects.Read(spec.Objects)
		if err == nil {
			api, err = objects.Handler(api, more)
		}
		if err != nil {
			_ = ln.Close()
			return "", nil, fmt.Errorf("fake cluster objects: %w", err)
		}
	}
	srv := &http.Server{Handler: podforward.Handler(shells.Handler(logs.Handler(kubelet.Handler(api)))), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slox.Error(ctx, "fake cluster API server failed", "error", err)
		}
	}()
	churnCtx, cancelChurn := context.WithCancel(ctx)
	c.Start(churnCtx)
	return scheme + ln.Addr().String(), func() {
		cancelChurn()
		_ = srv.Close()
	}, nil
}

// handler is the fake API server plus POST
// /klados-fake/{update,delete,delete-unseen,create}?gvr=&index=, which change the
// synthetic objects at the source for tests, POST
// /klados-fake/log/{write,restart}?namespace=&pod=&container=, which has the
// container write the lines of the body and no others, or begin its log anew, POST
// /klados-fake/shells, whose body names the programs that the containers have for a
// shell (podexec.Shells.Image), POST /klados-fake/release-full, which ends hold_full, POST /klados-fake/rights, which
// takes the synthetic.Rules that the user is under from then on, and GET /klados-fake/stats, what the server served by
// request kind (synthetic.RequestStats).
func handler(c *synthetic.Cluster, logs *podlogs.Logs, shells *podexec.Shells) http.Handler {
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
	mux.HandleFunc("POST /klados-fake/rights", func(w http.ResponseWriter, r *http.Request) {
		rules := &synthetic.Rules{}
		if err := json.NewDecoder(r.Body).Decode(rules); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		c.Restrict(rules)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /klados-fake/shells", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		shells.Image(strings.Fields(string(body))...)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /klados-fake/log/{op}", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		q := r.URL.Query()
		log := logs.Container(q.Get("namespace"), q.Get("pod"), q.Get("container"))
		switch op := r.PathValue("op"); {
		case err != nil:
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		case op == "write":
			log.Write(strings.Split(string(body), "\n")...)
		case op == "restart":
			log.Restart()
		default:
			http.NotFound(w, r)
			return
		}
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
