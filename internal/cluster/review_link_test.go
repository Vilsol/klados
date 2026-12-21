package cluster

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/metrics"
)

// natProxy forwards TCP to backend and can forget the connections it has, as
// a NAT or VPN gateway does over a laptop's sleep: they stay open and carry
// nothing, and new ones work.
type natProxy struct {
	ln      net.Listener
	mu      sync.Mutex
	epoch   int
	dropped atomic.Int64
}

func newNAT(t *testing.T, backend string) *natProxy {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	testza.AssertNoError(t, err)
	p := &natProxy{ln: ln}
	var conns sync.Map
	t.Cleanup(func() {
		_ = ln.Close()
		conns.Range(func(k, _ any) bool { _ = k.(net.Conn).Close(); return true })
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s, err := net.Dial("tcp", backend)
			if err != nil {
				_ = c.Close()
				continue
			}
			conns.Store(c, nil)
			conns.Store(s, nil)
			p.mu.Lock()
			mine := p.epoch
			p.mu.Unlock()
			pipe := func(dst, src net.Conn) {
				buf := make([]byte, 32<<10)
				for {
					n, err := src.Read(buf)
					if err != nil {
						_ = dst.Close()
						return
					}
					p.mu.Lock()
					live := p.epoch == mine
					p.mu.Unlock()
					if live {
						_, _ = dst.Write(buf[:n])
					} else {
						p.dropped.Add(1)
					}
				}
			}
			go pipe(c, s)
			go pipe(s, c)
		}
	}()
	return p
}

func (p *natProxy) forget() { p.mu.Lock(); p.epoch++; p.mu.Unlock() }

// The API server is healthy and reachable all the time; only the TCP
// connection klados had is dead. Real timing: takes a minute or two.
func TestReview_DeadTCPConnectionToAHealthyCluster(t *testing.T) {
	if os.Getenv("REVIEW_SLOW") == "" {
		t.Skip("REVIEW_SLOW=1 runs it (about two minutes)")
	}
	srv := httptest.NewUnstartedServer(syntheticAPI())
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	nat := newNAT(t, srv.Listener.Addr().String())

	log := &eventLog{}
	m := NewManager(log.emit, nil, noopLogger())
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{token: t0ken}", map[string]string{"prod": "https://" + nat.ln.Addr().String()}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "prod"))
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	defer func() { _ = m.DisconnectAll() }()
	f := linkFixture{m: m, log: log, id: id}
	f.await(t, StatusConnected)
	testza.AssertNoError(t, f.listPods(context.Background()))

	// The same calls without the gate, as they were made before it.
	plainNAT := newNAT(t, srv.Listener.Addr().String())
	plain, err := kubernetes.NewForConfig(&rest.Config{Host: "https://" + plainNAT.ln.Addr().String(), BearerToken: "t0ken", QPS: -1, TLSClientConfig: rest.TLSClientConfig{Insecure: true}})
	testza.AssertNoError(t, err)
	plainList := func(d time.Duration) error {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		defer cancel()
		_, err := plain.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
		return err
	}
	testza.AssertNoError(t, plainList(5*time.Second))
	plainNAT.forget()
	plainBack := make(chan time.Duration, 1)
	go func() {
		begin := time.Now()
		for plainList(4*time.Second) != nil {
			time.Sleep(500 * time.Millisecond)
		}
		plainBack <- time.Since(begin)
	}()

	nat.forget()
	start := time.Now()
	fresh := func() error {
		c := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: srv.Client().Transport.(*http.Transport).TLSClientConfig}, Timeout: 5 * time.Second}
		resp, err := c.Get("https://" + nat.ln.Addr().String() + "/version")
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	var refusals, freshOK int
	var firstRefusal, lastRefusal, firstOK time.Duration
	for time.Since(start) < 150*time.Second && firstOK == 0 {
		if fresh() == nil {
			freshOK++
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		err := f.listPods(ctx)
		cancel()
		if _, ok := Unavailable(err); ok {
			refusals++
			lastRefusal = time.Since(start)
			if firstRefusal == 0 {
				firstRefusal = lastRefusal
			}
		} else if err == nil {
			firstOK = time.Since(start)
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Logf("a fresh connection worked %d times; calls refused from %s to %s (%d of them), first success at %s; statuses %v",
		freshOK, firstRefusal, lastRefusal, refusals, firstOK, log.statuses(id))
	t.Logf("without the gate, calls worked again after %s", <-plainBack)
	testza.AssertEqual(t, 0, refusals, "calls to a healthy cluster were refused")
}

// "Retry now" while a question to a silent cluster is open. The network came
// back, but the open question was lost with the old one.
func TestReview_RetryDuringAnOpenQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := &fakeCluster{serve: silent}
		conn, log, stop := monitored(t, cluster)
		defer stop()
		time.Sleep(6 * time.Second)
		testza.AssertEqual(t, []string{"error"}, log.statuses("c"))
		// The network is back: every new request is answered at once.
		cluster.set(after(10 * time.Millisecond))
		asked := len(cluster.times())
		start := time.Now()
		conn.link.retry()
		for !conn.link.ready() && time.Since(start) < 2*time.Minute {
			time.Sleep(100 * time.Millisecond)
		}
		t.Logf("usable %s after Retry now; %d questions asked before, the next one at +%s", time.Since(start), asked, cluster.times()[asked].Sub(start))
		testza.AssertTrue(t, time.Since(start) < 5*time.Second, "Retry now took %s", time.Since(start))
	})
}

