package synthetic

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
)

// RequestStats is what the Cluster served for one kind of request, keyed
// "<resource> <verb> <form>" in Stats: verb list, watch or get, form full or
// metadata as the client asked (a metadata request answered in full under
// IgnoreMetadata still counts as metadata, with its payload bytes).
type RequestStats struct {
	Requests int64 `json:"requests"`
	// Objects rendered into responses, watch events included.
	Objects int64 `json:"objects"`
	// Body bytes before compression.
	Bytes int64 `json:"bytes"`
	// Body bytes as sent, after gzip; over HTTP only.
	WireBytes int64 `json:"wireBytes"`
	// Bytes of Helm release payloads (the release value) in those objects.
	PayloadBytes int64 `json:"payloadBytes"`
}

type counter struct {
	requests, objects, bytes, wire, payload atomic.Int64
}

// counter counts one more request of kind, verb and form.
func (c *Cluster) counter(kind int, verb string, meta bool) *counter {
	form := "full"
	if meta {
		form = "metadata"
	}
	v, _ := c.stats.LoadOrStore(kinds[kind].resource+" "+verb+" "+form, &counter{})
	ct := v.(*counter)
	ct.requests.Add(1)
	return ct
}

// Stats is what was served so far, by request kind.
func (c *Cluster) Stats() map[string]RequestStats {
	out := map[string]RequestStats{}
	c.stats.Range(func(k, v any) bool {
		ct := v.(*counter)
		out[k.(string)] = RequestStats{Requests: ct.requests.Load(), Objects: ct.objects.Load(), Bytes: ct.bytes.Load(),
			WireBytes: ct.wire.Load(), PayloadBytes: ct.payload.Load()}
		return true
	})
	return out
}

// sent counts what was rendered and goes out: not all of it does with a label selector.
func (ct *counter) sent(rendered *counter) {
	if ct != nil {
		ct.objects.Add(rendered.objects.Load())
		ct.payload.Add(rendered.payload.Load())
	}
}

// countingWriter counts what passes to w into n.
type countingWriter struct {
	w io.Writer
	n *atomic.Int64
}

func (c countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n.Add(int64(n))
	return n, err
}

// tap counts a response's bytes as sent once the handler knows the request's
// kind (tap.ct); wire puts it in the request's context.
type tap struct {
	ct atomic.Pointer[counter]
}

type tapKey struct{}

func tapOf(ctx context.Context) *tap {
	t, _ := ctx.Value(tapKey{}).(*tap)
	return t
}

type tapped struct {
	http.ResponseWriter
	tap *tap
}

func (t *tapped) Write(p []byte) (int, error) {
	n, err := t.ResponseWriter.Write(p)
	if ct := t.tap.ct.Load(); ct != nil {
		ct.wire.Add(int64(n))
	}
	return n, err
}

func (t *tapped) Flush() {
	if f, ok := t.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// bodyCounted counts a response's bytes before compression.
type bodyCounted struct {
	http.ResponseWriter
	ct *counter
}

func (b *bodyCounted) Write(p []byte) (int, error) {
	n, err := b.ResponseWriter.Write(p)
	b.ct.bytes.Add(int64(n))
	return n, err
}

func (b *bodyCounted) Flush() {
	if f, ok := b.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// wantsMetadata reports whether an Accept header asks for
// PartialObjectMetadataList (a list) or PartialObjectMetadata (a watch or a
// get) from meta.k8s.io/v1, the way client-go's metadata client does.
func wantsMetadata(accept string, list bool) bool {
	want := "PartialObjectMetadata"
	if list {
		want += "List"
	}
	for mediaType := range strings.SplitSeq(accept, ",") {
		params := map[string]string{}
		parts := strings.Split(mediaType, ";")
		if strings.TrimSpace(parts[0]) != "application/json" {
			continue
		}
		for _, p := range parts[1:] {
			k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
			params[k] = v
		}
		if params["as"] == want && params["g"] == "meta.k8s.io" && params["v"] == "v1" {
			return true
		}
	}
	return false
}
