package server_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/exec"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/server"
	"github.com/Vilsol/klados/internal/session/sessiontest"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// tlsClient is klados with two clusters whose certificates nobody vouches for.
type tlsClient struct {
	*testing.T
	server.Deps
	m *uitest.Machine
}

func startTLSClient(t *testing.T) *tlsClient {
	m := uitest.New(t, map[string]synthetic.Config{"home": uitest.Pods(5), "prod": uitest.Pods(7)})
	kubeconfig, err := os.ReadFile(m.Kubeconfig)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.WriteFile(m.Kubeconfig, []byte(strings.ReplaceAll(string(kubeconfig), "insecure-skip-tls-verify: true", "tls-server-name: example.com")), 0o600))
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	deps, err := server.Bootstrap(t.Context(), server.NewHub(t.Context()), cfg, sessiontest.Load(t), server.Capabilities{Mode: "server", PortForwarding: true, NoPlugins: true})
	testza.AssertNoError(t, err)
	t.Cleanup(deps.Shutdown)
	c := &tlsClient{T: t, Deps: deps, m: m}
	c.App.ClusterManager().QuickMonitorForTest()
	for _, kc := range c.Cluster.ListContexts() {
		m.Clusters[kc.Name].ID = kc.ID
		testza.AssertNoError(t, c.Cluster.Connect(string(kc.ID)))
	}
	return c
}

func (c *tlsClient) id(name string) string { return string(c.m.Clusters[name].ID) }

func (c *tlsClient) skip(name string, on bool) {
	c.Helper()
	testza.AssertNoError(c, c.Config.UpdateClusterSettings(c.id(name), config.ClusterSettingsPatch{InsecureSkipTLSVerify: config.Optional[bool]{Set: true, Value: &on}}))
}

func (c *tlsClient) until(name string, status cluster.ConnectionStatus) {
	c.Helper()
	realtimetest.Eventually(c.T, name+" is "+status.String(), func() bool {
		now, p := c.App.ClusterManager().ConnectionState(c.id(name))
		return now == status && (status != cluster.StatusError || p != nil && p.Kind == cluster.ProblemCertificate)
	})
}

// list opens the pods of a cluster, and returns how to wait for as many and for
// what the list says of itself, "" while it is live.
func (c *tlsClient) list(name string) (has func(total int, says string)) {
	c.Helper()
	view, release, err := c.Realtime.Views.Acquire(c.Context(), realtime.Query{Scope: realtime.Scope{Context: c.id(name), GVR: synthetic.GVRPods}})
	testza.AssertNoError(c, err)
	c.Cleanup(release)
	return func(total int, says string) {
		c.Helper()
		realtimetest.Eventually(c.T, fmt.Sprintf("%d pods in %s, saying %q", total, name, says), func() bool {
			st := view.Status()
			return view.Window(realtime.WindowRequest{}).Total == total && (st.State == realtime.StateLive) == (says == "") && strings.Contains(st.Message, says)
		})
	}
}

func (c *tlsClient) forward(name string) (is func(portforward.ForwardStatus) portforward.ForwardSpec) {
	c.Helper()
	fwd, err := c.PortForward.StartForward(c.id(name), "ns-001", portforward.TargetKindPod, "pod-0000001", "", 0, 8080)
	testza.AssertNoError(c, err)
	return func(want portforward.ForwardStatus) (got portforward.ForwardSpec) {
		c.Helper()
		realtimetest.Eventually(c.T, fmt.Sprintf("the forward to %s is %s", name, want), func() bool {
			for _, f := range c.PortForward.ListForwards(c.id(name)) {
				if f.ID == fwd.ID {
					got = f
				}
			}
			return got.Status == want
		})
		return got
	}
}

func (c *tlsClient) shell(name string) (sh *exec.Shell, err error) {
	c.Helper()
	pod := c.m.Clusters[name].API
	return c.Exec.OpenShell(c.Context(), c.id(name), pod.Namespace(synthetic.GVRPods, 0), pod.Name(synthetic.GVRPods, 0), "main", "sh")
}