// With an HTTP proxy the message names who refuses.
func TestReview_ProxyIsNamedInTheCause(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	testza.AssertNoError(t, err)
	proxy := ln.Addr().String()
	_ = ln.Close()
	cfg := &rest.Config{Host: "https://api.example.test:6443", Proxy: func(*http.Request) (*url.URL, error) { return url.Parse("http://" + proxy) }}
	conn, err := newConnection(context.Background(), cfg, defaultMonitorTiming, KubeContext{ID: "c", Name: "c"}, func() string { return "c" })
	testza.AssertNoError(t, err)
	defer conn.cancel()
	a := conn.monitor.ask(context.Background())
	t.Log("cause:", conn.monitor.cause(a.err), "| error:", a.err)
	testza.AssertContains(t, conn.monitor.cause(a.err), proxy)
}

// A context behind a proxy-url gets a transport of its own per client; the
// link keeps every one until the disconnect.
func TestReview_TransportsOfAProxiedCluster(t *testing.T) {
	cfg := &rest.Config{Host: "https://api.example.test:6443", Proxy: func(*http.Request) (*url.URL, error) { return nil, nil }}
	conn, err := newConnection(context.Background(), cfg, defaultMonitorTiming, KubeContext{ID: "c", Name: "c"}, func() string { return "c" })
	testza.AssertNoError(t, err)
	defer conn.cancel()
	before := len(conn.link.transports)
	for range 100 {
		p, err := metrics.NewPrometheusProvider("https://api.example.test:6443/api/v1/namespaces/m/services/http:p:80/proxy", conn.Config)
		testza.AssertNoError(t, err)
		p.Close()
	}
	t.Logf("transports held: %d, after 100 short-lived clients %d", before, len(conn.link.transports))
	testza.AssertEqual(t, before, len(conn.link.transports))
}

// A call that was in flight gets its answer: the cluster is there. How long
// are other calls still refused?
func TestReview_HeardWhileRefusing(t *testing.T) {
	worst := time.Duration(0)
	for _, down := range []time.Duration{40 * time.Second, 60 * time.Second, 75 * time.Second, 90 * time.Second, 110 * time.Second} {
		synctest.Test(t, func(t *testing.T) {
			cluster := &fakeCluster{serve: after(10 * time.Millisecond)}
			conn, _, stop := monitored(t, cluster)
			defer stop()
			time.Sleep(time.Second)
			back := make(chan struct{})
			held := func(ctx context.Context, n int) (int, error) {
				if n >= 0 {
					return 0, errRefused // the probe's own requests
				}
				select {
				case <-back:
					return http.StatusOK, nil
				case <-ctx.Done():
					return 0, ctx.Err()
				}
			}
			cluster.set(held)
			answered := make(chan time.Time, 1)
			go func() { _ = call(conn); answered <- time.Now() }()
			time.Sleep(down)
			testza.AssertFalse(t, conn.link.ready())
			cluster.set(after(10 * time.Millisecond))
			close(back)
			at := <-answered
			_, refused := Unavailable(call(conn))
			testza.AssertTrue(t, refused)
			for !conn.link.ready() {
				time.Sleep(10 * time.Millisecond)
			}
			worst = max(worst, time.Since(at))
		})
	}
	t.Logf("calls refused for up to %s after the cluster was heard from", worst)
	testza.AssertTrue(t, worst < 3*time.Second)
}

// Bytes on an upgraded connection (a shell, a port-forward, a download
// through exec) that starves the probe do not count as hearing from the
// cluster.
func TestReview_UpgradedStreamCountsAsAlive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := &fakeCluster{serve: after(10 * time.Millisecond)}
		conn, log, stop := monitored(t, cluster)
		defer stop()
		time.Sleep(time.Second)
		pr, pw := io.Pipe()
		tr := conn.link.transportWrapper(roundTrip(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusSwitchingProtocols, Header: http.Header{}, Body: pr, Request: r}, nil
		}))
		req, _ := http.NewRequest(http.MethodPost, "http://api.test/exec", nil)
		resp, err := tr.RoundTrip(req)
		testza.AssertNoError(t, err)
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			for ctx.Err() == nil {
				time.Sleep(200 * time.Millisecond)
				_, _ = pw.Write([]byte("data"))
			}
			_ = pw.Close()
		}()
		go func() { _, _ = io.Copy(io.Discard, resp.Body) }()
		cluster.set(silent)
		time.Sleep(time.Minute)
		cancel()
		testza.AssertEqual(t, []string{"connected"}, log.statuses("c"))
		time.Sleep(time.Second)
	})
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// What a cluster that stays down costs in an hour.
func TestReview_AnHourDown(t *testing.T) {
	for name, serve := range map[string]func(context.Context, int) (int, error){"refusing": nil, "silent": silent} {
		synctest.Test(t, func(t *testing.T) {
			cluster := &fakeCluster{serve: serve}
			_, log, stop := monitored(t, cluster)
			defer stop()
			time.Sleep(time.Hour)
			t.Logf("%s: %d questions, status events %v, %d problem events", name, len(cluster.times()), log.statuses("c"), len(log.on("status:c:problem")))
			testza.AssertEqual(t, 1, len(log.statuses("c")))
			testza.AssertEqual(t, 1, len(log.on("status:c:problem")))
		})
	}
}
