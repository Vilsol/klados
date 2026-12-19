package portforward

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
)

func webService(targetPort intstr.IntOrString) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default"},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{"app": "test"},
			Ports:    []corev1.ServicePort{{Port: 80, TargetPort: targetPort}},
		},
	}
}

func TestSupervisor(t *testing.T) {
	release := make(chan struct{})
	cases := []struct {
		name  string
		objs  []runtime.Object
		fwd   config.SavedPortForward
		steps []tunnelStep
		// during runs once the first tunnel is up.
		during func(h *harness)
		check  func(t *testing.T, h *harness)
	}{
		{
			name:  "transient drops reconnect with growing backoff",
			objs:  []runtime.Object{makePod("api-7f9c-x2", "Running", true, time.Now())},
			fwd:   config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "api-7f9c-x2"},
			steps: []tunnelStep{{ready: true, err: errors.New("drop 1")}, {ready: true, err: errors.New("drop 2")}, {err: errors.New("drop 3")}},
			check: func(t *testing.T, h *harness) {
				h.waitCalls(4)
				h.waitStatus("f", StatusActive)
				gap1 := h.tun.call(1).at.Sub(h.tun.call(0).at)
				gap3 := h.tun.call(3).at.Sub(h.tun.call(2).at)
				testza.AssertTrue(t, gap1 >= h.m.backoffMin, "first retry before backoff: %s", gap1)
				testza.AssertTrue(t, gap3 >= 4*h.m.backoffMin, "backoff did not grow: %s", gap3)
				for i := range 4 {
					testza.AssertEqual(t, "api-7f9c-x2", h.tun.call(i).pod)
				}
			},
		},
		{
			name:  "reconnecting shows the drop reason",
			objs:  []runtime.Object{makePod("api-7f9c-x2", "Running", true, time.Now())},
			fwd:   config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "api-7f9c-x2"},
			// The retry dials but never becomes ready.
			steps: []tunnelStep{{ready: true, block: true, release: release, err: errors.New("connection reset by peer")}, {block: true}},
			during: func(h *harness) {
				release <- struct{}{}
			},
			check: func(t *testing.T, h *harness) {
				h.waitStatus("f", StatusReconnecting)
				testza.AssertEqual(t, "connection reset by peer", h.state("f").Error)
			},
		},
		{
			name:  "generated pod name gone: target gone, kept, not retried",
			objs:  []runtime.Object{makePod("api-7f9c-x2", "Running", true, time.Now())},
			fwd:   config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "api-7f9c-x2"},
			steps: []tunnelStep{{ready: true, block: true, release: release, err: errors.New("pod deleted")}},
			during: func(h *harness) {
				h.deletePod("api-7f9c-x2")
				h.createPod(makePod("api-7f9c-y8", "Running", true, time.Now()))
				release <- struct{}{}
			},
			check: func(t *testing.T, h *harness) {
				h.waitStatus("f", StatusTargetGone)
				testza.AssertContains(t, h.state("f").Error, "no longer exists")
				time.Sleep(10 * h.m.backoffMin)
				testza.AssertEqual(t, 1, h.tun.callCount())
				testza.AssertLen(t, h.m.ListForwards("ctx1"), 1)
				saved := h.m.ListSavedForwards("ctx1")
				testza.AssertLen(t, saved, 1)
				testza.AssertTrue(t, saved[0].Enabled)
				testza.AssertEqual(t, StatusTargetGone, h.lastSnapshot()[0].Status)
				h.evMu.Lock()
				perForward, _ := h.events["portforward:ctx1:f"].(ForwardSpec)
				h.evMu.Unlock()
				testza.AssertEqual(t, StatusTargetGone, perForward.Status)
			},
		},
		{
			name: "service re-resolves to the replacement pod and its named targetPort",
			objs: []runtime.Object{
				webService(intstr.FromString("http")),
				withPort(makePod("web-a", "Running", true, time.Now()), "http", 8080),
			},
			fwd:   config.SavedPortForward{ID: "f", TargetKind: "selector", TargetGVR: "core.v1.services", TargetName: "web", RemotePort: 80},
			steps: []tunnelStep{{ready: true, block: true, release: release, err: errors.New("pod went away")}},
			during: func(h *harness) {
				h.deletePod("web-a")
				h.createPod(withPort(makePod("web-b", "Running", true, time.Now()), "http", 9090))
				release <- struct{}{}
			},
			check: func(t *testing.T, h *harness) {
				h.waitCalls(2)
				h.waitStatus("f", StatusActive)
				testza.AssertEqual(t, tunnelCall{pod: "web-a", remotePort: 8080}, stripTime(h.tun.call(0)))
				testza.AssertEqual(t, tunnelCall{pod: "web-b", remotePort: 9090}, stripTime(h.tun.call(1)))
				testza.AssertEqual(t, "web-b", h.state("f").PodName)
				testza.AssertEqual(t, 9090, h.state("f").PodPort)
				testza.AssertEqual(t, 80, h.state("f").RemotePort)
			},
		},
		{
			name: "statefulset pod reconnects to its recreated self",
			objs: []runtime.Object{ownedBy(makePod("db-0", "Running", true, time.Now()), "StatefulSet", "db", "sts-uid")},
			// Saved as a plain pod (what pod panels send); the owner reference upgrades it.
			fwd:   config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "db-0"},
			steps: []tunnelStep{{ready: true, block: true, release: release, err: errors.New("pod deleted")}},
			during: func(h *harness) {
				h.deletePod("db-0")
				release <- struct{}{}
				h.waitStatus("f", StatusReconnecting)
				h.t.Logf("while absent: %s", h.state("f").Error)
				h.createPod(ownedBy(makePod("db-0", "Running", true, time.Now()), "StatefulSet", "db", "sts-uid"))
			},
			check: func(t *testing.T, h *harness) {
				h.waitCalls(2)
				h.waitStatus("f", StatusActive)
				testza.AssertEqual(t, "db-0", h.tun.call(1).pod)
				testza.AssertEqual(t, TargetKindStatefulPod, h.state("f").TargetKind)
				testza.AssertEqual(t, string(TargetKindStatefulPod), h.m.ListSavedForwards("ctx1")[0].TargetKind)
			},
		},
		{
			name: "service without selector fails permanently",
			objs: []runtime.Object{&corev1.Service{
				ObjectMeta: metav1.ObjectMeta{Name: "ext", Namespace: "default"},
				Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 80}}},
			}},
			fwd: config.SavedPortForward{ID: "f", TargetKind: "selector", TargetGVR: "core.v1.services", TargetName: "ext"},
			check: func(t *testing.T, h *harness) {
				h.waitStatus("f", StatusFailed)
				testza.AssertContains(t, h.state("f").Error, "no pod selector")
				testza.AssertEqual(t, 0, h.tun.callCount())
			},
		},
		{
			name:  "auto-assigned local port is kept for reconnects",
			objs:  []runtime.Object{makePod("p", "Running", true, time.Now())},
			fwd:   config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p", LocalPort: 0},
			steps: []tunnelStep{{ready: true, err: errors.New("drop")}},
			check: func(t *testing.T, h *harness) {
				h.waitCalls(2)
				h.waitStatus("f", StatusActive)
				testza.AssertEqual(t, 0, h.tun.call(0).localPort)
				testza.AssertEqual(t, 40123, h.tun.call(1).localPort)
				testza.AssertEqual(t, 40123, h.m.ListSavedForwards("ctx1")[0].LocalPort)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, tc.objs...)
			h.script(tc.steps...)
			h.save(tc.fwd)
			h.m.ConnectContext("ctx1")
			if tc.during != nil {
				h.waitCalls(1)
				tc.during(h)
			}
			tc.check(t, h)
		})
	}
}

