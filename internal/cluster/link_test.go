package cluster

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	stdlog "log"
	"log/slog"
	"math/big"
	mathrand "math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/testenv"
)

// eventLog records what a Manager emits, in order.
type eventLog struct {
	mu     sync.Mutex
	events []loggedEvent
}

type loggedEvent struct {
	topic string
	data  any
}

func (l *eventLog) emit(topic string, data any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, loggedEvent{topic, data})
}

func (l *eventLog) on(topic string) []any {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []any
	for _, e := range l.events {
		if e.topic == topic {
			out = append(out, e.data)
		}
	}
	return out
}

// statuses are the status events of a context, in order.
func (l *eventLog) statuses(id string) []string {
	var out []string
	for _, d := range l.on("status:" + id + ":connection") {
		out = append(out, d.(string))
	}
	return out
}

// eventually waits for cond; a loaded machine only makes it take longer.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	testenv.Eventually(t, what, cond)
}

type linkFixture struct {
	m      *Manager
	log    *eventLog
	outage *clustertest.Outage
	id     string
}

// connectThrough connects a context called prod to h behind an Outage that
// before has a chance to start first.
func connectThrough(t *testing.T, h http.Handler, user string, before func(*clustertest.Outage)) linkFixture {
	t.Helper()
	outage := clustertest.Serve(t, h)
	if before != nil {
		before(outage)
	}
	log := &eventLog{}
	m := NewManager(log.emit, nil, noopLogger())
	m.QuickMonitorForTest()
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, user, map[string]string{"prod": outage.URL()}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "prod"))
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	t.Cleanup(func() { _ = m.DisconnectAll() })
	return linkFixture{m: m, log: log, outage: outage, id: id}
}

func (f linkFixture) status() ConnectionStatus {
	s, _ := f.m.ConnectionState(f.id)
	return s
}

func (f linkFixture) await(t *testing.T, want ConnectionStatus) {
	t.Helper()
	eventually(t, "status "+want.String(), func() bool { return f.status() == want })
}

// listPods is a call that fails fast unless ctx says otherwise.
func (f linkFixture) listPods(ctx context.Context) error {
	return f.listPodsAs(marked(ctx, FailFast))
}

func (f linkFixture) listPodsAs(ctx context.Context) error {
	conn, err := f.m.GetConnection(f.id)
	if err != nil {
		return err
	}
	_, err = conn.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	return err
}

type warned struct{ said []string }

func (w *warned) HandleWarningHeader(_ int, _, text string) { w.said = append(w.said, text) }

// What a policy warns of a Secret may quote a value, and client-go would log it.
func TestLink_NoWarningsOfSecrets(t *testing.T) {
	f := connectThrough(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Warning", `299 - "of `+path.Base(r.URL.Path)+`"`)
		_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Success","metadata":{}}`)
	}), "{}", nil)
	f.await(t, StatusConnected)
	conn, err := f.m.GetConnection(f.id)
	testza.AssertNoError(t, err)
	said := &warned{}
	cfg := rest.CopyConfig(conn.Config)
	cfg.WarningHandler = said
	client, err := kubernetes.NewForConfig(cfg)
	testza.AssertNoError(t, err)
	for _, kind := range []string{"secrets", "secrets/s", "configmaps", "configmaps/c"} {
		client.CoreV1().RESTClient().Get().AbsPath("/api/v1/namespaces/n/" + kind).Do(t.Context())
	}
	testza.AssertEqual(t, []string{"of configmaps", "of c"}, said.said)
}

func syntheticAPI() http.Handler {
	return synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 3}, Namespaces: 1, History: 64}).Handler()
}

func assertRefused(t *testing.T, err error, kind ProblemKind) {
	t.Helper()
	u, ok := Unavailable(err)
	testza.AssertTrue(t, ok, "want an UnavailableError, got %v", err)
	if ok {
		testza.AssertEqual(t, "prod", u.Cluster)
		testza.AssertEqual(t, kind, u.Problem.Kind)
	}
}

// Connecting to a cluster that refuses connections reports it with the
// cause, refuses calls naming the cluster, and recovers by itself: status,
// recovery hooks and discovery.
func TestLink_RefusedClusterIsReportedAndRecovers(t *testing.T) {
	f := connectThrough(t, syntheticAPI(), "{}", (*clustertest.Outage).Refuse)
	recovered := make(chan string, 8)
	f.m.OnRecovery(func(id string) { recovered <- id })
	testza.AssertNoError(t, f.m.Activate(context.Background(), f.id))

	f.await(t, StatusError)
	kc := f.m.ListContexts()[0]
	testza.AssertEqual(t, StatusError, kc.Status)
	want := strings.TrimPrefix(f.outage.URL(), "https://") + ": connection refused"
	testza.AssertEqual(t, &Problem{Kind: ProblemUnreachable, Message: want}, kc.Problem)

	err := f.listPods(context.Background())
	assertRefused(t, err, ProblemUnreachable)
	testza.AssertContains(t, err.Error(), `cluster "prod" is unreachable: `+want)
	testza.AssertLen(t, f.log.on("discovery:"+f.id+":resources"), 0)

	f.outage.Restore()
	f.await(t, StatusConnected)
	testza.AssertEqual(t, f.id, <-recovered)
	testza.AssertNoError(t, f.listPods(context.Background()))
	eventually(t, "discovery after the recovery", func() bool { return len(f.log.on("discovery:"+f.id+":resources")) > 0 })
	eventually(t, "the server version", func() bool { return f.m.ListContexts()[0].ServerVersion == synthetic.ServerVersion })

	testza.AssertEqual(t, []string{"connecting", "error", "connected"}, f.log.statuses(f.id))
	testza.AssertEqual(t, []any{kc.Problem, (*Problem)(nil)}, f.log.on("status:"+f.id+":problem"))
}

