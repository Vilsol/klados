package loadtest

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/server"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

var (
	widgets  = flag.Int("widgets", 20_000, "objects of a CRD in each synthetic cluster (TestClusterPage)")
	patience = flag.Duration("patience", 5*time.Minute, "how long TestClusterPage waits for a page")
	minutes  = flag.Int("minutes", 5, "how long TestClusterPage watches the memory after the clusters were left")
	away     = flag.Duration("away", 90*time.Second, "how long TestClusterPage is on the lists before it comes back to the page")
	profiles = flag.String("profiles", "", "write a CPU and a heap profile of each step of TestClusterPage into this directory")
)

const (
	apiEnv     = "KLADOS_LOADTEST_API"
	gvrWidgets = "example.com.v1.widgets"
)

// serveAPI is the fake API server of TestClusterPage, in a process of its own
// so that its costs are not klados'. It churns from the first line on stdin
// to the second, and ends with stdin.
func serveAPI(spec string) {
	var cfg synthetic.Config
	if err := json.Unmarshal([]byte(spec), &cfg); err != nil {
		panic(err)
	}
	api := synthetic.New(cfg)
	srv := httptest.NewUnstartedServer(api.Handler())
	srv.EnableHTTP2 = true
	srv.StartTLS()
	fmt.Println(apiEnv, srv.URL)
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		ctx, stop := context.WithCancel(context.Background())
		api.Start(ctx)
		in.Scan()
		stop()
	}
}

type remoteAPI struct {
	url   string
	churn func()
}

func startAPI(t *testing.T, cfg synthetic.Config) remoteAPI {
	spec, err := json.Marshal(cfg)
	testza.AssertNoError(t, err)
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = append(os.Environ(), apiEnv+"="+string(spec), "GOMAXPROCS=1")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	testza.AssertNoError(t, err)
	out, err := cmd.StdoutPipe()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, cmd.Start())
	t.Cleanup(func() { _ = in.Close(); _ = cmd.Wait() })
	for lines := bufio.NewScanner(out); lines.Scan(); {
		if url, ok := strings.CutPrefix(lines.Text(), apiEnv+" "); ok {
			return remoteAPI{url, func() { _, _ = in.Write([]byte("\n")) }}
		}
	}
	t.Fatal("the fake API server did not start")
	return remoteAPI{}
}

// rss is what the process holds of the machine's memory, and the most it held
// since the last call with reset.
func rss(reset bool) (now, peak int64) {
	b, _ := os.ReadFile("/proc/self/status")
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		kb, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "VmRSS:":
			now = kb << 10
		case "VmHWM:":
			peak = kb << 10
		}
	}
	if reset {
		_ = os.WriteFile("/proc/self/clear_refs", []byte("5"), 0)
	}
	return now, peak
}