func stripTime(c tunnelCall) tunnelCall {
	c.at = time.Time{}
	c.localPort = 0
	return c
}

func TestSecondStartForSameIDIsIdempotent(t *testing.T) {
	h := newHarness(t, makePod("p", "Running", true, time.Now()))
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p", LocalPort: 18080})

	h.m.ConnectContext("ctx1")
	h.waitStatus("f", StatusActive)
	for range 3 {
		h.m.ConnectContext("ctx1")
		_, err := h.m.Enable("ctx1", "f")
		testza.AssertNoError(t, err)
		testza.AssertNoError(t, h.m.SetForwardEnabled("ctx1", "f", true))
	}

	testza.AssertEqual(t, 1, h.tun.callCount())
	live, maxLive := h.tun.liveCount()
	testza.AssertEqual(t, 1, live)
	testza.AssertEqual(t, 1, maxLive)
	testza.AssertEqual(t, StatusActive, h.state("f").Status)
}

func TestClusterConnectDisconnectReconnect(t *testing.T) {
	h := newHarness(t, makePod("p", "Running", true, time.Now()))
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p", LocalPort: 18080})
	h.prov.setConnected(false)

	h.m.ConnectContext("ctx1")
	testza.AssertEqual(t, StatusWaiting, h.state("f").Status)
	testza.AssertEqual(t, 0, h.tun.callCount())

	h.prov.setConnected(true)
	h.m.ConnectContext("ctx1")
	h.waitStatus("f", StatusActive)

	h.prov.setConnected(false)
	h.m.DisconnectContext("ctx1")
	live, _ := h.tun.liveCount()
	testza.AssertEqual(t, 0, live)
	testza.AssertEqual(t, StatusWaiting, h.state("f").Status)
	testza.AssertEqual(t, StatusWaiting, h.lastSnapshot()[0].Status)
	testza.AssertTrue(t, h.m.ListSavedForwards("ctx1")[0].Enabled)

	h.prov.setConnected(true)
	h.m.ConnectContext("ctx1")
	h.waitStatus("f", StatusActive)
	testza.AssertEqual(t, 2, h.tun.callCount())
	_, maxLive := h.tun.liveCount()
	testza.AssertEqual(t, 1, maxLive)
}