// What lists a cluster asks what it serves and is told of news. That comes
// whether or not anybody activates it, also when it was asked before Connect.
func TestRealtimeInfo_DiscoversAConnectedCluster(t *testing.T) {
	outage := clustertest.Serve(t, syntheticAPI())
	m := NewManager(func(string, any) {}, nil, noopLogger())
	m.QuickMonitorForTest()
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	t.Cleanup(func() { _ = m.DisconnectAll() })
	id := string(onlyID(t, m, "prod"))
	info := m.RealtimeInfo(nil)
	discovered := make(chan bool, 100)
	ask := func(string) { discovered <- info.Discovered(id, "core.v1.pods") }
	defer info.OnChange(ask)()
	ask(id)
	testza.AssertFalse(t, <-discovered)
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	eventually(t, "news that it is discovered", func() bool { return <-discovered })
}

// A cluster that accepts connections and never answers: calls made before
// the verdict wait for it, not for the cluster, and later ones do not wait.
func TestLink_SilentClusterRefusesCalls(t *testing.T) {
	var served atomic.Int32
	h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served.Add(1) })
	f := connectThrough(t, h, "{}", (*clustertest.Outage).Silence)
	for range 20 {
		assertRefused(t, f.listPods(context.Background()), ProblemUnreachable)
	}
	testza.AssertEqual(t, StatusError, f.status())
	testza.AssertEqual(t, int32(0), served.Load())
}

// A cluster that goes silent while connected, and is not the one on screen
// (never activated): it is reported, new calls are refused, and a call that
// was already sent is left alone and gets its answer when the network is
// back. The recovery hooks run (they redial port-forwards).
func TestLink_SilenceDoesNotCutRunningCalls(t *testing.T) {
	arrived := make(chan struct{})
	answer := make(chan struct{})
	api := syntheticAPI()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/pods" && r.URL.Query().Get("limit") == "7" {
			close(arrived)
			select {
			case <-answer:
			case <-r.Context().Done():
				return
			}
		}
		api.ServeHTTP(w, r)
	})
	f := connectThrough(t, h, "{}", nil)
	recovered := make(chan string, 8)
	f.m.OnRecovery(func(id string) { recovered <- id })
	f.await(t, StatusConnected)

	conn, err := f.m.GetConnection(f.id)
	testza.AssertNoError(t, err)
	running := make(chan error, 1)
	go func() {
		_, err := conn.Clientset.CoreV1().Pods("").List(context.Background(), metav1.ListOptions{Limit: 7})
		running <- err
	}()
	<-arrived
	f.outage.Silence()
	f.await(t, StatusError)
	assertRefused(t, f.listPods(context.Background()), ProblemUnreachable)
	select {
	case err := <-running:
		t.Fatalf("the running call ended with the outage: %v", err)
	default:
	}

	close(answer)
	f.outage.Restore()
	testza.AssertNoError(t, <-running)
	f.await(t, StatusConnected)
	testza.AssertEqual(t, f.id, <-recovered)
	testza.AssertNoError(t, f.listPods(context.Background()))
}

// An operation that asked for it waits out an outage between two of its
// calls; one that starts during an outage is refused.
func TestLink_OperationWaitsOutAnOutage(t *testing.T) {
	f := connectThrough(t, syntheticAPI(), "{}", nil)
	op := ThroughOutages(context.Background())
	testza.AssertNoError(t, f.listPods(op))
	f.outage.Refuse()
	f.await(t, StatusError)
	assertRefused(t, f.listPods(context.Background()), ProblemUnreachable)
	assertRefused(t, f.listPods(ThroughOutages(context.Background())), ProblemUnreachable)
	step, cancel := context.WithCancel(op)
	next := make(chan error, 1)
	go func() { next <- f.listPods(step) }()
	ended := make(chan error, 1)
	go func() { ended <- f.listPods(op) }()
	cancel()
	testza.AssertErrorIs(t, <-next, context.Canceled)
	select {
	case err := <-ended:
		t.Fatalf("the operation's call did not wait: %v", err)
	default:
	}
	f.outage.Restore()
	testza.AssertNoError(t, <-ended)
}

// A disconnect ends the calls in flight and leaves no connection to the
// cluster, and is reported as nothing but a disconnect.
func TestLink_DisconnectLeavesNothingBehind(t *testing.T) {
	arrived := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		close(arrived)
		<-r.Context().Done()
	})
	f := connectThrough(t, h, "{}", nil)
	f.await(t, StatusConnected)
	conn, err := f.m.GetConnection(f.id)
	testza.AssertNoError(t, err)
	running := make(chan error, 1)
	go func() {
		_, err := conn.Clientset.CoreV1().Pods("").List(context.Background(), metav1.ListOptions{})
		running <- err
	}()
	<-arrived

	testza.AssertNoError(t, f.m.Disconnect(f.id))
	testza.AssertNotNil(t, <-running)
	eventually(t, "every connection to close", func() bool { return f.outage.Connections() == 0 })
	_, err = conn.Clientset.CoreV1().Pods("").List(context.Background(), metav1.ListOptions{})
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), `not connected to "prod"`)
	testza.AssertEqual(t, []string{"connecting", "connected", "disconnected"}, f.log.statuses(f.id))
	testza.AssertLen(t, f.log.on("status:"+f.id+":problem"), 0)
}

// Reconnecting while the old connection's probe hangs: the old one reports
// nothing about the new one.
func TestLink_OldConnectionNeverSpeaksForTheNew(t *testing.T) {
	f := connectThrough(t, syntheticAPI(), "{}", nil)
	f.await(t, StatusConnected)
	old, err := f.m.GetConnection(f.id)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, f.m.Disconnect(f.id))
	testza.AssertNoError(t, f.m.Connect(context.Background(), f.id))
	f.await(t, StatusConnected)

	f.m.setLinkState(old, linkState{phase: phaseRefusing, status: StatusError, problem: &Problem{Kind: ProblemUnreachable}})
	f.m.setServerVersion(old, "v0")
	testza.AssertEqual(t, StatusConnected, f.status())
	testza.AssertNoError(t, f.listPods(context.Background()))
	testza.AssertNotEqual(t, "v0", f.m.ListContexts()[0].ServerVersion)
	testza.AssertEqual(t, []string{"connecting", "connected", "disconnected", "connecting", "connected"}, f.log.statuses(f.id))
}

