package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/sasha-s/go-deadlock"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	fakediscovery "k8s.io/client-go/discovery/fake"
	kfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
)

// The mutexes' deadlock detector pools its timers, and synctest forbids one
// made in its bubble outside of it.
func init() { deadlock.Opts.TimerPool = deadlock.TimerPoolDisabled }

// drainBench drains node1 of a fake cluster. Its tests run on synctest's
// clock, so the pauses they measure are exact and cost no time.
type drainBench struct {
	svc  *DrainService
	conn *cluster.Connection
	cs   *kfake.Clientset

	mu sync.Mutex
	// evictions is when each pod's eviction was asked for.
	evictions map[string][]time.Time
	ended     []DrainEnded
}

func benchPod(name string) *corev1.Pod {
	controller := true
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", UID: types.UID("uid-" + name), OwnerReferences: []metav1.OwnerReference{
			{APIVersion: "apps/v1", Kind: "ReplicaSet", Name: "rs", Controller: &controller},
		}},
		Spec: corev1.PodSpec{NodeName: "node1"},
	}
}

// newDrainBench has evict answer the nth eviction of a pod (from 1).
func newDrainBench(evict func(b *drainBench, e *policyv1.Eviction, n int) error, objs ...runtime.Object) *drainBench {
	b := &drainBench{evictions: map[string][]time.Time{}}
	b.cs = kfake.NewSimpleClientset(append(objs, &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node1"}})...)
	b.cs.Discovery().(*fakediscovery.FakeDiscovery).Resources = []*metav1.APIResourceList{
		{GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: "pods/eviction", Kind: "Eviction", Group: "policy", Version: "v1"}}},
	}
	b.cs.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		e := action.(k8stesting.CreateAction).GetObject().(*policyv1.Eviction)
		b.mu.Lock()
		b.evictions[e.Name] = append(b.evictions[e.Name], time.Now())
		n := len(b.evictions[e.Name])
		b.mu.Unlock()
		return true, nil, evict(b, e, n)
	})
	cfg := config.DefaultConfig()
	mgr := cluster.NewManager(func(string, any) {}, cfg, context.Background())
	b.conn = cluster.NewTestConnection(nil, nil)
	b.conn.Clientset = b.cs
	mgr.SetConnectionForTest("ctx", b.conn)
	b.svc = NewDrainService(&AppService{clusterMgr: mgr, config: cfg, emit: func(name string, data any) {
		if name == "drain:ended" {
			b.mu.Lock()
			b.ended = append(b.ended, data.(DrainEnded))
			b.mu.Unlock()
		}
	}})
	_ = b.svc.Startup(context.Background())
	return b
}

func (b *drainBench) remove(name string) error {
	return b.cs.Tracker().Delete(corev1.SchemeGroupVersion.WithResource("pods"), "default", name)
}

func leaves(b *drainBench, e *policyv1.Eviction, _ int) error { return b.remove(e.Name) }

// budget is how the API server refuses an eviction a disruption budget
// forbids.
func budget() error {
	err := apierrors.NewTooManyRequests("Cannot evict pod as it would violate the pod's disruption budget.", 0)
	err.ErrStatus.Details.Causes = []metav1.StatusCause{{Type: "DisruptionBudget", Message: "The disruption budget web needs 1 healthy pods and has 1 currently"}}
	return err
}

// run drains node1 and waits for the end.
func (b *drainBench) run(t *testing.T) DrainReport {
	t.Helper()
	testza.AssertNoError(t, b.svc.StartDrain("ctx", "node1"))
	for late := time.Now().Add(time.Hour); b.svc.IsActive("ctx", "node1"); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(late) {
			t.Fatal("the drain has not ended in an hour")
		}
	}
	return b.report(t)
}

func (b *drainBench) report(t *testing.T) DrainReport {
	t.Helper()
	synctest.Wait()
	r, ok := b.svc.Report("ctx", "node1")
	testza.AssertTrue(t, ok, "the drain is not known")
	return r
}