func fetchForward(t *testing.T, port int) string {
	t.Helper()
	resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Get(fmt.Sprintf("http://127.0.0.1:%d/x", port))
	testza.AssertNoError(t, err)
	defer resp.Body.Close()
	text, err := io.ReadAll(resp.Body)
	testza.AssertNoError(t, err)
	return string(text)
}

// The check is off for one cluster at once and on again at once, for a list, a
// shell and a forward, and the other cluster never sees anything of it.
func TestSkipTLSVerify_AtOnceAndForOneCluster(t *testing.T) {
	c := startTLSClient(t)
	home, prod := c.list("home"), c.list("prod")
	homeForward, prodForward := c.forward("home"), c.forward("prod")
	refused := func(name string, forward func(portforward.ForwardStatus) portforward.ForwardSpec) {
		t.Helper()
		c.until(name, cluster.StatusError)
		testza.AssertContains(t, forward(portforward.StatusReconnecting).Error, "its certificate is not trusted")
		if sh, err := c.shell(name); err == nil {
			_, err = io.ReadAll(sh)
			testza.AssertContains(t, fmt.Sprint(err), "its certificate is not trusted")
		} else {
			testza.AssertContains(t, err.Error(), "its certificate is not trusted")
		}
	}
	refused("home", homeForward)
	home(0, "Waiting for API discovery")
	refused("prod", prodForward)
	prod(0, "Waiting for API discovery")
	testza.AssertEqual(t, 0, len(c.m.Clusters["home"].Asked()), "nothing was sent")

	c.skip("home", true)
	c.until("home", cluster.StatusConnected)
	home(5, "")
	port := homeForward(portforward.StatusActive).LocalPort
	testza.AssertEqual(t, "Hello from pod-0000001, port 8080: /x\n", fetchForward(t, port))
	sh, err := c.shell("home")
	testza.AssertNoError(t, err)
	first := make([]byte, 1)
	_, err = sh.Read(first)
	testza.AssertNoError(t, err)
	refused("prod", prodForward)
	prod(0, "Waiting for API discovery")

	// What ran over the connection without the check has ended when this returns.
	old, err := c.App.ClusterManager().GetConnection(c.id("home"))
	testza.AssertNoError(t, err)
	asked := len(c.m.Clusters["home"].Asked())
	c.skip("home", false)
	testza.AssertNotNil(t, old.Context().Err())
	_, err = sh.Write([]byte("x"))
	_, rest := io.ReadAll(sh)
	ended, ok := errors.AsType[*exec.EndedError](rest)
	testza.AssertTrue(t, ok, "%v, %v", err, rest)
	testza.AssertEqual(t, `shell closed: TLS verification was turned on for cluster "home"`, ended.Reason)
	refused("home", homeForward)
	home(5, "its certificate is not trusted: x509: certificate signed by unknown authority")
	realtimetest.Eventually(t, "the shell is gone", func() bool { return c.m.Clusters["home"].Shells.Running() == 0 })
	testza.AssertEqual(t, asked, len(c.m.Clusters["home"].Asked()), "nothing was sent")
	testza.AssertEqual(t, 0, len(c.m.Clusters["prod"].Asked()), "and nothing to the other")
}

// The kubeconfig's own flag goes away: what ran without the check ends, too.
func TestSkipTLSVerify_TakenOutOfTheKubeconfig(t *testing.T) {
	c := startTLSClient(t)
	c.until("home", cluster.StatusError)
	data, err := os.ReadFile(c.m.Kubeconfig)
	testza.AssertNoError(t, err)
	flagged := strings.ReplaceAll(string(data), "tls-server-name: example.com", "insecure-skip-tls-verify: true")
	testza.AssertNoError(t, os.WriteFile(c.m.Kubeconfig, []byte(flagged), 0o600))
	c.until("home", cluster.StatusConnected)
	sh, err := c.shell("home")
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.WriteFile(c.m.Kubeconfig, data, 0o600))
	_, err = io.ReadAll(sh)
	_, ok := errors.AsType[*exec.EndedError](err)
	testza.AssertTrue(t, ok, "%v", err)
	c.until("home", cluster.StatusError)
}