// status answers /version with whatever code holds, and other requests with
// other.
func statusAPI(version, other *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := other
		if r.URL.Path == "/version" {
			code = version
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(int(code.Load()))
		if r.URL.Path == "/version" {
			_, _ = w.Write([]byte(`{"gitVersion":"v1.35.0"}`))
			return
		}
		_, _ = w.Write([]byte(`{"kind":"PodList","apiVersion":"v1","items":[]}`))
	})
}

// A cluster that answers is connected whatever it answers; what is wrong is
// reported beside it, and calls pass.
func TestLink_AnswersCountAsReachable(t *testing.T) {
	for _, c := range []struct {
		code int
		kind ProblemKind
	}{
		{http.StatusUnauthorized, ProblemUnauthorized},
		{http.StatusForbidden, ProblemForbidden},
		{http.StatusServiceUnavailable, ProblemServer},
	} {
		t.Run(http.StatusText(c.code), func(t *testing.T) {
			var version, other atomic.Int32
			version.Store(int32(c.code))
			other.Store(int32(c.code))
			f := connectThrough(t, statusAPI(&version, &other), "{token: t0ken}", nil)
			f.await(t, StatusConnected)
			_, problem := f.m.ConnectionState(f.id)
			testza.AssertNotNil(t, problem)
			testza.AssertEqual(t, c.kind, problem.Kind)
			_, refused := Unavailable(f.listPods(context.Background()))
			testza.AssertFalse(t, refused)

			version.Store(http.StatusOK)
			other.Store(http.StatusOK)
			eventually(t, "the problem to clear", func() bool { _, p := f.m.ConnectionState(f.id); return p == nil })
			testza.AssertEqual(t, []string{"connecting", "connected"}, f.log.statuses(f.id))
			testza.AssertLen(t, f.log.on("status:"+f.id+":problem"), 2)
		})
	}
}

// A user who may not read /version but whose calls work has no problem.
func TestLink_ForbiddenVersionIsNoProblemOnceCallsWork(t *testing.T) {
	var version, other atomic.Int32
	version.Store(http.StatusForbidden)
	other.Store(http.StatusOK)
	f := connectThrough(t, statusAPI(&version, &other), "{token: t0ken}", nil)
	testza.AssertNoError(t, f.listPods(context.Background()))
	eventually(t, "the problem to clear", func() bool { _, p := f.m.ConnectionState(f.id); return p == nil })
}

// plugin is an exec credential plugin that logs its runs and does what step
// says: it waits while the file "hold" exists, and fails unless "ok" does.
type plugin struct{ dir string }

func newPlugin(t *testing.T) plugin {
	t.Helper()
	p := plugin{dir: t.TempDir()}
	testza.AssertNoError(t, os.WriteFile(filepath.Join(p.dir, "login"), []byte(`#!/bin/sh
cd "$(dirname "$0")" || exit 1
echo start >> runs
while [ -e hold ]; do sleep 0.02; done
echo end >> runs
[ -e ok ] || exit 3
echo '{"apiVersion":"client.authentication.k8s.io/v1","kind":"ExecCredential","status":{"token":"t0ken"}}'
`), 0o755))
	return p
}

func (p plugin) user() string {
	return fmt.Sprintf("{exec: {apiVersion: client.authentication.k8s.io/v1, command: %q, interactiveMode: Never}}", filepath.Join(p.dir, "login"))
}

func (p plugin) touch(t *testing.T, name string) {
	t.Helper()
	testza.AssertNoError(t, os.WriteFile(filepath.Join(p.dir, name), nil, 0o600))
}

func (p plugin) remove(t *testing.T, name string) {
	t.Helper()
	testza.AssertNoError(t, os.Remove(filepath.Join(p.dir, name)))
}

func (p plugin) runs(what string) int {
	b, _ := os.ReadFile(filepath.Join(p.dir, "runs"))
	return strings.Count(string(b), what+"\n")
}

// probes counts the requests for /version that reach the server.
func countingVersion(h http.Handler) (http.Handler, *atomic.Int32) {
	var n atomic.Int32
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			n.Add(1)
		}
		h.ServeHTTP(w, r)
	}), &n
}

func awaitProbes(t *testing.T, n *atomic.Int32, more int32) {
	t.Helper()
	from := n.Load()
	eventually(t, "more probes", func() bool { return n.Load() >= from+more })
}

// A plugin that waits for a login is started once, is not stopped by probes,
// holds up no call, and once it is done the cluster is usable.
func TestLink_SlowCredentialPlugin(t *testing.T) {
	p := newPlugin(t)
	p.touch(t, "hold")
	p.touch(t, "ok")
	h, probes := countingVersion(syntheticAPI())
	f := connectThrough(t, h, p.user(), nil)
	eventually(t, "the wait to be reported", func() bool {
		s, problem := f.m.ConnectionState(f.id)
		return s == StatusConnecting && problem != nil && problem.Kind == ProblemCredentials
	})
	_, problem := f.m.ConnectionState(f.id)
	testza.AssertEqual(t, `waiting for the credential plugin "login"`, problem.Message)

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() { assertRefused(t, f.listPods(context.Background()), ProblemCredentials) })
	}
	wg.Wait()
	awaitProbes(t, probes, 3)
	testza.AssertEqual(t, 1, p.runs("start"))
	testza.AssertEqual(t, 0, p.runs("end"))

	p.remove(t, "hold")
	f.await(t, StatusConnected)
	testza.AssertNoError(t, f.listPods(context.Background()))
	testza.AssertEqual(t, 1, p.runs("start"))
}

