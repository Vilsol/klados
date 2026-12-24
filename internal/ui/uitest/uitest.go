//go:build !release

// Package uitest runs the native client's services against synthetic clusters,
// for tests of what has no window: a UI goroutine that is the test's own, and
// clusters whose network can fail.
package uitest

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/fakecluster/podexec"
	"github.com/Vilsol/klados/internal/fakecluster/podforward"
	"github.com/Vilsol/klados/internal/fakecluster/podlogs"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/boot"
)

// patience ends a wait that a bug made endless.
const patience = 30 * time.Second

// Loop is the UI goroutine of a test: the test's, while it is in Until or
// Drain. Post is a backend.Post.
type Loop struct {
	mu     sync.Mutex
	posted []func()
	wake   chan struct{}
}

func NewLoop() *Loop { return &Loop{wake: make(chan struct{}, 1)} }

func (l *Loop) Post(fn func()) {
	l.mu.Lock()
	l.posted = append(l.posted, fn)
	l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// Drain runs what was posted so far.
func (l *Loop) Drain() {
	l.mu.Lock()
	posted := l.posted
	l.posted = nil
	l.mu.Unlock()
	for _, fn := range posted {
		fn()
	}
}

// Until runs what is posted until done is true, which is asked after each
// time something ran. what names it for the failure.
func (l *Loop) Until(t testing.TB, what string, done func() bool) {
	t.Helper()
	late := time.After(patience)
	for l.Drain(); !done(); l.Drain() {
		select {
		case <-l.wake:
		case <-late:
			t.Fatalf("waited in vain for %s", what)
		}
	}
}

// Cluster is a synthetic cluster behind a network that can fail.
type Cluster struct {
	Name   string
	ID     cluster.ContextID
	API    *synthetic.Cluster
	Logs   *podlogs.Logs
	Shells *podexec.Shells
	Net    *clustertest.Outage

	pods kubelet

	mu   sync.Mutex
	wrap http.Handler
	hold func(*http.Request) bool
	free chan struct{}
	// held has the path of every request that hold stopped.
	held chan string
	// asked has the method and path of every request, and tried after a dry run.
	asked []string
}

// tried is after a request that changes nothing, as it says dryRun=All.
const tried = " (dry run)"

// Asked is what the cluster was asked so far, and Writes what of it was more
// than reading: an access review is a POST, and changes nothing. Neither does a
// dry run: Tries are those.
func (c *Cluster) Asked() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.asked)
}

func (c *Cluster) Writes() []string {
	return slices.DeleteFunc(c.Asked(), func(asked string) bool {
		return strings.HasPrefix(asked, "GET ") || strings.HasSuffix(asked, tried) || (strings.HasPrefix(asked, "POST /apis/authorization.k8s.io/") && strings.HasSuffix(asked, "reviews"))
	})
}

func (c *Cluster) Tries() []string {
	return slices.DeleteFunc(c.Asked(), func(asked string) bool { return !strings.HasSuffix(asked, tried) })
}

// Hold makes the requests that match wait until the returned function is
// called or their client gives up. Each one's path is sent on the channel
// first.
func (c *Cluster) Hold(match func(*http.Request) bool) (held <-chan string, release func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	free := make(chan struct{})
	c.hold, c.free, c.held = match, free, make(chan string, 1024)
	return c.held, sync.OnceFunc(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.hold = nil
		close(free)
	})
}

func (c *Cluster) serve(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		asked := r.Method + " " + r.URL.Path
		if r.URL.Query().Get("dryRun") == "All" {
			asked += tried
		}
		c.asked = append(c.asked, asked)
		stop, free, held := c.hold != nil && c.hold(r), c.free, c.held
		c.mu.Unlock()
		if stop {
			held <- r.URL.Path
			select {
			case <-free:
			case <-r.Context().Done():
				return
			}
		}
		c.mu.Lock()
		handler := next
		if c.wrap != nil {
			handler = c.wrap
		}
		c.mu.Unlock()
		handler.ServeHTTP(w, r)
	})
}

