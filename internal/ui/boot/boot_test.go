package boot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/session"
)

// neighbour is the machine of an owner whose desktop app is in use: its files,
// and one cluster with a volume browser pod of it.
type neighbour struct {
	home string
	id   string
	// writes counts the requests that would change the cluster, scans those
	// for volume browser pods.
	writes, scans atomic.Int32
	// probed is closed at the first request for Helm releases, which a new
	// connection sends after it has looked for orphans.
	probed chan struct{}
}

const nativeState = "state/klados/session-native.json"

// newNeighbour's settings ask for everything the native client must not do:
// the cluster is not read-only, it has an enabled port-forward, orphaned
// volume browser pods are deleted on connect, and the desktop app was last
// connected to it.
func newNeighbour(t *testing.T) *neighbour {
	t.Helper()
	n := &neighbour{home: t.TempDir(), probed: make(chan struct{})}
	probed := sync.OnceFunc(func() { close(n.probed) })
	api := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 3}, Namespaces: 1, History: 64}).Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && !strings.HasPrefix(r.URL.Path, "/apis/authorization.k8s.io/") {
			n.writes.Add(1)
		}
		if strings.Contains(r.URL.Query().Get("labelSelector"), "klados.io/purpose") {
			n.scans.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"apiVersion":"v1","kind":"PodList","metadata":{},"items":[{"apiVersion":"v1","kind":"Pod",
				"metadata":{"name":"pvc-browser-x","namespace":"ns-000","labels":{"klados.io/session":"the-desktop-app"}}}]}`)
			return
		}
		if strings.HasPrefix(r.URL.Query().Get("fieldSelector"), "type=") {
			probed()
		}
		api.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	for _, k := range []string{"CONFIG", "STATE", "DATA", "CACHE"} {
		t.Setenv("XDG_"+k+"_HOME", filepath.Join(n.home, strings.ToLower(k)))
	}
	kubeconfig := filepath.Join(n.home, "kube", "config")
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(kubeconfig), 0o700))
	testza.AssertNoError(t, synthetic.WriteKubeconfig(kubeconfig, "prod", srv.URL))
	t.Setenv("KUBECONFIG", kubeconfig)
	t.Cleanup(xdg.Reload)
	xdg.Reload()

	mgr := cluster.NewManager(func(string, any) {}, nil, context.Background())
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	n.id = string(mgr.ListContexts()[0].ID)
	for path, content := range map[string]string{
		// From before context ids, so that a start wants to migrate it.
		"config/klados/config.json": `{"theme":"dark","readOnly":false,"clusters":{"prod":{"readOnly":false,"volumeBrowser":{"orphanCleanupOnStartup":"auto"}}},
			"portForwards":{"prod":[{"id":"f","namespace":"ns-000","resource":"pods","targetKind":"Pod","targetName":"pod-0000000","localPort":0,"remotePort":80,"enabled":true}]}}`,
		"state/klados/session.json":                      `{"schemaVersion":1,"connectedClusters":["` + n.id + `"],"lastActiveContext":"` + n.id + `","activeNamespaces":{},"openTabs":[]}`,
		"data/klados/plugins/notes/manifest.json":        `{"schemaVersion":1,"name":"notes","version":"1.0.0","displayName":"Notes","description":"n","minHostVersion":"0.1.0","permissions":{"storage":true}}`,
		"data/klados/plugins/notes/storage.json":         `{"note":"the desktop app's"}`,
		"cache/klados/wasm/host-of-the-app/abc/compiled": "x",
	} {
		p := filepath.Join(n.home, path)
		testza.AssertNoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		testza.AssertNoError(t, os.WriteFile(p, []byte(content), 0o600))
	}
	return n
}

// files is every file of the machine with its content.
func (n *neighbour) files(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	testza.AssertNoError(t, filepath.WalkDir(n.home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		rel, _ := filepath.Rel(n.home, p)
		out[rel] = string(data)
		return err
	}))
	return out
}

func TestStart_IsHarmlessBesideTheDesktopApp(t *testing.T) {
	for _, opt := range []Options{{}, {AllowWrites: true}} {
		t.Run(fmt.Sprintf("%+v", opt), func(t *testing.T) { harmless(t, opt) })
	}
}

func harmless(t *testing.T, opt Options) {
	n := newNeighbour(t)
	before := n.files(t)

	s, err := Start(context.Background(), opt)
	testza.AssertNoError(t, err)
	contexts := s.Cluster.ListContexts()
	testza.AssertLen(t, contexts, 1)
	testza.AssertEqual(t, n.id, string(contexts[0].ID))
	// The desktop app's last cluster is not connected to.
	_, err = s.App.ClusterManager().GetConnection(n.id)
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, string(s.Layers.Get("", "portForwards/"+n.id).File), `"localPort":0`, "shown, and not started")
	testza.AssertLen(t, s.Plugin.ListPlugins(), 0)
	// Its settings are used.
	testza.AssertEqual(t, "auto", s.Settings.ResolveForCluster(n.id).VolumeBrowser.OrphanCleanupOnStartup)

	testza.AssertNoError(t, s.Cluster.Connect(n.id))
	testza.AssertNoError(t, s.Cluster.Activate(n.id))
	<-n.probed
	testza.AssertLen(t, s.App.PortForwardManager().ForwardStates(n.id), 0)
	testza.AssertNoError(t, s.Config.SetTheme("light"))
	testza.AssertNoError(t, s.Layers.Set("", "fontSize", 20))
	s.Close()

	after := n.files(t)
	var native session.Session
	testza.AssertNotEqual(t, "", after[nativeState])
	testza.AssertNoError(t, json.Unmarshal([]byte(after[nativeState]), &native))
	testza.AssertEqual(t, []string{n.id}, native.ConnectedClusters)
	delete(after, nativeState)
	testza.AssertEqual(t, before, after)
	testza.AssertEqual(t, int32(0), n.writes.Load())
	testza.AssertEqual(t, int32(0), n.scans.Load())
}

// Beside a desktop app that has the same plugins open, the client changes
// nothing that they stored, and what is done to them here is kept where the
// desktop app sees it, too.
func TestStart_WithPluginsBesideTheDesktopApp(t *testing.T) {
	n := newNeighbour(t)
	before := n.files(t)
	theirs, err := plugin.Own("notes")
	testza.AssertNoError(t, err)
	defer theirs.Release()

	s, err := Start(context.Background(), Options{Plugins: true})
	testza.AssertNoError(t, err)
	infos := s.Plugin.ListPlugins()
	testza.AssertLen(t, infos, 1)
	testza.AssertEqual(t, "active", infos[0].Status)
	testza.AssertLen(t, infos[0].ConflictWarnings, 1)
	note, err := s.Plugin.GetPluginStorageKey("notes", "note")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "the desktop app's", note)
	testza.AssertErrorIs(t, s.Plugin.SetPluginStorageKey("notes", "note", "x"), plugin.ErrNotOwner)
	testza.AssertNoError(t, s.Plugin.DisablePlugin("notes"))
	s.Close()

	after := n.files(t)
	testza.AssertContains(t, after["config/klados/plugins.json"], `"disabled": [
    "notes"
  ]`)
	for _, own := range []string{nativeState, "config/klados/plugins.json", "config/klados/plugins.json.lock", "data/klados/plugin-owners/notes.lock"} {
		delete(after, own)
	}
	testza.AssertEqual(t, before, after)
}

// What the desktop app saves meanwhile counts here too: a cluster that it makes
// read-only, a kubeconfig that it adds.
func TestStart_FollowsTheDesktopApp(t *testing.T) {
	n := newNeighbour(t)
	s, err := Start(context.Background(), Options{AllowWrites: true})
	testza.AssertNoError(t, err)
	defer s.Close()
	testza.AssertNoError(t, s.Cluster.Connect(n.id))
	followed := make(chan struct{}, 1)
	defer s.Hub.On("config:followed", func([]byte) { followed <- struct{}{} })()

	more := filepath.Join(n.home, "kube", "more")
	testza.AssertNoError(t, synthetic.WriteKubeconfig(more, "another", "http://127.0.0.1:1"))
	desktop, err := config.Load()
	testza.AssertNoError(t, err)
	on := true
	testza.AssertNoError(t, desktop.Update(func(c *config.Config) {
		c.Clusters[n.id] = &config.ClusterPrefs{ReadOnly: &on}
		c.KubeconfigPaths = []string{more}
	}))
	<-followed
	testza.AssertLen(t, s.Cluster.ListContexts(), 2)
	testza.AssertErrorIs(t, s.Resource.DeleteResource(n.id, synthetic.GVRPods, "ns-000", "pod-0000000"), services.ErrReadOnly)
	testza.AssertEqual(t, int32(0), n.writes.Load())

	off := false
	testza.AssertNoError(t, desktop.Update(func(c *config.Config) { c.Clusters[n.id].ReadOnly, c.KubeconfigPaths = &off, nil }))
	<-followed
	testza.AssertLen(t, s.Cluster.ListContexts(), 1)
	testza.AssertNoError(t, s.Resource.DeleteResource(n.id, synthetic.GVRPods, "ns-000", "pod-0000000"))
}

// Both ways a write can come: through a service, and past them all straight
// at the cluster.
func TestStart_WritesNothing(t *testing.T) {
	n := newNeighbour(t)
	s, err := Start(context.Background(), Options{})
	testza.AssertNoError(t, err)
	defer s.Close()
	testza.AssertNoError(t, s.Cluster.Connect(n.id))
	testza.AssertNoError(t, s.App.SetReadOnly(context.Background(), false))

	err = s.Resource.DeleteResource(n.id, synthetic.GVRPods, "ns-000", "pod-0000000")
	testza.AssertErrorIs(t, err, services.ErrReadOnly)
	err = s.App.ClusterManager().DeleteNamespace(cluster.Writing(context.Background(), nil), n.id, "ns-000")
	_, refused := errors.AsType[*cluster.WriteRefusedError](err)
	testza.AssertTrue(t, refused, "%v", err)
	testza.AssertEqual(t, int32(0), n.writes.Load())

	pod, err := services.Ask(context.Background(), s.App, cluster.Request{Context: n.id}, func(ctx context.Context, id string) (map[string]any, error) {
		return s.Resource.For(ctx).GetResourceRaw(id, synthetic.GVRPods, "ns-000", "pod-0000000")
	})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "Pod", pod["kind"])
}

// Started to change clusters, it changes those that are not read-only in the
// user's settings.
func TestStart_AllowWrites(t *testing.T) {
	n := newNeighbour(t)
	s, err := Start(context.Background(), Options{AllowWrites: true})
	testza.AssertNoError(t, err)
	defer s.Close()
	testza.AssertNoError(t, s.Cluster.Connect(n.id))

	readOnly := func(on bool) {
		testza.AssertNoError(t, s.Settings.Update(func(c *config.Config) { c.Clusters[n.id].ReadOnly = &on }))
	}
	readOnly(true)
	del := func() error { return s.Resource.DeleteResource(n.id, synthetic.GVRPods, "ns-000", "pod-0000000") }
	testza.AssertErrorIs(t, del(), services.ErrReadOnly)
	testza.AssertEqual(t, int32(0), n.writes.Load())
	readOnly(false)
	testza.AssertNoError(t, del())
	testza.AssertEqual(t, int32(1), n.writes.Load())
}