// A plugin that fails is an authentication problem with its cause, and is
// not started again by probes or calls, but by the user asking to connect.
func TestLink_FailingCredentialPlugin(t *testing.T) {
	p := newPlugin(t)
	h, probes := countingVersion(syntheticAPI())
	f := connectThrough(t, h, p.user(), nil)
	f.await(t, StatusError)
	_, problem := f.m.ConnectionState(f.id)
	testza.AssertEqual(t, ProblemCredentials, problem.Kind)
	testza.AssertContains(t, problem.Message, "failed with exit code 3")
	for range 5 {
		assertRefused(t, f.listPods(context.Background()), ProblemCredentials)
	}
	awaitProbes(t, probes, 3)
	testza.AssertEqual(t, 1, p.runs("start"))

	p.touch(t, "ok")
	testza.AssertNoError(t, f.m.Connect(context.Background(), f.id))
	f.await(t, StatusConnected)
	testza.AssertEqual(t, 2, p.runs("start"))
	testza.AssertNoError(t, f.listPods(context.Background()))
}

// The plugin is not started for a cluster that is not there.
func TestLink_NoCredentialPluginForADeadCluster(t *testing.T) {
	p := newPlugin(t)
	p.touch(t, "ok")
	f := connectThrough(t, syntheticAPI(), p.user(), (*clustertest.Outage).Refuse)
	f.await(t, StatusError)
	assertRefused(t, f.listPods(context.Background()), ProblemUnreachable)
	testza.AssertEqual(t, 0, p.runs("start"))
	f.outage.Restore()
	f.await(t, StatusConnected)
	testza.AssertEqual(t, 1, p.runs("start"))
}

// A disconnect while the plugin waits for a login leaves it alone and
// reports nothing of its end.
func TestLink_DisconnectDuringCredentialPlugin(t *testing.T) {
	p := newPlugin(t)
	p.touch(t, "hold")
	f := connectThrough(t, syntheticAPI(), p.user(), nil)
	eventually(t, "the plugin to start", func() bool { return p.runs("start") == 1 })
	testza.AssertNoError(t, f.m.Disconnect(f.id))
	testza.AssertEqual(t, 0, p.runs("end"))
	before := len(f.log.statuses(f.id))
	p.remove(t, "hold")
	eventually(t, "the plugin to end by itself", func() bool { return p.runs("end") == 1 })
	eventually(t, "every connection to close", func() bool { return f.outage.Connections() == 0 })
	statuses := f.log.statuses(f.id)
	testza.AssertEqual(t, before, len(statuses))
	testza.AssertEqual(t, "disconnected", statuses[len(statuses)-1])
	testza.AssertFalse(t, slices.Contains(statuses, "error"))
}

// A cluster that was down when it was connected to recovers like any other,
// also when its credentials take another step first.
func TestLink_RecoveryHooksRunWhateverTheCredentials(t *testing.T) {
	for name, user := range map[string]func(t *testing.T) string{
		"token":  func(*testing.T) string { return "{token: t0ken}" },
		"plugin": func(t *testing.T) string { p := newPlugin(t); p.touch(t, "ok"); return p.user() },
	} {
		t.Run(name, func(t *testing.T) {
			f := connectThrough(t, syntheticAPI(), user(t), (*clustertest.Outage).Refuse)
			recovered := make(chan string, 8)
			f.m.OnRecovery(func(id string) { recovered <- id })
			f.await(t, StatusError)
			f.outage.Restore()
			testza.AssertEqual(t, f.id, <-recovered)
			testza.AssertNoError(t, f.listPods(context.Background()))
			testza.AssertLen(t, recovered, 0)
		})
	}
}

// What a refused login made wait asks again as soon as the login is good.
func TestLink_RecoveryHooksRunWhenTheLoginIsTakenAgain(t *testing.T) {
	api := syntheticAPI()
	var expired atomic.Bool
	f := connectThrough(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if expired.Load() {
			http.Error(w, `{"kind":"Status","status":"Failure","reason":"Unauthorized","code":401}`, http.StatusUnauthorized)
			return
		}
		api.ServeHTTP(w, r)
	}), "{token: t0ken}", nil)
	problem := func() *Problem { _, p := f.m.ConnectionState(f.id); return p }
	f.await(t, StatusConnected)
	recovered := make(chan string, 8)
	f.m.OnRecovery(func(id string) { recovered <- id })
	expired.Store(true)
	eventually(t, "the login to be refused", func() bool { p := problem(); return p != nil && p.Kind == ProblemUnauthorized })
	testza.AssertLen(t, recovered, 0)
	expired.Store(false)
	eventually(t, "the hooks to run", func() bool { return len(recovered) == 1 })
	testza.AssertEqual(t, f.id, <-recovered)
	testza.AssertNil(t, problem())
}

// countingAPI is a synthetic API that counts requests by method and can hold
// those a filter picks.
type countingAPI struct {
	api http.Handler
	// hold, when set, is asked for each request and runs before its answer.
	hold func(r *http.Request)

	mu sync.Mutex
	n  map[string]int
}

func (c *countingAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/version" {
		c.mu.Lock()
		if c.n == nil {
			c.n = map[string]int{}
		}
		c.n[r.Method]++
		c.mu.Unlock()
		if c.hold != nil {
			c.hold(r)
		}
	}
	c.api.ServeHTTP(w, r)
}

func (c *countingAPI) count(method string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n[method]
}

