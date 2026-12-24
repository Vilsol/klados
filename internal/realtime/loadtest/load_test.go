// Package loadtest drives the whole realtime engine with a synthetic cluster
// and reports the figures of docs/REALTIME_REDESIGN.md, sections 3 and 15.
// It runs only with -load (mise run load:realtime).
package loadtest

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"runtime/metrics"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/connect/v2/connectinprocess"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime/engine"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/session"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/realtime/transport"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/testenv"
)

var (
	load       = flag.Bool("load", false, "run the load test")
	pods       = flag.Int("pods", 100_000, "pods in the synthetic cluster")
	churn      = flag.Int("churn", 1000, "changes per second during the steady phase")
	seconds    = flag.Int("seconds", 20, "length of the steady phase")
	overHTTP   = flag.Bool("http", true, "read the cluster over HTTP through the real REST client (false: in process)")
	budget     = flag.Int64("budget", 1<<30, "cache budget in bytes; negative disables it")
	probeRows  = 100
	serveURL   = flag.String("url", "", "check a running `klados serve --fake-cluster` at this http://host:port instead")
	serveCtx   = flag.String("context", "FAKE-synthetic-cluster", "the context to open with -url")
	serveGVR   = flag.String("gvr", synthetic.GVRPods, "the kind to open with -url; -pods is how many it holds")
	profile    = flag.String("churnprofile", "", "write a CPU profile of the first steady phase here")
	syncProf   = flag.String("syncprofile", "", "write a CPU profile of the cold sync here")
	withPlugin = flag.Bool("plugin", false, "enrich pods with a Wasm plugin, as the app does")
	gzipLists  = flag.Bool("gzip", false, "gzip-compress the fake API server's list responses, as a real one does (costs the fake server CPU in this process)")
)

func TestMain(m *testing.M) {
	if spec := os.Getenv(apiEnv); spec != "" {
		serveAPI(spec)
		return
	}
	goEnv = captureGoEnv()
	testenv.Main(m)
}

func heap() uint64 {
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}

// samplePeakHeap samples the heap's object bytes (live and not yet swept)
// until stop, without stopping the world; peak is the largest sample.
func samplePeakHeap() (stop func(), peak func() int64) {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	var max atomic.Int64
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(20 * time.Millisecond)
		defer t.Stop()
		for {
			metrics.Read(sample)
			if v := int64(sample[0].Value.Uint64()); v > max.Load() {
				max.Store(v)
			}
			select {
			case <-done:
				return
			case <-t.C:
			}
		}
	}()
	return func() { close(done); <-finished }, max.Load
}

func cpu() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// client is a Session that tracks one view: its total, its state and when
// each row last arrived with a new version.
type client struct {
	stream kladosv1connect.RealtimeServiceSessionClientStream
	ack    bool

	mu      sync.Mutex
	total   uint32
	state   kladosv1.SourceState
	rows    map[uint32]*kladosv1.Row
	version map[string]uint64
	arrived map[string]time.Time
	data    int
	first   time.Time
	// Every ViewStatus, in arrival order.
	statuses []seenStatus
}

// seenStatus is a ViewStatus as the client saw it, with the window it had
// then.
type seenStatus struct {
	at                 time.Time
	state              kladosv1.SourceState
	total              uint32
	rows, pendingCells int
	pending, loaded    uint32
	onDemand           bool
}

func dial(t *testing.T, tr connect.Transport, ack bool) *client {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	rt := kladosv1connect.NewRealtimeServiceClient(connect.NewClient(tr))
	stream, err := rt.Session(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c := &client{stream: stream, ack: ack, rows: map[uint32]*kladosv1.Row{}, version: map[string]uint64{}, arrived: map[string]time.Time{}}
	credit := uint64(0)
	if !ack {
		credit = 1
	}
	_ = stream.Send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: session.ProtocolVersion, CreditBytes: credit}}})
	go c.read()
	return c
}

