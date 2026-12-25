//go:build realapi && linux

package realapi_test

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/cluster/realapi"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/exec"
	"github.com/Vilsol/klados/internal/fakecluster/podexec"
	"github.com/Vilsol/klados/internal/fakecluster/podforward"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/services"
)

// kubelet is a node that runs shells and port-forwards for the API server, over SPDY.
func (a *app) kubelet(shells *podexec.Shells) (node string, network *clustertest.Outage) {
	a.t.Helper()
	pods := podforward.Handler(shells.Handler(http.NotFoundHandler()))
	network = clustertest.Serve(a.t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// exec <ns> <pod> <container>, or portForward <ns> <pod>
		p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if p[2] == "stopped" {
			http.Error(w, `container not found ("main")`, http.StatusInternalServerError)
			return
		}
		r.URL.Path = "/api/v1/namespaces/" + p[1] + "/pods/" + p[2] + "/" + strings.ToLower(p[0])
		pods.ServeHTTP(w, r)
	}))
	host, port, err := net.SplitHostPort(strings.TrimPrefix(network.URL(), "https://"))
	must(a.t, err)
	number, err := strconv.Atoi(port)
	must(a.t, err)
	made, err := a.kube.CoreV1().Nodes().Create(a.ctx, &corev1.Node{ObjectMeta: metav1.ObjectMeta{GenerateName: "node-"}}, metav1.CreateOptions{})
	must(a.t, err)
	made.Status.Addresses = []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: host}}
	made.Status.DaemonEndpoints.KubeletEndpoint.Port = int32(number)
	_, err = a.kube.CoreV1().Nodes().UpdateStatus(a.ctx, made, updateOptions)
	must(a.t, err)
	return made.Name, network
}

// path is a way to the API server, for a user.
type path struct {
	t   *testing.T
	mgr *cluster.Manager
	id  string

	mu    sync.Mutex
	asked []string
}

func (a *app) path(user string, between func(http.Handler) http.Handler) *path {
	a.t.Helper()
	p := &path{t: a.t}
	target, err := url.Parse(a.api.URL())
	must(a.t, err)
	tls, err := rest.TLSConfigFor(a.api.Config(user))
	must(a.t, err)
	next := between(&httputil.ReverseProxy{Transport: &http.Transport{TLSClientConfig: tls}, Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(target) }})
	way := clustertest.Serve(a.t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if upgrade := r.Header.Get("Upgrade"); upgrade != "" {
			p.mu.Lock()
			p.asked = append(p.asked, upgrade)
			p.mu.Unlock()
		}
		next.ServeHTTP(w, r)
	}))
	a.t.Setenv("KUBECONFIG", clustertest.Kubeconfig(a.t, "{token: "+user+"-token}", map[string]string{"real": way.URL()}))
	p.mgr = cluster.NewManager(func(string, any) {}, config.DefaultConfig(), a.ctx)
	must(a.t, p.mgr.LoadKubeconfigs(nil))
	p.id = string(p.mgr.ListContexts()[0].ID)
	must(a.t, p.mgr.Connect(a.ctx, p.id))
	a.t.Cleanup(func() { _ = p.mgr.DisconnectAll() })
	return p
}

// shell opens one, and returns what it wrote, why it ended, and the upgrades it took.
func (p *path) shell(ns, pod string) (string, error, []string) {
	p.t.Helper()
	p.mu.Lock()
	p.asked = nil
	p.mu.Unlock()
	m := exec.NewManager(p.mgr, p.t.Context())
	defer m.StopAll()
	sh, err := m.Open(p.t.Context(), p.id, ns, pod, "a", "sh")
	must(p.t, err)
	sh.Resize(80, 25)
	_, _ = sh.Write([]byte("hello\n"))
	out, err := io.ReadAll(sh)
	p.mu.Lock()
	defer p.mu.Unlock()
	return string(out), err, p.asked
}

func without(protocol string) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler { return clustertest.Without(protocol, h) }
}

func asItIs(h http.Handler) http.Handler { return h }

// says is a program that repeats the size and what is typed, and ends with 3.
func says(s *podexec.Shell) int {
	size := <-s.Sizes
	line := make([]byte, len("hello\n"))
	_, _ = io.ReadFull(s.In, line)
	fmt.Fprintf(s.Out, "%dx%d %s", size.Width, size.Height, line)
	return 3
}

