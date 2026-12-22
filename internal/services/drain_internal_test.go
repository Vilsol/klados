package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	fakediscovery "k8s.io/client-go/discovery/fake"
	kfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
)

func TestDrainService_EvictionUsesPodGracePeriod(t *testing.T) {
	controller := true
	cs := kfake.NewSimpleClientset(
		&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node1"}},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "web",
				Namespace: "default",
				UID:       "web-uid",
				OwnerReferences: []metav1.OwnerReference{
					{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "web-rs", Controller: &controller},
				},
			},
			Spec: corev1.PodSpec{NodeName: "node1"},
		},
	)
	cs.Discovery().(*fakediscovery.FakeDiscovery).Resources = []*metav1.APIResourceList{
		{
			GroupVersion: "v1",
			APIResources: []metav1.APIResource{
				{Name: "pods/eviction", Kind: "Eviction", Group: "policy", Version: "v1"},
			},
		},
	}

	var mu sync.Mutex
	var evictions []*policyv1.Eviction
	cs.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		create := action.(k8stesting.CreateAction)
		if create.GetSubresource() != "eviction" {
			return false, nil, nil
		}
		eviction := create.GetObject().(*policyv1.Eviction)
		mu.Lock()
		evictions = append(evictions, eviction)
		mu.Unlock()
		return true, nil, cs.Tracker().Delete(corev1.SchemeGroupVersion.WithResource("pods"), eviction.Namespace, eviction.Name)
	})

	done := make(chan struct{})
	emit := func(name string, _ any) {
		if name == "drain:ended" {
			close(done)
		}
	}

	mgr := cluster.NewManager(func(string, any) {}, &config.Config{}, context.Background())
	mgr.SetConnectionForTest("ctx", &cluster.Connection{Clientset: cs})
	svc := NewDrainService(&AppService{clusterMgr: mgr, emit: emit})
	testza.AssertNoError(t, svc.Startup(context.Background()))
	changes := make(chan bool, 2)
	svc.OnChange(func(contextName, nodeName string) {
		if contextName == "ctx" && nodeName == "node1" {
			changes <- svc.IsActive(contextName, nodeName)
		}
	})

	testza.AssertNoError(t, svc.StartDrain("ctx", "node1"))
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("drain did not complete")
	}
	for _, want := range []bool{true, false} {
		select {
		case active := <-changes:
			testza.AssertEqual(t, want, active, "OnChange runs after the state changed")
		case <-time.After(10 * time.Second):
			t.Fatal("no drain state change")
		}
	}

	mu.Lock()
	defer mu.Unlock()
	report, _ := svc.Report("ctx", "node1")
	testza.AssertEqual(t, DrainSucceeded, report.Outcome, "%+v", report)
	testza.AssertLen(t, evictions, 1)
	testza.AssertNotNil(t, evictions[0].DeleteOptions)
	testza.AssertNil(t, evictions[0].DeleteOptions.GracePeriodSeconds)
}

func TestDrainWriter_ConcurrentWrites(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	w := &drainWriter{emit: func(msg string) {
		mu.Lock()
		lines = append(lines, msg)
		mu.Unlock()
	}}

	const writers, perWriter = 16, 200
	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range perWriter {
				_, _ = fmt.Fprintf(w, "writer %d line %d\n", i, j)
			}
		}()
	}
	wg.Wait()

	testza.AssertLen(t, lines, writers*perWriter)
	for _, line := range lines {
		testza.AssertTrue(t, strings.HasPrefix(line, "writer ") && strings.Count(line, "line") == 1, line)
	}
}

