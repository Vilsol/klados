package synthetic_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/util/wait"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/store"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestParseSpec(t *testing.T) {
	cfg, err := synthetic.ParseSpec("pods=1000,churn=50,nodes=7")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1000, cfg.Count[synthetic.GVRPods])
	testza.AssertEqual(t, 7, cfg.Count[synthetic.GVRNodes])
	testza.AssertEqual(t, 50, cfg.Count[synthetic.GVRDeployments])
	testza.AssertEqual(t, 100, cfg.Count[synthetic.GVREvents])
	testza.AssertEqual(t, 40, cfg.Namespaces)
	testza.AssertEqual(t, 50, cfg.Churn)
	for _, bad := range []string{"", "churn=1", "pods=x", "pods=1,bogus=2", "pods=-1"} {
		_, err := synthetic.ParseSpec(bad)
		testza.AssertNotNil(t, err, bad)
	}
}

func options() source.Options {
	opts := source.DefaultOptions()
	opts.Backoff = wait.Backoff{Duration: 10 * time.Millisecond, Factor: 2, Jitter: 0.1, Steps: 1 << 30, Cap: 100 * time.Millisecond}
	opts.ProgressInterval = 0
	return opts
}

func stores(t *testing.T, conn source.Connector) *store.Stores {
	info := realtimetest.NewClusterInfo()
	info.SetClusterScoped(synthetic.GVRNodes)
	info.SetClusterScoped(synthetic.GVRNamespaces)
	s := store.New(context.Background(), store.Config{
		Info: info, Projector: realtimetest.NewProjector(), Sources: source.NewFactory(conn, options(), nil), Grace: time.Minute,
	})
	t.Cleanup(s.Close)
	return s
}

func acquire(t *testing.T, s *store.Stores, gvr, ns string) realtime.Store {
	st, release, err := s.Acquire(context.Background(), realtime.SourceKey{Context: "fake", GVR: gvr, Namespace: ns})
	testza.AssertNoError(t, err)
	t.Cleanup(release)
	return st
}

type nop struct{}

func (nop) OnChanges([]realtime.Change) {}
func (nop) OnStatus(realtime.Status)    {}

func count(st realtime.Store) int {
	snap, cancel := st.Subscribe(nop{})
	cancel()
	return len(snap)
}

// Every kind lists, follows changes, and reconciles a delete no watch saw,
// in process and over HTTP.
func TestReflectorReadsTheCluster(t *testing.T) {
	for name, connect := range map[string]func(*synthetic.Cluster) source.Connector{
		"in process": func(c *synthetic.Cluster) source.Connector { return c.Connector() },
		"over HTTP": func(c *synthetic.Cluster) source.Connector {
			srv := httptest.NewServer(c.Handler())
			t.Cleanup(srv.Close)
			conn, err := synthetic.HTTPConnector(srv.URL)
			testza.AssertNoError(t, err)
			return conn
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := synthetic.New(synthetic.Config{Count: map[string]int{
				synthetic.GVRPods: 1200, synthetic.GVRDeployments: 12, synthetic.GVRConfigMaps: 30, synthetic.GVREvents: 40, synthetic.GVRNodes: 5,
			}, Namespaces: 4, History: 64})
			s := stores(t, connect(c))
			for _, gvr := range synthetic.GVRs() {
				st := acquire(t, s, gvr, "")
				want := c.Config().Count[gvr]
				if gvr == synthetic.GVRNamespaces {
					want = 4
				}
				realtimetest.Eventually(t, gvr+" listed", func() bool { return st.Status().State == realtime.StateLive && count(st) == want })
			}
			pods := acquire(t, s, synthetic.GVRPods, "")
			nsPods := acquire(t, s, synthetic.GVRPods, c.Namespace(synthetic.GVRPods, 7))
			realtimetest.Eventually(t, "namespace list", func() bool { return count(nsPods) == 300 })

			testza.AssertNoError(t, c.Update(synthetic.GVRPods, 7))
			uid7 := c.UID(synthetic.GVRPods, 7)
			realtimetest.Eventually(t, "update seen", func() bool {
				r := pods.Get(uid7)
				return r != nil && r.ResourceVersion != "" && nsPods.Get(uid7) != nil && nsPods.Get(uid7).ResourceVersion == r.ResourceVersion
			})
			testza.AssertNoError(t, c.Delete(synthetic.GVRPods, 7))
			realtimetest.Eventually(t, "delete seen", func() bool { return pods.Get(uid7) == nil && nsPods.Get(uid7) == nil })

			uid8 := c.UID(synthetic.GVRPods, 8)
			testza.AssertNoError(t, c.DeleteUnseen(synthetic.GVRPods, 8))
			for i := range 100 {
				testza.AssertNoError(t, c.Update(synthetic.GVRConfigMaps, i%30))
			}
			c.Compact()
			realtimetest.Eventually(t, "relist reconciled the unseen delete", func() bool { return pods.Get(uid8) == nil && count(pods) == 1198 })
		})
	}
}

