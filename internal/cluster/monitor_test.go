package cluster

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/metrics"
)

// Tests of the monitor's pace, with its real timing on synctest's fake
// clock: nothing in them depends on how fast the machine is.

// fakeCluster is a transport that answers in memory.
type fakeCluster struct {
	mu sync.Mutex
	// serve answers a request; nil refuses the connection.
	serve func(ctx context.Context, n int) (int, error)
	// asked is when each /version request was made.
	asked []time.Time
	open  int
}

var errRefused = &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}

func (c *fakeCluster) set(serve func(ctx context.Context, n int) (int, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.serve = serve
}

func (c *fakeCluster) RoundTrip(req *http.Request) (*http.Response, error) {
	c.mu.Lock()
	n := -1
	if req.URL.Path == "/version" {
		n = len(c.asked)
		c.asked = append(c.asked, time.Now())
	}
	serve := c.serve
	c.open++
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.open--
		c.mu.Unlock()
	}()
	if serve == nil {
		return nil, errRefused
	}
	code, err := serve(req.Context(), n)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"gitVersion":"v1"}`)), Request: req}, nil
}

// CloseIdleConnections is what tells a pooling transport.
func (c *fakeCluster) CloseIdleConnections() {}

func (c *fakeCluster) times() []time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Time(nil), c.asked...)
}

func silent(ctx context.Context, _ int) (int, error) {
	<-ctx.Done()
	return 0, ctx.Err()
}

func after(d time.Duration) func(context.Context, int) (int, error) {
	return func(ctx context.Context, _ int) (int, error) {
		select {
		case <-time.After(d):
			return http.StatusOK, nil
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}

// monitored runs the monitor of a connection to cluster and logs its states
// like a Manager's events; stop closes it. There is no Manager: its
// deadlock-detecting mutexes share timers with other tests, which a fake
// clock does not allow.
func monitored(t *testing.T, cluster *fakeCluster, change ...func(*monitorTiming)) (conn *Connection, log *eventLog, stop func()) {
	t.Helper()
	timing := defaultMonitorTiming
	for _, fn := range change {
		fn(&timing)
	}
	log = &eventLog{}
	conn, err := newConnection(context.Background(), &rest.Config{Host: "http://api.test", Transport: cluster}, timing, KubeContext{ID: "c", Name: "c"}, func() string { return "c" })
	testza.AssertNoError(t, err)
	conn.monitor.reportVersion = func(string) {}
	conn.monitor.report = func(st linkState) {
		prev, changed, recovered := conn.link.set(st)
		if recovered {
			log.emit("recovered", time.Now())
		}
		if changed && !prev.problem.equal(st.problem) {
			log.emit("status:c:problem", st.problem)
		}
		if changed && prev.status != st.status {
			log.emit("status:c:connection", st.status.String())
		}
	}
	go conn.monitor.run(conn.connCtx)
	return conn, log, func() {
		conn.link.close()
		conn.cancel()
		synctest.Wait()
		cluster.mu.Lock()
		defer cluster.mu.Unlock()
		testza.AssertEqual(t, 0, cluster.open)
	}
}

func call(conn *Connection) error { return callWith(FailFast(context.Background()), conn) }

func callWith(ctx context.Context, conn *Connection) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://api.test/api/v1/pods", nil)
	rt, err := rest.TransportFor(conn.Config)
	if err != nil {
		return err
	}
	resp, err := rt.RoundTrip(req)
	if err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return err
}

func TestMonitor_SilenceIsReportedWithinSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := &fakeCluster{serve: silent}
		conn, log, stop := monitored(t, cluster)
		defer stop()
		// A call made at once waits for the verdict, no longer.
		start := time.Now()
		err := call(conn)
		_, refused := Unavailable(err)
		testza.AssertTrue(t, refused, "%v", err)
		testza.AssertEqual(t, defaultMonitorTiming.first, time.Since(start))
		testza.AssertEqual(t, []string{"error"}, log.statuses("c"))
		testza.AssertEqual(t, []any{&Problem{Kind: ProblemUnreachable, Message: "api.test: no answer"}}, log.on("status:c:problem"))
	})
}

// The question stays open after the verdict: the answer of a very slow
// cluster counts when it comes, and from then on the cluster is given the
// time it needs.
func TestMonitor_SlowClusterIsNotLockedOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := &fakeCluster{serve: after(12 * time.Second)}
		_, log, stop := monitored(t, cluster)
		defer stop()
		time.Sleep(13 * time.Second)
		testza.AssertEqual(t, []string{"error", "connected"}, log.statuses("c"))
		time.Sleep(time.Hour)
		testza.AssertEqual(t, []string{"error", "connected"}, log.statuses("c"))
	})
}

func TestMonitor_OneFailedAnswerIsNotAnOutage(t *testing.T) {
	for name, fail := range map[string]func(context.Context, int) (int, error){
		"silent":  silent,
		"refused": func(context.Context, int) (int, error) { return 0, errRefused },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := &fakeCluster{serve: func(ctx context.Context, n int) (int, error) {
					if n%2 == 1 {
						return fail(ctx, n)
					}
					return http.StatusOK, nil
				}}
				_, log, stop := monitored(t, cluster)
				defer stop()
				time.Sleep(time.Hour)
				testza.AssertEqual(t, []string{"connected"}, log.statuses("c"))
				testza.AssertLen(t, log.on("status:c:problem"), 0)
			})
		})
	}
}

// Calls that hear from the cluster prove it is there, whatever becomes of
// the probes.
func TestMonitor_HearingFromTheClusterCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := &fakeCluster{serve: after(0)}
		conn, log, stop := monitored(t, cluster)
		synctest.Wait()
		cluster.set(silent)
		body, w := io.Pipe()
		stream := &linkBody{ReadCloser: body, link: conn.link, done: func() {}}
		go func() { _, _ = io.Copy(io.Discard, stream) }()
		for range 600 {
			time.Sleep(time.Second)
			_, _ = w.Write([]byte("log line\n"))
		}
		testza.AssertEqual(t, []string{"connected"}, log.statuses("c"))
		_ = w.Close()
		time.Sleep(time.Minute)
		testza.AssertEqual(t, []string{"connected", "error"}, log.statuses("c"))
		stop()
	})
}

// An unanswered call has the monitor look at once: nothing waits for the
// next periodic probe.
func TestMonitor_UnansweredCallBringsTheVerdictForward(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := &fakeCluster{serve: after(0)}
		conn, log, stop := monitored(t, cluster, func(tm *monitorTiming) { tm.interval = 24 * time.Hour })
		time.Sleep(time.Minute)
		testza.AssertNoError(t, call(conn))
		cluster.set(silent)
		time.Sleep(time.Minute)
		testza.AssertEqual(t, []string{"connected"}, log.statuses("c"))
		done := make(chan error, 1)
		go func() { done <- call(conn) }()
		tm := defaultMonitorTiming
		time.Sleep(tm.quiet + tm.silence + time.Millisecond)
		testza.AssertEqual(t, []string{"connected", "error"}, log.statuses("c"))
		select {
		case err := <-done:
			t.Fatalf("the unanswered call was cut: %v", err)
		default:
		}
		stop()
		testza.AssertNotNil(t, <-done)
	})
}

// An operation without a timeout does not wait for a cluster for ever: its
// call ends with the cause.
func TestMonitor_OperationGivesUpOnALongOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := &fakeCluster{serve: after(0)}
		conn, _, stop := monitored(t, cluster)
		defer stop()
		// The plain context is a library's that knows of no gate.
		op := ThroughOutages(context.Background())
		testza.AssertNoError(t, callWith(op, conn))
		cluster.set(nil)
		time.Sleep(time.Minute)
		start := time.Now()
		u, refused := Unavailable(callWith(op, conn))
		testza.AssertTrue(t, refused)
		testza.AssertEqual(t, "api.test: connection refused", u.Problem.Message)
		testza.AssertEqual(t, defaultMonitorTiming.outage, time.Since(start))
		start = time.Now()
		_, refused = Unavailable(callWith(context.Background(), conn))
		testza.AssertTrue(t, refused)
		testza.AssertEqual(t, defaultMonitorTiming.outage, time.Since(start))
	})
}

// A cluster that stays down is reported once and asked at a bounded, uneven
// pace.
func TestMonitor_BacksOffWithJitter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := &fakeCluster{}, &fakeCluster{}
		_, logA, stopA := monitored(t, a)
		_, _, stopB := monitored(t, b)
		defer stopA()
		defer stopB()
		time.Sleep(time.Hour)
		testza.AssertEqual(t, []string{"error"}, logA.statuses("c"))
		testza.AssertEqual(t, []any{&Problem{Kind: ProblemUnreachable, Message: "api.test: connection refused"}}, logA.on("status:c:problem"))
		asked := a.times()
		most := int(time.Hour/(defaultMonitorTiming.retryMax*3/4)) + 10
		testza.AssertTrue(t, len(asked) > 100 && len(asked) <= most, "%d probes in an hour", len(asked))
		testza.AssertTrue(t, asked[1].Sub(asked[0]) <= 2*time.Second, "the first retry waits %s", asked[1].Sub(asked[0]))
		testza.AssertNotEqual(t, asked[10:20], b.times()[10:20])
	})
}

// Whatever a disconnect interrupts, it is not a failure of the cluster.
func TestMonitor_DisconnectIsNoFailure(t *testing.T) {
	for _, at := range []time.Duration{0, time.Second, 3 * time.Second, 4999 * time.Millisecond} {
		synctest.Test(t, func(t *testing.T) {
			_, log, stop := monitored(t, &fakeCluster{serve: silent})
			time.Sleep(at)
			stop()
			time.Sleep(time.Minute)
			testza.AssertLen(t, log.statuses("c"), 0)
			testza.AssertLen(t, log.on("status:c:problem"), 0)
		})
	}
}

// Recovery is noticed within the longest pause, and the user's own retry at
// once.
func TestMonitor_RetryNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := &fakeCluster{}
		conn, log, stop := monitored(t, cluster)
		defer stop()
		time.Sleep(time.Hour)
		cluster.set(after(0))
		conn.link.retry(true)
		synctest.Wait()
		testza.AssertEqual(t, []string{"error", "connected"}, log.statuses("c"))
	})
}

func TestMonitor_CausesAreStable(t *testing.T) {
	u, _ := url.Parse("https://api.test:6443/version")
	mo := &monitor{base: u}
	wrap := func(err error) error { return &url.Error{Op: "Get", URL: u.String(), Err: err} }
	local := &net.TCPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 51234}
	for want, err := range map[string]error{
		"api.test:6443: connection refused":                                   wrap(errRefused),
		"api.test:6443: connection reset by peer":                             wrap(&net.OpError{Op: "read", Net: "tcp", Source: local, Err: os.NewSyscallError("read", syscall.ECONNRESET)}),
		"api.test:6443: no answer":                                            wrap(context.DeadlineExceeded),
		`host name "api.test" not found`:                                      wrap(&net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "api.test", Server: "10.0.0.2:53", IsNotFound: true}}),
		"api.test:6443: its certificate has expired or is not valid yet":      wrap(x509.CertificateInvalidError{Cert: &x509.Certificate{}, Reason: x509.Expired}),
		"api.test:6443: it closed the connection without an answer":           wrap(io.EOF),
		"getting credentials: exec: executable aws failed with exit code 255": wrap(errors.New("getting credentials: exec: executable aws failed with exit code 255")),
	} {
		testza.AssertEqual(t, want, mo.cause(err))
	}
}

func TestCause(t *testing.T) {
	sent := func(err error) error {
		return fmt.Errorf("opening it: %w", &url.Error{Op: "Post", URL: "https://api.test:6443/exec?command=env", Err: err})
	}
	refused := &apierrors.StatusError{ErrStatus: metav1.Status{Message: `pods "web" is forbidden`}}
	for want, err := range map[string]error{
		"the cluster cannot be reached: connection refused":       sent(errRefused),
		`cluster "prod" is unreachable: api.test:6443: no answer`: sent(&UnavailableError{Cluster: "prod", Problem: Problem{Kind: ProblemUnreachable, Message: "api.test:6443: no answer"}}),
		"the connection to the cluster was lost":                  &net.OpError{Op: "read", Net: "tcp", Source: &net.TCPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 51234}, Err: os.NewSyscallError("read", syscall.ECONNRESET)},
		`pods "web" is forbidden`:                                 refused,
	} {
		testza.AssertEqual(t, want, Cause(err))
	}
}

// "Retry now" while a question is open: the question may be lost with the
// old network, so a new one is asked at once.
func TestMonitor_RetryNowAbandonsAnOpenQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := &fakeCluster{serve: silent}
		conn, log, stop := monitored(t, cluster)
		defer stop()
		time.Sleep(6 * time.Second)
		cluster.set(after(10 * time.Millisecond))
		conn.link.retry(true)
		time.Sleep(20 * time.Millisecond)
		testza.AssertEqual(t, []string{"error", "connected"}, log.statuses("c"))
	})
}

// The answer to a call that was under way ends the refusal, wherever the
// monitor is in its backoff or in a question.
func TestMonitor_HearingFromTheClusterEndsTheRefusal(t *testing.T) {
	for _, down := range []time.Duration{20 * time.Second, 40 * time.Second, 60 * time.Second, 75 * time.Second, 90 * time.Second, 110 * time.Second} {
		for name, probe := range map[string]func(context.Context, int) (int, error){"refused": func(context.Context, int) (int, error) { return 0, errRefused }, "silent": silent} {
			t.Run(name+" "+down.String(), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					cluster := &fakeCluster{serve: after(0)}
					conn, _, stop := monitored(t, cluster)
					defer stop()
					time.Sleep(time.Second)
					back := make(chan struct{})
					cluster.set(func(ctx context.Context, n int) (int, error) {
						if n >= 0 {
							return probe(ctx, n)
						}
						<-back
						return http.StatusOK, nil
					})
					answered := make(chan error, 1)
					go func() { answered <- call(conn) }()
					time.Sleep(down)
					testza.AssertFalse(t, conn.link.ready())
					close(back)
					testza.AssertNoError(t, <-answered)
					synctest.Wait()
					testza.AssertTrue(t, conn.link.ready())
				})
			})
		}
	}
}

// The API server's listener is gone, and connections made before it went
// still work (a graceful shutdown, a load balancer that takes no new
// sessions): a shell on one shows output now and then. Calls pass, and the
// recovery, which relists every kind and redials every forward, waits for an
// answered question.
func TestMonitor_TrafficOnAnOldConnectionIsNoRecovery(t *testing.T) {
	for _, every := range []time.Duration{time.Second, 4 * time.Second, 8 * time.Second} {
		t.Run(every.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := &fakeCluster{serve: after(10 * time.Millisecond)}
				conn, log, stop := monitored(t, cluster)
				defer stop()
				time.Sleep(time.Second)
				cluster.set(nil)
				time.Sleep(30 * time.Second)
				testza.AssertEqual(t, []string{"connected", "error"}, log.statuses("c"))
				for range int(10 * time.Minute / every) {
					conn.Heard()
					synctest.Wait()
					testza.AssertTrue(t, conn.link.ready())
					time.Sleep(every)
				}
				testza.AssertEqual(t, []string{"connected", "error", "connected"}, log.statuses("c"))
				testza.AssertLen(t, log.on("recovered"), 0)

				cluster.set(after(10 * time.Millisecond))
				time.Sleep(5 * time.Second)
				testza.AssertEqual(t, []string{"connected", "error", "connected"}, log.statuses("c"))
				testza.AssertLen(t, log.on("recovered"), 1)

				// Without traffic nobody speaks for it.
				cluster.set(nil)
				time.Sleep(30 * time.Second)
				conn.Heard()
				time.Sleep(20 * time.Second)
				testza.AssertEqual(t, []string{"connected", "error", "connected", "error", "connected", "error"}, log.statuses("c"))
			})
		})
	}
}

// An upgraded connection (a shell, a port-forward) that carries data proves
// the cluster alive like any other.
func TestMonitor_UpgradedConnectionCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := &fakeCluster{serve: after(0)}
		conn, log, stop := monitored(t, cluster)
		defer stop()
		time.Sleep(time.Second)
		pr, pw := io.Pipe()
		resp, err := conn.link.transportWrapper(roundTrip(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusSwitchingProtocols, Header: http.Header{}, Body: pr, Request: r}, nil
		})).RoundTrip(httptest.NewRequestWithContext(Writing(context.Background(), nil), http.MethodPost, "http://api.test/exec", nil))
		testza.AssertNoError(t, err)
		go func() { _, _ = io.Copy(io.Discard, resp.Body) }()
		cluster.set(silent)
		for range 300 {
			time.Sleep(200 * time.Millisecond)
			_, _ = pw.Write([]byte("data"))
		}
		_ = pw.Close()
		testza.AssertEqual(t, []string{"connected"}, log.statuses("c"))
	})
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func proxied(t *testing.T, proxy func(*http.Request) (*url.URL, error)) *Connection {
	t.Helper()
	conn, err := newConnection(context.Background(), &rest.Config{Host: "https://api.example.test:6443", Proxy: proxy}, defaultMonitorTiming, KubeContext{ID: "c", Name: "c"}, func() string { return "c" })
	testza.AssertNoError(t, err)
	t.Cleanup(conn.cancel)
	return conn
}

func TestMonitor_CauseNamesTheProxy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	testza.AssertNoError(t, err)
	proxy := ln.Addr().String()
	testza.AssertNoError(t, ln.Close())
	mo := proxied(t, func(*http.Request) (*url.URL, error) { return url.Parse("http://" + proxy) }).monitor
	a := mo.ask(context.Background(), mo.question(nil), nil)
	testza.AssertEqual(t, "proxy "+proxy+": connection refused", mo.cause(a.err))
}

// client-go gives every client behind a proxy-url a transport of its own; a
// connection does not collect them.
func TestLink_ShortLivedClientsLeaveNothing(t *testing.T) {
	conn := proxied(t, func(*http.Request) (*url.URL, error) { return nil, nil })
	for range 100 {
		p, err := metrics.NewPrometheusProvider("https://api.example.test:6443/api/v1/namespaces/m/services/http:p:80/proxy", conn.Config)
		testza.AssertNoError(t, err)
		p.Close()
	}
	testza.AssertLen(t, conn.link.pools, 1)
}

// How long a cluster that is back stays refused when nobody asks: whatever
// was sent during the outage is lost for good.
func TestMonitor_NoticesTheReturnSoon(t *testing.T) {
	const most = 13 * time.Second
	for name, down := range map[string]func(context.Context, int) (int, error){"silent": silent, "refused": func(context.Context, int) (int, error) { return 0, errRefused }} {
		for at := 20 * time.Second; at < 3*time.Minute; at += 7 * time.Second {
			synctest.Test(t, func(t *testing.T) {
				cluster := &fakeCluster{serve: after(0)}
				conn, _, stop := monitored(t, cluster)
				defer stop()
				time.Sleep(time.Second)
				cluster.set(down)
				time.Sleep(at)
				cluster.set(after(0))
				start := time.Now()
				for conn.link.awaitReady(context.Background()) == nil && !conn.link.ready() {
				}
				testza.AssertTrue(t, time.Since(start) <= most, "%s for %s: refused for another %s", name, at, time.Since(start))
			})
		}
	}
}

// Calls without a mark that wait at a gate of a cluster that stays down.
func TestMonitor_WaitingCallsEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := &fakeCluster{}
		conn, _, stop := monitored(t, cluster)
		defer stop()
		time.Sleep(10 * time.Second)
		var waiting, peak atomic.Int64
		for range 360 {
			go func() {
				peak.Store(max(peak.Load(), waiting.Add(1)))
				_ = callWith(context.Background(), conn)
				waiting.Add(-1)
			}()
			time.Sleep(10 * time.Second)
		}
		// One every 10 s, for the 5 minutes that each waits.
		testza.AssertTrue(t, peak.Load() <= 31, "%d at once", peak.Load())
		time.Sleep(6 * time.Minute)
		testza.AssertEqual(t, int64(0), waiting.Load())
	})
}

// An upload's TCP connection is busy for long, and only it: the questions on
// the shared connection wait behind it while new connections are answered.
// The upload must not be cut.
func TestMonitor_BusyConnectionIsNotDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := &fakeCluster{serve: after(10 * time.Millisecond)}
		conn, log, stop := monitored(t, cluster)
		defer stop()
		time.Sleep(time.Second)
		began := make(chan struct{})
		cluster.set(func(ctx context.Context, n int) (int, error) {
			if n >= 0 {
				return http.StatusOK, nil
			}
			close(began)
			select {
			case <-time.After(3 * time.Minute):
				return http.StatusOK, nil
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		})
		done := make(chan error, 1)
		go func() { done <- callWith(context.Background(), conn) }()
		<-began
		testza.AssertNoError(t, <-done)
		testza.AssertEqual(t, []string{"connected"}, log.statuses("c"))
	})
}

// What a cluster that stays down costs in an hour: questions (each on a
// transport of its own) and events.
func TestMonitor_LongOutageIsReportedOnce(t *testing.T) {
	for name, serve := range map[string]func(context.Context, int) (int, error){"refusing": nil, "silent": silent} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := &fakeCluster{serve: serve}
				_, log, stop := monitored(t, cluster)
				defer stop()
				time.Sleep(time.Hour)
				testza.AssertEqual(t, 1, len(log.statuses("c")))
				testza.AssertEqual(t, 1, len(log.on("status:c:problem")))
				testza.AssertTrue(t, len(cluster.times()) < 600)
			})
		})
	}
}