func (c *client) read() {
	for {
		msg, err := c.stream.Receive()
		if err != nil {
			return
		}
		now := time.Now()
		c.mu.Lock()
		if ws := msg.GetWindowState(); ws != nil {
			c.data++
			if c.first.IsZero() && ws.GetTotal() > 0 {
				c.first = now
			}
			c.total = ws.GetTotal()
			for _, id := range ws.GetForgetRowIds() {
				delete(c.rows, id)
			}
			for _, r := range ws.GetRows() {
				c.rows[r.GetRowId()] = r
				if r.GetVersion() > c.version[r.GetName()] {
					c.version[r.GetName()], c.arrived[r.GetName()] = r.GetVersion(), now
				}
			}
		}
		if vs := msg.GetViewStatus(); vs != nil {
			c.state = vs.GetState()
			seen := seenStatus{at: now, state: vs.GetState(), total: c.total, rows: len(c.rows),
				pending: vs.GetDetailsPending(), loaded: vs.GetDetailsLoaded(), onDemand: vs.GetDetailsOnDemand()}
			for _, r := range c.rows {
				for _, cell := range r.GetCells() {
					if cell.GetState() == kladosv1.CellState_CELL_STATE_PENDING {
						seen.pendingCells++
					}
				}
			}
			c.statuses = append(c.statuses, seen)
		}
		c.mu.Unlock()
		if msg.GetPing() != nil {
			_ = c.stream.Send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Pong{Pong: &kladosv1.Pong{PingSeq: msg.GetSeq()}}})
		}
		if c.ack {
			_ = c.stream.Send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Ack{Ack: &kladosv1.Ack{AppliedSeq: msg.GetSeq()}}})
		}
	}
}

func (c *client) open(contextName, gvr string) {
	c.openView(contextName, gvr, []string{"Name", "Namespace", "Ready", "Containers", "Status", "Restarts", "Age"}, uint32(probeRows))
}

func (c *client) openView(contextName, gvr string, columns []string, limit uint32) {
	_ = c.stream.Send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_OpenView{OpenView: &kladosv1.OpenView{
		ViewId: 1, QueryRev: 1,
		Query:  &kladosv1.ViewQuery{Context: contextName, Gvr: gvr, Sort: &kladosv1.Sort{ColumnId: "Name"}, ColumnIds: columns},
		Window: &kladosv1.Window{Limit: limit},
	}}})
}

func (c *client) snapshot() (total uint32, state kladosv1.SourceState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.total, c.state
}

func percentile(ds []time.Duration, p float64) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	s := slices.Clone(ds)
	slices.Sort(s)
	return s[min(len(s)-1, int(float64(len(s))*p))]
}

// probe changes one visible pod at a time and measures until the window
// shows its new version.
func probe(c *client, cluster *synthetic.Cluster, stop <-chan struct{}) []time.Duration {
	var out []time.Duration
	for i := 0; ; i++ {
		select {
		case <-stop:
			return out
		case <-time.After(100 * time.Millisecond):
		}
		name := cluster.Name(synthetic.GVRPods, i%probeRows)
		c.mu.Lock()
		before := c.version[name]
		c.mu.Unlock()
		t0 := time.Now()
		_ = cluster.Update(synthetic.GVRPods, i%probeRows)
		for deadline := t0.Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Microsecond) {
			c.mu.Lock()
			v, at := c.version[name], c.arrived[name]
			c.mu.Unlock()
			if v > before {
				out = append(out, at.Sub(t0))
				break
			}
		}
	}
}

func startProfile(t *testing.T, path string) func() {
	if path == "" {
		return func() {}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		t.Fatal(err)
	}
	return func() {
		pprof.StopCPUProfile()
		_ = f.Close()
	}
}