// After a restore of etcd the API server knows no resourceVersion as high as the
// last one that the Source saw: it is asked with it once, not over and over.
func TestReflectorAfterResourceVersionsBeganAgain(t *testing.T) {
	before := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 3}, Namespaces: 1})
	for range 50 {
		testza.AssertNoError(t, before.Update(synthetic.GVRPods, 0))
	}
	after := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 5}, Namespaces: 1})
	var restored atomic.Bool
	var tooLarge, watches atomic.Int32
	old, restoredTo := before.Handler(), after.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !restored.Load() {
			old.ServeHTTP(w, r)
			return
		}
		switch q := r.URL.Query(); {
		case q.Get("watch") != "" && watches.Add(1) == 1:
			http.Error(w, "", http.StatusGone) // has the Source list again
			return
		case q.Get("watch") == "" && len(q.Get("resourceVersion")) > 1:
			tooLarge.Add(1)
		}
		restoredTo.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	conn, err := synthetic.HTTPConnector(srv.URL)
	testza.AssertNoError(t, err)
	st := acquire(t, stores(t, conn), synthetic.GVRPods, "")
	realtimetest.Eventually(t, "the pods", func() bool { return count(st) == 3 })
	restored.Store(true)
	realtimetest.Eventually(t, "the pods after the restore", func() bool {
		before.CloseWatches() // one may be on its way to the old server still
		return count(st) == 5
	})
	testza.AssertEqual(t, int32(1), tooLarge.Load())
}

// What a busy API server says to a list is what the list says.
func TestReflectorSaysThatTheAPIServerIsBusy(t *testing.T) {
	var busy atomic.Bool
	busy.Store(true)
	h := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 3}, Namespaces: 1}).Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if busy.Load() {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "too many requests, please try again later", http.StatusTooManyRequests)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	conn, err := synthetic.HTTPConnector(srv.URL)
	testza.AssertNoError(t, err)
	st := acquire(t, stores(t, conn), synthetic.GVRPods, "")
	realtimetest.Eventually(t, "the word of it", func() bool { return st.Status().State == realtime.StateError })
	testza.AssertContains(t, st.Status().Message, "too many requests")
	busy.Store(false)
	realtimetest.Eventually(t, "the pods", func() bool { return count(st) == 3 })
}

func TestRenderedPodLooksLikeTheAppendixPod(t *testing.T) {
	c := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 10, synthetic.GVRNodes: 2}, Namespaces: 2})
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL + "/api/v1/namespaces/ns-001/pods/pod-0000003")
	testza.AssertNoError(t, err)
	defer resp.Body.Close()
	var pod map[string]any
	testza.AssertNoError(t, json.NewDecoder(resp.Body).Decode(&pod))
	raw, _ := json.Marshal(pod)
	testza.AssertTrue(t, len(raw) > 7000 && len(raw) < 9000, "pod is %d bytes", len(raw))
	meta := pod["metadata"].(map[string]any)
	managed := meta["managedFields"]
	delete(meta, "managedFields")
	stripped, _ := json.Marshal(pod)
	meta["managedFields"] = managed
	t.Logf("pod %d bytes, %d without managedFields", len(raw), len(stripped))
	testza.AssertEqual(t, "pod-0000003", meta["name"])
	testza.AssertEqual(t, c.UID(synthetic.GVRPods, 3), meta["uid"])

	resp, err = srv.Client().Get(srv.URL + "/api/v1/namespaces/ns-000/pods/pod-0000003")
	testza.AssertNoError(t, err)
	resp.Body.Close()
	testza.AssertEqual(t, 404, resp.StatusCode, "wrong namespace")
}

