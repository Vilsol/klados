package source

import (
	"bufio"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/realtime"
)

// listServer streams a pod list of n items with pad bytes each, gzipped when
// the request accepts it, as the API server does for large lists. It records
// whether the last request asked for gzip.
func listServer(t *testing.T, n, pad int, tls bool) (*httptest.Server, *atomic.Bool) {
	asked := &atomic.Bool{}
	padding := strings.Repeat("x", pad)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		gz := strings.Contains(r.Header.Get("Accept-Encoding"), "gzip")
		asked.Store(gz)
		var out io.Writer = w
		if gz {
			w.Header().Set("Content-Encoding", "gzip")
			zw, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
			defer zw.Close()
			out = zw
		}
		bw := bufio.NewWriterSize(out, 64<<10)
		defer bw.Flush()
		_, _ = io.WriteString(bw, `{"kind":"PodList","apiVersion":"v1","metadata":{"resourceVersion":"7"},"items":[`)
		for i := range n {
			if i > 0 {
				_ = bw.WriteByte(',')
			}
			_, _ = fmt.Fprintf(bw, `{"metadata":{"namespace":"ns","name":"p%07d","uid":"u%d"},"spec":{"pad":"%s"}}`, i, i, padding)
		}
		_, _ = io.WriteString(bw, `]}`)
	}))
	if tls {
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	return srv, asked
}

func podAPI(t *testing.T, cfg *rest.Config) *RESTAPI {
	t.Helper()
	api, err := NewRESTAPI(cfg, realtime.SourceKey{GVR: "core.v1.pods"}, "Pod")
	testza.AssertNoError(t, err)
	return api
}

// Large lists are gzip-compressed. With debug logging the request's stats
// say so and count the bytes on the wire; without, Go's transport negotiates
// gzip itself. DisableCompression in the kubeconfig turns both off.
func TestListsNegotiateGzip(t *testing.T) {
	srv, asked := listServer(t, 200, 2000, false)
	api := podAPI(t, &rest.Config{Host: srv.URL})

	st := &reqStats{}
	n := 0
	meta, err := api.List(withReqStats(context.Background(), st), metav1.ListOptions{ResourceVersion: "0"}, func(*unstructured.Unstructured) { n++ })
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "7", meta.ResourceVersion)
	testza.AssertEqual(t, 200, n)
	testza.AssertTrue(t, asked.Load())
	testza.AssertTrue(t, st.gzip.Load(), "the response was compressed")
	testza.AssertTrue(t, st.wire() > 0 && st.wire() < st.bytes.Load()/10, "wire %d bytes %d", st.wire(), st.bytes.Load())

	n = 0
	_, err = api.List(context.Background(), metav1.ListOptions{ResourceVersion: "0"}, func(*unstructured.Unstructured) { n++ })
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 200, n)
	testza.AssertTrue(t, asked.Load(), "gzip without debug logging")

	// client-go honours DisableCompression only on transports of its own,
	// which a TLS connection gets.
	tlsSrv, asked := listServer(t, 200, 2000, true)
	plain := podAPI(t, &rest.Config{Host: tlsSrv.URL, DisableCompression: true, TLSClientConfig: rest.TLSClientConfig{Insecure: true}})
	st = &reqStats{}
	n = 0
	_, err = plain.List(withReqStats(context.Background(), st), metav1.ListOptions{}, func(*unstructured.Unstructured) { n++ })
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 200, n)
	testza.AssertFalse(t, asked.Load())
	testza.AssertFalse(t, st.gzip.Load())
	testza.AssertEqual(t, st.bytes.Load(), st.wire())
}

// A resourceVersion "0" list served from the watch cache ignores the page
// limit and arrives whole, hundreds of megabytes for a large kind. It is
// decoded as it streams in, so the heap holds a few items, never the body.
func TestAHugeListResponseIsDecodedInBoundedMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("streams 320 MB")
	}
	n, pad := 5000, 64<<10
	if raceEnabled {
		n = 500
	}
	srv, _ := listServer(t, n, pad, false)
	api := podAPI(t, &rest.Config{Host: srv.URL})

	runtime.GC()
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(sample)
	base := int64(sample[0].Value.Uint64())
	var peak atomic.Int64
	stop := make(chan struct{})
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
			metrics.Read(s)
			if v := int64(s[0].Value.Uint64()) - base; v > peak.Load() {
				peak.Store(v)
			}
		}
	}()
	st := &reqStats{}
	items := 0
	_, err := api.List(withReqStats(context.Background(), st), metav1.ListOptions{ResourceVersion: "0", Limit: 500}, func(*unstructured.Unstructured) { items++ })
	close(stop)
	<-sampled
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, n, items)
	testza.AssertTrue(t, st.gzip.Load())
	body := st.bytes.Load()
	t.Logf("%d MB body (%d KB on the wire), peak heap %d MB above the start", body>>20, st.wire()>>10, peak.Load()>>20)
	// About 130 items are in flight at once (the decode queues), 8 MB, and
	// the collector lets garbage reach about twice the live heap.
	testza.AssertTrue(t, peak.Load() < 96<<20, "peak heap %d MB for a %d MB body", peak.Load()>>20, body>>20)
}
