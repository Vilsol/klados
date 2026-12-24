//go:build e2e

// Package e2e holds end-to-end checks that drive a built klados binary.
// Run them with `mise run e2e:migration`, which builds the binary and sets
// KLADOS_E2E_BIN.
package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) {
	testenv.Main(m)
}

// The fake cluster's context (fakecluster.Context).
const fakeContext = "FAKE-synthetic-cluster"

const oldConfig = `{
  "theme": "dark",
  "kubeconfigPaths": [],
  "terminalWebGL": false,
  "clusters": {
    "FAKE-synthetic-cluster": {
      "displayName": "Fake",
      "favoriteNamespaces": ["ns-0"],
      "realtime": {"loading": {"metadataFirst": true}},
      "futureClusterSetting": 1
    },
    "arn:aws:eks:eu-west-1:123456789012:cluster/gone": {"readOnly": true}
  },
  "metrics": {"FAKE-synthetic-cluster": {"prometheusUrl": "http://127.0.0.1:9"}},
  "startupBehavior": "specific",
  "startupCluster": "FAKE-synthetic-cluster",
  "futureTopLevel": {"kept": true}
}
`

const oldSession = `{
  "connectedClusters": ["FAKE-synthetic-cluster", "arn:aws:eks:eu-west-1:123456789012:cluster/gone"],
  "lastActiveContext": "FAKE-synthetic-cluster",
  "activeNamespaces": {"FAKE-synthetic-cluster": "ns-1"},
  "openTabs": [
    {"clusterContext": "arn:aws:eks:eu-west-1:123456789012:cluster/gone", "gvr": "core.v1.pods", "namespace": "", "name": ""},
    {"clusterContext": "FAKE-synthetic-cluster", "gvr": "core.v1.pods", "namespace": "ns-1", "name": ""}
  ],
  "activeTab": 1,
  "sidebarCollapsed": false,
  "terminalFontSize": 14,
  "window": {"x": 0, "y": 0, "width": 1280, "height": 800}
}
`

type server struct {
	cmd  *exec.Cmd
	addr string
	done chan struct{}
}

// start runs `klados serve --fake-cluster` over state with a scrubbed
// environment: a throwaway HOME, no kubeconfig, no display, no session bus.
func start(t *testing.T, bin, state string) *server {
	return startSpec(t, bin, state, "pods=20,churn=0")
}

func startSpec(t *testing.T, bin, state, spec string) *server {
	t.Helper()
	home := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, bin, "serve", "--fake-cluster", spec, "--fake-cluster-state", state, "--addr", "127.0.0.1:0")
	cmd.Env = []string{"HOME=" + home, "TMPDIR=" + home, "PATH=/usr/bin:/bin"}
	out, err := cmd.StdoutPipe()
	testza.AssertNoError(t, err)
	cmd.Stderr = cmd.Stdout
	testza.AssertNoError(t, cmd.Start())
	s := &server{cmd: cmd, done: make(chan struct{})}
	t.Cleanup(func() { s.stop(t) })

	ready := make(chan string, 1)
	started := regexp.MustCompile(`server started addr=(\S+)`)
	ansi := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	go func() {
		defer close(s.done)
		sc := bufio.NewScanner(out)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			line := ansi.ReplaceAllString(sc.Text(), "")
			t.Log(line)
			if m := started.FindStringSubmatch(line); m != nil {
				select {
				case ready <- m[1]:
				default:
				}
			}
		}
		_, _ = io.Copy(io.Discard, out)
	}()
	select {
	case s.addr = <-ready:
	case <-s.done:
		t.Fatal("klados exited before it was ready")
	case <-time.After(60 * time.Second):
		t.Fatal("klados not ready after 60s")
	}
	return s
}

func (s *server) stop(t *testing.T) {
	if s.cmd.ProcessState != nil {
		return
	}
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-s.done:
	case <-time.After(15 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.done
	}
	_ = s.cmd.Wait()
}

func (s *server) client() *connect.Client {
	return connect.NewClient(connecthttp.NewTransport(http.DefaultClient, "http://"+s.addr))
}

func readJSON(t *testing.T, p string) map[string]json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(p)
	testza.AssertNoError(t, err)
	var m map[string]json.RawMessage
	testza.AssertNoError(t, json.Unmarshal(data, &m))
	return m
}

func decode[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var v T
	testza.AssertNoError(t, json.Unmarshal(raw, &v))
	return v
}

