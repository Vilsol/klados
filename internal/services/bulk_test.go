package services_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/client-go/dynamic"
	dynfake "k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/services"
)

var (
	podsGVR        = schema.GroupVersionResource{Version: "v1", Resource: "pods"}
	deploymentsGVR = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
)

func bulkObj(apiVersion, kind, ns, name, uid string, labels map[string]string) *unstructured.Unstructured {
	o := &unstructured.Unstructured{Object: map[string]any{"apiVersion": apiVersion, "kind": kind}}
	o.SetNamespace(ns)
	o.SetName(name)
	o.SetUID(types.UID(uid))
	o.SetLabels(labels)
	return o
}

// apiServer is a fake dynamic client that enforces what the fake tracker does
// not: delete UID preconditions (409 Conflict) and the immutability of
// metadata.uid on patch (422 Invalid on metadata.uid). It records patches.
type apiServer struct {
	*dynfake.FakeDynamicClient
	mu      sync.Mutex
	patches map[string]string
}

func newAPIServer(objs ...runtime.Object) *apiServer {
	s := &apiServer{FakeDynamicClient: dynfake.NewSimpleDynamicClient(runtime.NewScheme(), objs...), patches: map[string]string{}}
	storedUID := func(gvr schema.GroupVersionResource, ns, name string) (string, bool) {
		obj, err := s.Tracker().Get(gvr, ns, name)
		if err != nil {
			return "", false
		}
		return string(obj.(*unstructured.Unstructured).GetUID()), true
	}
	s.PrependReactor("delete", "*", func(action clienttesting.Action) (bool, runtime.Object, error) {
		a := action.(clienttesting.DeleteActionImpl)
		uid, ok := storedUID(a.GetResource(), a.GetNamespace(), a.Name)
		if !ok || a.DeleteOptions.Preconditions == nil || a.DeleteOptions.Preconditions.UID == nil {
			return false, nil, nil
		}
		if want := string(*a.DeleteOptions.Preconditions.UID); want != uid {
			return true, nil, apierrors.NewConflict(a.GetResource().GroupResource(), a.Name,
				fmt.Errorf("Precondition failed: UID in precondition: %s, UID in object meta: %s", want, uid))
		}
		return false, nil, nil
	})
	s.PrependReactor("patch", "*", func(action clienttesting.Action) (bool, runtime.Object, error) {
		a := action.(clienttesting.PatchActionImpl)
		s.mu.Lock()
		s.patches[a.Name] = string(a.Patch)
		s.mu.Unlock()
		uid, ok := storedUID(a.GetResource(), a.GetNamespace(), a.Name)
		if !ok {
			return false, nil, nil
		}
		var p struct {
			Metadata struct {
				UID string `json:"uid"`
			} `json:"metadata"`
		}
		_ = json.Unmarshal(a.Patch, &p)
		if p.Metadata.UID != "" && p.Metadata.UID != uid {
			gr := a.GetResource().GroupResource()
			return true, nil, apierrors.NewInvalid(schema.GroupKind{Group: gr.Group, Kind: gr.Resource}, a.Name, field.ErrorList{
				field.Invalid(field.NewPath("metadata", "uid"), p.Metadata.UID, "field is immutable"),
			})
		}
		return false, nil, nil
	})
	return s
}

func (s *apiServer) patch(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.patches[name]
}