// A client that knows nothing of the gate and passes no context makes a read
// and then a write. An outage between the two does not leave its work half
// done: the write waits and goes out once.
func TestLink_LibraryWithoutAContextIsNotCutHalfWay(t *testing.T) {
	for name, fail := range map[string]func(*clustertest.Outage){"silent": (*clustertest.Outage).Silence, "refusing": (*clustertest.Outage).Refuse} {
		t.Run(name, func(t *testing.T) {
			api := &countingAPI{api: syntheticAPI()}
			f := connectThrough(t, api, "{token: t0ken}", nil)
			conn, err := f.m.GetConnection(f.id)
			testza.AssertNoError(t, err)
			client, err := kubernetes.NewForConfig(conn.Config)
			testza.AssertNoError(t, err)
			pods, err := client.CoreV1().Pods("").List(context.TODO(), metav1.ListOptions{})
			testza.AssertNoError(t, err)
			fail(f.outage)
			f.await(t, StatusError)

			done := make(chan error, 1)
			go func() {
				p := pods.Items[0]
				done <- client.CoreV1().Pods(p.Namespace).Delete(Writing(context.TODO(), nil), p.Name, metav1.DeleteOptions{})
			}()
			assertRefused(t, f.listPods(context.Background()), ProblemUnreachable)
			select {
			case err := <-done:
				t.Fatalf("the write was refused half-way: %v", err)
			default:
			}
			testza.AssertEqual(t, 0, api.count(http.MethodDelete))
			f.outage.Restore()
			testza.AssertNoError(t, <-done)
			testza.AssertEqual(t, 1, api.count(http.MethodDelete))
		})
	}
}

// The connection breaks under a read and a write, before anybody knows of an
// outage. The read is sent again when the cluster is back; the write never.
func TestLink_OnlyReadsAreSentAgain(t *testing.T) {
	arrived, release := make(chan struct{}, 8), make(chan struct{})
	api := &countingAPI{api: syntheticAPI(), hold: func(*http.Request) {
		select {
		case <-release:
		default:
			arrived <- struct{}{}
			<-release
		}
	}}
	f := connectThrough(t, api, "{token: t0ken}", nil)
	f.await(t, StatusConnected)
	conn, _ := f.m.GetConnection(f.id)
	read, write := make(chan error, 1), make(chan error, 1)
	go func() { read <- f.listPodsAs(context.Background()) }()
	go func() {
		write <- conn.Clientset.CoreV1().Pods("ns").Delete(Writing(context.Background(), nil), "x", metav1.DeleteOptions{})
	}()
	<-arrived
	<-arrived
	f.outage.Refuse()
	testza.AssertNotNil(t, <-write)
	f.await(t, StatusError)
	close(release)
	f.outage.Restore()
	testza.AssertNoError(t, <-read)
	testza.AssertEqual(t, 1, api.count(http.MethodDelete))
}

// The connection breaks in the middle of an answer. The read is made again, as
// the library that asked cannot; the write is not.
func TestLink_AReadWhoseAnswerBreaksOffIsSentAgain(t *testing.T) {
	pod := `{"kind":"Pod","apiVersion":"v1","metadata":{"name":"x","namespace":"ns"}}`
	api := &countingAPI{}
	api.api = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if api.count(r.Method) == 1 {
			_, _ = io.WriteString(w, pod[:20])
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		}
		_, _ = io.WriteString(w, pod)
	})
	f := connectThrough(t, api, "{}", nil)
	f.await(t, StatusConnected)
	conn, _ := f.m.GetConnection(f.id)
	pods := conn.Clientset.CoreV1().Pods("ns")
	got, err := pods.Get(context.Background(), "x", metav1.GetOptions{})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "x", got.Name)
	testza.AssertNotNil(t, pods.Delete(Writing(context.Background(), nil), "x", metav1.DeleteOptions{}))
	testza.AssertEqual(t, 1, api.count(http.MethodDelete))
}

// Whatever streams, and an answer that is long, arrives while it is sent.
func TestLink_StreamsAreNotHeldBack(t *testing.T) {
	long := strings.Repeat("x", maxWhole)
	release := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			_, _ = io.WriteString(w, `{"gitVersion":"v1.35.0"}`)
			return
		}
		if r.URL.Path == "/long" {
			_, _ = io.WriteString(w, long)
		}
		_, _ = io.WriteString(w, "first")
		_ = http.NewResponseController(w).Flush()
		<-release
		_, _ = io.WriteString(w, "last")
	})
	f := connectThrough(t, h, "{}", nil)
	defer close(release)
	f.await(t, StatusConnected)
	conn, _ := f.m.GetConnection(f.id)
	for path, before := range map[string]string{
		"/long":                           long,
		"/api/v1/pods?watch=true":         "",
		"/api/v1/namespaces/n/pods/p/log": "",
		"/api/v1/namespaces/n/services/s:80/proxy/whatever": "",
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		body, err := conn.Clientset.CoreV1().RESTClient().Get().RequestURI(path).Stream(ctx)
		testza.AssertNoError(t, err, path)
		if err == nil {
			got := make([]byte, len(before)+len("first"))
			_, err = io.ReadFull(body, got)
			testza.AssertNoError(t, err, path)
			testza.AssertTrue(t, before+"first" == string(got), path)
			_ = body.Close()
		}
		cancel()
	}

	// The lists of the realtime engine, which go through the connector.
	cfg := conn.markedConfig(asItComes)
	client, err := kubernetes.NewForConfig(cfg)
	testza.AssertNoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	body, err := client.CoreV1().RESTClient().Get().RequestURI("/api/v1/pods").Stream(ctx)
	testza.AssertNoError(t, err)
	_ = body.Close()
}

// client-go sends a request again when a 429 or a 5xx says when to. A write that
// a server or a proxy failed at may have been done, so only a 429 lets it, which
// comes before the work; a read may always go again.
func TestLink_WriteAnsweredWithAnErrorIsSentOnce(t *testing.T) {
	for _, tc := range []struct{ code, writes, reads int }{{500, 1, 2}, {503, 1, 2}, {504, 1, 2}, {429, 2, 2}} {
		var mu sync.Mutex
		sent := map[string]int{}
		synth := syntheticAPI()
		f := connectThrough(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			first := false
			if strings.HasSuffix(r.URL.Path, "/namespaces/ns/pods/x") {
				sent[r.Method]++
				first = sent[r.Method] == 1
			}
			mu.Unlock()
			if first {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(tc.code)
				return
			}
			synth.ServeHTTP(w, r)
		}), "{token: t0ken}", nil)
		f.await(t, StatusConnected)
		conn, _ := f.m.GetConnection(f.id)
		pods, ctx := conn.Clientset.CoreV1().Pods("ns"), Writing(context.Background(), nil)
		_, err := pods.Patch(ctx, "x", types.MergePatchType, []byte("{}"), metav1.PatchOptions{})
		testza.AssertNotNil(t, err)
		testza.AssertNotNil(t, pods.Delete(ctx, "x", metav1.DeleteOptions{}))
		_, err = pods.Get(ctx, "x", metav1.GetOptions{})
		testza.AssertNotNil(t, err)
		mu.Lock()
		testza.AssertEqual(t, map[string]int{"PATCH": tc.writes, "DELETE": tc.writes, "GET": tc.reads}, sent, fmt.Sprint(tc.code))
		mu.Unlock()
	}
}