func TestRecoveryKicksBackoff(t *testing.T) {
	h := newHarness(t, makePod("p", "Running", true, time.Now()))
	h.m.backoffMin = time.Hour
	h.script(tunnelStep{err: errors.New("apiserver unreachable")})
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p"})

	h.m.ConnectContext("ctx1")
	h.waitStatus("f", StatusReconnecting)
	h.m.KickContext("ctx1")
	h.waitStatus("f", StatusActive)
	testza.AssertEqual(t, 2, h.tun.callCount())
}

func TestLateReadyFromDeadTunnelIsIgnored(t *testing.T) {
	h := newHarness(t, makePod("p", "Running", true, time.Now()))
	h.m.backoffMin = time.Hour
	fired := make(chan struct{})
	h.m.tunnel = func(_ context.Context, _ *cluster.Connection, _, _ string, _, _ int, onReady func(uint16)) error {
		go func() {
			time.Sleep(20 * time.Millisecond)
			onReady(1234)
			close(fired)
		}()
		return errors.New("dial failed")
	}
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p"})

	h.m.ConnectContext("ctx1")
	<-fired
	testza.AssertEqual(t, StatusReconnecting, h.state("f").Status)
	testza.AssertEqual(t, "dial failed", h.state("f").Error)
}

func TestStopDisablesAndSurvivesReconnect(t *testing.T) {
	h := newHarness(t, makePod("p", "Running", true, time.Now()))
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p"})
	h.m.ConnectContext("ctx1")
	h.waitStatus("f", StatusActive)

	testza.AssertNoError(t, h.m.StopForward("f"))
	live, _ := h.tun.liveCount()
	testza.AssertEqual(t, 0, live)
	testza.AssertFalse(t, h.m.ListSavedForwards("ctx1")[0].Enabled)
	testza.AssertLen(t, h.m.ListForwards("ctx1"), 0)
	testza.AssertEqual(t, StatusStopped, h.state("f").Status)

	h.m.DisconnectContext("ctx1")
	h.m.ConnectContext("ctx1")
	testza.AssertEqual(t, 1, h.tun.callCount())

	_, err := h.m.Enable("ctx1", "f")
	testza.AssertNoError(t, err)
	h.waitStatus("f", StatusActive)
	testza.AssertTrue(t, h.m.ListSavedForwards("ctx1")[0].Enabled)
}