// The first start of this version over a config.json and a session.json an
// older version wrote: both files are backed up and moved to context ids,
// the session reconnects the last context by its id, and the API serves the
// state under the id.
func TestMigration_FakeClusterServe(t *testing.T) {
	bin := os.Getenv("KLADOS_E2E_BIN")
	if bin == "" {
		t.Fatal("KLADOS_E2E_BIN is not set; run `mise run e2e:migration`")
	}
	state := t.TempDir()
	cfgPath := filepath.Join(state, "config", "klados", "config.json")
	sessPath := filepath.Join(state, "state", "klados", "session.json")
	for p, data := range map[string]string{cfgPath: oldConfig, sessPath: oldSession} {
		testza.AssertNoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		testza.AssertNoError(t, os.WriteFile(p, []byte(data), 0o644))
	}

	s := start(t, bin, state)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	cfgFile := readJSON(t, cfgPath)
	testza.AssertEqual(t, "1", string(cfgFile["schemaVersion"]))
	known := decode[[]struct{ ID, Name string }](t, cfgFile["knownContexts"])
	testza.AssertLen(t, known, 1)
	testza.AssertEqual(t, fakeContext, known[0].Name)
	id := known[0].ID
	testza.AssertTrue(t, regexp.MustCompile(`^k[0-9a-f]{10}$`).MatchString(id), id)

	clusters := decode[map[string]map[string]any](t, cfgFile["clusters"])
	testza.AssertEqual(t, []string{id}, keys(clusters))
	testza.AssertEqual(t, "Fake", clusters[id]["displayName"])
	testza.AssertEqual(t, float64(1), clusters[id]["futureClusterSetting"])
	testza.AssertEqual(t, `"`+id+`"`, string(cfgFile["startupCluster"]))
	testza.AssertEqual(t, []string{id}, keys(decode[map[string]any](t, cfgFile["metrics"])))
	testza.AssertEqual(t, `{"kept":true}`, compact(t, cfgFile["futureTopLevel"]))
	legacy := decode[map[string]map[string]any](t, cfgFile["legacyContexts"])
	testza.AssertEqual(t, map[string]any{"readOnly": true}, legacy["arn:aws:eks:eu-west-1:123456789012:cluster/gone"]["cluster"])
	bak, err := os.ReadFile(cfgPath + ".bak")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, oldConfig, string(bak))

	sessFile := readJSON(t, sessPath)
	testza.AssertEqual(t, "1", string(sessFile["schemaVersion"]))
	testza.AssertEqual(t, `["`+id+`"]`, compact(t, sessFile["connectedClusters"]))
	testza.AssertEqual(t, `"`+id+`"`, string(sessFile["lastActiveContext"]))
	testza.AssertEqual(t, `{"`+id+`":"ns-1"}`, compact(t, sessFile["activeNamespaces"]))
	tabs := decode[[]map[string]any](t, sessFile["openTabs"])
	testza.AssertLen(t, tabs, 1)
	testza.AssertEqual(t, id, tabs[0]["clusterContext"])
	testza.AssertEqual(t, "0", string(sessFile["activeTab"]))
	bak, err = os.ReadFile(sessPath + ".bak")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, oldSession, string(bak))

	// What the frontend reads: GetConfig and GetSession as stored, by id;
	// it addresses the context by id.
	client := s.client()
	cfgRes, err := kladosv1connect.NewConfigServiceClient(client).GetConfig(ctx, &kladosv1.EmptyRequest{})
	testza.AssertNoError(t, err)
	served := decode[struct {
		Clusters       map[string]struct{ DisplayName string }
		StartupCluster string
	}](t, cfgRes.GetResultJson())
	testza.AssertEqual(t, "Fake", served.Clusters[id].DisplayName)
	testza.AssertEqual(t, id, served.StartupCluster)
	prefs, err := kladosv1connect.NewConfigServiceClient(client).GetResolvedPrefs(ctx, &kladosv1.ContextRequest{Context: id})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"ns-0"}, decode[struct{ FavoriteNamespaces []string }](t, prefs.GetResultJson()).FavoriteNamespaces)
	sessRes, err := kladosv1connect.NewAppServiceClient(client).GetSession(ctx, &kladosv1.EmptyRequest{})
	testza.AssertNoError(t, err)
	gotSess := decode[struct {
		ConnectedClusters []string
		ActiveNamespaces  map[string]string
		OpenTabs          []struct{ ClusterContext string }
	}](t, sessRes.GetResultJson())
	testza.AssertEqual(t, []string{id}, gotSess.ConnectedClusters)
	testza.AssertEqual(t, "ns-1", gotSess.ActiveNamespaces[id])
	testza.AssertEqual(t, id, gotSess.OpenTabs[0].ClusterContext)
	ns, err := kladosv1connect.NewClusterServiceClient(client).GetActiveNamespace(ctx, &kladosv1.ContextRequest{Context: id})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "ns-1", ns.GetNamespace())

	// The startup reconnect found the context by its migrated id.
	deadline := time.Now().Add(30 * time.Second)
	for {
		list, err := kladosv1connect.NewClusterServiceClient(client).ListContexts(ctx, &kladosv1.EmptyRequest{})
		testza.AssertNoError(t, err)
		contexts := decode[[]struct {
			Name   string
			Status int
		}](t, list.GetResultJson())
		if len(contexts) == 1 && contexts[0].Status == 2 { // cluster.StatusConnected
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the context did not reconnect: %s", list.GetResultJson())
		}
		time.Sleep(200 * time.Millisecond)
	}

	// A second start changes neither file's migrated state, and backs up
	// nothing again.
	s.stop(t)
	before := readJSON(t, cfgPath)
	s = start(t, bin, state)
	_, err = kladosv1connect.NewConfigServiceClient(s.client()).GetConfig(ctx, &kladosv1.EmptyRequest{})
	testza.AssertNoError(t, err)
	after := readJSON(t, cfgPath)
	for _, key := range []string{"schemaVersion", "clusters", "metrics", "startupCluster", "legacyContexts", "futureTopLevel"} {
		testza.AssertEqual(t, compact(t, before[key]), compact(t, after[key]), key)
	}
	// The fake cluster listens on another port each start; the id stays.
	testza.AssertEqual(t, id, decode[[]struct{ ID string }](t, after["knownContexts"])[0].ID)
	s.stop(t)
	entries, err := os.ReadDir(filepath.Dir(cfgPath))
	testza.AssertNoError(t, err)
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "config.json") {
			names = append(names, e.Name())
		}
	}
	testza.AssertEqual(t, []string{"config.json", "config.json.bak", "config.json.lock"}, names)
}

