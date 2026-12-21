package cluster

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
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
	for deadline := time.Now().Add(30 * time.Second); !cond(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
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

func (f linkFixture) listPods(ctx context.Context) error {
	conn, err := f.m.GetConnection(f.id)
	if err != nil {
		return err
	}
	_, err = conn.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	return err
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

// AwaitRefusal answers only for a cluster that turns unavailable after the
// call, and ends with the connection.
func TestManager_AwaitRefusal(t *testing.T) {
	f := connectThrough(t, syntheticAPI(), "{}", nil)
	f.await(t, StatusConnected)
	turned := make(chan error, 1)
	go func() { turned <- f.m.AwaitRefusal(context.Background(), f.id) }()
	f.outage.Refuse()
	assertRefused(t, <-turned, ProblemUnreachable)

	ended := make(chan error, 1)
	go func() { ended <- f.m.AwaitRefusal(context.Background(), f.id) }()
	testza.AssertNoError(t, f.m.Disconnect(f.id))
	testza.AssertNil(t, <-ended)
	testza.AssertNil(t, f.m.AwaitRefusal(context.Background(), f.id))
}