// TestServe checks a running `klados serve --fake-cluster` end to end: the
// cluster connects through the Connect API, and a Session over the real
// WebSocket gets the whole pod list live.
func TestServe(t *testing.T) {
	if *serveURL == "" {
		t.Skip("run with -url")
	}
	httpClient := &http.Client{Timeout: 30 * time.Second}
	cl := kladosv1connect.NewClusterServiceClient(connect.NewClient(connecthttp.NewTransport(httpClient, *serveURL)))
	for _, call := range []func(context.Context, *kladosv1.ContextRequest) (*kladosv1.EmptyResponse, error){cl.Connect, cl.Activate} {
		if _, err := call(context.Background(), &kladosv1.ContextRequest{Context: *serveCtx}); err != nil {
			t.Fatal(err)
		}
	}
	ws := "ws" + strings.TrimPrefix(*serveURL, "http") + transport.Path
	c := dial(t, transport.NewClientTransport(ws, nil, nil), true)
	start := time.Now()
	c.open(*serveCtx, *serveGVR)
	for {
		total, state := c.snapshot()
		if total == uint32(*pods) && state == kladosv1.SourceState_SOURCE_STATE_LIVE {
			break
		}
		if time.Since(start) > 5*time.Minute {
			t.Fatalf("total %d state %v", total, state)
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.mu.Lock()
	rows := len(c.rows)
	c.mu.Unlock()
	t.Logf("%d pods live over the WebSocket after %v, %d rows in the window", *pods, time.Since(start), rows)
}

func TestLoad(t *testing.T) {
	if !*load {
		t.Skip("run with -load (mise run load:realtime)")
	}
	n := *pods
	spec := synthetic.Config{Count: map[string]int{synthetic.GVRPods: n, synthetic.GVRNodes: min(5000, max(3, n/100)), synthetic.GVRDeployments: max(1, n/20)},
		Namespaces: 40, Churn: *churn, History: 1 << 18, Gzip: *gzipLists}

	base := heap()
	cluster := synthetic.New(spec)
	var conn source.Connector = cluster.Connector()
	transport := "in process"
	if *overHTTP {
		srv := httptest.NewServer(cluster.Handler())
		t.Cleanup(srv.Close)
		var err error
		if conn, err = synthetic.HTTPConnector(srv.URL); err != nil {
			t.Fatal(err)
		}
		transport = "HTTP"
	}
	reg, err := resource.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	enr := resource.NewEnricherRegistry()
	if err := resource.RegisterBuiltin(reg, enr, nil); err != nil {
		t.Fatal(err)
	}
	info := realtimetest.NewClusterInfo()
	info.SetClusterScoped(synthetic.GVRNodes)
	info.SetClusterScoped(synthetic.GVRNamespaces)
	ecfg := engine.Config{
		Info:    info,
		Sources: source.NewFactory(conn, source.DefaultOptions(), nil),
		Descriptor: func(gvr string) *resource.Descriptor {
			d, _ := reg.Get(gvr)
			return d
		},
		Enrichers: enr,
		Budget:    *budget,
	}
	var enrichment *plugin.Enrichment
	if *withPlugin {
		enrichment = plugin.NewEnrichment(context.Background())
		t.Cleanup(enrichment.Close)
		ecfg.WrapProjector, ecfg.WrapStores = enrichment.WrapProjector, enrichment.WrapStores
		enrichingPlugin(t, enrichment)
	}
	pluginCalls := func() int64 {
		if enrichment == nil {
			return 0
		}
		return enrichment.Calls(pluginName, synthetic.GVRPods)
	}
	eng := engine.New(context.Background(), ecfg)
	t.Cleanup(eng.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	server := connect.NewServer()
	kladosv1connect.RegisterRealtimeServiceHandler(server, session.NewHandler(ctx, eng.Backend(nil), session.DefaultConfig()))
	before := heap()

	healthy := dial(t, connectinprocess.New(server), true)
	stopProfile := startProfile(t, *syncProf)
	stopPeak, peakHeap := samplePeakHeap()
	start, cpuStart := time.Now(), cpu()
	healthy.open("fake", synthetic.GVRPods)
	for {
		total, state := healthy.snapshot()
		if total == uint32(n) && state == kladosv1.SourceState_SOURCE_STATE_LIVE {
			break
		}
		if state == kladosv1.SourceState_SOURCE_STATE_TOO_LARGE {
			stats := eng.Cache.Stats()
			t.Logf("\nrealtime load test: %d pods refused as TOO_LARGE after %.1f s: budget %d MiB, %d MiB estimated when cut",
				n, time.Since(start).Seconds(), *budget>>20, stats.Bytes>>20)
			return
		}
		if time.Since(start) > 20*time.Minute {
			t.Fatalf("no sync after 20 minutes: total %d state %v", total, state)
		}
		time.Sleep(5 * time.Millisecond)
	}
	syncTime, syncCPU := time.Since(start), cpu()-cpuStart
	stopPeak()
	stopProfile()
	healthy.mu.Lock()
	firstRows := healthy.first.Sub(start)
	healthy.mu.Unlock()
	after := heap()
	stats := eng.Cache.Stats()
	callsAtSync := pluginCalls()

	// Steady churn: first with one acking window, then with a second window
	// that never acks.
	churnCtx, stopChurn := context.WithCancel(context.Background())
	cluster.Start(churnCtx)
	half := time.Duration(*seconds) * time.Second / 2
	phase := func() (lat []time.Duration, cores float64, changes int64) {
		stop := make(chan struct{})
		done := make(chan []time.Duration)
		c0, w0, ch0 := cpu(), time.Now(), cluster.Changes()
		go func() { done <- probe(healthy, cluster, stop) }()
		time.Sleep(half)
		close(stop)
		lat = <-done
		return lat, float64(cpu()-c0) / float64(time.Since(w0)), cluster.Changes() - ch0
	}
	time.Sleep(time.Second)
	stopProfile = startProfile(t, *profile)
	lat1, cores1, changes1 := phase()
	stopProfile()
	heapChurn1 := heap()
	goroutines1 := runtime.NumGoroutine()
	stuck := dial(t, connectinprocess.New(server), false)
	stuck.open("fake", synthetic.GVRPods)
	lat2, cores2, changes2 := phase()
	heapChurn2 := heap()
	goroutines2 := runtime.NumGoroutine()
	stopChurn()
	stuck.mu.Lock()
	stuckData := stuck.data
	stuck.mu.Unlock()

	time.Sleep(time.Second)
	total, state := healthy.snapshot()
	callsAtEnd := pluginCalls()
	pluginLine := "  plugin                            none\n"
	if enrichment != nil {
		pluginLine = fmt.Sprintf("  plugin %s                 %d enrich calls when LIVE, %d after %.0f s more (%.0f calls/s in the background)\n",
			pluginName, callsAtSync, callsAtEnd, time.Since(start).Seconds()-syncTime.Seconds(),
			float64(callsAtEnd-callsAtSync)/(time.Since(start).Seconds()-syncTime.Seconds()))
	}

	perObject := float64(after-before) / float64(n)
	t.Logf("\n"+
		"realtime load test: %d pods (%s), budget %d MiB, %d cores, GOMAXPROCS %d\n"+
		"  synthetic cluster state           %8.1f MB\n"+
		"  heap per object, end to end       %8.0f B   (design: 5,766 default form, 878 rows-only)\n"+
		"  store estimate per object         %8.0f B   (stores %d, rows-only %d, too large %d)\n"+
		"  cold sync to LIVE                 %8.2f s   (first rows after %.2f s; design: 7 to 10 s at 100k, 70 to 100 s at 1M)\n"+
		"  cold sync CPU                     %8.1f s   (%.0f us per object incl. the fake API server rendering)\n"+
		"  peak heap during cold sync        %8.0f MB  (above the heap before it, sampled every 20 ms)\n"+
		"  steady churn, one window          %8.2f cores at %d changes/s (%.0f us per change; design: about 140 us)\n"+
		"  change at source to window        p50 %v  p99 %v  max %v  (n=%d; design: p99 under 200 ms at 100k)\n"+
		"  with a window that stops acking   %8.2f cores at %d changes/s; p50 %v  p99 %v  (n=%d)\n"+
		"  stuck window received             %d data message(s); heap %d MB -> %d MB; goroutines %d -> %d\n"+
		"  after churn                       total %d, state %v\n"+
		"%s",
		n, transport, *budget>>20, runtime.NumCPU(), runtime.GOMAXPROCS(0),
		float64(before-base)/1e6,
		perObject,
		float64(stats.Bytes)/float64(n), stats.Stores, stats.RowsOnly, stats.TooLarge,
		syncTime.Seconds(), firstRows.Seconds(),
		syncCPU.Seconds(), syncCPU.Seconds()*1e6/float64(n),
		float64(peakHeap()-int64(before))/1e6,
		cores1, changes1/int64(half/time.Second), cores1*1e6*half.Seconds()/float64(max(1, changes1)),
		percentile(lat1, 0.5), percentile(lat1, 0.99), percentile(lat1, 1), len(lat1),
		cores2, changes2/int64(half/time.Second), percentile(lat2, 0.5), percentile(lat2, 0.99), len(lat2),
		stuckData, heapChurn1>>20, heapChurn2>>20, goroutines1, goroutines2,
		total, state,
		pluginLine,
	)
	if total != uint32(n) {
		t.Errorf("final total %d, want %d", total, n)
	}
}