func (s *apiServer) exists(t *testing.T, gvr schema.GroupVersionResource, ns, name string) *unstructured.Unstructured {
	t.Helper()
	obj, err := s.Resource(gvr).Namespace(ns).Get(context.Background(), name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	testza.AssertNoError(t, err)
	return obj
}

func newBulk(dyn dynamic.Interface, readOnly bool) *services.Bulk {
	cfg := config.DefaultConfig()
	cfg.ReadOnly = readOnly
	return newBulkWith(dyn, cfg)
}

func newBulkWith(dyn dynamic.Interface, cfg *config.Config) *services.Bulk {
	ctx := slox.Into(context.Background(), slog.Default())
	return services.NewBulk(ctx, services.NewAppService(cfg, nil, ctx, nil, nil), func(string) (dynamic.Interface, error) { return dyn, nil })
}

func statuses(results []services.BulkResult) []string {
	out := make([]string, len(results))
	for i, r := range results {
		out[i] = r.Status
	}
	return out
}

// Three pods: p1 is unchanged, p2 was deleted and recreated under the same
// name (the client holds the old UID), p3 is gone.
func replacedPods() (*apiServer, []services.BulkTarget) {
	s := newAPIServer(
		bulkObj("v1", "Pod", "ns", "p1", "u1", map[string]string{"old": "x", "keep": "y"}),
		bulkObj("v1", "Pod", "ns", "p2", "u2-new", map[string]string{"old": "x"}),
	)
	return s, []services.BulkTarget{
		{UID: "u1", Namespace: "ns", Name: "p1"},
		{UID: "u2-old", Namespace: "ns", Name: "p2"},
		{UID: "u3", Namespace: "ns", Name: "p3"},
	}
}

func TestBulk_DeleteHonoursUIDs(t *testing.T) {
	s, targets := replacedPods()
	results, err := newBulk(s, false).Run(context.Background(), services.BulkDelete, services.BulkRequest{Context: "c", GVR: "core.v1.pods", Targets: targets, Force: true})
	testza.AssertNoError(t, err)

	testza.AssertEqual(t, []string{services.BulkOK, services.BulkReplaced, services.BulkGone}, statuses(results))
	testza.AssertEqual(t, "p2", results[1].Name)
	testza.AssertEqual(t, "u2-old", results[1].UID)
	testza.AssertNil(t, s.exists(t, podsGVR, "ns", "p1"))
	testza.AssertNotNil(t, s.exists(t, podsGVR, "ns", "p2"), "the replacement must survive")

	for _, a := range s.Actions() {
		d, ok := a.(clienttesting.DeleteActionImpl)
		if !ok {
			continue
		}
		testza.AssertEqual(t, metav1.DeletePropagationBackground, *d.DeleteOptions.PropagationPolicy)
		testza.AssertEqual(t, int64(0), *d.DeleteOptions.GracePeriodSeconds)
	}
}

func TestBulk_DeleteWithoutForceKeepsGracePeriod(t *testing.T) {
	s := newAPIServer(bulkObj("v1", "Pod", "ns", "p1", "u1", nil))
	_, err := newBulk(s, false).Run(context.Background(), services.BulkDelete, services.BulkRequest{Context: "c", GVR: "core.v1.pods", Targets: []services.BulkTarget{{UID: "u1", Namespace: "ns", Name: "p1"}}})
	testza.AssertNoError(t, err)
	d := s.Actions()[0].(clienttesting.DeleteActionImpl)
	testza.AssertNil(t, d.DeleteOptions.GracePeriodSeconds)
}

func TestBulk_LabelSetAndRemove(t *testing.T) {
	s, targets := replacedPods()
	results, err := newBulk(s, false).Run(context.Background(), services.BulkLabel, services.BulkRequest{
		Context: "c", GVR: "core.v1.pods", Targets: targets,
		Set: map[string]string{"team": "a"}, Remove: []string{"old"},
	})
	testza.AssertNoError(t, err)

	testza.AssertEqual(t, []string{services.BulkOK, services.BulkReplaced, services.BulkGone}, statuses(results))
	testza.AssertEqual(t, `{"metadata":{"labels":{"old":null,"team":"a"},"uid":"u1"}}`, s.patch("p1"))
	testza.AssertEqual(t, map[string]string{"keep": "y", "team": "a"}, s.exists(t, podsGVR, "ns", "p1").GetLabels())
	replaced := s.exists(t, podsGVR, "ns", "p2")
	testza.AssertEqual(t, map[string]string{"old": "x"}, replaced.GetLabels(), "the replacement is untouched")
	testza.AssertEqual(t, types.UID("u2-new"), replaced.GetUID())
}

func TestBulk_Annotate(t *testing.T) {
	s := newAPIServer(bulkObj("v1", "Pod", "ns", "p1", "u1", nil))
	results, err := newBulk(s, false).Run(context.Background(), services.BulkAnnotate, services.BulkRequest{
		Context: "c", GVR: "core.v1.pods", Targets: []services.BulkTarget{{UID: "u1", Namespace: "ns", Name: "p1"}},
		Set: map[string]string{"note": "hi"},
	})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{services.BulkOK}, statuses(results))
	testza.AssertEqual(t, `{"metadata":{"annotations":{"note":"hi"},"uid":"u1"}}`, s.patch("p1"))
	testza.AssertEqual(t, map[string]string{"note": "hi"}, s.exists(t, podsGVR, "ns", "p1").GetAnnotations())
}

