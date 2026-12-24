package cluster

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
)

// checked makes a kubeconfig as clustertest writes it one of clusters whose
// certificate is checked: it is for example.com, of an authority nobody knows.
func checked(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.WriteFile(path, []byte(strings.ReplaceAll(string(data), "insecure-skip-tls-verify: true", "tls-server-name: example.com")), 0o600))
	return path
}

// Nobody vouches for the certificates of the two clusters here.
func TestSkipTLSVerify_OfOneCluster(t *testing.T) {
	apiHome, apiProd := clustertest.Serve(t, syntheticAPI()), clustertest.Serve(t, syntheticAPI())
	t.Setenv("KUBECONFIG", checked(t, clustertest.Kubeconfig(t, "{token: T}", map[string]string{"home": apiHome.URL(), "prod": apiProd.URL()})))
	log := &eventLog{}
	m := NewManager(log.emit, nil, noopLogger())
	m.QuickMonitorForTest()
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	t.Cleanup(func() { _ = m.DisconnectAll() })
	fixture := func(name string) linkFixture { return linkFixture{m: m, log: log, id: string(onlyID(t, m, name))} }
	home, prod := fixture("home"), fixture("prod")
	refused := func(f linkFixture) {
		t.Helper()
		f.await(t, StatusError)
		_, p := m.ConnectionState(f.id)
		testza.AssertEqual(t, ProblemCertificate, p.Kind)
		testza.AssertContains(t, p.Message, "its certificate is not trusted: x509: certificate signed by unknown authority")
		err := f.listPods(context.Background())
		down, ok := errors.AsType[*UnavailableError](err)
		testza.AssertTrue(t, ok, "%v", err)
		testza.AssertEqual(t, ProblemCertificate, down.Problem.Kind)
		testza.AssertContains(t, err.Error(), `klados does not trust cluster "`+m.DisplayName(f.id)+`": 127.`)
		kc, _ := m.LookupContext(ContextID(f.id))
		testza.AssertEqual(t, Unverified(""), kc.Unverified)
	}
	reconnect := func(f linkFixture) {
		t.Helper()
		testza.AssertNoError(t, m.Disconnect(f.id))
		testza.AssertNoError(t, m.Connect(context.Background(), f.id))
	}
	reconnect(home)
	reconnect(prod)
	refused(home)
	refused(prod)

	stale, changed := m.SetSkipTLSVerify(map[string]bool{home.id: true})
	testza.AssertEqual(t, []string{home.id}, stale)
	testza.AssertTrue(t, changed)
	reconnect(home)
	home.await(t, StatusConnected)
	testza.AssertNoError(t, home.listPods(context.Background()))
	kc, _ := m.LookupContext(ContextID(home.id))
	testza.AssertEqual(t, UnverifiedBySettings, kc.Unverified)
	refused(prod)
	reconnect(prod)
	refused(prod)

	stale, changed = m.SetSkipTLSVerify(map[string]bool{home.id: true})
	testza.AssertEqual(t, 0, len(stale))
	testza.AssertFalse(t, changed)

	stale, _ = m.SetSkipTLSVerify(nil)
	testza.AssertEqual(t, []string{home.id}, stale)
	reconnect(home)
	refused(home)
}

// A connection that was dialled for the setting of before is made again.
func TestSkipTLSVerify_ChangedWhileConnecting(t *testing.T) {
	api := clustertest.Serve(t, syntheticAPI())
	t.Setenv("KUBECONFIG", checked(t, clustertest.Kubeconfig(t, "{}", map[string]string{"home": api.URL()})))
	m := NewManager(func(string, any) {}, nil, noopLogger())
	m.QuickMonitorForTest()
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "home"))
	m.SetSkipTLSVerify(map[string]bool{id: true})
	m.afterDial = func() {
		stale, _ := m.SetSkipTLSVerify(nil)
		testza.AssertEqual(t, 0, len(stale), "there is no connection yet")
	}
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	defer func() { _ = m.DisconnectAll() }()
	conn, err := m.GetConnection(id)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, conn.Config.Insecure)
	testza.AssertEqual(t, Unverified(""), conn.Unverified)
}