// notNoticed is a connected cluster that begins to refuse connections before
// its monitor asks again.
func notNoticed(t *testing.T, h http.Handler) (linkFixture, *Connection) {
	t.Helper()
	outage := clustertest.Serve(t, h)
	log := &eventLog{}
	m := NewManager(log.emit, nil, noopLogger())
	m.QuickMonitorForTest()
	m.timing.interval = time.Hour
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{token: t0ken}", map[string]string{"prod": outage.URL()}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	f := linkFixture{m: m, log: log, outage: outage, id: string(onlyID(t, m, "prod"))}
	testza.AssertNoError(t, m.Connect(context.Background(), f.id))
	t.Cleanup(func() { _ = m.DisconnectAll() })
	f.await(t, StatusConnected)
	conn, _ := m.GetConnection(f.id)
	outage.Refuse()
	eventually(t, "the connections to be seen closed", conn.link.currentPool().empty)
	testza.AssertTrue(t, conn.link.ready())
	return f, conn
}

// A library's write finds the connection refused before the monitor knows of
// the outage. It never left the machine, so it waits for the cluster and then
// goes out, whole and once.
func TestLink_WriteThatNeverGotAConnectionIsSentLater(t *testing.T) {
	bodies := make(chan string, 8)
	api := &countingAPI{api: syntheticAPI(), hold: func(r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies <- string(b)
	}}
	f, conn := notNoticed(t, api)
	done := make(chan error, 1)
	go func() {
		done <- conn.Clientset.CoreV1().Pods("ns").Delete(Writing(context.Background(), nil), "x", metav1.DeleteOptions{})
	}()
	f.await(t, StatusError)
	f.outage.Restore()
	testza.AssertContains(t, (<-done).Error(), "not found")
	testza.AssertEqual(t, 1, api.count(http.MethodDelete))
	testza.AssertContains(t, <-bodies, "DeleteOptions")
}

// The same for what a user waits for: the answer is that the cluster is
// unreachable, nothing of effects, and the write does not go out later.
func TestServe_WriteThatNeverGotAConnectionIsOver(t *testing.T) {
	api := &countingAPI{api: syntheticAPI()}
	f, conn := notNoticed(t, api)
	ended := make(chan error, 1)
	err := f.m.Serve(context.Background(), Request{Context: f.id, Write: "deleting a resource"}, func(ctx context.Context) error {
		err := conn.Clientset.CoreV1().Pods("ns").Delete(ctx, "x", metav1.DeleteOptions{})
		ended <- err
		return err
	})
	assertRefused(t, err, ProblemUnreachable)
	testza.AssertNotContains(t, err.Error(), "take effect")
	testza.AssertNotNil(t, <-ended)
	f.outage.Restore()
	f.await(t, StatusConnected)
	testza.AssertEqual(t, 0, api.count(http.MethodDelete))
}

// The TCP connections died (a suspend, a NAT) and the cluster is fine: no
// call is refused, the ones under way are answered on a new connection if
// they may be sent again, and the dead connection is closed.
func TestLink_DeadConnectionIsNotADeadCluster(t *testing.T) {
	p := newPlugin(t)
	p.touch(t, "ok")
	for name, user := range map[string]string{"token": "{token: t0ken}", "plugin": p.user()} {
		t.Run(name, func(t *testing.T) { deadConnection(t, user) })
	}
}

func deadConnection(t *testing.T, user string) {
	arrived := make(chan struct{}, 8)
	api := &countingAPI{api: syntheticAPI(), hold: func(r *http.Request) {
		if r.URL.Query().Get("limit") == "7" {
			arrived <- struct{}{}
		}
	}}
	outage := clustertest.Serve(t, api)
	log := &eventLog{}
	m := NewManager(log.emit, nil, noopLogger())
	m.QuickMonitorForTest()
	// Long enough that a loaded machine answers on a new connection in time.
	m.timing.silence, m.timing.attempt, m.timing.patient = 6*time.Second, 10*time.Second, 20*time.Second
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, user, map[string]string{"prod": outage.URL()}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	id := string(onlyID(t, m, "prod"))
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	defer func() { _ = m.DisconnectAll() }()
	f := linkFixture{m: m, log: log, outage: outage, id: id}
	f.await(t, StatusConnected)
	testza.AssertNoError(t, f.listPods(context.Background()))

	outage.Forget()
	conn, _ := m.GetConnection(id)
	dead := conn.link.currentPool()
	_, err := conn.Clientset.CoreV1().Pods("").List(context.Background(), metav1.ListOptions{Limit: 7})
	testza.AssertNoError(t, err)
	<-arrived
	for range 5 {
		testza.AssertNoError(t, f.listPods(context.Background()))
	}
	eventually(t, "the dead connection to be closed", dead.empty)
	testza.AssertEqual(t, []string{"connecting", "connected"}, log.statuses(id))
}

