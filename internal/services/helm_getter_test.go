package services

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/helm"
)

// Hosts use the reserved .invalid TLD; nothing is contacted.
func helmTestKubeconfigs(t *testing.T) (a, b string) {
	t.Helper()
	dir := t.TempDir()
	a = writeFile(t, dir, "a.yaml", `apiVersion: v1
kind: Config
clusters:
- name: default
  cluster: {server: "https://a.invalid:6443"}
users:
- name: admin
  user: {token: token-a}
contexts:
- name: ctx-a
  context: {cluster: default, user: admin}
`)
	b = writeFile(t, dir, "b.yaml", `apiVersion: v1
kind: Config
clusters:
- name: default
  cluster:
    server: "https://b.invalid:6443"
    proxy-url: "http://proxy.invalid:3128"
    tls-server-name: api.b.internal
users:
- name: admin
  user:
    token: token-b
    as: deployer
    as-groups: [release-managers]
- name: exec-user
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1
      command: ./bin/cred
      args: ["get-token"]
      interactiveMode: Never
contexts:
- name: ctx-b
  context: {cluster: default, user: admin, namespace: team-b}
- name: ctx-exec
  context: {cluster: default, user: exec-user}
`)
	return a, b
}

func helmServiceFor(t *testing.T, mgr *cluster.Manager) *HelmService {
	t.Helper()
	s := NewHelmService(&AppService{clusterMgr: mgr}, &ResourceService{})
	testza.AssertNoError(t, s.Startup(context.Background()))
	return s
}

// Two files reuse the cluster name "default" and the user name "admin": the
// Helm getter for file B's context must resolve file B's server and token,
// the same configuration as the connection.
func TestHelmGetter_UsesTheConnectionsResolvedConfig(t *testing.T) {
	a, b := helmTestKubeconfigs(t)
	t.Setenv("KUBECONFIG", a+string(os.PathListSeparator)+b)
	mgr := cluster.NewManager(func(string, any) {}, nil, context.Background())
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	for _, name := range []string{"ctx-b", "ctx-exec"} {
		testza.AssertNoError(t, mgr.Connect(context.Background(), idOf(t, mgr, name)))
	}
	ctxB := idOf(t, mgr, "ctx-b")
	s := helmServiceFor(t, mgr)

	getter, err := s.getterFor(context.Background(), ctxB, "")
	testza.AssertNoError(t, err)
	cfg, err := getter.ToRESTConfig()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "https://b.invalid:6443", cfg.Host)
	testza.AssertTrue(t, cfg.BearerToken == "token-b", "file B's token")
	testza.AssertEqual(t, "deployer", cfg.Impersonate.UserName)
	testza.AssertEqual(t, []string{"release-managers"}, cfg.Impersonate.Groups)
	testza.AssertEqual(t, "api.b.internal", cfg.TLSClientConfig.ServerName)
	testza.AssertNotNil(t, cfg.Proxy)
	proxy, err := cfg.Proxy(&http.Request{URL: &url.URL{Scheme: "https", Host: "b.invalid:6443"}})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "http://proxy.invalid:3128", proxy.String())

	conn, err := mgr.GetConnection(ctxB)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, conn.Config.QPS, cfg.QPS)
	testza.AssertEqual(t, conn.Config.Burst, cfg.Burst)

	ns, _, err := getter.ToRawKubeConfigLoader().Namespace()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "team-b", ns, "the context's namespace when none is asked for")
	getter, err = s.getterFor(context.Background(), ctxB, "apps")
	testza.AssertNoError(t, err)
	ns, _, err = getter.ToRawKubeConfigLoader().Namespace()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "apps", ns)

	getter, err = s.getterFor(context.Background(), idOf(t, mgr, "ctx-exec"), "")
	testza.AssertNoError(t, err)
	cfg, err = getter.ToRESTConfig()
	testza.AssertNoError(t, err)
	conn, _ = mgr.GetConnection(idOf(t, mgr, "ctx-exec"))
	testza.AssertEqual(t, conn.Config.ExecProvider, cfg.ExecProvider)
	testza.AssertEqual(t, filepath.Join(filepath.Dir(b), "bin", "cred"), cfg.ExecProvider.Command)
}

func TestHelmGetter_UnusableContextFailsWithItsError(t *testing.T) {
	dir := t.TempDir()
	a := writeFile(t, dir, "a.yaml", importableKubeconfigFor("ctx-a", "c", "https://a.invalid:6443", "admin", "tok-a"))
	c := writeFile(t, dir, "c.yaml", importableKubeconfigFor("ctx-c", "c", "https://c.invalid:6443", "admin", "tok-c"))
	split := writeFile(t, dir, "split.yaml", `apiVersion: v1
kind: Config
clusters:
- name: s
  cluster: {server: "https://split.invalid:6443"}
contexts:
- name: split
  context: {cluster: s, user: admin}
`)
	mgr := cluster.NewManager(func(string, any) {}, nil, context.Background())
	testza.AssertNoError(t, mgr.LoadKubeconfigs([]string{a, c, split}))
	s := helmServiceFor(t, mgr)
	splitID := idOf(t, mgr, "split")

	for name, call := range map[string]func() error{
		"getter": func() error {
			_, err := s.getterFor(context.Background(), splitID, "")
			return err
		},
		"rollback": func() error {
			return s.Rollback(context.Background(), splitID, "ns", "rel", 1, helm.RollbackOpts{})
		},
	} {
		err := call()
		unusable, ok := errors.AsType[*cluster.UnusableContextError](err)
		testza.AssertTrue(t, ok, name)
		if ok {
			testza.AssertEqual(t, "split", unusable.Context, name)
		}
		testza.AssertNotNil(t, err, name)
		if err != nil {
			testza.AssertTrue(t, strings.Contains(err.Error(), `user "admin" is not defined in this file and is defined in several others`), name)
		}
	}
}