func TestTargetGoneCanBeRetried(t *testing.T) {
	h := newHarness(t)
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p"})
	h.m.ConnectContext("ctx1")
	h.waitStatus("f", StatusTargetGone)

	h.createPod(makePod("p", "Running", true, time.Now()))
	_, err := h.m.Enable("ctx1", "f")
	testza.AssertNoError(t, err)
	h.waitStatus("f", StatusActive)
}

func TestRemoveStopsAndForgets(t *testing.T) {
	h := newHarness(t, makePod("p", "Running", true, time.Now()))
	h.save(config.SavedPortForward{ID: "f", TargetKind: "pod", TargetName: "p"})
	h.m.ConnectContext("ctx1")
	h.waitStatus("f", StatusActive)

	testza.AssertNoError(t, h.m.RemoveSavedForward("ctx1", "f"))
	live, _ := h.tun.liveCount()
	testza.AssertEqual(t, 0, live)
	testza.AssertLen(t, h.m.ListSavedForwards("ctx1"), 0)
	testza.AssertLen(t, h.m.ListForwards("ctx1"), 0)
	testza.AssertLen(t, h.lastSnapshot(), 0)
}

func TestStart(t *testing.T) {
	sts := ownedBy(makePod("db-0", "Running", true, time.Now()), "StatefulSet", "db", "uid")
	plain := makePod("api-x", "Running", true, time.Now())

	cases := []struct {
		name     string
		spec     ForwardSpec
		portErr  error
		wantErr  string
		wantKind TargetKind
	}{
		{name: "generated pod", spec: ForwardSpec{TargetKind: TargetKindPod, TargetName: "api-x", RemotePort: 80}, wantKind: TargetKindPod},
		{name: "statefulset pod is classified by owner", spec: ForwardSpec{TargetKind: TargetKindPod, TargetName: "db-0", RemotePort: 5432}, wantKind: TargetKindStatefulPod},
		{name: "missing pod", spec: ForwardSpec{TargetKind: TargetKindPod, TargetName: "nope", RemotePort: 80}, wantErr: "not found"},
		{name: "busy local port", spec: ForwardSpec{TargetKind: TargetKindPod, TargetName: "api-x", LocalPort: 8080, RemotePort: 80}, portErr: errors.New("address already in use"), wantErr: "already in use"},
		{name: "bad remote port", spec: ForwardSpec{TargetKind: TargetKindPod, TargetName: "api-x"}, wantErr: "invalid remote port"},
		{name: "bad gvr", spec: ForwardSpec{TargetKind: TargetKindSelector, TargetName: "web", RemotePort: 80}, wantErr: "invalid GVR"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, sts, plain)
			if tc.portErr != nil {
				h.m.checkPort = func(int) error { return tc.portErr }
			}
			tc.spec.ContextName = "ctx1"
			tc.spec.Namespace = "default"
			got, err := h.m.Start(tc.spec)
			if tc.wantErr != "" {
				testza.AssertNotNil(t, err)
				testza.AssertContains(t, err.Error(), tc.wantErr)
				testza.AssertLen(t, h.m.ListSavedForwards("ctx1"), 0)
				return
			}
			testza.AssertNoError(t, err)
			testza.AssertLen(t, got.ID, 32)
			testza.AssertEqual(t, tc.wantKind, got.TargetKind)
			testza.AssertTrue(t, got.Enabled)
			h.waitStatus(got.ID, StatusActive)
			saved := h.m.ListSavedForwards("ctx1")
			testza.AssertLen(t, saved, 1)
			testza.AssertEqual(t, string(tc.wantKind), saved[0].TargetKind)
		})
	}
}

