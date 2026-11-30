package source

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/util/flowcontrol"

	"github.com/Vilsol/klados/internal/realtime"
)

// Debug logging of a Source (docs/REALTIME_REDESIGN.md, section 21). None of
// this exists unless the Run context's logger emits debug lines: the
// listerWatcher's diag is nil then, no request carries reqStats, and the
// API measures nothing.

// reqStats is one request's measurements. The body is read, split and
// decoded on different goroutines, hence the atomics.
type reqStats struct {
	// Set by the API before it returns: time to response headers, without
	// the rate limiter's wait.
	ttfb      time.Duration
	rateLimit time.Duration
	// Set by gzipTransport: whether the response was gzip-compressed, and
	// its body bytes as they crossed the wire (bytes counts them after
	// decompression).
	gzip      atomic.Bool
	wireBytes atomic.Int64
	bytes     atomic.Int64
	readNs    atomic.Int64
	splitNs   atomic.Int64
	decodeNs  atomic.Int64
	// For a metadata request: 1 when the server honoured it, 2 when it
	// answered with full objects; 0 otherwise.
	partial atomic.Int32
}

type reqStatsKey struct{}

func withReqStats(ctx context.Context, st *reqStats) context.Context {
	return context.WithValue(ctx, reqStatsKey{}, st)
}

func reqStatsOf(ctx context.Context) *reqStats {
	st, _ := ctx.Value(reqStatsKey{}).(*reqStats)
	return st
}

// countingBody counts the bytes of a response body and the time spent
// blocked reading them (bytes after the transport's decompression).
type countingBody struct {
	io.ReadCloser
	st *reqStats
}

func (b countingBody) Read(p []byte) (int, error) {
	t := time.Now()
	n, err := b.ReadCloser.Read(p)
	b.st.readNs.Add(int64(time.Since(t)))
	b.st.bytes.Add(int64(n))
	return n, err
}

// wire is the response body's size on the wire.
func (st *reqStats) wire() int64 {
	if st.gzip.Load() {
		return st.wireBytes.Load()
	}
	return st.bytes.Load()
}

// gzipTransport makes visible what Go's transport otherwise does out of
// sight. For a request with reqStats (debug logging) it asks for gzip itself,
// exactly as the transport would, and decompresses the response itself, so
// the log can tell whether the server compressed it and how many bytes
// crossed the wire. Other requests pass through, and the transport's own
// transparent gzip applies.
type gzipTransport struct{ next http.RoundTripper }

func (g gzipTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	st := reqStatsOf(req.Context())
	if st == nil || req.Header.Get("Accept-Encoding") != "" || req.Header.Get("Range") != "" {
		return g.next.RoundTrip(req)
	}
	req = req.Clone(req.Context())
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := g.next.RoundTrip(req)
	if err != nil || !strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		return resp, err
	}
	st.gzip.Store(true)
	resp.Header.Del("Content-Encoding")
	resp.Header.Del("Content-Length")
	resp.ContentLength = -1
	resp.Uncompressed = true
	resp.Body = &gunzipBody{wire: resp.Body, st: st}
	return resp, nil
}

// gunzipBody decompresses lazily, so the gzip header is read with the body,
// not while the caller waits for the response headers.
type gunzipBody struct {
	wire io.ReadCloser
	st   *reqStats
	zr   *gzip.Reader
}

func (b *gunzipBody) Read(p []byte) (int, error) {
	if b.zr == nil {
		zr, err := gzip.NewReader(wireCounter{b.wire, b.st})
		if err != nil {
			return 0, err
		}
		b.zr = zr
	}
	return b.zr.Read(p)
}

func (b *gunzipBody) Close() error { return b.wire.Close() }

type wireCounter struct {
	r  io.Reader
	st *reqStats
}

func (w wireCounter) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	w.st.wireBytes.Add(int64(n))
	return n, err
}

// timedLimiter is the connection's shared rate limiter, unchanged, recording
// how long a request with reqStats waited in it.
type timedLimiter struct{ flowcontrol.RateLimiter }

func (l timedLimiter) Wait(ctx context.Context) error {
	st := reqStatsOf(ctx)
	if st == nil {
		return l.RateLimiter.Wait(ctx)
	}
	t := time.Now()
	err := l.RateLimiter.Wait(ctx)
	st.rateLimit += time.Since(t)
	return err
}

// arrival records the order objects of a snapshot reach the Sink, to tell
// whether it follows namespace-then-name order (the default list order).
type arrival struct {
	n          int
	inversions int
	first      [2]string
	prev       [2]string
}

func (a *arrival) add(ns, name string) {
	if a.n == 0 {
		a.first = [2]string{ns, name}
	} else if ns < a.prev[0] || (ns == a.prev[0] && name < a.prev[1]) {
		a.inversions++
	}
	a.prev = [2]string{ns, name}
	a.n++
}

func objKey(k [2]string) string {
	if k[0] == "" {
		return k[1]
	}
	return k[0] + "/" + k[1]
}