func TestBulk_Scale(t *testing.T) {
	d1 := bulkObj("apps/v1", "Deployment", "ns", "d1", "u1", nil)
	_ = unstructured.SetNestedField(d1.Object, int64(1), "spec", "replicas")
	d2 := bulkObj("apps/v1", "Deployment", "ns", "d2", "u2-new", nil)
	_ = unstructured.SetNestedField(d2.Object, int64(1), "spec", "replicas")
	s := newAPIServer(d1, d2)

	results, err := newBulk(s, false).Run(context.Background(), services.BulkScale, services.BulkRequest{
		Context: "c", GVR: "apps.v1.deployments", Replicas: new(int64(3)),
		Targets: []services.BulkTarget{{UID: "u1", Namespace: "ns", Name: "d1"}, {UID: "u2-old", Namespace: "ns", Name: "d2"}},
	})
	testza.AssertNoError(t, err)

	testza.AssertEqual(t, []string{services.BulkOK, services.BulkReplaced}, statuses(results))
	testza.AssertEqual(t, `{"metadata":{"uid":"u1"},"spec":{"replicas":3}}`, s.patch("d1"))
	replicas, _, _ := unstructured.NestedInt64(s.exists(t, deploymentsGVR, "ns", "d1").Object, "spec", "replicas")
	testza.AssertEqual(t, int64(3), replicas)
	replicas, _, _ = unstructured.NestedInt64(s.exists(t, deploymentsGVR, "ns", "d2").Object, "spec", "replicas")
	testza.AssertEqual(t, int64(1), replicas)
}

func TestBulk_OtherErrorsAreReported(t *testing.T) {
	s := newAPIServer(bulkObj("v1", "Pod", "ns", "p1", "u1", nil))
	s.PrependReactor("delete", "*", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(podsGVR.GroupResource(), "p1", errors.New("no delete for you"))
	})
	results, err := newBulk(s, false).Run(context.Background(), services.BulkDelete, services.BulkRequest{Context: "c", GVR: "core.v1.pods", Targets: []services.BulkTarget{{UID: "u1", Namespace: "ns", Name: "p1"}}})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, services.BulkError, results[0].Status)
	testza.AssertContains(t, results[0].Error, "no delete for you")
}

func TestBulk_ManyTargetsKeepOrder(t *testing.T) {
	var objs []runtime.Object
	var targets []services.BulkTarget
	for i := range 100 {
		name := fmt.Sprintf("p%03d", i)
		uid := fmt.Sprintf("u%03d", i)
		if i%2 == 0 {
			objs = append(objs, bulkObj("v1", "Pod", "ns", name, uid, nil))
		}
		targets = append(targets, services.BulkTarget{UID: uid, Namespace: "ns", Name: name})
	}
	results, err := newBulk(newAPIServer(objs...), false).Run(context.Background(), services.BulkDelete, services.BulkRequest{Context: "c", GVR: "core.v1.pods", Targets: targets})
	testza.AssertNoError(t, err)
	for i, r := range results {
		testza.AssertEqual(t, targets[i].Name, r.Name)
		want := services.BulkGone
		if i%2 == 0 {
			want = services.BulkOK
		}
		testza.AssertEqual(t, want, r.Status, r.Name)
	}
}

