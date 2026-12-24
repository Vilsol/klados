package loadtest

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"github.com/Vilsol/slox"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/engine"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/session"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
)

// Load plans on the fake cluster (docs/REALTIME_REDESIGN.md, section 22.14):
// the whole engine, its plans from the built-in descriptors and the loading
// settings, reading the fake API server over HTTP through the real REST
// client, as the app does.

// logBuf collects debug log lines for the rt.* checks (section 21).
type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

var logAttr = regexp.MustCompile(`(\w+)=("(?:[^"\\]|\\.)*"|\S*)`)

// lines returns the attributes of every line logged with message msg.
func (l *logBuf) lines(msg string) []map[string]string {
	l.mu.Lock()
	text := l.b.String()
	l.mu.Unlock()
	var out []map[string]string
	for line := range strings.SplitSeq(text, "\n") {
		if !strings.Contains(line, " msg="+msg+" ") {
			continue
		}
		attrs := map[string]string{}
		for _, m := range logAttr.FindAllStringSubmatch(line, -1) {
			attrs[m[1]] = strings.Trim(m[2], `"`)
		}
		out = append(out, attrs)
	}
	return out
}

type rig struct {
	cluster *synthetic.Cluster
	// The fake API server's URL.
	url    string
	eng    *engine.Engine
	server *connect.Server
	logs   *logBuf
}

func newRig(t testing.TB, cfg synthetic.Config, loading config.LoadingSettings, budget int64) *rig {
	cluster := synthetic.New(cfg)
	srv := httptest.NewServer(cluster.Handler())
	t.Cleanup(srv.Close)
	conn, err := synthetic.HTTPConnector(srv.URL)
	if err != nil {
		t.Fatal(err)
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
	logs := &logBuf{}
	ctx, cancel := context.WithCancel(slox.Into(context.Background(), slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))))
	t.Cleanup(cancel)
	descriptor := func(gvr string) *resource.Descriptor {
		d, _ := reg.Get(gvr)
		return d
	}
	eng := engine.New(ctx, engine.Config{
		Info:       info,
		Sources:    source.NewFactory(conn, source.DefaultOptions(), nil),
		Descriptor: descriptor,
		Plans:      engine.NewPlans(ctx, descriptor, nil, loading),
		Enrichers:  enr,
		Budget:     budget,
	})
	t.Cleanup(eng.Close)
	server := connect.NewServer()
	kladosv1connect.RegisterRealtimeServiceHandler(server, session.NewHandler(ctx, eng.Backend(nil), session.DefaultConfig()))
	return &rig{cluster: cluster, url: srv.URL, eng: eng, server: server, logs: logs}
}

func metadataFirst(on bool) config.LoadingSettings {
	return config.LoadingSettings{Global: config.LoadingConfig{MetadataFirst: &on}}
}

// eventually polls cond every 5 ms until it holds or timeout passes.
func eventually(timeout time.Duration, cond func() bool) bool {
	for end := time.Now().Add(timeout); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

func waitFor(t testing.TB, label string, timeout time.Duration, cond func() bool) {
	t.Helper()
	if !eventually(timeout, cond) {
		t.Fatalf("timed out after %v waiting for %s", timeout, label)
	}
}

// statusLog is every ViewStatus the client saw, one per line.
func (c *client) statusLog() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	for _, s := range c.statuses {
		fmt.Fprintf(&b, "  %s %v total=%d rows=%d pending_cells=%d details_pending=%d details_loaded=%d on_demand=%v\n",
			s.at.Format("15:04:05.000"), s.state, s.total, s.rows, s.pendingCells, s.pending, s.loaded, s.onDemand)
	}
	return b.String()
}

// live reports whether the view shows n rows LIVE.
func (c *client) live(n int) bool {
	total, state := c.snapshot()
	return total == uint32(n) && state == kladosv1.SourceState_SOURCE_STATE_LIVE
}

// detailsDone reports whether the last ViewStatus of n rows, after some
// said details were pending, says none is (details are zero once the first
// sweep retires).
func (c *client) detailsDone(n int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	last := len(c.statuses) - 1
	if last < 0 || c.statuses[last].pending != 0 || c.statuses[last].total != uint32(n) {
		return false
	}
	for _, s := range c.statuses[:last] {
		if s.pending > 0 {
			return true
		}
	}
	return false
}

// firstLive is the first ViewStatus that said LIVE.
func (c *client) firstLive() (seenStatus, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.statuses {
		if s.state == kladosv1.SourceState_SOURCE_STATE_LIVE {
			return s, true
		}
	}
	return seenStatus{}, false
}

func cellText(c *kladosv1.Cell) string {
	switch v := c.GetV().(type) {
	case *kladosv1.Cell_S:
		return v.S
	case *kladosv1.Cell_State:
		return v.State.String()
	case nil:
		return "null"
	}
	return c.String()
}