func keys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func compact(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var v any
	testza.AssertNoError(t, json.Unmarshal(raw, &v))
	out, err := json.Marshal(v)
	testza.AssertNoError(t, err)
	return string(out)
}

// One switch skipped TLS verification for every cluster. It stays for the
// contexts there are now, one by one, and what comes later is checked; an older
// klados that reads the file finds no switch.
func TestMigration_SkipTLSVerify(t *testing.T) {
	bin := os.Getenv("KLADOS_E2E_BIN")
	if bin == "" {
		t.Fatal("KLADOS_E2E_BIN is not set; run `mise run e2e:migration`")
	}
	for name, old := range map[string]string{
		"from before context ids": `{"insecureSkipTLSVerify":true,"clusters":{"FAKE-synthetic-cluster":{"displayName":"Fake"}}}`,
		"with context ids":        `{"schemaVersion":1,"insecureSkipTLSVerify":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			state := t.TempDir()
			cfgPath := filepath.Join(state, "config", "klados", "config.json")
			testza.AssertNoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
			testza.AssertNoError(t, os.WriteFile(cfgPath, []byte(old), 0o600))
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()

			type listed struct{ ID, Name, DisplayName, Unverified string }
			run := func(spec string) (contexts map[string]listed, notice string, clusters kladosv1connect.ClusterServiceClient, stop func()) {
				s := startSpec(t, bin, state, spec)
				clusters = kladosv1connect.NewClusterServiceClient(s.client())
				list, err := clusters.ListContexts(ctx, &kladosv1.EmptyRequest{})
				testza.AssertNoError(t, err)
				contexts = map[string]listed{}
				for _, c := range decode[[]listed](t, list.GetResultJson()) {
					contexts[c.Name] = c
				}
				issues, err := clusters.ListKubeconfigIssues(ctx, &kladosv1.EmptyRequest{})
				testza.AssertNoError(t, err)
				return contexts, decode[struct{ TLSNotice string }](t, issues.GetResultJson()).TLSNotice, clusters, func() { s.stop(t) }
			}
			contexts, notice, clusters, stop := run("pods=20,churn=0,tls=true")
			testza.AssertEqual(t, "settings", contexts[fakeContext].Unverified)
			testza.AssertContains(t, notice, "does not check the certificate of "+contexts[fakeContext].DisplayName)
			file := readJSON(t, cfgPath)
			testza.AssertNil(t, file["insecureSkipTLSVerify"])
			testza.AssertEqual(t, true, decode[map[string]map[string]any](t, file["clusters"])[contexts[fakeContext].ID]["insecureSkipTLSVerify"])
			_, err := clusters.DismissTLSNotice(ctx, &kladosv1.EmptyRequest{})
			testza.AssertNoError(t, err)
			stop()

			// Another kubeconfig, with a cluster that was not there.
			contexts, notice, _, stop = run("pods=20,churn=0,tls=true,twin_kubeconfig=true")
			defer stop()
			testza.AssertEqual(t, "", contexts[synthetic.TwinContext].Unverified)
			testza.AssertEqual(t, "", notice)
		})
	}
}
