package synthetic

import (
	"compress/gzip"
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
)

// gzipThreshold is the response size above which the API server compresses
// (k8s.io/apiserver responsewriters, defaultGzipThresholdBytes).
const gzipThreshold = 128 << 10

// wire applies Config.TTFB, BytesPerSecond, LinkBytesPerSecond and Gzip to
// next's responses, and counts the bytes each sends (Stats).
func (c *Cluster) wire(next http.Handler) http.Handler {
	var shared *link
	if c.cfg.LinkBytesPerSecond > 0 {
		shared = &link{bps: float64(c.cfg.LinkBytesPerSecond)}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t := &tap{}
		w = &tapped{ResponseWriter: w, tap: t}
		r = r.WithContext(context.WithValue(r.Context(), tapKey{}, t))
		q := r.URL.Query()
		watching := q.Get("watch") == "true" || q.Get("watch") == "1"
		_, _, _, name, ok := route(r.URL.Path)
		list := r.Method == http.MethodGet && ok && name == "" && !watching
		fresh := (list && q.Get("resourceVersion") == "" && q.Get("continue") == "") || (watching && q.Get("sendInitialEvents") == "true")
		if fresh && c.cfg.TTFB > 0 && !sleep(r.Context(), c.cfg.TTFB) {
			return
		}
		if shared != nil {
			w = &linked{ResponseWriter: w, ctx: r.Context(), link: shared}
		}
		if c.cfg.BytesPerSecond > 0 {
			w = &throttled{ResponseWriter: w, ctx: r.Context(), bps: float64(c.cfg.BytesPerSecond)}
		}
		if list && c.cfg.Gzip && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			g := &gzipped{ResponseWriter: w}
			defer g.close()
			w = g
		}
		next.ServeHTTP(w, r)
	})
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// throttled paces a response body to bps bytes per second since its first
// byte.
type throttled struct {
	http.ResponseWriter
	ctx   context.Context
	bps   float64
	start time.Time
	sent  int64
}

func (t *throttled) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		if t.start.IsZero() {
			t.start = time.Now()
		}
		n, err := t.ResponseWriter.Write(p[:min(len(p), 16<<10)])
		written += n
		t.sent += int64(n)
		if err != nil {
			return written, err
		}
		p = p[n:]
		due := t.start.Add(time.Duration(float64(t.sent) / t.bps * float64(time.Second)))
		if wait := time.Until(due); wait > 0 {
			t.Flush()
			if !sleep(t.ctx, wait) {
				return written, t.ctx.Err()
			}
		}
	}
	return written, nil
}

func (t *throttled) Flush() {
	if f, ok := t.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// link is one connection's bandwidth that every response shares: each chunk
// takes the next free slot of the link and is written when its slot ends.
type link struct {
	bps  float64
	mu   sync.Mutex
	free time.Time
}

const linkChunk = 4 << 10

// reserve books n bytes on the link and returns when they have crossed it.
func (l *link) reserve(n int) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	start := time.Now()
	if l.free.After(start) {
		start = l.free
	}
	l.free = start.Add(time.Duration(float64(n) / l.bps * float64(time.Second)))
	return l.free
}

type linked struct {
	http.ResponseWriter
	ctx  context.Context
	link *link
}

func (l *linked) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		chunk := p[:min(len(p), linkChunk)]
		if !sleep(l.ctx, time.Until(l.link.reserve(len(chunk)))) {
			return written, l.ctx.Err()
		}
		n, err := l.ResponseWriter.Write(chunk)
		written += n
		if err != nil {
			return written, err
		}
		l.Flush()
		p = p[n:]
	}
	return written, nil
}

func (l *linked) Flush() {
	if f, ok := l.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// gzipped holds a response back until it passes gzipThreshold, then sends
// it gzip-compressed; a smaller one goes out as it is when the handler ends.
type gzipped struct {
	http.ResponseWriter
	code int
	buf  []byte
	zw   *gzip.Writer
}

func (g *gzipped) WriteHeader(code int) {
	if g.zw == nil {
		g.code = code
	}
}

func (g *gzipped) Write(p []byte) (int, error) {
	if g.zw != nil {
		return g.zw.Write(p)
	}
	g.buf = append(g.buf, p...)
	if len(g.buf) < gzipThreshold {
		return len(p), nil
	}
	h := g.ResponseWriter.Header()
	h.Set("Content-Encoding", "gzip")
	h.Add("Vary", "Accept-Encoding")
	h.Del("Content-Length")
	if g.code != 0 {
		g.ResponseWriter.WriteHeader(g.code)
	}
	g.zw, _ = gzip.NewWriterLevel(g.ResponseWriter, gzip.BestSpeed)
	_, err := g.zw.Write(g.buf)
	g.buf = nil
	return len(p), err
}

func (g *gzipped) Flush() {
	if g.zw != nil {
		_ = g.zw.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipped) close() {
	if g.zw != nil {
		_ = g.zw.Close()
		return
	}
	if g.code != 0 {
		g.ResponseWriter.WriteHeader(g.code)
	}
	if len(g.buf) > 0 {
		_, _ = g.ResponseWriter.Write(g.buf)
	}
}
