package cluster

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/client-go/tools/clientcmd"
)

// clusterOnlyContext defines a context and its cluster but not its user.
func clusterOnlyContext(ctxName, clusterName, server, userName string) string {
	return `apiVersion: v1
kind: Config
clusters:
- name: ` + clusterName + `
  cluster: {server: "` + server + `"}
contexts:
- name: ` + ctxName + `
  context: {cluster: ` + clusterName + `, user: ` + userName + `}
`
}

func mkdir(t *testing.T, parts ...string) string {
	t.Helper()
	d := filepath.Join(parts...)
	testza.AssertNoError(t, os.MkdirAll(d, 0o700))
	return d
}

// A classic split layout resolves exactly as client-go's merged loading does
// when every name is unique across the files.
func TestSplitKubeconfig_MatchesClientGoMergedLoading(t *testing.T) {
	dir := t.TempDir()
	clustersDir := mkdir(t, dir, "clusters")
	usersDir := mkdir(t, dir, "users")
	contextsDir := mkdir(t, dir, "contexts")
	mkdir(t, usersDir, "certs")
	writeKubeconfigFile(t, clustersDir, "ca.crt", "placeholder")
	writeKubeconfigFile(t, usersDir, "certs/client.crt", "placeholder")
	writeKubeconfigFile(t, usersDir, "certs/client.key", "placeholder")

	clusters := writeKubeconfigFile(t, clustersDir, "clusters.yaml", `apiVersion: v1
kind: Config
clusters:
- name: file-ca
  cluster:
    server: "https://file-ca.invalid:6443"
    certificate-authority: ca.crt
- name: data-ca
  cluster:
    server: "https://data-ca.invalid:6443"
    certificate-authority-data: cGxhY2Vob2xkZXI=
    tls-server-name: api.internal
`)
	users := writeKubeconfigFile(t, usersDir, "users.yaml", `apiVersion: v1
kind: Config
users:
- name: token-user
  user: {token: split-token}
- name: cert-user
  user:
    client-certificate: certs/client.crt
    client-key: certs/client.key
- name: exec-user
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1
      command: ./bin/cred
      args: ["get-token"]
      env:
      - {name: FOO, value: bar}
      provideClusterInfo: true
      interactiveMode: Never
`)
	contexts := writeKubeconfigFile(t, contextsDir, "contexts.yaml", `apiVersion: v1
kind: Config
contexts:
- name: token
  context: {cluster: file-ca, user: token-user}
- name: cert
  context: {cluster: file-ca, user: cert-user}
- name: exec
  context: {cluster: data-ca, user: exec-user}
`)
	t.Setenv("KUBECONFIG", strings.Join([]string{contexts, clusters, users}, string(os.PathListSeparator)))

	mgr := NewManager(func(string, any) {}, nil, noopLogger())
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	testza.AssertEqual(t, KubeconfigIssues{Errors: []SourceError{}, Shadowed: []ShadowedContext{}}, mgr.Issues())

	for _, name := range []string{"token", "cert", "exec"} {
		cfg, err := mgr.restConfigFor(name)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, oldRestConfig(t, nil, name), cfg, name)
		kc := contextByName(mgr.ListContexts(), name)
		testza.AssertEqual(t, clusters, kc.ClusterSourcePath)
		testza.AssertEqual(t, users, kc.UserSourcePath)
	}

	// Relative paths of borrowed definitions resolve against their own file.
	cfg, _ := mgr.restConfigFor("cert")
	testza.AssertEqual(t, filepath.Join(clustersDir, "ca.crt"), cfg.TLSClientConfig.CAFile)
	testza.AssertEqual(t, filepath.Join(usersDir, "certs", "client.crt"), cfg.TLSClientConfig.CertFile)
	testza.AssertEqual(t, filepath.Join(usersDir, "certs", "client.key"), cfg.TLSClientConfig.KeyFile)
	cfg, _ = mgr.restConfigFor("exec")
	testza.AssertEqual(t, filepath.Join(usersDir, "bin", "cred"), cfg.ExecProvider.Command)
	testza.AssertEqual(t, []byte("placeholder"), cfg.TLSClientConfig.CAData)
	cfg, _ = mgr.restConfigFor("token")
	testza.AssertTrue(t, cfg.BearerToken == "split-token", "borrowed token is used")
}