// Read-only turned on while a drain runs stops it before its next eviction
// (here the retry of an eviction a disruption budget refused), and the drain
// reports what was and was not evicted.
func TestDrainService_ReadOnlyStopsBeforeTheNextEviction(t *testing.T) {
	controller := true
	pod := func(name string) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", UID: types.UID("uid-" + name), OwnerReferences: []metav1.OwnerReference{
				{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "rs", Controller: &controller},
			}},
			Spec: corev1.PodSpec{NodeName: "node1"},
		}
	}
	cs := kfake.NewSimpleClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node1"}}, pod("a"), pod("b"))
	cs.Discovery().(*fakediscovery.FakeDiscovery).Resources = []*metav1.APIResourceList{
		{GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: "pods/eviction", Kind: "Eviction", Group: "policy", Version: "v1"}}},
	}
	cfg := config.DefaultConfig()
	var mu sync.Mutex
	attempts := map[string]int{}
	cs.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		create := action.(k8stesting.CreateAction)
		if create.GetSubresource() != "eviction" {
			return false, nil, nil
		}
		eviction := create.GetObject().(*policyv1.Eviction)
		mu.Lock()
		attempts[eviction.Name]++
		mu.Unlock()
		if eviction.Name == "b" {
			// The user turns read-only on while the budget holds b back.
			cfg.Read(func(c *config.Config) { c.ReadOnly = true })
			return true, nil, apierrors.NewTooManyRequests("disruption budget", 0)
		}
		return true, nil, cs.Tracker().Delete(corev1.SchemeGroupVersion.WithResource("pods"), eviction.Namespace, eviction.Name)
	})

	done := make(chan struct{})
	emit := func(name string, _ any) {
		if name == "drain:ended" {
			close(done)
		}
	}
	mgr := cluster.NewManager(func(string, any) {}, cfg, context.Background())
	mgr.SetConnectionForTest("ctx", &cluster.Connection{Clientset: cs})
	svc := NewDrainService(&AppService{clusterMgr: mgr, emit: emit, config: cfg})
	testza.AssertNoError(t, svc.Startup(context.Background()))
	testza.AssertNoError(t, svc.StartDrain("ctx", "node1"))
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("drain did not stop")
	}

	mu.Lock()
	defer mu.Unlock()
	testza.AssertEqual(t, 1, attempts["b"], "b's eviction is not tried again on a read-only cluster")
	report, _ := svc.Report("ctx", "node1")
	testza.AssertEqual(t, DrainReadOnly, report.Outcome)
	testza.AssertContains(t, report.Message, `Draining refused: cluster "ctx" is read-only.`)
	// a may or may not have been evicted before b's refusal turned
	// read-only on: the evictions start concurrently.
	b := report.PodsLeft[len(report.PodsLeft)-1]
	testza.AssertEqual(t, "b", b.Name)
	testza.AssertContains(t, b.Reason, "Not evicted: ")
}

// A drain stopped by read-only reports each pod as it is: evicted and gone,
// eviction accepted and still terminating, or not evicted. kubectl sends
// every eviction at once, so on a real node most pods are terminating when
// the drain stops; they were evicted, and the report must not list them as
// not evicted (review N5). a's eviction is accepted and nothing marks it
// yet, t's is accepted and t is terminating, c's is accepted and c is gone,
// and a disruption budget refuses b until read-only turns on.
func TestDrainService_StopReportTellsTerminatingFromNotEvicted(t *testing.T) {
	controller := true
	pod := func(name string) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", UID: types.UID("uid-" + name), OwnerReferences: []metav1.OwnerReference{
				{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "rs", Controller: &controller},
			}},
			Spec: corev1.PodSpec{NodeName: "node1"},
		}
	}
	cs := kfake.NewSimpleClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node1"}}, pod("a"), pod("b"), pod("c"), pod("t"))
	cs.Discovery().(*fakediscovery.FakeDiscovery).Resources = []*metav1.APIResourceList{
		{GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: "pods/eviction", Kind: "Eviction", Group: "policy", Version: "v1"}}},
	}
	cfg := config.DefaultConfig()
	podsGVR := corev1.SchemeGroupVersion.WithResource("pods")
	var mu sync.Mutex
	accepted, refused := 0, false
	// Once every pod was asked for: "b" says why it stays only if it was.
	stopWhenAsked := func() {
		if accepted == 3 && refused {
			cfg.Read(func(c *config.Config) { c.ReadOnly = true })
		}
	}
	cs.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		create := action.(k8stesting.CreateAction)
		if create.GetSubresource() != "eviction" {
			return false, nil, nil
		}
		eviction := create.GetObject().(*policyv1.Eviction)
		if eviction.Name == "b" {
			mu.Lock()
			defer mu.Unlock()
			refused = true
			stopWhenAsked()
			return true, nil, apierrors.NewTooManyRequests("disruption budget", 0)
		}
		var err error
		switch eviction.Name {
		case "t":
			p := pod("t")
			p.DeletionTimestamp = new(metav1.Now())
			err = cs.Tracker().Update(podsGVR, p, "default")
		case "c":
			err = cs.Tracker().Delete(podsGVR, "default", "c")
		}
		mu.Lock()
		accepted++
		stopWhenAsked()
		mu.Unlock()
		return true, nil, err
	})

	done := make(chan struct{})
	emit := func(name string, _ any) {
		if name == "drain:ended" {
			close(done)
		}
	}
	mgr := cluster.NewManager(func(string, any) {}, cfg, context.Background())
	mgr.SetConnectionForTest("ctx", &cluster.Connection{Clientset: cs})
	svc := NewDrainService(&AppService{clusterMgr: mgr, emit: emit, config: cfg})
	testza.AssertNoError(t, svc.Startup(context.Background()))
	testza.AssertNoError(t, svc.StartDrain("ctx", "node1"))
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("drain did not stop")
	}
	mu.Lock()
	defer mu.Unlock()
	report, _ := svc.Report("ctx", "node1")
	testza.AssertEqual(t, DrainReadOnly, report.Outcome)
	testza.AssertEqual(t, []DrainPodLeft{
		{"default", "a", "Evicted, still terminating"},
		{"default", "b", "Not evicted: disruption budget"},
		{"default", "t", "Evicted, still terminating"},
	}, report.PodsLeft)
	testza.AssertContains(t, report.Message, "3 of 4 pods are still on the node. The node stays cordoned.")
}