func TestBulk_CancelledContextAttemptsNothing(t *testing.T) {
	s := newAPIServer(bulkObj("v1", "Pod", "ns", "p1", "u1", nil))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results, err := newBulk(s, false).Run(ctx, services.BulkDelete, services.BulkRequest{Context: "c", GVR: "core.v1.pods", Targets: []services.BulkTarget{{UID: "u1", Namespace: "ns", Name: "p1"}}})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, services.BulkError, results[0].Status)
	testza.AssertContains(t, results[0].Error, "context canceled")
}

func TestBulk_ReadOnlyRefused(t *testing.T) {
	s, targets := replacedPods()
	_, err := newBulk(s, true).Run(context.Background(), services.BulkDelete, services.BulkRequest{Context: "c", GVR: "core.v1.pods", Targets: targets})
	testza.AssertTrue(t, errors.Is(err, services.ErrReadOnly))
	testza.AssertLen(t, s.Actions(), 0)
	testza.AssertNotNil(t, s.exists(t, podsGVR, "ns", "p1"))
}

// Read-only turned on while a bulk action runs stops it before its next
// item: what ran is reported done, every other target refused with the
// cluster named, and nothing more reaches the API.
func TestBulk_ReadOnlyTurnedOnMidRunStopsBeforeTheNextItem(t *testing.T) {
	var objs []runtime.Object
	var targets []services.BulkTarget
	for i := range 40 {
		name := fmt.Sprintf("p%d", i)
		objs = append(objs, bulkObj("v1", "Pod", "ns", name, "u"+name, nil))
		targets = append(targets, services.BulkTarget{UID: "u" + name, Namespace: "ns", Name: name})
	}
	s := newAPIServer(objs...)
	cfg := config.DefaultConfig()
	var deletes atomic.Int32
	s.PrependReactor("delete", "*", func(clienttesting.Action) (bool, runtime.Object, error) {
		deletes.Add(1)
		cfg.Read(func(c *config.Config) { c.ReadOnly = true })
		return false, nil, nil
	})
	results, err := newBulkWith(s, cfg).Run(context.Background(), services.BulkDelete, services.BulkRequest{Context: "c", GVR: "core.v1.pods", Targets: targets})
	testza.AssertNoError(t, err)
	done := 0
	for _, r := range results {
		switch r.Status {
		case services.BulkOK:
			done++
		case services.BulkError:
			testza.AssertEqual(t, `deleting refused: cluster "c" is read-only`, r.Error)
		default:
			t.Fatalf("unexpected status %q", r.Status)
		}
	}
	testza.AssertTrue(t, done >= 1 && done <= 8, done)
	testza.AssertEqual(t, int32(done), deletes.Load(), "only the items reported done reached the API")
}

func TestBulk_InvalidRequests(t *testing.T) {
	ok := []services.BulkTarget{{UID: "u1", Namespace: "ns", Name: "p1"}}
	for name, tc := range map[string]struct {
		op  services.BulkOp
		req services.BulkRequest
	}{
		"no uid":           {services.BulkDelete, services.BulkRequest{Context: "c", GVR: "core.v1.pods", Targets: []services.BulkTarget{{Namespace: "ns", Name: "p1"}}}},
		"no name":          {services.BulkDelete, services.BulkRequest{Context: "c", GVR: "core.v1.pods", Targets: []services.BulkTarget{{UID: "u1", Namespace: "ns"}}}},
		"no gvr":           {services.BulkDelete, services.BulkRequest{Context: "c", Targets: ok}},
		"bad gvr":          {services.BulkDelete, services.BulkRequest{Context: "c", GVR: "pods", Targets: ok}},
		"unknown op":       {"evict", services.BulkRequest{Context: "c", GVR: "core.v1.pods", Targets: ok}},
		"empty label":      {services.BulkLabel, services.BulkRequest{Context: "c", GVR: "core.v1.pods", Targets: ok}},
		"propagation":      {services.BulkDelete, services.BulkRequest{Context: "c", GVR: "core.v1.pods", Targets: ok, Propagation: "Everything"}},
		"scale no count":   {services.BulkScale, services.BulkRequest{Context: "c", GVR: "apps.v1.deployments", Targets: ok}},
		"scale below zero": {services.BulkScale, services.BulkRequest{Context: "c", GVR: "apps.v1.deployments", Targets: ok, Replicas: new(int64(-1))}},
	} {
		s := newAPIServer()
		_, err := newBulk(s, false).Run(context.Background(), tc.op, tc.req)
		testza.AssertTrue(t, errors.Is(err, services.ErrBulkInvalid), name)
		testza.AssertLen(t, s.Actions(), 0, name)
	}
}

