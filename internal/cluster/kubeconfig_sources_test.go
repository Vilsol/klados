package cluster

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
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// Hosts in these tests use the reserved .invalid TLD, so nothing can resolve
// them; the tests only look at resolved configuration.

func writeKubeconfigFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	testza.AssertNoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

func tokenKubeconfig(ctxName, clusterName, server, userName, token string) string {
	return `apiVersion: v1
kind: Config
clusters:
- name: ` + clusterName + `
  cluster:
    server: ` + server + `
users:
- name: ` + userName + `
  user:
    token: ` + token + `
contexts:
- name: ` + ctxName + `
  context:
    cluster: ` + clusterName + `
    user: ` + userName + `
`
}

// Regression for H5: with client-go's merged loading the first file's
// "default" cluster and "admin" user win, so ctx-b reached file A's server
// with file A's token.
func TestConnect_SameClusterAndUserNamesInTwoFiles_UsesOwnFile(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("ctx-a", "default", "https://a.invalid:6443", "admin", "token-a"))
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("ctx-b", "default", "https://b.invalid:6443", "admin", "token-b"))

	mgr := NewManager(func(string, any) {}, nil, noopLogger())
	testza.AssertNoError(t, mgr.LoadKubeconfigs([]string{a, b}))

	id := string(onlyID(t, mgr, "ctx-b"))
	testza.AssertNoError(t, mgr.Connect(context.Background(), id))
	conn, err := mgr.GetConnection(id)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "https://b.invalid:6443", conn.Config.Host)
	testza.AssertTrue(t, conn.Config.BearerToken == "token-b", "ctx-b must use file B's credentials")
	testza.AssertNoError(t, mgr.Disconnect(id))
}

// restConfigFor resolves a context exactly as dial does, without building
// clients. ref is an id or, for the tests' convenience, the name of the
// first context of that name in load order.
func (m *Manager) restConfigFor(ref string) (*rest.Config, error) {
	m.mu.RLock()
	e := m.byID[ContextID(ref)]
	if e == nil {
		e = m.byName[ref]
	}
	m.mu.RUnlock()
	if e == nil {
		return nil, errors.New("context not found")
	}
	return e.restConfig()
}

func contextByName(contexts []KubeContext, name string) *KubeContext {
	for i := range contexts {
		if contexts[i].Name == name {
			return &contexts[i]
		}
	}
	return nil
}

// oldRestConfig resolves a context the way the manager did before per-file
// loading: client-go's merged loading rules plus a DirectClientConfig.
func oldRestConfig(t *testing.T, paths []string, name string) *rest.Config {
	t.Helper()
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.Precedence = append(rules.Precedence, paths...)
	merged, err := rules.Load()
	testza.AssertNoError(t, err)
	cfg, err := clientcmd.NewDefaultClientConfig(*merged, &clientcmd.ConfigOverrides{CurrentContext: name}).ClientConfig()
	testza.AssertNoError(t, err)
	return cfg
}