// Read-only turned on while a drain only waits for evicted pods to go, with
// no eviction left to send, stops it through the guard's polling: kubectl
// would wait up to its timeout otherwise (mutant N18).
func TestDrainService_ReadOnlyStopsADrainThatOnlyWaits(t *testing.T) {
	controller := true
	pod := func(name string) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", UID: types.UID("uid-" + name), OwnerReferences: []metav1.OwnerReference{
				{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "rs", Controller: &controller},
			}},
			Spec: corev1.PodSpec{NodeName: "node1"},
		}
	}
	cs := kfake.NewSimpleClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node1"}}, pod("a"))
	cs.Discovery().(*fakediscovery.FakeDiscovery).Resources = []*metav1.APIResourceList{
		{GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: "pods/eviction", Kind: "Eviction", Group: "policy", Version: "v1"}}},
	}
	cfg := config.DefaultConfig()
	accepted := make(chan struct{})
	cs.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.(k8stesting.CreateAction).GetSubresource() != "eviction" {
			return false, nil, nil
		}
		close(accepted)
		return true, nil, nil // a terminates slowly
	})
	done := make(chan struct{})
	emit := func(name string, _ any) {
		if name == "drain:ended" {
			close(done)
		}
	}
	mgr := cluster.NewManager(func(string, any) {}, cfg, context.Background())
	mgr.SetConnectionForTest("ctx", &cluster.Connection{Clientset: cs})
	svc := NewDrainService(&AppService{clusterMgr: mgr, emit: emit, config: cfg})
	testza.AssertNoError(t, svc.Startup(context.Background()))
	testza.AssertNoError(t, svc.StartDrain("ctx", "node1"))
	<-accepted
	time.Sleep(100 * time.Millisecond)
	cfg.Read(func(c *config.Config) { c.ReadOnly = true })
	select {
	case <-done:
		report, _ := svc.Report("ctx", "node1")
		testza.AssertEqual(t, []DrainPodLeft{{"default", "a", "Evicted, still terminating"}}, report.PodsLeft)
	case <-time.After(30 * time.Second):
		t.Fatal("the drain kept waiting on a read-only cluster")
	}
}

// The result reads the node's pods once: gone (kubectl saw it go, it is no
// longer on the node, or another pod has its name), terminating (its eviction
// was accepted, or it is marked for deletion), else not evicted; when the list
// fails, not known, except what the drain itself saw.
func TestDrainGuard_PodsLeftReadsTheNodesPodsOnce(t *testing.T) {
	pod := func(name string) corev1.Pod {
		return corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns", UID: types.UID("uid-" + name)}}
	}
	g := &drainGuard{done: []string{"ns/seen"}, accepted: map[string]bool{"ns/accepted": true}, refused: map[string]string{"ns/held": "budget"}}
	lists := 0
	listNode := func() ([]corev1.Pod, error) {
		lists++
		replaced, marked := pod("replaced"), pod("marked")
		replaced.UID = "uid-new"
		marked.DeletionTimestamp = new(metav1.Now())
		marked.Finalizers = []string{"example.com/f"}
		return []corev1.Pod{pod("seen"), replaced, pod("accepted"), marked, pod("held"), pod("untouched")}, nil
	}
	pods := []corev1.Pod{pod("seen"), pod("notfound"), pod("replaced"), pod("accepted"), pod("marked"), pod("held"), pod("untouched")}
	left, err := g.podsLeft(pods, listNode)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, lists, "one read for every pod")
	testza.AssertEqual(t, []DrainPodLeft{
		{"ns", "accepted", "Evicted, still terminating"},
		{"ns", "marked", "Evicted, still terminating; finalizers: example.com/f"},
		{"ns", "held", "Not evicted: budget"},
		{"ns", "untouched", "Not evicted: the drain ended first"},
	}, left)

	unread := "Not known: the node's pods could not be read"
	refused := func() ([]corev1.Pod, error) { return nil, errors.New("connection refused") }
	left, err = g.podsLeft(pods, refused)
	testza.AssertEqual(t, "connection refused", err.Error())
	testza.AssertEqual(t, []DrainPodLeft{
		{"ns", "notfound", unread},
		{"ns", "replaced", unread},
		{"ns", "accepted", "Evicted, still terminating"},
		{"ns", "marked", unread},
		{"ns", "held", "Not evicted: budget"},
		{"ns", "untouched", unread},
	}, left)

	got := g.result(DrainReadOnly, errors.New("read-only"), "The node stays cordoned.", pods, refused)
	testza.AssertEqual(t, "Read-only. Up to 6 of 7 pods are still on the node, which could not be read (connection refused). The node stays cordoned.", got.Message)
	testza.AssertEqual(t, DrainResult{Outcome: DrainReadOnly, Message: "Read-only. Nothing was evicted."}, g.result(DrainReadOnly, errors.New("read-only"), "", nil, listNode))
}
