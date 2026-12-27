package fakecluster

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/fakecluster/podexec"
	"github.com/Vilsol/klados/internal/fakecluster/podlogs"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

func TestFakeClusterControl(t *testing.T) {
	c := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 3}, Namespaces: 1})
	srv := httptest.NewServer(handler(c, podlogs.New(), podexec.New()))
	defer srv.Close()

	post := func(op, gvr, index string) int {
		res, err := http.Post(srv.URL+"/klados-fake/"+op+"?gvr="+gvr+"&index="+index, "", nil)
		testza.AssertNoError(t, err)
		_ = res.Body.Close()
		return res.StatusCode
	}
	get := func(name string) (int, map[string]any) {
		res, err := http.Get(srv.URL + "/api/v1/namespaces/ns-000/pods/" + name)
		testza.AssertNoError(t, err)
		defer res.Body.Close()
		var obj map[string]any
		_ = json.NewDecoder(res.Body).Decode(&obj)
		return res.StatusCode, obj
	}
	restarts := func(obj map[string]any) any {
		return obj["status"].(map[string]any)["containerStatuses"].([]any)[0].(map[string]any)["restartCount"]
	}

	testza.AssertEqual(t, http.StatusNoContent, post("update", synthetic.GVRPods, "0"))
	code, obj := get("pod-0000000")
	testza.AssertEqual(t, http.StatusOK, code)
	testza.AssertEqual(t, float64(1), restarts(obj))

	testza.AssertEqual(t, http.StatusNoContent, post("delete", synthetic.GVRPods, "1"))
	code, _ = get("pod-0000001")
	testza.AssertEqual(t, http.StatusNotFound, code)

	testza.AssertEqual(t, http.StatusNoContent, post("create", synthetic.GVRPods, "3"))
	code, _ = get("pod-0000003")
	testza.AssertEqual(t, http.StatusOK, code)

	testza.AssertEqual(t, http.StatusNoContent, post("delete-unseen", synthetic.GVRPods, "2"))
	code, _ = get("pod-0000002")
	testza.AssertEqual(t, http.StatusNotFound, code)

	testza.AssertEqual(t, http.StatusNotFound, post("explode", synthetic.GVRPods, "0"))
	testza.AssertEqual(t, http.StatusBadRequest, post("update", synthetic.GVRPods, "x"))
	testza.AssertEqual(t, http.StatusBadRequest, post("update", synthetic.GVRPods, "9"))
	testza.AssertEqual(t, http.StatusBadRequest, post("update", "core.v1.serviceaccounts", "0"))

	res, err := http.Get(srv.URL + "/klados-fake/update?gvr=" + synthetic.GVRPods + "&index=0")
	testza.AssertNoError(t, err)
	_ = res.Body.Close()
	testza.AssertEqual(t, http.StatusNotFound, res.StatusCode)
}

// GET /klados-fake/stats is what the fake API server served, by request
// kind, for browser checks.
func TestFakeClusterStats(t *testing.T) {
	c := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRSecrets: 4}, HelmSecrets: 2, HelmPayloadBytes: 1024, Namespaces: 1})
	srv := httptest.NewServer(handler(c, podlogs.New(), podexec.New()))
	defer srv.Close()
	res, err := http.Get(srv.URL + "/api/v1/secrets")
	testza.AssertNoError(t, err)
	// A write is counted once it returned, and the body ends after the
	// handler has: at EOF the counts are final.
	_, err = io.Copy(io.Discard, res.Body)
	testza.AssertNoError(t, err)
	_ = res.Body.Close()

	res, err = http.Get(srv.URL + "/klados-fake/stats")
	testza.AssertNoError(t, err)
	defer res.Body.Close()
	testza.AssertEqual(t, "application/json", res.Header.Get("Content-Type"))
	var stats map[string]synthetic.RequestStats
	testza.AssertNoError(t, json.NewDecoder(res.Body).Decode(&stats))
	testza.AssertEqual(t, synthetic.RequestStats{Requests: 1, Objects: 4, Bytes: stats["secrets list full"].Bytes,
		WireBytes: stats["secrets list full"].Bytes, PayloadBytes: 2048}, stats["secrets list full"])
	testza.AssertTrue(t, stats["secrets list full"].Bytes > 2048)
}

func TestFakeClusterStateDirIsKeptAndKeepsTheConfig(t *testing.T) {
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "KUBECONFIG"} {
		t.Setenv(k, os.Getenv(k))
	}
	t.Cleanup(xdg.Reload)
	dir := t.TempDir()

	run := func() bool {
		stop, err := Start(t.Context(), "pods=10", dir)
		testza.AssertNoError(t, err)
		defer stop()
		testza.AssertEqual(t, filepath.Join(dir, "config"), os.Getenv("XDG_CONFIG_HOME"))
		cfg, err := config.Load()
		testza.AssertNoError(t, err)
		return cfg.CompactRows
	}

	testza.AssertFalse(t, run())
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, cfg.Update(func(c *config.Config) { c.CompactRows = true }))
	testza.AssertTrue(t, run())
	testza.AssertFileExists(t, filepath.Join(dir, "kubeconfig"))
}

// twin_kubeconfig=true lists two kubeconfigs that both define the fake
// context, the second also TwinContext: three contexts, two of one name; the
// second file's contexts are on their own API server with one pod more.
// A folder is named from where the user is, and never means the user's own.
func TestHome_OfARelativePath(t *testing.T) {
	t.Cleanup(xdg.Reload)
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(key, os.Getenv(key))
	}
	t.Chdir(t.TempDir())
	here, err := os.Getwd()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, Home("look"))
	testza.AssertEqual(t, filepath.Join(here, "look", "data"), xdg.DataHome)
	testza.AssertEqual(t, filepath.Join(here, "look", "config"), xdg.ConfigHome)
}

func TestFakeClusterTwinKubeconfig(t *testing.T) {
	for _, k := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "KUBECONFIG"} {
		t.Setenv(k, os.Getenv(k))
	}
	t.Cleanup(xdg.Reload)
	dir := t.TempDir()

	stop, err := Start(t.Context(), "pods=10,twin_kubeconfig=true", dir)
	testza.AssertNoError(t, err)
	defer stop()
	first, twin := filepath.Join(dir, "kubeconfig"), filepath.Join(dir, "work.yaml")
	testza.AssertEqual(t, first+string(os.PathListSeparator)+twin, os.Getenv("KUBECONFIG"))
	var contexts []string
	servers := map[string]string{}
	for _, path := range []string{first, twin} {
		cfg, err := clientcmd.LoadFromFile(path)
		testza.AssertNoError(t, err)
		for name, c := range cfg.Contexts {
			testza.AssertEqual(t, cfg.Clusters[Context].Server, cfg.Clusters[c.Cluster].Server, "a file's contexts share its API server")
			contexts = append(contexts, name)
		}
		servers[path] = cfg.Clusters[Context].Server
	}
	slices.Sort(contexts)
	testza.AssertNotEqual(t, servers[first], servers[twin])
	pods := func(server string) int {
		res, err := http.Get(server + "/api/v1/pods")
		testza.AssertNoError(t, err)
		defer res.Body.Close()
		var list struct{ Items []json.RawMessage }
		testza.AssertNoError(t, json.NewDecoder(res.Body).Decode(&list))
		return len(list.Items)
	}
	testza.AssertEqual(t, 10, pods(servers[first]))
	testza.AssertEqual(t, 11, pods(servers[twin]))
	testza.AssertEqual(t, []string{synthetic.TwinContext, Context, Context}, contexts)
}