func TestStart_NotConnected(t *testing.T) {
	h := newHarness(t)
	h.prov.setConnected(false)
	_, err := h.m.Start(ForwardSpec{ContextName: "ctx1", Namespace: "default", TargetKind: TargetKindPod, TargetName: "p", RemotePort: 80})
	testza.AssertNotNil(t, err)
}

func TestDeploymentFollowsOwnerChain(t *testing.T) {
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "default", UID: "dep-uid"},
		Spec:       appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "test"}}},
	}
	rs := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "api-7f9c", Namespace: "default", UID: "rs-uid"}}
	isController := true
	rs.OwnerReferences = []metav1.OwnerReference{{Kind: "Deployment", Name: "api", UID: "dep-uid", Controller: &isController}}

	own := ownedBy(makePod("api-7f9c-a", "Running", true, time.Now().Add(-time.Hour)), "ReplicaSet", "api-7f9c", "rs-uid")
	// Same labels, newer, but belongs to some other workload.
	foreign := ownedBy(makePod("other-1", "Running", true, time.Now()), "ReplicaSet", "other", "other-rs")

	conn := fakeConn(dep, rs, own, foreign)
	tgt, err := resolveTarget(context.Background(), conn, ForwardSpec{Namespace: "default", TargetKind: TargetKindSelector, TargetGVR: "apps.v1.deployments", TargetName: "api", RemotePort: 3000})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, target{pod: "api-7f9c-a", port: 3000}, tgt)
}

func TestSaveForward_PersistsToConfig(t *testing.T) {
	h := newHarness(t)
	h.prov.setConnected(false)
	testza.AssertNoError(t, h.m.SaveForward("ctx1", config.SavedPortForward{Namespace: "default", TargetKind: "pod", TargetName: "p", RemotePort: 80}))
	saved := h.m.ListSavedForwards("ctx1")
	testza.AssertLen(t, saved, 1)
	testza.AssertLen(t, saved[0].ID, 32)
}

func TestConfigRoundTrip(t *testing.T) {
	m := NewManager(&fakeProvider{err: errors.New("offline")}, config.DefaultConfig(), nil, context.Background())
	testza.AssertNoError(t, m.SaveForward("ctx1", config.SavedPortForward{Namespace: "default", TargetKind: "pod", TargetName: "p", LocalPort: 9090, RemotePort: 80, Enabled: true}))

	_, statErr := os.Stat(filepath.Join(xdg.ConfigHome, "klados", "config.json"))
	testza.AssertNoError(t, statErr)

	cfg2, err := config.Load()
	testza.AssertNoError(t, err)
	saved := NewManager(&fakeProvider{}, cfg2, nil, context.Background()).ListSavedForwards("ctx1")
	testza.AssertLen(t, saved, 1)
	testza.AssertEqual(t, 9090, saved[0].LocalPort)
}

// keyedProvider is a provider that, like cluster.Manager, knows the context
// kprod, named prod. With held, prod's stored state is still keyed by the
// name (a held name, see docs/KUBECONFIG_IDENTITY.md).
type keyedProvider struct {
	fakeProvider
	held bool
}

func (p *keyedProvider) StateKey(ref string) string {
	if ref == "kprod" && p.held {
		return "prod"
	}
	return ref
}

func (p *keyedProvider) ContextOfStateKey(key string) (cluster.ContextID, bool) {
	if key == "kprod" || key == "prod" && p.held {
		return "kprod", true
	}
	return "", false
}

func (*keyedProvider) WriteState(write func() error) error { return write() }