// gateway is an API server that takes only clients with a certificate. A
// client without one is told so by a TLS alert, or dropped without a word.
func gateway(t *testing.T, pool *x509.CertPool, alert bool) string {
	t.Helper()
	srv := httptest.NewUnstartedServer(syntheticAPI())
	srv.EnableHTTP2 = true
	srv.Config.ErrorLog = stdlog.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	if !alert {
		srv.TLS.ClientAuth = tls.VerifyClientCertIfGiven
		srv.Config.ConnContext = func(ctx context.Context, c net.Conn) context.Context {
			tc := c.(*tls.Conn)
			if tc.HandshakeContext(ctx) == nil && len(tc.ConnectionState().PeerCertificates) == 0 {
				_ = tc.NetConn().(*net.TCPConn).SetLinger(0)
				_ = tc.NetConn().Close()
			}
			return ctx
		}
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.URL
}

func clientCert(t *testing.T) (certPEM, keyPEM string, pool *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	testza.AssertNoError(t, err)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "user"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	testza.AssertNoError(t, err)
	kb, err := x509.MarshalECPrivateKey(key)
	testza.AssertNoError(t, err)
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}))
	pool = x509.NewCertPool()
	pool.AppendCertsFromPEM([]byte(certPEM))
	return certPEM, keyPEM, pool
}

// A gateway that demands a client certificate, which the plugin delivers:
// the probes without credentials do not take it for an outage, however it
// ends them.
func TestLink_GatewayThatDemandsAClientCertificate(t *testing.T) {
	cert, key, pool := clientCert(t)
	dir := t.TempDir()
	cred, err := json.Marshal(map[string]any{"apiVersion": "client.authentication.k8s.io/v1", "kind": "ExecCredential",
		"status": map[string]any{"clientCertificateData": cert, "clientKeyData": key}})
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "cred"), cred, 0o600))
	cmd := filepath.Join(dir, "login")
	testza.AssertNoError(t, os.WriteFile(cmd, []byte("#!/bin/sh\ncat \"$(dirname \"$0\")/cred\"\n"), 0o755))

	for name, alert := range map[string]bool{"alert": true, "dropped": false} {
		t.Run(name, func(t *testing.T) {
			log := &eventLog{}
			m := NewManager(log.emit, nil, noopLogger())
			m.QuickMonitorForTest()
			// How the gateway ends a request is what counts, not how long a
			// busy machine takes for it.
			m.timing.first, m.timing.silence, m.timing.attempt, m.timing.patient = time.Minute, time.Minute, time.Minute, time.Minute
			t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{exec: {apiVersion: client.authentication.k8s.io/v1, command: "+cmd+", interactiveMode: Never}}",
				map[string]string{"prod": gateway(t, pool, alert)}))
			testza.AssertNoError(t, m.LoadKubeconfigs(nil))
			id := string(onlyID(t, m, "prod"))
			testza.AssertNoError(t, m.Connect(context.Background(), id))
			defer func() { _ = m.DisconnectAll() }()
			f := linkFixture{m: m, log: log, id: id}
			f.await(t, StatusConnected)

			conn, _ := m.GetConnection(id)
			for range 100 {
				a := conn.monitor.ask(context.Background(), conn.monitor.question(nil), rest.AnonymousClientConfig(conn.Config))
				testza.AssertTrue(t, a.ok(), "taken for an outage: %v", a.err)
			}
			testza.AssertNoError(t, f.listPods(context.Background()))
			testza.AssertEqual(t, []string{"connecting", "connected"}, log.statuses(id))
		})
	}
}

// certFiles is a user whose certificate is in files, and a function that
// replaces them by another certificate, which it returns.
func certFiles(t *testing.T) (user string, rotate func() (der []byte)) {
	t.Helper()
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "client.crt"), filepath.Join(dir, "client.key")
	rotate = func() []byte {
		cert, key, _ := clientCert(t)
		testza.AssertNoError(t, os.WriteFile(certFile, []byte(cert), 0o600))
		testza.AssertNoError(t, os.WriteFile(keyFile, []byte(key), 0o600))
		block, _ := pem.Decode([]byte(cert))
		return block.Bytes
	}
	return fmt.Sprintf("{client-certificate: %q, client-key: %q}", certFile, keyFile), rotate
}

// probesFailed counts the questions that got no answer, by the log.
type probesFailed struct{ atomic.Int64 }

func (p *probesFailed) Enabled(context.Context, slog.Level) bool { return true }
func (p *probesFailed) WithAttrs([]slog.Attr) slog.Handler       { return p }
func (p *probesFailed) WithGroup(string) slog.Handler            { return p }
func (p *probesFailed) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "cluster probe failed" {
		p.Add(1)
	}
	return nil
}

// Every question to a cluster that is down has a transport of its own, for
// which client-go watches the certificate files. That ends when the transport
// is collected, so there are always a few, but not one for every question.
func TestLink_QuestionsLeaveNoWatchOnCertificateFiles(t *testing.T) {
	user, rotate := certFiles(t)
	rotate()
	outage := clustertest.Serve(t, syntheticAPI())
	outage.Refuse()
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, user, map[string]string{"prod": outage.URL()}))
	failed := &probesFailed{}
	ctx := slox.Into(context.Background(), slog.New(failed))
	m := NewManager(func(string, any) {}, nil, ctx)
	m.QuickMonitorForTest()
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	testza.AssertNoError(t, m.Connect(ctx, string(onlyID(t, m, "prod"))))
	defer func() { _ = m.DisconnectAll() }()
	eventually(t, "40 questions without an answer", func() bool { return failed.Load() >= 40 })
	eventually(t, "the watches of most of them to end", func() bool {
		runtime.GC()
		stacks := make([]byte, 4<<20)
		return bytes.Count(stacks[:runtime.Stack(stacks, true)], []byte("transport.(*dynamicClientCert).run(")) <= 15
	})
}