// step measures what fn costs.
func step(t *testing.T, name string, fn func()) {
	runtime.GC()
	rss(true)
	stop := func() {}
	if *profiles != "" {
		stop = startProfile(t, filepath.Join(*profiles, name+".cpu"))
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	c, start := cpu(), time.Now()
	fn()
	took, used := time.Since(start), cpu()-c
	runtime.ReadMemStats(&after)
	stop()
	now, peak := rss(false)
	live := heap()
	if *profiles != "" {
		f, err := os.Create(filepath.Join(*profiles, name+".heap"))
		testza.AssertNoError(t, err)
		testza.AssertNoError(t, pprof.Lookup("allocs").WriteTo(f, 0))
		testza.AssertNoError(t, f.Close())
	}
	fmt.Printf("%-26s %7.2fs %7.2fs cpu %8.1f MB alloc %7.2fM objects %7.1f MB live %7.0f MB rss %7.0f MB peak\n", name,
		took.Seconds(), used.Seconds(), float64(after.TotalAlloc-before.TotalAlloc)/1e6, float64(after.Mallocs-before.Mallocs)/1e6,
		float64(live)/1e6, float64(now)/1e6, float64(peak)/1e6)
}

var (
	pageRunning  = regexp.MustCompile(`"sub":"([0-9,]+) running"`)
	pageRequests = regexp.MustCompile(`"label":"CPU requests","value":{"t":"meter","value":([0-9.]+)`)
)

// openPage opens the page of a cluster and waits until it has counted every
// pod; the returned function closes it.
func openPage(ctx context.Context, t *testing.T, deps server.Deps, id string, pods int) func() {
	changed := make(chan struct{}, 1)
	p, err := deps.Panels.Open(ctx, realtime.PanelRequest{Plugin: ui.App, Slot: "page", TemplateID: "cluster", Context: id, Caps: realtime.RendererCaps{Model: "model/1.0"}}, func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	testza.AssertNoError(t, err)
	counted := fmt.Sprintf(`"label":"Pods","value":{"t":"meter","value":%d,`, pods)
	number := func(m string, at *regexp.Regexp) float64 {
		found := at.FindStringSubmatch(m)
		if found == nil {
			return 0
		}
		n, _ := strconv.ParseFloat(strings.ReplaceAll(found[1], ",", ""), 64)
		return n
	}
	complete := func(m string) bool {
		return strings.Contains(m, counted) && number(m, pageRunning) > 0.9*float64(pods) && number(m, pageRequests) > 0.1*float64(pods)
	}
	timeout := time.After(*patience)
	for {
		st := p.Current()
		if st.Status == realtime.PanelLive && complete(string(st.Model)) {
			return p.Close
		}
		select {
		case <-changed:
		case <-timeout:
			t.Fatalf("the page is not complete: %v %s\n%.9000s", st.Status, st.Message, st.Model)
		}
	}
}

// TestClusterPage measures what a user of large clusters waits for and pays:
// the first page of a cluster, its lists, a second cluster, and leaving.
func TestClusterPage(t *testing.T) {
	if !*load {
		t.Skip("run with -load (mise run load:cluster)")
	}
	n := *pods
	cfg := synthetic.Config{Count: map[string]int{synthetic.GVRPods: n, synthetic.GVRNodes: max(3, n/50), synthetic.GVRDeployments: max(1, n/20), synthetic.GVREvents: n / 20, gvrWidgets: *widgets},
		BareKinds: 200, Namespaces: 40, Churn: *churn, History: 1 << 16, Gzip: true}
	one, two := startAPI(t, cfg), startAPI(t, cfg)
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"one": one.url, "two": two.url}))
	ctx := t.Context()
	conf, err := config.Load()
	testza.AssertNoError(t, err)
	deps, err := server.Bootstrap(ctx, server.NewHub(ctx), conf, sessiontest.Load(t), server.Capabilities{Mode: "desktop", NoPlugins: true})
	testza.AssertNoError(t, err)
	t.Cleanup(deps.Shutdown)
	mgr := deps.App.ClusterManager()
	ids := map[string]string{}
	for _, c := range mgr.ListContexts() {
		ids[c.Name] = string(c.ID)
	}
	enter := func(name string) func() {
		testza.AssertNoError(t, mgr.Connect(ctx, ids[name]))
		return openPage(ctx, t, deps, ids[name], n)
	}

	fmt.Printf("%d pods, %d widgets, GOMAXPROCS %d\n", n, *widgets, runtime.GOMAXPROCS(0))
	var leave, leaveTwo func()
	step(t, "page", func() { leave = enter("one") })
	one.churn()
	step(t, "steady", func() { time.Sleep(time.Duration(*seconds) * time.Second) })
	one.churn()

	view := func(name string, q realtime.Query, more func(realtime.View)) {
		q.Context = ids["one"]
		step(t, name, func() {
			v, release, err := deps.Realtime.Engine.Views.Acquire(ctx, q)
			testza.AssertNoError(t, err)
			defer release()
			changed := make(chan struct{}, 1)
			defer v.Subscribe(func() {
				select {
				case changed <- struct{}{}:
				default:
				}
			})()
			for v.Status().State != realtime.StateLive || v.Window(realtime.WindowRequest{Limit: 100}).Total == 0 {
				<-changed
			}
			if more != nil {
				more(v)
			}
		})
	}
	podsBy := func(column string) realtime.Query {
		return realtime.Query{Scope: realtime.Scope{GVR: synthetic.GVRPods}, Sort: realtime.Sort{ColumnID: column}}
	}
	view("list", podsBy("Name"), nil)
	view("sort", podsBy("Restarts"), nil)
	filtered := podsBy("Name")
	filtered.Filter.Terms = []realtime.FilterTerm{{Field: realtime.FilterName, Value: "77"}}
	view("filter", filtered, nil)
	filtered.Filter = realtime.Filter{CEL: "spec.nodeName.endsWith('7')"}
	view("cel filter", filtered, nil)
	view("facets", podsBy("Name"), func(v realtime.View) {
		v.Facets([]realtime.FacetRequest{{Kind: realtime.FacetCell, Key: "Node"}, {Kind: realtime.FacetCell, Key: "Status"}})
	})
	view("widgets", realtime.Query{Scope: realtime.Scope{GVR: gvrWidgets}, Sort: realtime.Sort{ColumnID: "Name"}}, nil)
	leave()
	time.Sleep(*away)
	step(t, "page again", func() { leave = openPage(ctx, t, deps, ids["one"], n) })
	step(t, "second cluster", func() { leaveTwo = enter("two") })
	leave()
	step(t, "back", func() { leave = openPage(ctx, t, deps, ids["one"], n) })
	leave()
	leaveTwo()
	// Without a collection of the test's own, which would hide a missing one.
	left := time.Now()
	for time.Since(left) < time.Duration(*minutes)*time.Minute {
		now, _ := rss(false)
		fmt.Printf("%4.0f s after leaving %7.0f MB rss\n", time.Since(left).Seconds(), float64(now)/1e6)
		time.Sleep(15 * time.Second)
	}
	fmt.Printf("%+v\n", deps.Realtime.Engine.Cache.Stats())
}
