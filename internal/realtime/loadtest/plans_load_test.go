package loadtest

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"testing"
	"time"

	"connectrpc.com/connect/v2/connectinprocess"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// The load-plan profiles of docs/REALTIME_REDESIGN.md, section 22.14 (mise
// run load:realtime, not in ci).

var (
	helmSecrets  = flag.Int("helm", 10_000, "Helm release Secrets for TestLoadPlanSecrets")
	helmKB       = flag.Int("helm_kb", 50, "size of a Helm release value in KB")
	otherSecrets = flag.Int("secrets", 2_000, "Opaque and TLS Secrets for TestLoadPlanSecrets")
)

// sweep is one cold load of the pod list through a Session.
type sweep struct {
	rowsLive, details time.Duration
	perObject         float64
	peak              int64
	stats             map[string]synthetic.RequestStats
	retire            map[string]string
	notFull           int
	records           int
}

func loadPods(t *testing.T, n int, first bool) sweep {
	spec := synthetic.Config{Count: map[string]int{synthetic.GVRPods: n, synthetic.GVRNodes: min(5000, max(3, n/100)), synthetic.GVRDeployments: max(1, n/20)},
		Namespaces: 40, History: 1 << 18, Gzip: true}
	r := newRig(t, spec, metadataFirst(first), *budget)
	before := heap()
	c := dial(t, connectinprocess.New(r.server), true)
	stopPeak, peakHeap := samplePeakHeap()
	start := time.Now()
	c.open("fake", synthetic.GVRPods)
	var out sweep
	waitFor(t, "rows live", 20*time.Minute, func() bool { return c.live(n) })
	out.rowsLive = time.Since(start)
	if first {
		waitFor(t, "details", 20*time.Minute, func() bool { return c.detailsDone(n) })
		out.details = time.Since(start)
		waitFor(t, "first sweep retired", 2*realtime.RetireTimeout+time.Minute, func() bool { return len(r.logs.lines("rt.store.retire")) > 0 })
		out.retire = r.logs.lines("rt.store.retire")[0]
	}
	stopPeak()
	out.peak = peakHeap() - int64(before)
	recs := r.records(t, synthetic.GVRPods)
	out.records = len(recs)
	for _, rec := range recs {
		if rec.Fidelity() != realtime.FidelityFull {
			out.notFull++
		}
	}
	recs = nil
	out.perObject = float64(heap()-before) / float64(n)
	out.stats = r.cluster.Stats()
	return out
}

func mb(n int64) float64 { return float64(n) / 1e6 }

// 100k pods with metadata first against the same load in one full sweep.
func TestLoadPlanPods(t *testing.T) {
	if !*load {
		t.Skip("run with -load (mise run load:realtime)")
	}
	n := *pods
	var single, plan sweep
	t.Run("single sweep", func(t *testing.T) { single = loadPods(t, n, false) })
	runtime.GC()
	t.Run("metadata first", func(t *testing.T) { plan = loadPods(t, n, true) })
	if t.Failed() {
		return
	}
	meta, full := plan.stats["pods list metadata"], plan.stats["pods list full"]
	one := single.stats["pods list full"]
	t.Logf("\n"+
		"load plan, metadata first: %d pods (HTTP, gzip), budget %d MiB, %d cores, GOMAXPROCS %d\n"+
		"  single sweep: LIVE after               %8.2f s, heap per object %6.0f B, peak heap %6.0f MB, list %7.1f MB wire (%7.1f MB raw)\n"+
		"  metadata first: rows LIVE after         %8.2f s\n"+
		"                  details complete after  %8.2f s\n"+
		"                  metadata sweep          %8.1f MB wire (%7.1f MB raw), %.0f %% of the full list's wire bytes\n"+
		"                  full sweep              %8.1f MB wire (%7.1f MB raw)\n"+
		"                  peak heap               %8.0f MB above the heap before the load (first sweep and full steps overlapping)\n"+
		"                  heap per object after   %8.0f B   (%+.1f %% against the single sweep; fails above +20 %%)\n"+
		"                  rt.store.retire         dropped=%s kept_newer=%s expired=%s retire_ms=%s; %d of %d Records not full afterwards\n",
		n, *budget>>20, runtime.NumCPU(), runtime.GOMAXPROCS(0),
		single.rowsLive.Seconds(), single.perObject, mb(single.peak), mb(one.WireBytes), mb(one.Bytes),
		plan.rowsLive.Seconds(), plan.details.Seconds(),
		mb(meta.WireBytes), mb(meta.Bytes), 100*float64(meta.WireBytes)/float64(max(1, full.WireBytes)),
		mb(full.WireBytes), mb(full.Bytes),
		mb(plan.peak),
		plan.perObject, 100*(plan.perObject/single.perObject-1),
		plan.retire["dropped"], plan.retire["kept_newer"], plan.retire["expired"], plan.retire["retire_ms"], plan.notFull, plan.records)
	if plan.perObject > 1.2*single.perObject {
		t.Errorf("heap per object after retirement %.0f B is more than 20 %% above the single sweep's %.0f B", plan.perObject, single.perObject)
	}
	if expired, _ := strconv.Atoi(plan.retire["expired"]); expired > 0 || plan.notFull > 0 {
		t.Errorf("first-sweep entries survived retirement: %d expired, %d Records not full", expired, plan.notFull)
	}
	if plan.records != n {
		t.Errorf("%d Records after retirement, want %d", plan.records, n)
	}
}