func TestLoadKubeconfigs_PerFileResolution(t *testing.T) {
	type env struct {
		dir string
		mgr *Manager
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, dir string) (kubeconfigEnv string, extras []string)
		check func(t *testing.T, e env)
	}{
		{
			name: "same user name, different credentials",
			setup: func(t *testing.T, dir string) (string, []string) {
				a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("ctx-a", "cluster-a", "https://a.invalid:6443", "admin", "token-a"))
				b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("ctx-b", "cluster-b", "https://b.invalid:6443", "admin", "token-b"))
				return "", []string{a, b}
			},
			check: func(t *testing.T, e env) {
				for ctx, token := range map[string]string{"ctx-a": "token-a", "ctx-b": "token-b"} {
					cfg, err := e.mgr.restConfigFor(ctx)
					testza.AssertNoError(t, err)
					testza.AssertTrue(t, cfg.BearerToken == token, ctx+" must use its own file's token")
				}
			},
		},
		{
			name: "same cluster name, different servers",
			setup: func(t *testing.T, dir string) (string, []string) {
				a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("ctx-a", "default", "https://a.invalid:6443", "user-a", "token-a"))
				b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("ctx-b", "default", "https://b.invalid:6443", "user-b", "token-b"))
				return "", []string{a, b}
			},
			check: func(t *testing.T, e env) {
				for ctx, host := range map[string]string{"ctx-a": "https://a.invalid:6443", "ctx-b": "https://b.invalid:6443"} {
					cfg, err := e.mgr.restConfigFor(ctx)
					testza.AssertNoError(t, err)
					testza.AssertEqual(t, host, cfg.Host)
					testza.AssertEqual(t, host, e.mgr.ServerURL(string(contextByName(e.mgr.ListContexts(), ctx).ID)))
				}
			},
		},
		{
			name: "same context name: both listed, each with its own file",
			setup: func(t *testing.T, dir string) (string, []string) {
				a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("shared", "default", "https://a.invalid:6443", "admin", "token-a"))
				b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("shared", "default", "https://b.invalid:6443", "admin", "token-b"))
				return "", []string{a, b}
			},
			check: func(t *testing.T, e env) {
				kc := contextByName(e.mgr.ListContexts(), "shared")
				testza.AssertNotNil(t, kc)
				testza.AssertEqual(t, filepath.Join(e.dir, "a.yaml"), kc.SourcePath)
				cfg, err := e.mgr.restConfigFor("shared")
				testza.AssertNoError(t, err)
				testza.AssertEqual(t, "https://a.invalid:6443", cfg.Host)
				testza.AssertTrue(t, cfg.BearerToken == "token-a", "the first context keeps its own file's token")
				for _, kc := range e.mgr.ListContexts() {
					if kc.SourcePath == filepath.Join(e.dir, "b.yaml") {
						cfg, err := e.mgr.restConfigFor(string(kc.ID))
						testza.AssertNoError(t, err)
						testza.AssertTrue(t, cfg.BearerToken == "token-b", "the second keeps its own")
					}
				}
				testza.AssertLen(t, e.mgr.Issues().Errors, 0)
			},
		},
		{
			name: "malformed file among good ones",
			setup: func(t *testing.T, dir string) (string, []string) {
				a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("ctx-a", "default", "https://a.invalid:6443", "admin", "token-a"))
				bad := writeKubeconfigFile(t, dir, "bad.yaml", "apiVersion: v1\nusers:\n- name: u\n  user:\n    token: secret-in-bad\nclusters: [::: oops\n")
				c := writeKubeconfigFile(t, dir, "c.yaml", tokenKubeconfig("ctx-c", "default", "https://c.invalid:6443", "admin", "token-c"))
				return "", []string{a, bad, c}
			},
			check: func(t *testing.T, e env) {
				contexts := e.mgr.ListContexts()
				testza.AssertNotNil(t, contextByName(contexts, "ctx-a"))
				testza.AssertNotNil(t, contextByName(contexts, "ctx-c"))
				errs := e.mgr.Issues().Errors
				testza.AssertLen(t, errs, 1)
				testza.AssertEqual(t, filepath.Join(e.dir, "bad.yaml"), errs[0].Path)
				testza.AssertContains(t, errs[0].Error, "not a valid kubeconfig")
				testza.AssertFalse(t, strings.Contains(errs[0].Error, "secret-in-bad"), "errors never carry file content")
			},
		},
		{
			name: "missing extra file is reported, missing default is not",
			setup: func(t *testing.T, dir string) (string, []string) {
				a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("ctx-a", "default", "https://a.invalid:6443", "admin", "token-a"))
				return filepath.Join(dir, "no-default.yaml"), []string{filepath.Join(dir, "gone.yaml"), a}
			},
			check: func(t *testing.T, e env) {
				testza.AssertNotNil(t, contextByName(e.mgr.ListContexts(), "ctx-a"))
				errs := e.mgr.Issues().Errors
				testza.AssertLen(t, errs, 1)
				testza.AssertEqual(t, filepath.Join(e.dir, "gone.yaml"), errs[0].Path)
				testza.AssertContains(t, errs[0].Error, "no such file")
			},
		},
		{
			name: "user only defined in one other file is borrowed from it",
			setup: func(t *testing.T, dir string) (string, []string) {
				a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("ctx-a", "cluster-a", "https://a.invalid:6443", "admin", "token-a"))
				b := writeKubeconfigFile(t, dir, "b.yaml", clusterOnlyContext("ctx-b", "cluster-b", "https://b.invalid:6443", "admin"))
				return "", []string{a, b}
			},
			check: func(t *testing.T, e env) {
				kc := contextByName(e.mgr.ListContexts(), "ctx-b")
				testza.AssertNotNil(t, kc)
				testza.AssertEqual(t, filepath.Join(e.dir, "a.yaml"), kc.UserSourcePath)
				testza.AssertEqual(t, "", kc.ClusterSourcePath)
				cfg, err := e.mgr.restConfigFor("ctx-b")
				testza.AssertNoError(t, err)
				testza.AssertEqual(t, "https://b.invalid:6443", cfg.Host)
				testza.AssertTrue(t, cfg.BearerToken == "token-a", "the only definition of the user is used")
				testza.AssertLen(t, e.mgr.Issues().Errors, 0)
			},
		},
		{
			name: "user defined in several other files is an error naming them",
			setup: func(t *testing.T, dir string) (string, []string) {
				a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("ctx-a", "cluster-a", "https://a.invalid:6443", "admin", "token-a"))
				c := writeKubeconfigFile(t, dir, "c.yaml", tokenKubeconfig("ctx-c", "cluster-c", "https://c.invalid:6443", "admin", "token-c"))
				b := writeKubeconfigFile(t, dir, "b.yaml", clusterOnlyContext("ctx-b", "cluster-b", "https://b.invalid:6443", "admin"))
				return "", []string{a, c, b}
			},
			check: func(t *testing.T, e env) {
				testza.AssertNotNil(t, contextByName(e.mgr.ListContexts(), "ctx-b"))
				want := `user "admin" is not defined in this file and is defined in several others: ` +
					filepath.Join(e.dir, "a.yaml") + ", " + filepath.Join(e.dir, "c.yaml")
				_, err := e.mgr.restConfigFor("ctx-b")
				testza.AssertNotNil(t, err)
				testza.AssertContains(t, err.Error(), want)
				testza.AssertEqual(t, []SourceError{{Path: filepath.Join(e.dir, "b.yaml"), Context: "ctx-b", Error: want}}, e.mgr.Issues().Errors)
			},
		},
		{
			name: "user defined nowhere is an error",
			setup: func(t *testing.T, dir string) (string, []string) {
				b := writeKubeconfigFile(t, dir, "b.yaml", clusterOnlyContext("ctx-b", "cluster-b", "https://b.invalid:6443", "admin"))
				return "", []string{b}
			},
			check: func(t *testing.T, e env) {
				_, err := e.mgr.restConfigFor("ctx-b")
				testza.AssertNotNil(t, err)
				testza.AssertContains(t, err.Error(), `user "admin" is not defined in any loaded kubeconfig`)
				testza.AssertLen(t, e.mgr.Issues().Errors, 1)
			},
		},
		{
			name: "KUBECONFIG with several paths",
			setup: func(t *testing.T, dir string) (string, []string) {
				a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("ctx-a", "default", "https://a.invalid:6443", "admin", "token-a"))
				b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("ctx-b", "default", "https://b.invalid:6443", "admin", "token-b"))
				x := writeKubeconfigFile(t, dir, "x.yaml", tokenKubeconfig("ctx-a", "default", "https://x.invalid:6443", "admin", "token-x"))
				// b is listed again as an extra path: it loads once, as a default.
				return a + string(os.PathListSeparator) + b, []string{b, x}
			},
			check: func(t *testing.T, e env) {
				contexts := e.mgr.ListContexts()
				for ctx, file := range map[string]string{"ctx-a": "a.yaml", "ctx-b": "b.yaml"} {
					kc := contextByName(contexts, ctx)
					testza.AssertNotNil(t, kc)
					testza.AssertEqual(t, filepath.Join(e.dir, file), kc.SourcePath)
					testza.AssertTrue(t, kc.IsDefault)
				}
				cfg, err := e.mgr.restConfigFor("ctx-b")
				testza.AssertNoError(t, err)
				testza.AssertEqual(t, "https://b.invalid:6443", cfg.Host)
				testza.AssertLen(t, e.mgr.ListContexts(), 3, "x.yaml's ctx-a is listed too")
			},
		},
		{
			name: "exec plugin config is preserved, relative command resolved against its file",
			setup: func(t *testing.T, dir string) (string, []string) {
				sub := filepath.Join(dir, "sub")
				testza.AssertNoError(t, os.MkdirAll(sub, 0o700))
				p := writeKubeconfigFile(t, sub, "exec.yaml", `apiVersion: v1
kind: Config
clusters:
- name: c
  cluster: {server: "https://exec.invalid:6443"}
users:
- name: rel
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1
      command: ./bin/cred
      args: ["get-token", "--cluster", "c"]
      env:
      - {name: FOO, value: bar}
      provideClusterInfo: true
      interactiveMode: Never
- name: path
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1beta1
      command: aws
      args: ["eks", "get-token"]
      interactiveMode: IfAvailable
contexts:
- name: exec-rel
  context: {cluster: c, user: rel}
- name: exec-path
  context: {cluster: c, user: path}
`)
				return "", []string{p}
			},
			check: func(t *testing.T, e env) {
				p := filepath.Join(e.dir, "sub", "exec.yaml")
				for _, ctx := range []string{"exec-rel", "exec-path"} {
					cfg, err := e.mgr.restConfigFor(ctx)
					testza.AssertNoError(t, err)
					old := oldRestConfig(t, []string{p}, ctx)
					testza.AssertEqual(t, old.ExecProvider, cfg.ExecProvider)
				}
				cfg, _ := e.mgr.restConfigFor("exec-rel")
				testza.AssertEqual(t, filepath.Join(e.dir, "sub", "bin", "cred"), cfg.ExecProvider.Command)
				testza.AssertEqual(t, []string{"get-token", "--cluster", "c"}, cfg.ExecProvider.Args)
				testza.AssertTrue(t, cfg.ExecProvider.ProvideClusterInfo)
				cfg, _ = e.mgr.restConfigFor("exec-path")
				testza.AssertEqual(t, "aws", cfg.ExecProvider.Command)
			},
		},
		{
			name: "relative certificate paths resolve against their own file, proxy and TLS settings kept",
			setup: func(t *testing.T, dir string) (string, []string) {
				sub := filepath.Join(dir, "sub")
				testza.AssertNoError(t, os.MkdirAll(filepath.Join(sub, "certs"), 0o700))
				for _, f := range []string{"ca.crt", "certs/client.crt", "certs/client.key"} {
					writeKubeconfigFile(t, sub, f, "placeholder")
				}
				p := writeKubeconfigFile(t, sub, "certs.yaml", `apiVersion: v1
kind: Config
clusters:
- name: c
  cluster:
    server: "https://certs.invalid:6443"
    certificate-authority: ca.crt
    tls-server-name: api.internal
    proxy-url: "http://proxy.invalid:3128"
    disable-compression: true
- name: insecure
  cluster:
    server: "https://insecure.invalid:6443"
    insecure-skip-tls-verify: true
users:
- name: u
  user:
    client-certificate: certs/client.crt
    client-key: certs/client.key
contexts:
- name: certs
  context: {cluster: c, user: u}
- name: insecure
  context: {cluster: insecure, user: u}
`)
				return "", []string{p}
			},
			check: func(t *testing.T, e env) {
				sub := filepath.Join(e.dir, "sub")
				p := filepath.Join(sub, "certs.yaml")
				cfg, err := e.mgr.restConfigFor("certs")
				testza.AssertNoError(t, err)
				testza.AssertEqual(t, filepath.Join(sub, "ca.crt"), cfg.TLSClientConfig.CAFile)
				testza.AssertEqual(t, filepath.Join(sub, "certs", "client.crt"), cfg.TLSClientConfig.CertFile)
				testza.AssertEqual(t, filepath.Join(sub, "certs", "client.key"), cfg.TLSClientConfig.KeyFile)
				testza.AssertEqual(t, "api.internal", cfg.TLSClientConfig.ServerName)
				testza.AssertTrue(t, cfg.DisableCompression)
				testza.AssertNotNil(t, cfg.Proxy)
				proxy, err := cfg.Proxy(&http.Request{URL: &url.URL{Scheme: "https", Host: "certs.invalid:6443"}})
				testza.AssertNoError(t, err)
				testza.AssertEqual(t, "http://proxy.invalid:3128", proxy.String())
				testza.AssertEqual(t, oldRestConfig(t, []string{p}, "certs").TLSClientConfig, cfg.TLSClientConfig)

				cfg, err = e.mgr.restConfigFor("insecure")
				testza.AssertNoError(t, err)
				testza.AssertTrue(t, cfg.TLSClientConfig.Insecure)
				testza.AssertEqual(t, oldRestConfig(t, []string{p}, "insecure").TLSClientConfig, cfg.TLSClientConfig)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			kubeconfigEnv, extras := tc.setup(t, dir)
			// Unset KUBECONFIG means ~/.kube/config, inside testenv's home.
			t.Setenv("KUBECONFIG", kubeconfigEnv)
			if kubeconfigEnv == "" {
				testza.AssertNoError(t, os.Unsetenv("KUBECONFIG"))
			}
			mgr := NewManager(func(string, any) {}, nil, noopLogger())
			testza.AssertNoError(t, mgr.LoadKubeconfigs(extras))
			tc.check(t, env{dir: dir, mgr: mgr})
		})
	}
}
