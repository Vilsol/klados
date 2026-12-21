package cluster

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
)

// The API server's listener is gone, and connections made before it went
// still work (a graceful shutdown, a load balancer taking no new sessions):
// a shell on one of them shows output every few seconds. Each recovery
// relists every kind and redials every forward.
func TestReview2_TrafficOnAnOldConnectionDoesNotFlap(t *testing.T) {
	for _, every := range []time.Duration{time.Second, 4 * time.Second, 8 * time.Second} {
		synctest.Test(t, func(t *testing.T) {
			cluster := &fakeCluster{serve: after(10 * time.Millisecond)}
			conn, log, stop := monitored(t, cluster)
			defer stop()
			time.Sleep(time.Second)
			cluster.set(nil)
			for range int(10 * time.Minute / every) {
				time.Sleep(every)
				conn.Heard()
			}
			n := 0
			for _, s := range log.statuses("c")[1:] {
				if s == "connected" {
					n++
				}
			}
			t.Logf("output every %s: %d recoveries in 10 minutes, %d questions", every, n, len(cluster.times()))
			testza.AssertTrue(t, n <= 5, "output every %s: %d recoveries", every, n)
		})
	}
}

// balancer accepts every TCP connection and ends it at once while its
// backend is down.
func balancer(t *testing.T, backend string, down *atomic.Bool) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if down.Load() {
				_ = c.Close()
				continue
			}
			s, err := net.Dial("tcp", backend)
			if err != nil {
				_ = c.Close()
				continue
			}
			go func() { _, _ = io.Copy(s, c); _ = s.Close() }()
			go func() { _, _ = io.Copy(c, s); _ = c.Close() }()
		}
	}()
	return "https://" + ln.Addr().String()
}

// A user retries while the API server is down behind a load balancer, and it
// comes back while the credential plugin runs. Is the plugin still kept away
// from the periodic probes afterwards? The token expires, and the plugin
// cannot renew it: how often is it started, with no call made?
func TestReview2_RetryDoesNotDropThePluginsProtection(t *testing.T) {
	p := plugin{dir: t.TempDir()}
	testza.AssertNoError(t, os.WriteFile(filepath.Join(p.dir, "login"), []byte(`#!/bin/sh
cd "$(dirname "$0")" || exit 1
echo start >> runs
[ -e fail ] && exit 3
sleep 0.3
echo '{"apiVersion":"client.authentication.k8s.io/v1","kind":"ExecCredential","status":{"token":"t0ken","expirationTimestamp":"'$(date -u -d '+3 seconds' +%Y-%m-%dT%H:%M:%SZ)'"}}'
`), 0o755))
	var down atomic.Bool
	down.Store(true)
	backend := clustertest.Serve(t, syntheticAPI())
	url := balancer(t, backend.URL()[len("https://"):], &down)
	log := &eventLog{}
	m := NewManager(log.emit, nil, noopLogger())
	m.QuickMonitorForTest()
	// The pauses between questions last longer than the plugin, as they do
	// with the real timing (up to 10 s).
	m.timing.retryMin, m.timing.retryMax = time.Second, 2*time.Second
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, p.user(), map[string]string{"prod": url}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "prod"))
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	defer func() { _ = m.DisconnectAll() }()
	f := linkFixture{m: m, log: log, id: id}
	f.await(t, StatusError)
	testza.AssertEqual(t, 0, p.runs("start"))

	testza.AssertNoError(t, m.Connect(context.Background(), id)) // Retry now
	eventually(t, "the plugin to start", func() bool { return p.runs("start") == 1 })
	down.Store(false)
	f.await(t, StatusConnected)
	conn, _ := m.GetConnection(id)
	p.touch(t, "fail")
	time.Sleep(3500 * time.Millisecond)
	before := p.runs("start")
	time.Sleep(6 * time.Second)
	started := p.runs("start") - before
	t.Logf("no call made: started %d times in 6 s; a failed plugin is due again only after pluginMin, an hour here; status %v", started, f.status())
	_ = conn
	testza.AssertTrue(t, started <= 1, "started %d times", started)
}

// A cluster that is down makes a new transport for every question. With
// certificate files client-go starts a goroutine for each.
func TestReview2_QuestionsLeaveNoGoroutineWithCertificateFiles(t *testing.T) {
	cert, key, _ := clientCert(t)
	dir := t.TempDir()
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "c"), []byte(cert), 0o600))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "k"), []byte(key), 0o600))
	f := connectThrough(t, syntheticAPI(), fmt.Sprintf("{client-certificate: %q, client-key: %q}", filepath.Join(dir, "c"), filepath.Join(dir, "k")), (*clustertest.Outage).Refuse)
	f.await(t, StatusError)
	count := func() int {
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
		return runtime.NumGoroutine()
	}
	before := count()
	time.Sleep(6 * time.Second)
	after := count()
	testza.AssertNoError(t, f.m.Disconnect(f.id))
	gone := count()
	t.Logf("goroutines %d -> %d in 6 s; %d after the disconnect", before, after, gone)
	buf := make([]byte, 1<<21)
	stacks := string(buf[:runtime.Stack(buf, true)])
	t.Logf("%d of them run client-go's certificate rotation", strings.Count(stacks, "cert_rotation.go")/2)
	testza.AssertTrue(t, after <= before+4)
}