// An eviction that a disruption budget refuses is tried again every 5 s, not
// at once, and the log says once what it waits for.
func TestDrain_RefusedEvictionIsRetriedAsKubectlDoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newDrainBench(func(b *drainBench, e *policyv1.Eviction, n int) error {
			if e.Name == "b" && n < 4 {
				return budget()
			}
			return b.remove(e.Name)
		}, benchPod("a"), benchPod("b"))
		r := b.run(t)

		testza.AssertEqual(t, DrainSucceeded, r.Outcome, "%+v", r)
		testza.AssertEqual(t, "Every pod to evict left the node (2). The node stays cordoned.", r.Message)
		testza.AssertLen(t, b.evictions["b"], 4)
		for i, at := range b.evictions["b"][1:] {
			testza.AssertEqual(t, 5*time.Second, at.Sub(b.evictions["b"][i]))
		}
		testza.AssertContains(t, r.Log, "default/b is evicted now.")
		waits := slices.DeleteFunc(r.Log, func(l string) bool { return !strings.Contains(l, "budget") })
		testza.AssertEqual(t, []string{"default/b is not evicted yet, trying again every 5s: Cannot evict pod as it would violate the pod's disruption budget. The disruption budget web needs 1 healthy pods and has 1 currently"}, waits)
	})
}

// A drain that gives up says failed, which pods are left and why, and tells
// every window once it is over.
func TestDrain_FailureIsAFailure(t *testing.T) {
	for name, c := range map[string]struct {
		pods    []runtime.Object
		evict   func(b *drainBench, e *policyv1.Eviction, n int) error
		after   time.Duration
		message string
		left    []DrainPodLeft
	}{
		"budget never allows": {
			pods: []runtime.Object{benchPod("a"), benchPod("b")},
			evict: func(b *drainBench, e *policyv1.Eviction, n int) error {
				if e.Name == "b" {
					return budget()
				}
				return b.remove(e.Name)
			},
			after:   5 * time.Minute,
			message: "The pods did not leave within 5m0s. 1 of 2 pods are still on the node. The node stays cordoned.",
			left:    []DrainPodLeft{{"default", "b", "Not evicted: Cannot evict pod as it would violate the pod's disruption budget. The disruption budget web needs 1 healthy pods and has 1 currently"}},
		},
		"never goes away": {
			pods: []runtime.Object{benchPod("a")},
			evict: func(b *drainBench, e *policyv1.Eviction, n int) error {
				p := benchPod("a")
				p.DeletionTimestamp, p.Finalizers = new(metav1.Now()), []string{"example.com/hold"}
				return b.cs.Tracker().Update(corev1.SchemeGroupVersion.WithResource("pods"), p, "default")
			},
			after:   5 * time.Minute,
			message: "The pods did not leave within 5m0s. 1 of 1 pods are still on the node. The node stays cordoned.",
			left:    []DrainPodLeft{{"default", "a", "Evicted, still terminating; finalizers: example.com/hold"}},
		},
		"not permitted": {
			pods: []runtime.Object{benchPod("a"), benchPod("b")},
			evict: func(b *drainBench, e *policyv1.Eviction, n int) error {
				if e.Name == "b" {
					return apierrors.NewForbidden(corev1.Resource("pods"), "b", errors.New("no"))
				}
				return b.remove(e.Name)
			},
			message: "1 of 2 pods are still on the node. The node stays cordoned.",
			left:    []DrainPodLeft{{"default", "b", `Not evicted: pods "b" is forbidden: no`}},
		},
		"unmanaged pod": {
			pods: []runtime.Object{benchPod("a"), func() *corev1.Pod {
				p := benchPod("bare")
				p.OwnerReferences = nil
				return p
			}()},
			evict:   leaves,
			message: "Cannot delete Pods that declare no controller: default/bare. Nothing was evicted. The node stays cordoned.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := newDrainBench(c.evict, c.pods...)
				start := time.Now()
				r := b.run(t)
				testza.AssertEqual(t, DrainFailed, r.Outcome, "%+v", r)
				testza.AssertEqual(t, c.message, r.Message)
				testza.AssertEqual(t, c.left, r.PodsLeft)
				testza.AssertTrue(t, time.Since(start) >= c.after)
				testza.AssertEqual(t, []DrainEnded{{Context: "ctx", Node: "node1", Outcome: DrainFailed, Message: c.message}}, b.ended)
			})
		})
	}
}