// Wrap puts a handler before the API server, which wrap is given: for what a
// synthetic cluster does not do.
func (c *Cluster) Wrap(wrap func(api http.Handler) http.Handler) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.wrap = wrap(c.handler())
}

func (c *Cluster) handler() http.Handler {
	return podforward.Handler(c.Shells.Handler(c.Logs.Handler(c.pods.handler(c.API.Handler()))))
}

// Machine is a user's machine: directories of its own, a kubeconfig, the
// clusters it names.
type Machine struct {
	Kubeconfig string
	// AllowWrites is how Boot starts the client.
	AllowWrites bool
	// Plugins loads those in the data directory (boot.Options.Plugins).
	Plugins bool
	// Clusters by their context's name.
	Clusters map[string]*Cluster
}

// New makes a machine whose kubeconfig has one context for each cluster.
func New(t testing.TB, clusters map[string]synthetic.Config) *Machine {
	t.Helper()
	home := t.TempDir()
	m := &Machine{Kubeconfig: filepath.Join(home, "kube", "config"), Clusters: map[string]*Cluster{}}
	for name, cfg := range clusters {
		if cfg.History == 0 {
			cfg.History = 1024
		}
		c := &Cluster{Name: name, API: synthetic.New(cfg), Logs: podlogs.New(), Shells: podexec.New()}
		c.Net = clustertest.Serve(t, c.serve(c.handler()))
		m.Clusters[name] = c
	}
	for _, k := range []string{"CONFIG", "STATE", "DATA", "CACHE"} {
		t.Setenv("XDG_"+k+"_HOME", filepath.Join(home, strings.ToLower(k)))
	}
	t.Setenv("KUBECONFIG", m.Kubeconfig)
	t.Cleanup(xdg.Reload)
	xdg.Reload()
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(m.Kubeconfig), 0o700))
	names := make([]string, 0, len(clusters))
	for name := range clusters {
		names = append(names, name)
	}
	m.WriteKubeconfig(t, names...)
	return m
}

// WriteKubeconfig replaces the kubeconfig, at once, by one with the contexts
// of the named clusters.
func (m *Machine) WriteKubeconfig(t testing.TB, names ...string) {
	t.Helper()
	urls := map[string]string{}
	for _, name := range names {
		urls[name] = m.Clusters[name].Net.URL()
	}
	data, err := os.ReadFile(clustertest.Kubeconfig(t, "{}", urls))
	testza.AssertNoError(t, err)
	next := m.Kubeconfig + ".next"
	testza.AssertNoError(t, os.WriteFile(next, data, 0o600))
	testza.AssertNoError(t, os.Rename(next, m.Kubeconfig))
}

// CheckTLS has the kubeconfig ask for the check of the certificates, which are for
// example.com and of an authority that nobody knows.
func (m *Machine) CheckTLS(t testing.TB) {
	t.Helper()
	data, err := os.ReadFile(m.Kubeconfig)
	testza.AssertNoError(t, err)
	data = []byte(strings.ReplaceAll(string(data), "insecure-skip-tls-verify: true", "tls-server-name: example.com"))
	testza.AssertNoError(t, os.WriteFile(m.Kubeconfig, data, 0o600))
}

// Boot starts the client's services on the machine, and fills in the ids of
// the clusters. The caller closes them.
func (m *Machine) Boot(t testing.TB) *boot.Services {
	t.Helper()
	svc, err := boot.Start(context.Background(), boot.Options{AllowWrites: m.AllowWrites, Plugins: m.Plugins})
	testza.AssertNoError(t, err)
	for _, kc := range svc.Cluster.ListContexts() {
		if c := m.Clusters[kc.Name]; c != nil {
			c.ID = kc.ID
		}
	}
	return svc
}

// Pods is a cluster told apart by its number of pods, in three namespaces.
func Pods(n int) synthetic.Config {
	return synthetic.Config{Count: map[string]int{synthetic.GVRPods: n, synthetic.GVRDeployments: 1}, Namespaces: 3}
}