// windowCells is the window's rows: name to cells by column.
func (c *client) windowCells(columns []string) map[string]map[string]*kladosv1.Cell {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]map[string]*kladosv1.Cell{}
	for _, r := range c.rows {
		cells := map[string]*kladosv1.Cell{}
		for i, cell := range r.GetCells() {
			cells[columns[i]] = cell
		}
		out[r.GetName()] = cells
	}
	return out
}

// records is the Store's Records for gvr, from a Store the View already
// holds.
func (r *rig) records(t testing.TB, gvr string) []*realtime.Record {
	snap, cancel := r.store(t, gvr).Subscribe(nopSub{})
	cancel()
	return snap
}

// store is the Store of gvr, which the View already holds.
func (r *rig) store(t testing.TB, gvr string) realtime.Store {
	st, release, err := r.eng.Stores.Acquire(context.Background(), realtime.SourceKey{Context: "fake", GVR: gvr})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	return st
}

type nopSub struct{}

func (nopSub) OnChanges([]realtime.Change) {}
func (nopSub) OnStatus(realtime.Status)    {}

func payloadBytes(stats map[string]synthetic.RequestStats) int64 {
	var n int64
	for _, s := range stats {
		n += s.PayloadBytes
	}
	return n
}

var secretColumns = []string{"Name", "Namespace", "Type", "Keys", "Age"}

func secretsSpec(ignoreMetadata bool) synthetic.Config {
	return synthetic.Config{Count: map[string]int{synthetic.GVRSecrets: 180, synthetic.GVRPods: 1}, HelmSecrets: 120, HelmPayloadBytes: 8 << 10,
		Namespaces: 4, Gzip: true, IgnoreMetadata: ignoreMetadata}
}

// checkSecretRows checks the window of a Secrets view: Helm release rows
// show their Type (filled from the selector) and Keys 1 (the plan's
// constant), the others their own.
func checkSecretRows(t *testing.T, c *client) {
	t.Helper()
	rows := c.windowCells(secretColumns)
	if len(rows) != 180 {
		t.Fatalf("%d rows in the window, want 180", len(rows))
	}
	helm := 0
	for name, cells := range rows {
		typ, keys := cellText(cells["Type"]), cells["Keys"]
		if strings.HasPrefix(name, "sh.helm.release.v1.") {
			helm++
			if typ != "helm.sh/release.v1" || keys.GetI() != 1 {
				t.Errorf("%s: Type %s, Keys %v", name, typ, keys)
			}
			continue
		}
		if typ != "Opaque" && typ != "kubernetes.io/tls" {
			t.Errorf("%s: Type %s", name, typ)
		}
	}
	if helm != 120 {
		t.Errorf("%d Helm release rows, want 120", helm)
	}
}

// A Secrets list reaches LIVE without the fake API server ever serving a
// Helm release payload: Helm release Secrets arrive as metadata.
func TestPlanSecretsListServesNoHelmPayload(t *testing.T) {
	r := newRig(t, secretsSpec(false), config.LoadingSettings{}, -1)
	c := dial(t, connectinprocess.New(r.server), true)
	c.openView("fake", synthetic.GVRSecrets, secretColumns, 500)
	waitFor(t, "180 Secrets live", time.Minute, func() bool { return c.live(180) && len(c.windowCells(secretColumns)) == 180 })
	checkSecretRows(t, c)

	stats := r.cluster.Stats()
	if n := payloadBytes(stats); n != 0 {
		t.Errorf("%d Helm payload bytes served: %v", n, stats)
	}
	if got := stats["secrets list metadata"].Objects; got != 120 {
		t.Errorf("%d Secrets listed as metadata, want 120: %v", got, stats)
	}
	if got := stats["secrets list full"].Objects; got != 60 {
		t.Errorf("%d Secrets listed in full, want 60: %v", got, stats)
	}
	if got := stats["secrets watch metadata"].Requests; got < 1 {
		t.Errorf("no metadata watch: %v", stats)
	}
	for _, l := range r.logs.lines("rt.source.page") {
		if l["partial"] == "false" {
			t.Errorf("the fake API server ignored a metadata request: %v", l)
		}
	}
}

var podColumns = []string{"Name", "Namespace", "Age", "Status", "Ready", "Restarts"}

func podsSpec(ignoreMetadata bool) synthetic.Config {
	// Bodies throttled, so the full sweep visibly follows the rows.
	return synthetic.Config{Count: map[string]int{synthetic.GVRPods: 300, synthetic.GVRNodes: 3, synthetic.GVRDeployments: 15},
		Namespaces: 4, BytesPerSecond: 2 << 20, IgnoreMetadata: ignoreMetadata}
}

