package portforward

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/Vilsol/slox"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	fakeDynamic "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
)

var testScheme = runtime.NewScheme()

func init() {
	_ = corev1.AddToScheme(testScheme)
	_ = appsv1.AddToScheme(testScheme)
}

type fakeProvider struct {
	mu   sync.Mutex
	conn *cluster.Connection
	err  error
}

func (f *fakeProvider) GetConnection(_ string) (*cluster.Connection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return f.conn, nil
}

func (f *fakeProvider) DisplayName(id string) string { return id }

func (f *fakeProvider) setConnected(connected bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if connected {
		f.err = nil
	} else {
		f.err = fmt.Errorf("not connected")
	}
}

func fakeConn(objs ...runtime.Object) *cluster.Connection {
	return &cluster.Connection{
		Clientset: fake.NewSimpleClientset(objs...),
		Dynamic:   fakeDynamic.NewSimpleDynamicClient(testScheme, objs...),
	}
}

func makePod(name string, phase corev1.PodPhase, ready bool, created time.Time) *corev1.Pod {
	readyStatus := corev1.ConditionFalse
	if ready {
		readyStatus = corev1.ConditionTrue
	}
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:              name,
			Namespace:         "default",
			Labels:            map[string]string{"app": "test"},
			CreationTimestamp: metav1.NewTime(created),
		},
		Status: corev1.PodStatus{
			Phase:      phase,
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: readyStatus}},
		},
	}
}

func ownedBy(pod *corev1.Pod, kind, name string, uid types.UID) *corev1.Pod {
	isController := true
	pod.OwnerReferences = []metav1.OwnerReference{{Kind: kind, Name: name, UID: uid, Controller: &isController}}
	return pod
}

func withPort(pod *corev1.Pod, name string, port int32) *corev1.Pod {
	pod.Spec.Containers = []corev1.Container{{Name: "main", Ports: []corev1.ContainerPort{{Name: name, ContainerPort: port}}}}
	return pod
}

// tunnelStep scripts one tunnel attempt. The zero value fails immediately
// without becoming ready.
type tunnelStep struct {
	ready   bool
	block   bool
	release chan struct{}
	err     error
}

var liveStep = tunnelStep{ready: true, block: true}

type tunnelCall struct {
	pod        string
	localPort  int
	remotePort int
	at         time.Time
}

type scriptedTunnel struct {
	mu      sync.Mutex
	steps   []tunnelStep
	calls   []tunnelCall
	live    int
	maxLive int
}

func (s *scriptedTunnel) run(ctx context.Context, _ *cluster.Connection, _, pod string, local endpoint, remotePort int, onReady func(uint16)) error {
	localPort := local.port
	s.mu.Lock()
	step := liveStep
	if len(s.steps) > 0 {
		step, s.steps = s.steps[0], s.steps[1:]
	}
	s.calls = append(s.calls, tunnelCall{pod: pod, localPort: localPort, remotePort: remotePort, at: time.Now()})
	s.live++
	s.maxLive = max(s.maxLive, s.live)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.live--
		s.mu.Unlock()
	}()

	if step.ready {
		port := localPort
		if port == 0 {
			port = 40123
		}
		onReady(uint16(port))
	}
	if step.block {
		select {
		case <-ctx.Done():
			return nil
		case <-step.release:
		}
	}
	return step.err
}

func (s *scriptedTunnel) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *scriptedTunnel) call(i int) tunnelCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[i]
}

func (s *scriptedTunnel) liveCount() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.live, s.maxLive
}

type harness struct {
	t    *testing.T
	m    *Manager
	prov *fakeProvider
	conn *cluster.Connection
	tun  *scriptedTunnel

	evMu   sync.Mutex
	events map[string]any
}

func newHarness(t *testing.T, objs ...runtime.Object) *harness {
	t.Helper()
	h := &harness{t: t, conn: fakeConn(objs...), tun: &scriptedTunnel{}, events: map[string]any{}}
	h.prov = &fakeProvider{conn: h.conn}
	ctx := slox.Into(context.Background(), slog.Default())
	h.m = NewManager(h.prov, config.DefaultConfig(), func(name string, data any) {
		h.evMu.Lock()
		h.events[name] = data
		h.evMu.Unlock()
	}, ctx)
	h.m.tunnel = h.tun.run
	h.m.checkPort = func(endpoint) error { return nil }
	h.m.backoffMin = 5 * time.Millisecond
	h.m.backoffMax = 40 * time.Millisecond
	h.m.stableAfter = time.Hour
	h.m.stopTimeout = hang
	t.Cleanup(h.m.StopAll)
	return h
}

func (h *harness) script(steps ...tunnelStep) {
	h.tun.mu.Lock()
	h.tun.steps = append(h.tun.steps, steps...)
	h.tun.mu.Unlock()
}

func (h *harness) save(fwd config.SavedPortForward) {
	h.t.Helper()
	if fwd.Namespace == "" {
		fwd.Namespace = "default"
	}
	if fwd.RemotePort == 0 {
		fwd.RemotePort = 80
	}
	fwd.Enabled = true
	if err := h.m.cfg.Update(func(c *config.Config) {
		if c.PortForwards == nil {
			c.PortForwards = map[string][]config.SavedPortForward{}
		}
		c.PortForwards["ctx1"] = append(c.PortForwards["ctx1"], fwd)
	}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) state(id string) ForwardSpec {
	return h.m.get("ctx1", id)
}

func (h *harness) lastSnapshot() []ForwardSpec {
	h.evMu.Lock()
	defer h.evMu.Unlock()
	s, _ := h.events["portforward:ctx1:updated"].([]ForwardSpec)
	return s
}

func (h *harness) waitStatus(id string, status ForwardStatus) {
	h.t.Helper()
	if !eventually(hang, func() bool { return h.state(id).Status == status }) {
		h.t.Fatalf("forward %s: want status %q, have %+v", id, status, h.state(id))
	}
}

func (h *harness) waitCalls(n int) {
	h.t.Helper()
	if !eventually(hang, func() bool { return h.tun.callCount() >= n }) {
		h.t.Fatalf("want %d tunnel calls, have %d", n, h.tun.callCount())
	}
}

func (h *harness) deletePod(name string) {
	h.t.Helper()
	if err := h.conn.Clientset.CoreV1().Pods("default").Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) createPod(pod *corev1.Pod) {
	h.t.Helper()
	if _, err := h.conn.Clientset.CoreV1().Pods("default").Create(context.Background(), pod, metav1.CreateOptions{}); err != nil {
		h.t.Fatal(err)
	}
}

// hang bounds waits for something that must happen: it is reached only when it
// never does, however slowly the machine runs.
const hang = 30 * time.Second

func eventually(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(2 * time.Millisecond)
	}
	return cond()
}