// Cancelling and disconnecting end a drain at once, also while it waits to
// repeat an eviction, and are no failure and no success.
func TestDrain_EndsAtOnce(t *testing.T) {
	for want, stop := range map[DrainOutcome]func(b *drainBench){
		DrainCancelled:    func(b *drainBench) { _ = b.svc.CancelDrain("ctx", "node1") },
		DrainDisconnected: func(b *drainBench) { b.conn.CloseForTest() },
	} {
		t.Run(string(want), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := newDrainBench(func(*drainBench, *policyv1.Eviction, int) error { return budget() }, benchPod("a"))
				testza.AssertNoError(t, b.svc.StartDrain("ctx", "node1"))
				time.Sleep(time.Second)
				synctest.Wait()
				at := time.Now()
				stop(b)
				r := b.report(t)
				testza.AssertEqual(t, time.Duration(0), time.Since(at))
				testza.AssertFalse(t, r.Active)
				testza.AssertEqual(t, want, r.Outcome, "%+v", r)
				testza.AssertLen(t, r.PodsLeft, 1)
				testza.AssertLen(t, b.evictions["a"], 1)
				testza.AssertNotNil(t, b.svc.CancelDrain("ctx", "node1"))
			})
		})
	}
}

// An eviction names the pod it means: one of the same name that took its
// place (a StatefulSet's, on another node) is not evicted, and the drain's
// own pod counts as gone.
func TestDrain_DoesNotEvictAReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newDrainBench(func(b *drainBench, e *policyv1.Eviction, n int) error {
			testza.AssertEqual(t, types.UID("uid-a"), *e.DeleteOptions.Preconditions.UID)
			if n > 1 {
				return apierrors.NewConflict(corev1.Resource("pods"), "a", errors.New("the UID in the precondition does not match"))
			}
			p := benchPod("a")
			p.UID, p.Spec.NodeName = "uid-new", "node2"
			if err := b.cs.Tracker().Update(corev1.SchemeGroupVersion.WithResource("pods"), p, "default"); err != nil {
				return err
			}
			return budget()
		}, benchPod("a"))
		testza.AssertEqual(t, DrainSucceeded, b.run(t).Outcome)
		testza.AssertLen(t, b.evictions["a"], 2)
	})
}

// What is kept of drains is bounded, and a node's next drain starts anew.
func TestDrain_ReportsAreBounded(t *testing.T) {
	svc := NewDrainService(&AppService{})
	sess := &DrainSession{contextName: "ctx", nodeName: "n0", cancel: func(error) {}}
	svc.sessions[sessionKey("ctx", "n0")] = sess
	line := strings.Repeat("x", 1<<10)
	for i := range 300 {
		svc.log(sess, fmt.Sprintf("%03d%s", i, line))
	}
	r, _ := svc.Report("ctx", "n0")
	testza.AssertTrue(t, r.Active)
	testza.AssertEqual(t, 300, r.Dropped+len(r.Log))
	testza.AssertTrue(t, len(strings.Join(r.Log, "")) <= maxDrainLog)
	testza.AssertEqual(t, "299"+line, r.Log[len(r.Log)-1])

	svc.end(sess, DrainResult{Outcome: DrainFailed})
	for i := range maxEndedDrains {
		node := fmt.Sprintf("n%d", i+1)
		next := &DrainSession{contextName: "ctx", nodeName: node, cancel: func(error) {}}
		svc.sessions[sessionKey("ctx", node)] = next
		svc.end(next, DrainResult{Outcome: DrainSucceeded})
	}
	_, known := svc.Report("ctx", "n0")
	testza.AssertFalse(t, known, "the oldest ended drain is forgotten")
	testza.AssertLen(t, svc.sessions, maxEndedDrains)

	synctest.Test(t, func(t *testing.T) {
		b := newDrainBench(leaves, benchPod("a"))
		testza.AssertEqual(t, []string{"evicting pod default/a"}, b.run(t).Log)
		testza.AssertLen(t, b.run(t).Log, 0)
		testza.AssertLen(t, b.svc.ended, 1)
	})
}