// insecure-skip-tls-verify of the kubeconfig is what kubectl makes of it, and no
// setting of klados.
func TestSkipTLSVerify_OfTheKubeconfig(t *testing.T) {
	api := clustertest.Serve(t, syntheticAPI())
	f := func() linkFixture {
		t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"lab": api.URL()}))
		m := NewManager(func(string, any) {}, nil, noopLogger())
		m.QuickMonitorForTest()
		testza.AssertNoError(t, m.LoadKubeconfigs(nil))
		return linkFixture{m: m, id: string(onlyID(t, m, "lab"))}
	}()
	testza.AssertNoError(t, f.m.Connect(context.Background(), f.id))
	defer func() { _ = f.m.DisconnectAll() }()
	f.await(t, StatusConnected)
	kc, _ := f.m.LookupContext(ContextID(f.id))
	testza.AssertEqual(t, UnverifiedByKubeconfig, kc.Unverified)
	for _, on := range []bool{true, false} {
		stale, _ := f.m.SetSkipTLSVerify(map[string]bool{f.id: on})
		testza.AssertEqual(t, 0, len(stale), "it changes nothing there")
	}
}

func TestVerifiedContexts(t *testing.T) {
	const one = `apiVersion: v1
kind: Config
clusters:
- {name: tls, cluster: {server: "https://tls.invalid"}}
- {name: plain, cluster: {server: "HTTP://plain.invalid"}}
- {name: exempt, cluster: {server: "https://exempt.invalid", insecure-skip-tls-verify: true}}
contexts:
- {name: tls, context: {cluster: tls}}
- {name: plain, context: {cluster: plain}}
- {name: exempt, context: {cluster: exempt}}
- {name: lost, context: {cluster: nowhere}}
`
	context := func(name string) string {
		return fmt.Sprintf("apiVersion: v1\nkind: Config\nclusters:\n- {name: c, cluster: {server: \"https://%[1]s.invalid\"}}\ncontexts:\n- {name: %[1]s, context: {cluster: c}}\n", name)
	}
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	t.Setenv("KUBECONFIG", writeKubeconfigFile(t, dir, "one", one))
	listed := []string{path("broken"), path("gone"), path("other"), path("emptied"), path("half"), path("never")}
	for _, name := range []string{"broken", "gone", "other", "emptied", "half", "unlisted"} {
		writeKubeconfigFile(t, dir, name, context(name))
	}
	m := NewManager(func(string, any) {}, nil, noopLogger())
	testza.AssertNoError(t, m.LoadKubeconfigs(append(listed, path("unlisted"))))
	all := map[string]string{}
	for _, kc := range m.ListContexts() {
		all[string(kc.ID)] = kc.Name
	}

	testza.AssertNoError(t, os.Remove(path("gone")))
	writeKubeconfigFile(t, dir, "broken", "{")
	writeKubeconfigFile(t, dir, "never", "{")
	writeKubeconfigFile(t, dir, "half", "")                      // read in the middle of a rewrite
	writeKubeconfigFile(t, dir, "other", context("replacement")) // its context is gone, and the new one is there now
	writeKubeconfigFile(t, dir, "emptied", "apiVersion: v1\nkind: Config\nusers:\n- {name: u, user: {}}\n")
	testza.AssertNoError(t, m.LoadKubeconfigs(listed))
	for _, kc := range m.ListContexts() {
		all[string(kc.ID)] = kc.Name
	}
	ids, unread := m.VerifiedContexts()
	var names []string
	for _, id := range ids {
		names = append(names, all[id])
	}
	testza.AssertEqual(t, []string{"lost", "tls", "replacement", "broken", "gone", "half"}, names)
	testza.AssertEqual(t, []string{path("never")}, unread)
}