func TestBorrowedUser_RefreshedAuthProviderTokenGoesToTheUsersFile(t *testing.T) {
	dir := t.TempDir()
	users := writeKubeconfigFile(t, dir, "users.yaml", `apiVersion: v1
kind: Config
users:
- name: oidc-user
  user:
    auth-provider:
      name: oidc
      config: {client-id: klados-test, id-token: old-id-token}
`)
	ctxFile := writeKubeconfigFile(t, dir, "ctx.yaml", clusterOnlyContext("oidc", "c", "https://oidc.invalid:6443", "oidc-user"))

	mgr := NewManager(func(string, any) {}, nil, noopLogger())
	testza.AssertNoError(t, mgr.LoadKubeconfigs([]string{ctxFile, users}))
	cfg, err := mgr.restConfigFor("oidc")
	testza.AssertNoError(t, err)
	testza.AssertNotNil(t, cfg.AuthConfigPersister)
	testza.AssertNoError(t, cfg.AuthConfigPersister.Persist(map[string]string{"client-id": "klados-test", "id-token": "new-id-token"}))

	written, err := clientcmd.LoadFromFile(users)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, written.AuthInfos["oidc-user"].AuthProvider.Config["id-token"] == "new-id-token", "the user's own file gets the refreshed token")
	ctxCfg, err := clientcmd.LoadFromFile(ctxFile)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, ctxCfg.AuthInfos, 0)
}

// A connected context whose borrowed user disappears or becomes ambiguous is
// disconnected and listed with the error; it never reconnects with another
// definition.
func TestReload_BorrowedDefinitionGoneOrAmbiguous(t *testing.T) {
	cases := []struct {
		name    string
		change  func(t *testing.T, dir, a, b string) []string
		message string
	}{
		{"user file removed", func(t *testing.T, dir, a, b string) []string {
			return []string{a}
		}, `user "admin" is not defined in any loaded kubeconfig`},
		{"user file unreadable", func(t *testing.T, dir, a, b string) []string {
			testza.AssertNoError(t, os.WriteFile(b, []byte("clusters: [::: oops\n"), 0o600))
			return []string{a, b}
		}, `user "admin" is not defined in any loaded kubeconfig`},
		{"second definition added", func(t *testing.T, dir, a, b string) []string {
			c := writeKubeconfigFile(t, dir, "c.yaml", tokenKubeconfig("ctx-c", "cluster-c", "https://c.invalid:6443", "admin", "token-c"))
			return []string{a, b, c}
		}, `is defined in several others`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			a := writeKubeconfigFile(t, dir, "a.yaml", clusterOnlyContext("split", "cluster-a", "https://a.invalid:6443", "admin"))
			b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("ctx-b", "cluster-b", "https://b.invalid:6443", "admin", "token-b"))
			mgr := NewManager(func(string, any) {}, nil, noopLogger())
			testza.AssertNoError(t, mgr.LoadKubeconfigs([]string{a, b}))
			testza.AssertNoError(t, mgr.Connect(context.Background(), "split"))

			changed := mgr.ReloadKubeconfigs(tc.change(t, dir, a, b))

			testza.AssertFalse(t, strings.Contains(strings.Join(changed, ","), "split"), "not handed back for a reconnect")
			_, err := mgr.GetConnection("split")
			testza.AssertNotNil(t, err, "the connection is closed")
			testza.AssertNotNil(t, contextByName(mgr.ListContexts(), "split"), "the context stays listed")
			var found bool
			for _, e := range mgr.Issues().Errors {
				if e.Context == "split" {
					found = true
					testza.AssertContains(t, e.Error, tc.message)
				}
			}
			testza.AssertTrue(t, found)
		})
	}
}