// The cluster Manager connects to the Handler like to a real API server:
// version, discovery and permissions, which the fake cluster mode relies on.
func TestManagerConnectsToTheHandler(t *testing.T) {
	c := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 10, synthetic.GVRNodes: 2}, Namespaces: 2})
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	testza.AssertNoError(t, synthetic.WriteKubeconfig(kubeconfig, "fake", srv.URL))

	ctx := context.Background()
	m := cluster.NewManager(func(string, any) {}, config.DefaultConfig(), ctx)
	testza.AssertNoError(t, m.LoadKubeconfigs([]string{kubeconfig}))
	testza.AssertTrue(t, slices.ContainsFunc(m.ListContexts(), func(k cluster.KubeContext) bool { return k.Name == "fake" }))
	testza.AssertNoError(t, m.Connect(ctx, fakeID(t, m)))
	resources, err := m.DiscoverResources(fakeID(t, m))
	testza.AssertNoError(t, err)
	var gvrs []string
	for _, r := range resources {
		gvrs = append(gvrs, r.GVR)
	}
	for _, gvr := range synthetic.GVRs() {
		testza.AssertTrue(t, slices.Contains(gvrs, gvr), "%s discovered: %v", gvr, gvrs)
	}
	perms := cluster.FetchPermissions(ctx, mustConn(t, m).Clientset, "kube-system")
	testza.AssertFalse(t, perms.Inferred)
	_, err = os.Stat(kubeconfig)
	testza.AssertNoError(t, err)
}

func TestHandlerHonoursLabelSelectors(t *testing.T) {
	c := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 5}, Namespaces: 1})
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	names := func(selector string) []string {
		res, err := http.Get(srv.URL + "/api/v1/pods?labelSelector=" + url.QueryEscape(selector))
		testza.AssertNoError(t, err)
		defer res.Body.Close()
		var list struct {
			Items []struct {
				Metadata struct {
					Name string `json:"name"`
				} `json:"metadata"`
			} `json:"items"`
		}
		testza.AssertNoError(t, json.NewDecoder(res.Body).Decode(&list))
		out := []string{}
		for _, i := range list.Items {
			out = append(out, i.Metadata.Name)
		}
		return out
	}
	testza.AssertLen(t, names(""), 5)
	testza.AssertLen(t, names("tier=backend"), 5)
	sent := c.Stats()["pods list full"].Objects
	testza.AssertLen(t, names("tier=backend,klados.io/purpose=pvc-browser"), 0)
	testza.AssertEqual(t, sent, c.Stats()["pods list full"].Objects, "what no selector lets out was not sent")
	testza.AssertLen(t, names("tier!=backend"), 0)

	res, err := http.Get(srv.URL + "/api/v1/pods?labelSelector=" + url.QueryEscape("a=(b"))
	testza.AssertNoError(t, err)
	_ = res.Body.Close()
	testza.AssertEqual(t, http.StatusBadRequest, res.StatusCode)
}

func TestHandlerDeleteChecksTheUIDPrecondition(t *testing.T) {
	c := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 2}, Namespaces: 1})
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	del := func(i int, uid string) int {
		body := `{"kind":"DeleteOptions","apiVersion":"v1","preconditions":{"uid":"` + uid + `"}}`
		req, err := http.NewRequest(http.MethodDelete, srv.URL+"/api/v1/namespaces/ns-000/pods/"+c.Name(synthetic.GVRPods, i), strings.NewReader(body))
		testza.AssertNoError(t, err)
		res, err := http.DefaultClient.Do(req)
		testza.AssertNoError(t, err)
		_ = res.Body.Close()
		return res.StatusCode
	}
	testza.AssertEqual(t, http.StatusConflict, del(0, "not-the-uid"))
	testza.AssertEqual(t, http.StatusOK, del(0, c.UID(synthetic.GVRPods, 0)))
	testza.AssertEqual(t, http.StatusNotFound, del(0, c.UID(synthetic.GVRPods, 0)))
	testza.AssertEqual(t, http.StatusOK, del(1, c.UID(synthetic.GVRPods, 1)))
}

