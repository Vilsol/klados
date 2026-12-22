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
	"sync/atomic"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/session"
)

// neighbour is the machine of an owner whose desktop app is in use: its files,
// and one cluster with a volume browser pod of it.
type neighbour struct {
	home string
	id   string
	// writes counts the requests that would change the cluster.
	writes atomic.Int32
}

const nativeState = "state/klados/session-native.json"

// newNeighbour's settings ask for everything the native client must not do:
// the cluster is not read-only, it has an enabled port-forward, orphaned
// volume browser pods are deleted on connect, and the desktop app was last
// connected to it.
func newNeighbour(t *testing.T) *neighbour {
	t.Helper()
	n := &neighbour{home: t.TempDir()}
	api := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 3}, Namespaces: 1, History: 64}).Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && !strings.HasPrefix(r.URL.Path, "/apis/authorization.k8s.io/") {
			n.writes.Add(1)
		}
		if strings.Contains(r.URL.Query().Get("labelSelector"), "klados.io/purpose") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"apiVersion":"v1","kind":"PodList","metadata":{},"items":[{"apiVersion":"v1","kind":"Pod",
				"metadata":{"name":"pvc-browser-x","namespace":"ns-000","labels":{"klados.io/session":"the-desktop-app"}}}]}`)
			return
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
	n := newNeighbour(t)
	before := n.files(t)

	s, err := Start(context.Background())
	testza.AssertNoError(t, err)
	contexts := s.Cluster.ListContexts()
	testza.AssertLen(t, contexts, 1)
	testza.AssertEqual(t, n.id, string(contexts[0].ID))
	// The desktop app's last cluster is not connected to.
	_, err = s.App.ClusterManager().GetConnection(n.id)
	testza.AssertNotNil(t, err)
	testza.AssertNil(t, s.App.PortForwardManager())
	testza.AssertLen(t, s.Plugin.ListPlugins(), 0)
	// Its settings are used.
	testza.AssertEqual(t, "auto", s.Settings.ResolveForCluster(n.id).VolumeBrowser.OrphanCleanupOnStartup)

	scanned := make(chan struct{}, 1)
	defer s.Hub.On("volumebrowser:orphans:"+n.id, func([]byte) { scanned <- struct{}{} })()
	testza.AssertNoError(t, s.Cluster.Connect(n.id))
	testza.AssertNoError(t, s.Cluster.Activate(n.id))
	<-scanned
	testza.AssertNoError(t, s.Config.SetTheme("light"))
	s.Close()

	after := n.files(t)
	var native session.Session
	testza.AssertNotEqual(t, "", after[nativeState])
	testza.AssertNoError(t, json.Unmarshal([]byte(after[nativeState]), &native))
	testza.AssertEqual(t, []string{n.id}, native.ConnectedClusters)
	delete(after, nativeState)
	testza.AssertEqual(t, before, after)
	testza.AssertEqual(t, int32(0), n.writes.Load())
}

// Both ways a write can come: asked for as a user's request, and past
// AppService straight at the cluster.
func TestStart_WritesNothing(t *testing.T) {
	n := newNeighbour(t)
	s, err := Start(context.Background())
	testza.AssertNoError(t, err)
	defer s.Close()
	testza.AssertNoError(t, s.Cluster.Connect(n.id))
	testza.AssertNoError(t, s.App.SetReadOnly(context.Background(), false))

	remove := func(ctx context.Context, id string) error {
		return s.Resource.For(ctx).DeleteResource(id, synthetic.GVRPods, "ns-000", "pod-0000000")
	}
	err = s.App.Serve(context.Background(), cluster.Request{Context: n.id, Write: "deleting a resource"}, remove)
	testza.AssertErrorIs(t, err, services.ErrReadOnly)
	err = remove(context.Background(), n.id)
	_, refused := errors.AsType[*cluster.WriteRefusedError](err)
	testza.AssertTrue(t, refused, "%v", err)
	testza.AssertEqual(t, int32(0), n.writes.Load())

	pod, err := services.Ask(context.Background(), s.App, cluster.Request{Context: n.id}, func(ctx context.Context, id string) (map[string]any, error) {
		return s.Resource.For(ctx).GetResourceRaw(id, synthetic.GVRPods, "ns-000", "pod-0000000")
	})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "Pod", pod["kind"])
}