// Shells and port-forwards through a genuine API server, over a WebSocket and over
// SPDY, each where the other does not pass.
func TestStreams(t *testing.T) {
	a := connected(t, realapi.Admin)
	shells := podexec.New()
	shells.Run(says)
	node, network := a.kubelet(shells)
	ns := a.namespace()
	for _, name := range []string{"web", "stopped"} {
		a.put(pods, ns, pod(name, node, ""))
	}
	ways := map[string]*path{clustertest.WebSocket: a.path(realapi.Admin, without(clustertest.SPDY)), clustertest.SPDY: a.path(realapi.Admin, without(clustertest.WebSocket))}

	for name, p := range ways {
		for i := range 2 {
			out, err, asked := p.shell(ns, "web")
			testza.AssertEqual(t, "80x25 hello\n", out, name)
			testza.AssertEqual(t, "command terminated with exit code 3", fmt.Sprint(err), name)
			if i == 0 && name == clustertest.WebSocket {
				testza.AssertEqual(t, []string{clustertest.SPDY, name}, asked)
			} else {
				testza.AssertEqual(t, []string{name}, asked, "not even after a kubelet that refused")
			}
			_, err, _ = p.shell(ns, "stopped")
			testza.AssertEqual(t, `container not found ("main")`, fmt.Sprint(err), name)
		}

		forwards := portforward.NewManager(p.mgr, config.DefaultConfig(), func(string, any) {}, a.ctx)
		f, err := forwards.Start(portforward.ForwardSpec{ContextName: p.id, Namespace: ns, TargetKind: portforward.TargetKindPod, TargetName: "web", RemotePort: 8080})
		must(t, err)
		a.eventually("the forward over "+name, func() bool {
			f = forwards.ListForwards(p.id)[0]
			return f.Status == portforward.StatusActive
		})
		res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/x", f.LocalPort))
		must(t, err)
		body, err := io.ReadAll(res.Body)
		must(t, err)
		_ = res.Body.Close()
		testza.AssertEqual(t, "Hello from web, port 8080: /x\n", string(body), name)
		forwards.StopAll()
	}

	// The kubelet goes away under a shell. Of a WebSocket the API server says then that
	// the program ended well (docs/port-forwarding.md, "SPDY and WebSockets").
	for name, p := range ways {
		shells.Run(func(s *podexec.Shell) int { fmt.Fprint(s.Out, "x"); <-s.Ctx.Done(); return 0 })
		m := exec.NewManager(p.mgr, a.ctx)
		sh, err := m.Open(a.ctx, p.id, ns, "web", "a", "sh")
		must(t, err)
		_, err = io.ReadFull(sh, make([]byte, 1))
		must(t, err)
		network.Refuse()
		_, err = io.ReadAll(sh)
		if name == clustertest.SPDY {
			testza.AssertErrorIs(t, err, exec.ErrBroken)
		} else {
			testza.AssertNoError(t, err)
		}

		_, err, _ = p.shell(ns, "web")
		testza.AssertContains(t, fmt.Sprint(err), "error dialing backend: dial tcp "+strings.TrimPrefix(network.URL(), "https://"), name)
		network.Restore()
	}
}

// Which rights a shell takes: "create", which is what the button goes by, and "get" as
// well where a proxy does not pass SPDY.
func TestStreams_Rights(t *testing.T) {
	a := connected(t, realapi.Admin)
	shells := podexec.New()
	shells.Run(says)
	node, _ := a.kubelet(shells)
	limited := connected(t, realapi.Limited)
	direct, noSPDY := a.path(realapi.Limited, asItIs), a.path(realapi.Limited, without(clustertest.SPDY))
	for verbs, want := range map[string]struct {
		opens, noSPDY   bool   // directly, and where SPDY does not pass
		lacks, lacksToo string // what is said to be missing where it does not
	}{
		"get create": {opens: true, noSPDY: true},
		"create":     {opens: true, lacksToo: `cannot get resource "pods/exec"`},
		"get":        {lacks: `cannot create resource "pods/exec"`, lacksToo: `cannot create resource "pods/exec"`},
		"list":       {lacks: `cannot create resource "pods/exec"`, lacksToo: `cannot create resource "pods/exec"`},
	} {
		t.Run(verbs, func(t *testing.T) {
			ns := a.namespace()
			a.put(pods, ns, pod("web", node, ""))
			a.put(pods, ns, strings.Replace(pod("pending", node, ""), "nodeName: "+node+", ", "", 1))
			a.bind(ns, policy(verbs, "pods/exec"), policy("get", "pods"))
			a.eventually("the rights", func() bool {
				_, err := limited.Resource.GetResource(limited.id, pods, ns, "web")
				return err == nil
			})
			check := func(p *path, opens bool, lacks string) []string {
				out, err, asked := p.shell(ns, "web")
				if opens {
					testza.AssertEqual(t, "80x25 hello\n", out)
					return asked
				}
				testza.AssertTrue(t, apierrors.IsForbidden(err), "%v", err)
				testza.AssertContains(t, fmt.Sprint(err), lacks)
				return asked
			}
			testza.AssertEqual(t, []string{clustertest.SPDY}, check(direct, want.opens, want.lacks))
			check(noSPDY, want.noSPDY, want.lacksToo)
			if want.opens {
				_, err, asked := direct.shell(ns, "pending")
				testza.AssertContains(t, fmt.Sprint(err), "does not have a host assigned")
				testza.AssertEqual(t, []string{clustertest.SPDY}, asked)
			}
			why := limited.App.Refusal(a.ctx, limited.id, "exec", pods, services.ObjectName{Namespace: ns, Name: "web"})
			testza.AssertEqual(t, !want.opens, why != "", why)
		})
	}
}