// The connection in use goes on watching its certificate files: when they
// change, its TCP connections are replaced by ones with the new certificate.
func TestLink_RotatedCertificateFilesAreUsed(t *testing.T) {
	user, rotate := certFiles(t)
	old := rotate()
	var seen atomic.Pointer[[]byte]
	api := syntheticAPI()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if certs := r.TLS.PeerCertificates; r.URL.Path != "/version" && len(certs) > 0 {
			seen.Store(&certs[0].Raw)
		}
		api.ServeHTTP(w, r)
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
	srv.StartTLS()
	defer srv.Close()
	m := NewManager(func(string, any) {}, nil, noopLogger())
	m.QuickMonitorForTest()
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, user, map[string]string{"prod": srv.URL}))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	f := linkFixture{m: m, id: string(onlyID(t, m, "prod"))}
	testza.AssertNoError(t, m.Connect(context.Background(), f.id))
	defer func() { _ = m.DisconnectAll() }()
	testza.AssertNoError(t, f.listPods(context.Background()))
	testza.AssertEqual(t, old, *seen.Load())

	// The watch must not end like that of a transport nobody uses.
	runtime.GC()
	runtime.GC()
	rotated := rotate()
	eventually(t, "calls with the new certificate", func() bool {
		return f.listPodsAs(context.Background()) == nil && bytes.Equal(rotated, *seen.Load())
	})
}

// The user retries a cluster that takes connections and does not answer
// without credentials, so the plugin runs and its request is answered. If the
// cluster was down and is back, the plugin is kept away from the periodic
// probes as before; if it is a gateway that wants credentials, they carry
// them from then on.
func TestLink_RetryKeepsThePluginFromProbesThatNeedNone(t *testing.T) {
	for name, wasDown := range map[string]bool{"down and back": true, "gateway": false} {
		t.Run(name, func(t *testing.T) {
			var back atomic.Bool
			var mu sync.Mutex
			var withCredentials []bool
			api := syntheticAPI()
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/version" {
					has := r.Header.Get("Authorization") != ""
					if has && wasDown {
						back.Store(true)
					}
					mu.Lock()
					withCredentials = append(withCredentials, has)
					mu.Unlock()
					if !has && !back.Load() {
						<-r.Context().Done()
						return
					}
				}
				api.ServeHTTP(w, r)
			})
			p := newPlugin(t)
			p.touch(t, "ok")
			outage := clustertest.Serve(t, h)
			log := &eventLog{}
			m := NewManager(log.emit, nil, noopLogger())
			m.QuickMonitorForTest()
			// The pause between two questions outlasts the plugin: it is what a question's own
			// second leaves of it.
			m.timing.retryMin, m.timing.retryMax = 3*time.Second, 3*time.Second
			m.timing.first, m.timing.silence = time.Second, time.Second
			m.timing.attempt, m.timing.patient = time.Second, time.Second
			t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, p.user(), map[string]string{"prod": outage.URL()}))
			testza.AssertNoError(t, m.LoadKubeconfigs(nil))
			f := linkFixture{m: m, log: log, outage: outage, id: string(onlyID(t, m, "prod"))}
			testza.AssertNoError(t, m.Connect(context.Background(), f.id))
			defer func() { _ = m.DisconnectAll() }()
			f.await(t, StatusError)
			testza.AssertEqual(t, 0, p.runs("start"))

			testza.AssertNoError(t, m.Connect(context.Background(), f.id))
			f.await(t, StatusConnected)
			eventually(t, "the later probes to be of one kind", func() bool {
				mu.Lock()
				defer mu.Unlock()
				i := slices.Index(withCredentials, true) + 1
				last := withCredentials[max(i, len(withCredentials)-5):]
				return len(last) == 5 && !slices.Contains(last, wasDown)
			})
			// Once it is back, a question without credentials may be answered before the
			// one with them: it is connecting until then.
			later := slices.DeleteFunc(log.statuses(f.id), func(s string) bool { return s == "connecting" })
			testza.AssertEqual(t, []string{"error", "connected"}, later)
			testza.AssertEqual(t, 1, p.runs("start"))
		})
	}
}

// Everything at once, at any moment: the last event matches the state, and a
// disconnect leaves no goroutine.
func TestLink_ChurnLeavesNothing(t *testing.T) {
	log := &eventLog{}
	m := NewManager(log.emit, nil, noopLogger())
	m.QuickMonitorForTest()
	outs, urls := map[string]*clustertest.Outage{}, map[string]string{}
	for _, n := range []string{"a", "b"} {
		outs[n] = clustertest.Serve(t, syntheticAPI())
		urls[n] = outs[n].URL()
	}
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{token: t0ken}", urls))
	testza.AssertNoError(t, m.LoadKubeconfigs(nil))
	ctx := context.Background()
	before := runtime.NumGoroutine()
	var wg sync.WaitGroup
	for _, kc := range m.ListContexts() {
		id, out := string(kc.ID), outs[kc.Name]
		for w := range 3 {
			wg.Go(func() {
				rnd := mathrand.New(mathrand.NewPCG(uint64(w), uint64(kc.Name[0])))
				for range 60 {
					switch op := rnd.IntN(8); {
					case op == 0:
						_ = m.Connect(ctx, id)
					case op == 1:
						_ = m.Disconnect(id)
					case op == 2:
						_ = m.Activate(ctx, id)
					case op == 3:
						m.Deactivate(id)
					case op == 4:
						go func() { _ = linkFixture{m: m, id: id}.listPods(ctx) }()
					case w > 0:
					case op == 5:
						out.Silence()
					case op == 6:
						out.Refuse()
					default:
						out.Restore()
						out.Forget()
					}
					time.Sleep(time.Duration(rnd.IntN(40)) * time.Millisecond)
				}
			})
		}
	}
	wg.Wait()
	for _, kc := range m.ListContexts() {
		id := string(kc.ID)
		outs[kc.Name].Restore()
		testza.AssertNoError(t, m.Connect(ctx, id))
		f := linkFixture{m: m, log: log, id: id}
		f.await(t, StatusConnected)
		eventually(t, "the event of the last state", func() bool { st := log.statuses(id); return st[len(st)-1] == "connected" })
	}
	testza.AssertNoError(t, m.DisconnectAll())
	eventually(t, "every goroutine to end", func() bool { return runtime.NumGoroutine() <= before })
}