// diag is a Source's debug state. mu guards everything below it; it is taken
// once per object only while a snapshot is open.
type diag struct {
	ctx   context.Context
	store string
	start time.Time

	mu sync.Mutex
	// The open snapshot, if any.
	open     bool
	strategy string
	rv       string
	began    time.Time
	load     realtime.LoadStats
	// Order of the current page or stream batch, and of the whole snapshot.
	page, total arrival
	sinkNs      int64
	// The streaming watch of a watchlist snapshot; its bytes count at the end.
	stream  *reqStats
	pages   int
	watches int
	cycles  int
}

func newDiag(ctx context.Context, key realtime.SourceKey) *diag {
	if !realtime.DebugEnabled(ctx) {
		return nil
	}
	return &diag{ctx: ctx, store: realtime.LogKey(key), start: time.Now()}
}

func (d *diag) sinceStart() float64 { return realtime.Ms(time.Since(d.start)) }

// begin opens a snapshot.
func (d *diag) begin(strategy, rv, match string, limit int64) {
	d.mu.Lock()
	d.open, d.strategy, d.rv, d.began = true, strategy, rv, time.Now()
	d.load = realtime.LoadStats{Strategy: strategy, ResourceVersion: rv}
	d.page, d.total, d.sinkNs, d.pages, d.stream = arrival{}, arrival{}, 0, 0, nil
	d.mu.Unlock()
	slox.Debug(d.ctx, "rt.source.snapshot.start", "store", d.store, "strategy", strategy, "rv", rv,
		"rv_match", match, "limit", limit, "since_start_ms", d.sinceStart())
}

// upserted times one Sink.Upsert of an open snapshot and records its order.
// ns and name are read before the Upsert: the Sink owns the object after it.
func (d *diag) upserted(ns, name string, wait time.Duration) {
	d.mu.Lock()
	if d.open {
		d.page.add(ns, name)
		d.total.add(ns, name)
		d.sinkNs += int64(wait)
		if d.strategy == "watchlist" && d.page.n >= streamBatch {
			d.flushStreamLocked()
		}
	}
	d.mu.Unlock()
}

// streamBatch is how many streamed objects one rt.source.stream line covers.
const streamBatch = 1000

func (d *diag) flushStreamLocked() {
	if d.page.n == 0 {
		return
	}
	p := d.page
	d.page = arrival{}
	slox.Debug(d.ctx, "rt.source.stream", "store", d.store, "items", p.n, "first", objKey(p.first), "last", objKey(p.prev),
		"inversions", p.inversions, "snapshot_items", d.total.n, "elapsed_ms", realtime.Ms(time.Since(d.began)))
}

// request adds one request's measurements to the snapshot.
func (d *diag) request(st *reqStats, ttfb time.Duration) {
	d.mu.Lock()
	if d.open {
		d.load.Requests++
		d.load.Bytes += st.bytes.Load()
		d.load.WireBytes += st.wire()
		if st.gzip.Load() {
			d.load.Gzipped++
		}
		d.load.TTFB += ttfb
		d.load.Read += time.Duration(st.readNs.Load())
		d.load.Decode += time.Duration(st.decodeNs.Load() + st.splitNs.Load())
		d.load.RateLimit += st.rateLimit
	}
	d.mu.Unlock()
}

// page logs one LIST response of a snapshot and takes its order stats.
func (d *diag) pageDone(st *reqStats, ttfb, total time.Duration, cont bool, remaining *int64, rv string, err error) {
	d.request(st, ttfb)
	d.mu.Lock()
	p := d.page
	d.page = arrival{}
	d.pages++
	n, sink := d.pages, d.sinkNs
	d.sinkNs = 0
	d.load.SinkWait += time.Duration(sink)
	d.mu.Unlock()
	rem := int64(-1)
	if remaining != nil {
		rem = *remaining
	}
	args := []any{"store", d.store, "page", n, "items", p.n, "bytes", st.bytes.Load(), "wire_bytes", st.wire(), "gzip", st.gzip.Load(),
		"ttfb_ms", realtime.Ms(ttfb), "read_ms", realtime.Ms(time.Duration(st.readNs.Load())),
		"split_ms", realtime.Ms(time.Duration(st.splitNs.Load())), "decode_ms", realtime.Ms(time.Duration(st.decodeNs.Load())),
		"sink_ms", realtime.Ms(time.Duration(sink)), "ratelimit_ms", realtime.Ms(st.rateLimit), "total_ms", realtime.Ms(total),
		"continue", cont, "remaining", rem, "rv", rv,
		"first", objKey(p.first), "last", objKey(p.prev), "inversions", p.inversions}
	if p := st.partial.Load(); p != 0 {
		args = append(args, "partial", p == 1)
	}
	if err != nil {
		args = append(args, "error", err)
	}
	slox.Debug(d.ctx, "rt.source.page", args...)
}