// checkRowsBeforeDetails checks a metadata-first load of n pods: LIVE with
// every row and their details pending, then the details, then every
// Record full (the first sweep retired).
func checkRowsBeforeDetails(t *testing.T, r *rig, c *client, n int) {
	t.Helper()
	waitFor(t, "rows live", time.Minute, func() bool { return c.live(n) })
	first, _ := c.firstLive()
	if first.total != uint32(n) || first.rows != n {
		t.Errorf("first LIVE with total %d and %d rows, want %d", first.total, first.rows, n)
	}
	if first.pending == 0 || first.pendingCells == 0 {
		t.Errorf("the first LIVE status has no details pending (%+v): the rows did not complete before the details", first)
	}
	if !eventually(time.Minute, func() bool { return c.detailsDone(n) }) {
		t.Fatalf("no ViewStatus with every detail loaded after a minute; statuses:\n%s\nStore status: %+v\nrt.store.status: %v",
			c.statusLog(), r.store(t, synthetic.GVRPods).Status(), r.logs.lines("rt.store.status"))
	}
	for name, cells := range c.windowCells(podColumns) {
		for _, col := range podColumns {
			if cells[col].GetState() == kladosv1.CellState_CELL_STATE_PENDING {
				t.Errorf("%s: %s still pending after the details", name, col)
			}
		}
		if s := cellText(cells["Status"]); s != "Running" && s != "Pending" {
			t.Errorf("%s: Status %s", name, s)
		}
	}
	waitFor(t, "first sweep retired", 30*time.Second, func() bool { return len(r.logs.lines("rt.store.retire")) > 0 })
	recs := r.records(t, synthetic.GVRPods)
	if len(recs) != n {
		t.Errorf("%d Records, want %d", len(recs), n)
	}
	for _, rec := range recs {
		if rec.Fidelity() != realtime.FidelityFull {
			t.Fatalf("%s is still %v after retirement", rec.Name, rec.Fidelity())
		}
	}
	stats := r.cluster.Stats()
	if stats["pods list metadata"].Objects != int64(n) || stats["pods list full"].Objects != int64(n) {
		t.Errorf("want one metadata and one full sweep of %d pods: %v", n, stats)
	}
}

// Metadata first on pods: rows are complete, with their details pending,
// before the full sweep fills them.
func TestPlanMetadataFirstRowsCompleteBeforeDetails(t *testing.T) {
	r := newRig(t, podsSpec(false), metadataFirst(true), -1)
	c := dial(t, connectinprocess.New(r.server), true)
	c.openView("fake", synthetic.GVRPods, podColumns, 500)
	checkRowsBeforeDetails(t, r, c, 300)
	for _, l := range r.logs.lines("rt.source.page") {
		if l["partial"] == "false" {
			t.Errorf("the fake API server ignored a metadata request: %v", l)
		}
	}
}

// A server that ignores metadata requests (partial=false) answers with full
// objects; the Sources cut them down, and both plans still end correct.
func TestPlanIgnoredMetadataRequestsStillEndCorrect(t *testing.T) {
	t.Run("metadata first", func(t *testing.T) {
		r := newRig(t, podsSpec(true), metadataFirst(true), -1)
		c := dial(t, connectinprocess.New(r.server), true)
		c.openView("fake", synthetic.GVRPods, podColumns, 500)
		checkRowsBeforeDetails(t, r, c, 300)
		ignored := 0
		for _, l := range r.logs.lines("rt.source.page") {
			if l["partial"] == "false" {
				ignored++
			}
		}
		if ignored == 0 {
			t.Error("no rt.source.page partial=false line")
		}
	})
	t.Run("secrets", func(t *testing.T) {
		r := newRig(t, secretsSpec(true), config.LoadingSettings{}, -1)
		c := dial(t, connectinprocess.New(r.server), true)
		c.openView("fake", synthetic.GVRSecrets, secretColumns, 500)
		waitFor(t, "180 Secrets live", time.Minute, func() bool { return c.live(180) && len(c.windowCells(secretColumns)) == 180 })
		checkSecretRows(t, c)
		if n := r.cluster.Stats()["secrets list metadata"].PayloadBytes; n != 120*8<<10 {
			t.Errorf("%d payload bytes in the ignored metadata list, want every payload", n)
		}
		for _, rec := range r.records(t, synthetic.GVRSecrets) {
			if strings.HasPrefix(rec.Name, "sh.helm.") != (rec.Fidelity() == realtime.FidelityMetadata) || bytes.Contains(rec.Object.JSON(), []byte(`"release"`)) {
				t.Errorf("%s: %v, %s", rec.Name, rec.Fidelity(), rec.Object.JSON())
			}
		}
	})
}