// The package keys forwards by context id; saved forwards live under the
// context's state key, the id unless its name is held, and a forward is found
// by its id under either.
func TestSavedForwards_StoredByContextID(t *testing.T) {
	for _, held := range []bool{false, true} {
		cfg := config.DefaultConfig()
		m := NewManager(&keyedProvider{fakeProvider: fakeProvider{err: errors.New("offline")}, held: held}, cfg, nil, context.Background())
		testza.AssertNoError(t, m.SaveForward("kprod", config.SavedPortForward{ID: "f1", Namespace: "default", TargetKind: "pod", TargetName: "p", LocalPort: 9090, RemotePort: 80, Enabled: true}))

		want := map[bool]string{false: "kprod", true: "prod"}[held]
		cfg.Read(func(c *config.Config) {
			testza.AssertEqual(t, []string{want}, slices.Collect(maps.Keys(c.PortForwards)))
		})
		testza.AssertLen(t, m.ListSavedForwards("kprod"), 1)
		testza.AssertEqual(t, "kprod", m.ListForwards("kprod")[0].ContextName)
		testza.AssertNoError(t, m.SetForwardEnabled("kprod", "f1", false))
		testza.AssertFalse(t, m.ListSavedForwards("kprod")[0].Enabled)
		testza.AssertNoError(t, m.SetForwardEnabled("kprod", "f1", true))
		testza.AssertNoError(t, m.StopForward("f1"), "found by id, under its context's id")
		testza.AssertFalse(t, m.ListSavedForwards("kprod")[0].Enabled)
		testza.AssertNoError(t, m.RemoveSavedForward("kprod", "f1"))
		cfg.Read(func(c *config.Config) { testza.AssertLen(t, c.PortForwards, 0) })
	}
}

// Topics go out under the context id only, a held name's context too.
func TestPublish_TopicsUnderID(t *testing.T) {
	var mu sync.Mutex
	got := map[string]any{}
	emit := func(topic string, payload any) {
		mu.Lock()
		defer mu.Unlock()
		got[topic] = payload
	}
	m := NewManager(&keyedProvider{fakeProvider: fakeProvider{err: errors.New("offline")}, held: true}, config.DefaultConfig(), emit, context.Background())
	testza.AssertNoError(t, m.SaveForward("kprod", config.SavedPortForward{ID: "f1", Namespace: "default", TargetKind: "pod", TargetName: "p", RemotePort: 80, Enabled: true}))

	mu.Lock()
	defer mu.Unlock()
	for _, topic := range []string{"portforward:kprod:f1", "portforward:kprod:updated"} {
		testza.AssertTrue(t, got[topic] != nil, topic)
	}
	for _, topic := range []string{"portforward:prod:f1", "portforward:prod:updated"} {
		testza.AssertNil(t, got[topic], topic)
	}
	testza.AssertEqual(t, "kprod", got["portforward:kprod:f1"].(ForwardSpec).ContextName)
}

// Stopping a held name's saved forward by its forward id publishes the
// change under the context's id, where the frontend listens.
func TestStopForward_HeldNamePublishesUnderID(t *testing.T) {
	var mu sync.Mutex
	got := map[string]any{}
	emit := func(topic string, payload any) {
		mu.Lock()
		defer mu.Unlock()
		got[topic] = payload
	}
	m := NewManager(&keyedProvider{fakeProvider: fakeProvider{err: errors.New("offline")}, held: true}, config.DefaultConfig(), emit, context.Background())
	testza.AssertNoError(t, m.SaveForward("kprod", config.SavedPortForward{ID: "f1", Namespace: "default", TargetKind: "pod", TargetName: "p", RemotePort: 80, Enabled: true}))
	mu.Lock()
	clear(got)
	mu.Unlock()

	testza.AssertNoError(t, m.StopForward("f1"))

	mu.Lock()
	defer mu.Unlock()
	spec, ok := got["portforward:kprod:f1"].(ForwardSpec)
	testza.AssertTrue(t, ok, "the stop is published under the id: %v", got)
	testza.AssertFalse(t, spec.Enabled)
	testza.AssertEqual(t, "kprod", spec.ContextName)
	testza.AssertTrue(t, got["portforward:kprod:updated"] != nil)
	for _, topic := range []string{"portforward:prod:f1", "portforward:prod:updated"} {
		testza.AssertNil(t, got[topic], topic)
	}
}