// 10k Helm release Secrets with 50 KB payloads plus 2k others: the list's
// wire bytes against the full list's.
func TestLoadPlanSecrets(t *testing.T) {
	if !*load {
		t.Skip("run with -load (mise run load:realtime)")
	}
	n := *helmSecrets + *otherSecrets
	spec := synthetic.Config{Count: map[string]int{synthetic.GVRSecrets: n, synthetic.GVRPods: 1}, HelmSecrets: *helmSecrets,
		HelmPayloadBytes: *helmKB << 10, Namespaces: 40, Gzip: true}
	r := newRig(t, spec, config.LoadingSettings{}, *budget)
	before := heap()
	c := dial(t, connectinprocess.New(r.server), true)
	start := time.Now()
	c.openView("fake", synthetic.GVRSecrets, secretColumns, uint32(probeRows))
	waitFor(t, "Secrets live", 10*time.Minute, func() bool { return c.live(n) })
	took := time.Since(start)
	perObject := float64(heap()-before) / float64(n)
	stats := r.cluster.Stats()
	meta, other := stats["secrets list metadata"], stats["secrets list full"]
	planWire := meta.WireBytes + other.WireBytes

	// The full list, as a single full step would read it.
	start = time.Now()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, r.url+"/api/v1/secrets?resourceVersion=0", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "gzip")
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
	fullTook := time.Since(start)
	fullStats := r.cluster.Stats()["secrets list full"]
	fullWire, fullRaw := fullStats.WireBytes-other.WireBytes, fullStats.Bytes-other.Bytes

	ratio := float64(planWire) / float64(fullWire)
	t.Logf("\n"+
		"load plan, Secrets: %d Helm release Secrets with %d KB payloads and %d others (HTTP, gzip), %d cores, GOMAXPROCS %d\n"+
		"  list LIVE after                %8.2f s, heap per object %.0f B\n"+
		"  Helm step (metadata)           %8.2f MB wire (%7.2f MB raw), %d objects\n"+
		"  other step (full)              %8.2f MB wire (%7.2f MB raw), %d objects\n"+
		"  Helm payload bytes served      %8d\n"+
		"  the full list                  %8.1f MB wire (%7.1f MB raw), served in %.2f s\n"+
		"  list / full list wire bytes    %8.2f %%  (fails above 2 %%)\n",
		*helmSecrets, *helmKB, *otherSecrets, runtime.NumCPU(), runtime.GOMAXPROCS(0),
		took.Seconds(), perObject,
		mb(meta.WireBytes), mb(meta.Bytes), meta.Objects,
		mb(other.WireBytes), mb(other.Bytes), other.Objects,
		payloadBytes(stats),
		mb(fullWire), mb(fullRaw), fullTook.Seconds(),
		100*ratio)
	if n := payloadBytes(stats); n != 0 {
		t.Errorf("the Secrets list served %d Helm payload bytes", n)
	}
	if ratio > 0.02 {
		t.Errorf("the list's wire bytes are %s of the full list's, above 2 %%", fmt.Sprintf("%.2f %%", 100*ratio))
	}
}
