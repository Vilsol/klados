package services

import (
	"context"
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
	var events []map[string]string
	emit := func(name string, data any) {
		if name != "drain:ctx:node1" {
			return
		}
		ev := data.(map[string]string)
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		if ev["type"] == "complete" || ev["type"] == "cancelled" {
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
	for _, ev := range events {
		testza.AssertNotEqual(t, "error", ev["type"], ev["message"])
	}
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
	var events []map[string]string
	emit := func(name string, data any) {
		if name != "drain:ctx:node1" {
			return
		}
		ev := data.(map[string]string)
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		if ev["type"] == "complete" || ev["type"] == "cancelled" {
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
	var report string
	for _, ev := range events {
		if ev["type"] == "error" {
			report = ev["message"]
		}
	}
	testza.AssertContains(t, report, `draining refused: cluster "ctx" is read-only`)
	// a may or may not have been evicted before b's refusal turned
	// read-only on: the evictions start concurrently.
	notEvicted := report[strings.Index(report, "Not evicted: "):]
	testza.AssertContains(t, notEvicted, "default/b")
	testza.AssertEqual(t, "complete", events[len(events)-1]["type"])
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
	accepted := 0
	cs.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		create := action.(k8stesting.CreateAction)
		if create.GetSubresource() != "eviction" {
			return false, nil, nil
		}
		eviction := create.GetObject().(*policyv1.Eviction)
		if eviction.Name == "b" {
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
		if accepted++; accepted == 3 {
			cfg.Read(func(c *config.Config) { c.ReadOnly = true })
		}
		mu.Unlock()
		return true, nil, err
	})

	done := make(chan struct{})
	var report string
	emit := func(name string, data any) {
		ev, _ := data.(map[string]string)
		if name != "drain:ctx:node1" || ev == nil {
			return
		}
		mu.Lock()
		if ev["type"] == "error" {
			report = ev["message"]
		}
		mu.Unlock()
		if ev["type"] == "complete" || ev["type"] == "cancelled" {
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
	testza.AssertContains(t, report, "Evicted and gone: default/c.")
	testza.AssertContains(t, report, "Eviction accepted, still terminating: default/a, default/t.")
	testza.AssertContains(t, report, "Not evicted: default/b.")
	testza.AssertContains(t, report, "sent to every pod at once")
}