// A PUT replaces what GET by name returns, as on an API server, so a check
// can read back what a client wrote; a stale resourceVersion is a conflict.
func TestHandlerPutReplacesTheObject(t *testing.T) {
	c := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRSecrets: 1}, Namespaces: 1})
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	path := srv.URL + "/api/v1/namespaces/ns-000/secrets/" + c.Name(synthetic.GVRSecrets, 0)
	get := func() map[string]any {
		res, err := http.Get(path)
		testza.AssertNoError(t, err)
		defer func() { _ = res.Body.Close() }()
		var o map[string]any
		testza.AssertNoError(t, json.NewDecoder(res.Body).Decode(&o))
		return o
	}
	put := func(o map[string]any) (int, map[string]any) {
		b, err := json.Marshal(o)
		testza.AssertNoError(t, err)
		req, err := http.NewRequest(http.MethodPut, path, strings.NewReader(string(b)))
		testza.AssertNoError(t, err)
		res, err := http.DefaultClient.Do(req)
		testza.AssertNoError(t, err)
		defer func() { _ = res.Body.Close() }()
		var out map[string]any
		testza.AssertNoError(t, json.NewDecoder(res.Body).Decode(&out))
		return res.StatusCode, out
	}

	o := get()
	meta := o["metadata"].(map[string]any)
	rv := meta["resourceVersion"]
	meta["labels"] = map[string]any{"edited": "yes"}
	code, stored := put(o)
	testza.AssertEqual(t, http.StatusOK, code)
	testza.AssertNotEqual(t, rv, stored["metadata"].(map[string]any)["resourceVersion"])

	again := get()
	testza.AssertEqual(t, map[string]any{"edited": "yes"}, again["metadata"].(map[string]any)["labels"])
	testza.AssertEqual(t, o["data"], again["data"])

	// Lists and watches have it too.
	for _, query := range []string{"", "?watch=true&resourceVersion=" + rv.(string)} {
		res, err := http.Get(srv.URL + "/api/v1/namespaces/ns-000/secrets" + query)
		testza.AssertNoError(t, err)
		line, _ := bufio.NewReader(res.Body).ReadString('\n')
		testza.AssertContains(t, line, `"labels":{"edited":"yes"}`)
		_ = res.Body.Close()
	}

	code, _ = put(o)
	testza.AssertEqual(t, http.StatusConflict, code)
}

// A merge patch changes what it names of the object with the UID and version
// it brings, and with dryRun only tells.
func TestHandlerMergePatch(t *testing.T) {
	c := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 1}, Namespaces: 1})
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	path := srv.URL + "/api/v1/namespaces/ns-000/pods/" + c.Name(synthetic.GVRPods, 0)
	patch := func(query, body string) (int, map[string]any) {
		req, err := http.NewRequest(http.MethodPatch, path+query, strings.NewReader(body))
		testza.AssertNoError(t, err)
		req.Header.Set("Content-Type", "application/merge-patch+json")
		res, err := http.DefaultClient.Do(req)
		testza.AssertNoError(t, err)
		defer func() { _ = res.Body.Close() }()
		var out map[string]any
		testza.AssertNoError(t, json.NewDecoder(res.Body).Decode(&out))
		spec, _ := out["spec"].(map[string]any)
		return res.StatusCode, spec
	}
	uid := c.UID(synthetic.GVRPods, 0)
	code, spec := patch("?dryRun=All", `{"spec":{"paused":true}}`)
	testza.AssertEqual(t, http.StatusOK, code)
	testza.AssertEqual(t, true, spec["paused"])
	code, spec = patch("", `{"metadata":{"uid":"`+uid+`"},"spec":{"other":{"a":1}}}`)
	testza.AssertEqual(t, http.StatusOK, code)
	testza.AssertNil(t, spec["paused"], "the dry run changed nothing")
	testza.AssertNotNil(t, spec["containers"])
	_, spec = patch("", `{"spec":{"other":null}}`)
	testza.AssertNil(t, spec["other"])
	for meta, want := range map[string]int{`{"uid":"x"}`: http.StatusUnprocessableEntity, `{"resourceVersion":"1"}`: http.StatusConflict} {
		code, _ = patch("", `{"metadata":`+meta+`}`)
		testza.AssertEqual(t, want, code, meta)
	}
}