// end closes the snapshot at the reflector's Replace and returns its totals.
func (d *diag) end(rv string) (realtime.LoadStats, bool) {
	d.mu.Lock()
	if !d.open {
		d.mu.Unlock()
		return realtime.LoadStats{}, false
	}
	if d.strategy == "watchlist" {
		d.flushStreamLocked()
	}
	d.open = false
	load := d.load
	if st := d.stream; st != nil {
		load.Bytes += st.bytes.Load()
		load.WireBytes += st.wire()
		load.Read += time.Duration(st.readNs.Load())
		load.Decode += time.Duration(st.decodeNs.Load() + st.splitNs.Load())
	}
	load.Items = d.total.n
	load.SinkWait += time.Duration(d.sinkNs)
	load.Wall = time.Since(d.began)
	if load.ResourceVersion == "" || load.ResourceVersion == "0" {
		load.ResourceVersion = rv
	}
	total := d.total
	d.mu.Unlock()
	slox.Debug(d.ctx, "rt.source.synced", "store", d.store, "strategy", load.Strategy, "rv", rv, "items", load.Items,
		"bytes", load.Bytes, "wire_bytes", load.WireBytes, "gzipped", load.Gzipped, "requests", load.Requests, "ttfb_ms", realtime.Ms(load.TTFB), "read_ms", realtime.Ms(load.Read),
		"decode_ms", realtime.Ms(load.Decode), "sink_ms", realtime.Ms(load.SinkWait), "ratelimit_ms", realtime.Ms(load.RateLimit),
		"total_ms", realtime.Ms(load.Wall), "first", objKey(total.first), "last", objKey(total.prev), "inversions", total.inversions,
		"since_start_ms", d.sinceStart())
	return load, true
}

// waitForChange logs that the Source stopped retrying until the connection
// changes. d may be nil.
func (d *diag) waitForChange(state realtime.SourceState) {
	if d == nil {
		return
	}
	slox.Debug(d.ctx, "rt.source.wait", "store", d.store, "state", realtime.StateName(state), "until", "connection_changed", "since_start_ms", d.sinceStart())
}

// watchDiag counts one watch's events for its end line.
type watchDiag struct {
	d                                           *diag
	id                                          int
	st                                          *reqStats
	start                                       time.Time
	initial                                     bool
	added, modified, deleted, bookmarks, errors int
	lastRV                                      string
}

func (d *diag) watchStarted(st *reqStats, ttfb time.Duration, rv string, initial bool, timeout *int64, bookmarks bool) *watchDiag {
	d.mu.Lock()
	d.watches++
	id := d.watches
	if initial && d.open {
		d.stream = st
		d.load.Requests++
		d.load.TTFB += ttfb
		d.load.RateLimit += st.rateLimit
	}
	d.mu.Unlock()
	to := int64(-1)
	if timeout != nil {
		to = *timeout
	}
	kind := "resume"
	if initial {
		kind = "watchlist"
	} else if rv == "" || rv == "0" {
		kind = "fresh"
	}
	slox.Debug(d.ctx, "rt.source.watch.start", "store", d.store, "watch", id, "kind", kind, "rv", rv, "timeout_s", to,
		"bookmarks", bookmarks, "ttfb_ms", realtime.Ms(ttfb), "ratelimit_ms", realtime.Ms(st.rateLimit), "since_start_ms", d.sinceStart())
	return &watchDiag{d: d, id: id, st: st, start: time.Now(), initial: initial}
}

func (d *diag) watchFailed(st *reqStats, ttfb time.Duration, rv string, initial bool, err error) {
	slox.Debug(d.ctx, "rt.source.watch.fail", "store", d.store, "rv", rv, "watchlist", initial, "ttfb_ms", realtime.Ms(ttfb),
		"ratelimit_ms", realtime.Ms(st.rateLimit), "error", err, "since_start_ms", d.sinceStart())
}

// event counts one event; errors (a 410 among them) get a line each.
func (w *watchDiag) event(e watch.Event) {
	switch e.Type {
	case watch.Added:
		w.added++
	case watch.Modified:
		w.modified++
	case watch.Deleted:
		w.deleted++
	case watch.Bookmark:
		w.bookmarks++
	case watch.Error:
		w.errors++
		err := apierrors.FromObject(e.Object)
		slox.Debug(w.d.ctx, "rt.source.watch.error", "store", w.d.store, "watch", w.id, "code", apierrors.ReasonForError(err),
			"expired", apierrors.IsResourceExpired(err) || apierrors.IsGone(err), "error", err, "since_start_ms", w.d.sinceStart())
		return
	}
	if m, ok := e.Object.(metav1.Object); ok {
		w.lastRV = m.GetResourceVersion()
	}
}

func (w *watchDiag) end(reason string) {
	slox.Debug(w.d.ctx, "rt.source.watch.end", "store", w.d.store, "watch", w.id, "reason", reason,
		"duration_ms", realtime.Ms(time.Since(w.start)), "bytes", w.st.bytes.Load(), "added", w.added, "modified", w.modified,
		"deleted", w.deleted, "bookmarks", w.bookmarks, "errors", w.errors, "last_rv", w.lastRV,
		"decode_ms", realtime.Ms(time.Duration(w.st.decodeNs.Load()+w.st.splitNs.Load())), "since_start_ms", w.d.sinceStart())
}