// Calls without a mark that wait at a gate of a cluster that stays down.
func TestReview2_WaitersEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := &fakeCluster{}
		conn, _, stop := monitored(t, cluster)
		defer stop()
		time.Sleep(10 * time.Second)
		start := time.Now()
		var waiting, peak atomic.Int64
		for range 360 {
			go func() {
				peak.Store(max(peak.Load(), waiting.Add(1)))
				_ = callWith(context.Background(), conn)
				waiting.Add(-1)
			}()
			time.Sleep(10 * time.Second)
		}
		t.Logf("one unmarked call every 10 s for %s: at most %d wait", time.Since(start), peak.Load())
		testza.AssertTrue(t, peak.Load() <= 31)
		time.Sleep(6 * time.Minute)
		testza.AssertEqual(t, int64(0), waiting.Load())
	})
}

// Ask: fn succeeded at the moment the cluster went away.
func TestReview2_AskDoesNotTurnASuccessIntoAnError(t *testing.T) {
	f := connectThrough(t, syntheticAPI(), "{}", nil)
	f.await(t, StatusConnected)
	conn, _ := f.m.GetConnection(f.id)
	wrong := 0
	for range 200 {
		conn.link.set(linkState{phase: phaseReady, status: StatusConnected})
		done := make(chan struct{})
		got, err := Ask(context.Background(), f.m, Request{Context: f.id, Write: "scaling"}, func(ctx context.Context) (int, error) {
			_, err := conn.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
			go func() { conn.link.set(linkState{phase: phaseRefusing, status: StatusError}); close(done) }()
			return 7, err
		})
		<-done
		if err != nil || got != 7 {
			wrong++
		}
	}
	t.Logf("%d of 200", wrong)
	testza.AssertEqual(t, 0, wrong)
}

// A library's write that finds the connection refused before the monitor
// knows of the outage: nothing was sent, so waiting would repeat nothing.
func TestReview2_AWriteThatNeverLeftWaitsToo(t *testing.T) {
	api := &countingAPI{api: syntheticAPI()}
	outage := clustertest.Serve(t, api)
	m := NewManager(func(string, any) {}, nil, noopLogger())
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{token: t0ken}", map[string]string{"prod": outage.URL()}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "prod"))
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	defer func() { _ = m.DisconnectAll() }()
	conn, _ := m.GetConnection(id)
	pods, err := conn.Clientset.CoreV1().Pods("").List(context.TODO(), metav1.ListOptions{})
	testza.AssertNoError(t, err)
	outage.Refuse()
	time.Sleep(50 * time.Millisecond) // the transport sees its connection closed
	done := make(chan error, 1)
	go func() {
		p := pods.Items[0]
		done <- conn.Clientset.CoreV1().Pods(p.Namespace).Delete(context.TODO(), p.Name, metav1.DeleteOptions{})
	}()
	time.AfterFunc(4*time.Second, outage.Restore)
	err = <-done
	t.Logf("requests that reached the server: %d; %v", api.count(http.MethodDelete), err)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, api.count(http.MethodDelete))
}

// An upload's TCP connection is busy for long, and only it: the questions on
// the shared connection wait behind it while new connections are answered.
// The upload must not be cut.
func TestReview2_ABusyConnectionIsNotDropped(t *testing.T) {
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
func TestReview2_AnHourDown(t *testing.T) {
	for name, serve := range map[string]func(context.Context, int) (int, error){"refusing": nil, "silent": silent} {
		synctest.Test(t, func(t *testing.T) {
			cluster := &fakeCluster{serve: serve}
			_, log, stop := monitored(t, cluster)
			defer stop()
			time.Sleep(time.Hour)
			t.Logf("%s: %d questions, status events %v", name, len(cluster.times()), log.statuses("c"))
			testza.AssertEqual(t, 1, len(log.statuses("c")))
			testza.AssertEqual(t, 1, len(log.on("status:c:problem")))
			testza.AssertTrue(t, len(cluster.times()) < 600)
		})
	}
}

// The TCP connections died and the cluster is fine, with the monitor's own
// timing, and with credentials from a plugin: is any call refused, and how
// long does the longest take?
func TestReview2_DeadConnectionsWithRealTiming(t *testing.T) {
	if os.Getenv("REVIEW_SLOW") == "" {
		t.Skip("REVIEW_SLOW=1 runs it (about half a minute)")
	}
	p := newPlugin(t)
	p.touch(t, "ok")
	for name, user := range map[string]string{"token": "{token: t0ken}", "exec": p.user()} {
		t.Run(name, func(t *testing.T) {
			outage := clustertest.Serve(t, syntheticAPI())
			log := &eventLog{}
			m := NewManager(log.emit, nil, noopLogger())
			t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, user, map[string]string{"prod": outage.URL()}))
			testza.AssertNoError(t, m.LoadKubeconfigs(nil))
			id := string(onlyID(t, m, "prod"))
			testza.AssertNoError(t, m.Connect(context.Background(), id))
			defer func() { _ = m.DisconnectAll() }()
			f := linkFixture{m: m, log: log, outage: outage, id: id}
			f.await(t, StatusConnected)
			testza.AssertNoError(t, f.listPods(context.Background()))
			outage.Forget()
			start, longest, failed := time.Now(), time.Duration(0), 0
			for time.Since(start) < 15*time.Second {
				at := time.Now()
				if err := f.listPods(context.Background()); err != nil {
					failed++
				}
				longest = max(longest, time.Since(at))
				time.Sleep(200 * time.Millisecond)
			}
			t.Logf("failed %d, longest %s, statuses %v", failed, longest, log.statuses(id))
			testza.AssertEqual(t, 0, failed)
			testza.AssertEqual(t, []string{"connecting", "connected"}, log.statuses(id))
		})
	}
}