// A POST makes an object that GET finds, once, and none with dryRun.
func TestHandlerCreate(t *testing.T) {
	c := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRConfigMaps: 1}, Namespaces: 1})
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	path := srv.URL + "/api/v1/namespaces/ns-000/configmaps"
	code := func(res *http.Response, err error) int {
		testza.AssertNoError(t, err)
		_ = res.Body.Close()
		return res.StatusCode
	}
	create := func(query, name string) int {
		return code(http.Post(path+query, "application/json", strings.NewReader(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"`+name+`"}}`)))
	}
	testza.AssertEqual(t, http.StatusCreated, create("?dryRun=All", "made"))
	testza.AssertEqual(t, http.StatusNotFound, code(http.Get(path+"/made")))
	testza.AssertEqual(t, http.StatusCreated, create("", "made"))
	testza.AssertEqual(t, http.StatusOK, code(http.Get(path+"/made")))
	testza.AssertEqual(t, http.StatusConflict, create("", "made"))
	testza.AssertEqual(t, http.StatusConflict, create("", c.Name(synthetic.GVRConfigMaps, 0)))
	testza.AssertEqual(t, http.StatusUnprocessableEntity, create("", ""))
}

func mustConn(t *testing.T, m *cluster.Manager) *cluster.Connection {
	conn, err := m.GetConnection(fakeID(t, m))
	testza.AssertNoError(t, err)
	return conn
}

// fakeID is the id of the context "fake": a context name is no reference.
func fakeID(t *testing.T, m *cluster.Manager) string {
	t.Helper()
	id, match := m.ResolveName("fake")
	testza.AssertEqual(t, cluster.NameUnique, match)
	return string(id)
}

// The --fake-cluster keys ttfb_ms and bytes_per_s model a slow remote API
// server: a request that needs a fresh read (a list at resourceVersion "", a
// WatchList) waits before its first byte, a list from the watch cache
// ("0") does not, every body is throttled, and lists above 128 KB are
// gzip-compressed. A resourceVersion "0" list ignores the limit, as a watch
// cache does.
// link_bytes_per_s is one link all responses share, as on a remote cluster: a
// small request made while a big list downloads waits for its share of the
// link instead of arriving at once. Only lower bounds are asserted, which a
// loaded machine cannot break: the link sends no faster than its rate, so
// responses that run at once end no sooner than all their bytes take at that
// rate, where links of their own would end with the biggest.
func TestLinkIsSharedByConcurrentResponses(t *testing.T) {
	cfg, err := synthetic.ParseSpec("pods=40,namespaces=2,link_bytes_per_s=200000")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 200000, cfg.LinkBytesPerSecond)
	srv := httptest.NewServer(synthetic.New(cfg).Handler())
	defer srv.Close()
	raw := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	get := func(path string) (time.Duration, int) {
		start := time.Now()
		res, err := raw.Get(srv.URL + path)
		testza.AssertNoError(t, err)
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		return time.Since(start), len(body)
	}
	over := func(n int) time.Duration {
		return time.Duration(float64(n) / float64(cfg.LinkBytesPerSecond) * float64(time.Second))
	}
	const small = "/api/v1/namespaces/ns-000/pods?resourceVersion=0&fieldSelector=metadata.name%3Dpod-0000000"
	alone, n := get(small)
	testza.AssertTrue(t, alone >= over(n), "%d bytes alone took %v", n, alone)

	paths := []string{"/api/v1/pods?resourceVersion=0", "/api/v1/namespaces/ns-000/pods?resourceVersion=0", small}
	sizes := make([]int, len(paths))
	start := time.Now()
	var wg sync.WaitGroup
	for i, path := range paths {
		wg.Go(func() { _, sizes[i] = get(path) })
	}
	wg.Wait()
	took, total := time.Since(start), sizes[0]+sizes[1]+sizes[2]
	testza.AssertTrue(t, took >= over(total), "%v bytes at once took %v, the link needs %v", sizes, took, over(total))
}

// The TTFB is long so that "not delayed" (under it) holds on a loaded machine
// too.
func TestHandlerModelsASlowAPIServer(t *testing.T) {
	cfg, err := synthetic.ParseSpec("pods=60,namespaces=2,ttfb_ms=2000,bytes_per_s=2000000")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 2*time.Second, cfg.TTFB)
	testza.AssertEqual(t, 2000000, cfg.BytesPerSecond)
	testza.AssertTrue(t, cfg.Gzip)
	c := synthetic.New(cfg)
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	raw := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	get := func(query, encoding string) (time.Duration, *http.Response, int) {
		req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/pods?"+query, nil)
		testza.AssertNoError(t, err)
		if encoding != "" {
			req.Header.Set("Accept-Encoding", encoding)
		}
		start := time.Now()
		res, err := raw.Do(req)
		testza.AssertNoError(t, err)
		ttfb := time.Since(start)
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		return ttfb, res, len(body)
	}

	ttfb, res, gzBytes := get("resourceVersion=0&limit=10", "gzip")
	testza.AssertTrue(t, ttfb < cfg.TTFB, "a watch-cache list is not delayed: %v", ttfb)
	testza.AssertEqual(t, "gzip", res.Header.Get("Content-Encoding"))
	ttfb, res, _ = get("limit=500", "gzip")
	testza.AssertTrue(t, ttfb >= cfg.TTFB, "a consistent list waits: %v", ttfb)
	testza.AssertEqual(t, "gzip", res.Header.Get("Content-Encoding"))

	start := time.Now()
	_, res, plain := get("resourceVersion=0&limit=10", "")
	took := time.Since(start)
	testza.AssertEqual(t, "", res.Header.Get("Content-Encoding"))
	testza.AssertTrue(t, plain > 60*7000, "the whole list despite the limit: %d bytes", plain)
	testza.AssertTrue(t, gzBytes < plain/5, "gzip %d of %d bytes", gzBytes, plain)
	want := time.Duration(float64(plain) / 2e6 * float64(time.Second))
	testza.AssertTrue(t, took >= want*8/10, "%d bytes in %v at 2 MB/s", plain, took)

	_, res, _ = get("resourceVersion=0&labelSelector=nope%3Dx", "gzip")
	testza.AssertEqual(t, "", res.Header.Get("Content-Encoding"), "a small list is not compressed")

	// WatchList through the real reflector: the initial events, then LIVE.
	for _, watchList := range []bool{true, false} {
		conn, err := synthetic.HTTPConnector(srv.URL)
		testza.AssertNoError(t, err)
		opts := options()
		opts.WatchList = watchList
		s := store.New(context.Background(), store.Config{Info: realtimetest.NewClusterInfo(), Projector: realtimetest.NewProjector(),
			Sources: source.NewFactory(conn, opts, nil), Grace: time.Minute})
		start := time.Now()
		st := acquire(t, s, synthetic.GVRPods, "")
		realtimetest.Eventually(t, "live", func() bool { return st.Status().State == realtime.StateLive && count(st) == 60 })
		if took := time.Since(start); watchList {
			testza.AssertTrue(t, took >= cfg.TTFB, "WatchList waits for a fresh read: %v", took)
		} else {
			testza.AssertTrue(t, took < cfg.TTFB, "the cache list does not: %v", took)
		}
		s.Close()
	}
}

func TestParseSpecTwinKubeconfig(t *testing.T) {
	cfg, err := synthetic.ParseSpec("pods=10,twin_kubeconfig=true")
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, cfg.TwinKubeconfig)
	testza.AssertContains(t, cfg.String(), "twin_kubeconfig=true")
	_, err = synthetic.ParseSpec("pods=10,twin_kubeconfig=maybe")
	testza.AssertNotNil(t, err)
}

func TestCreateInANamespace(t *testing.T) {
	c := synthetic.New(synthetic.Config{Namespaces: 2})
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	for namespace, want := range map[string]int{"default": http.StatusCreated, "ns-001": http.StatusCreated, "nowhere": http.StatusNotFound} {
		res, err := http.Post(srv.URL+"/api/v1/namespaces/"+namespace+"/configmaps?dryRun=All", "application/json", strings.NewReader(`{"metadata": {"name": "a"}}`))
		testza.AssertNoError(t, err)
		_ = res.Body.Close()
		testza.AssertEqual(t, want, res.StatusCode, namespace)
	}
}