// Connections that are refused, which a call finds out before the connection
// is known to be down, do not end a drain either.
func TestDrain_GoesOnAfterRefusedConnections(t *testing.T) {
	api := &drainAPI{evictions: map[string]int{}}
	outage := clustertest.Serve(t, api)
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": outage.URL()}))
	cfg := config.DefaultConfig()
	// With the monitor's own timing: a quick one knows of the outage first.
	mgr := cluster.NewManager(func(string, any) {}, cfg, context.Background())
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	id := string(mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, mgr.Connect(context.Background(), id))
	t.Cleanup(func() { _ = mgr.DisconnectAll() })
	svc := NewDrainService(&AppService{clusterMgr: mgr, config: cfg})
	testza.AssertNoError(t, svc.Startup(context.Background()))
	testza.AssertNoError(t, svc.StartDrain(id, "node1"))
	drainEventually(t, "both evictions and a poll", func() bool {
		return api.read(func() bool { return len(api.evictions) == 2 && api.polls > 2 })
	})
	log := func() string {
		r, _ := svc.Report(id, "node1")
		return strings.Join(append(r.Log, r.Message), "\n")
	}
	outage.Refuse()
	drainEventually(t, "the log to tell of the outage", func() bool { return strings.Contains(log(), "Waiting.") || !svc.IsActive(id, "node1") })
	testza.AssertTrue(t, svc.IsActive(id, "node1"), log())
	api.read(func() bool { api.gone = true; return true })
	outage.Restore()
	drainEventually(t, "the drain to end", func() bool { return !svc.IsActive(id, "node1") })
	r, _ := svc.Report(id, "node1")
	testza.AssertEqual(t, DrainSucceeded, r.Outcome, log())
	testza.AssertEqual(t, map[string]int{"a": 1, "b": 1}, api.evictions)
}

// While a drain runs it says of each pod that stays why, and no longer once it goes.
func TestDrain_SaysWhyAPodStaysWhileItRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newDrainBench(func(b *drainBench, e *policyv1.Eviction, n int) error {
			switch {
			case e.Name == "b" && n < 4, e.Name == "gone" && n < 3:
				return budget()
			case e.Name == "gone":
				_ = b.remove(e.Name)
				return apierrors.NewNotFound(corev1.Resource("pods"), e.Name)
			case e.Name == "no":
				return apierrors.NewForbidden(corev1.Resource("pods"), "no", errors.New("no"))
			}
			return b.remove(e.Name)
		}, benchPod("a"), benchPod("b"), benchPod("gone"), benchPod("no"))
		told := map[string]bool{}
		b.svc.OnReport(func(ctx, node string) {
			r, _ := b.svc.Report(ctx, node)
			if !r.Active {
				return
			}
			var names []string
			for _, p := range r.PodsLeft {
				names = append(names, p.Name)
			}
			b.mu.Lock() // the pods report at the same time
			defer b.mu.Unlock()
			told[strings.Join(names, " ")] = true
		})
		testza.AssertNoError(t, b.svc.StartDrain("ctx", "node1"))
		time.Sleep(time.Second)
		r := b.report(t)
		testza.AssertTrue(t, r.Active)
		const why = "Not evicted: Cannot evict pod as it would violate the pod's disruption budget. The disruption budget web needs 1 healthy pods and has 1 currently"
		testza.AssertEqual(t, []DrainPodLeft{{"default", "b", why}, {"default", "gone", why}, {"default", "no", `Not evicted: pods "no" is forbidden: no`}}, r.PodsLeft)
		time.Sleep(10 * time.Second)
		testza.AssertEqual(t, 2, len(b.report(t).PodsLeft))
		time.Sleep(5 * time.Second)
		synctest.Wait()
		b.mu.Lock()
		for _, at := range []string{"b gone no", "b no", "no"} {
			testza.AssertTrue(t, told[at], "every window hears it: %s of %v", at, told)
		}
		b.mu.Unlock()
		for b.svc.IsActive("ctx", "node1") {
			time.Sleep(time.Second)
		}
		testza.AssertEqual(t, []DrainPodLeft{{"default", "no", `Not evicted: pods "no" is forbidden: no`}}, b.report(t).PodsLeft)
	})
}