func TestBulk_DeletePropagation(t *testing.T) {
	for asked, sent := range map[metav1.DeletionPropagation]metav1.DeletionPropagation{
		"":                                 metav1.DeletePropagationBackground,
		metav1.DeletePropagationOrphan:     metav1.DeletePropagationOrphan,
		metav1.DeletePropagationForeground: metav1.DeletePropagationForeground,
	} {
		s, targets := replacedPods()
		_, err := newBulk(s, false).Run(context.Background(), services.BulkDelete, services.BulkRequest{Context: "c", GVR: "core.v1.pods", Targets: targets[:1], Propagation: asked})
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, sent, *s.Actions()[0].(clienttesting.DeleteActionImpl).DeleteOptions.PropagationPolicy)
	}
}

func TestBulk_RestartIsARolloutRestartOfThatObject(t *testing.T) {
	s := newAPIServer(bulkObj("apps/v1", "Deployment", "ns", "d1", "u1", nil), bulkObj("apps/v1", "Deployment", "ns", "d2", "new", nil))
	results, err := newBulk(s, false).Run(context.Background(), services.BulkRestart, services.BulkRequest{Context: "c", GVR: "apps.v1.deployments", Targets: []services.BulkTarget{
		{UID: "u1", Namespace: "ns", Name: "d1"}, {UID: "old", Namespace: "ns", Name: "d2"},
	}})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{services.BulkOK, services.BulkReplaced}, statuses(results))
	testza.AssertContains(t, s.patch("d1"), `"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":"`)
}

// The caller leaves while one is being deleted: that one is reported as it
// ended, and no other is begun.
func TestBulk_StoppedMidRunTellsWhatBecameOfEach(t *testing.T) {
	s := newAPIServer()
	ctx, stop := context.WithCancel(context.Background())
	var deletes atomic.Int32
	s.PrependReactor("delete", "*", func(clienttesting.Action) (bool, runtime.Object, error) {
		deletes.Add(1)
		stop()
		return true, nil, nil
	})
	targets := make([]services.BulkTarget, 100)
	for i := range targets {
		targets[i] = services.BulkTarget{UID: fmt.Sprintf("u%d", i), Namespace: "ns", Name: fmt.Sprintf("p%d", i)}
	}
	var told atomic.Int32
	results, err := newBulk(s, false).Run(ctx, services.BulkDelete, services.BulkRequest{
		Context: "c", GVR: "core.v1.pods", Targets: targets, Each: func(services.BulkResult) { told.Add(1) },
	})
	testza.AssertNoError(t, err)
	done := 0
	for _, r := range results {
		if r.Status == services.BulkOK {
			done++
		} else {
			testza.AssertTrue(t, errors.Is(r.Err, context.Canceled), r)
		}
	}
	testza.AssertTrue(t, done >= 1 && done <= 16, done)
	testza.AssertEqual(t, int32(done), deletes.Load())
	testza.AssertEqual(t, int32(done), told.Load(), "each that was begun is told of as it ends")
}
