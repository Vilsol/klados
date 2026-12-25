package services

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiresource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynfake "k8s.io/client-go/dynamic/fake"
	kfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	clienttesting "k8s.io/client-go/testing"
)

// objectBulk is a Bulk whose cluster has these objects, for both of its clients.
func objectBulk(objects ...runtime.Object) (*Bulk, *kfake.Clientset, *dynfake.FakeDynamicClient) {
	cs, dyn := kfake.NewClientset(objects...), dynfake.NewSimpleDynamicClient(scheme.Scheme, objects...)
	app := NewResourceServiceForTest(cs, nil, nil, nil).appService
	return NewBulk(context.Background(), app, func(string) (dynamic.Interface, error) { return dyn, nil }), cs, dyn
}

// doTo does op to the object "x" that had the UID, and gives what became of it.
func doTo(t *testing.T, b *Bulk, op BulkOp, uid string, req BulkRequest) BulkResult {
	t.Helper()
	req.Context, req.Targets = "ctx", []BulkTarget{{UID: uid, Namespace: "ns", Name: "x"}}
	results, err := b.Run(context.Background(), op, req)
	testza.AssertNoError(t, err)
	return results[0]
}

func patchesOf(actions []clienttesting.Action) (out []string) {
	for _, a := range actions {
		if p, ok := a.(clienttesting.PatchAction); ok {
			out = append(out, string(p.GetPatch()))
		}
	}
	return out
}

var x = metav1.ObjectMeta{Namespace: "ns", Name: "x", UID: "u1"}

func TestBulk_OneObjectIsPatchedByItsUID(t *testing.T) {
	for _, tc := range []struct {
		op      BulkOp
		gvr     string
		object  runtime.Object
		patched string
	}{
		{BulkPause, "apps.v1.deployments", &appsv1.Deployment{ObjectMeta: x}, `{"metadata":{"uid":"u1"},"spec":{"paused":true}}`},
		{BulkResume, "apps.v1.deployments", &appsv1.Deployment{ObjectMeta: x}, `{"metadata":{"uid":"u1"},"spec":{"paused":false}}`},
		{BulkSuspend, "batch.v1.cronjobs", &batchv1.CronJob{ObjectMeta: x}, `{"metadata":{"uid":"u1"},"spec":{"suspend":true}}`},
		{BulkUnsuspend, "batch.v1.cronjobs", &batchv1.CronJob{ObjectMeta: x}, `{"metadata":{"uid":"u1"},"spec":{"suspend":false}}`},
	} {
		b, _, dyn := objectBulk(tc.object)
		testza.AssertEqual(t, BulkOK, doTo(t, b, tc.op, "u1", BulkRequest{GVR: tc.gvr}).Status, tc.op)
		testza.AssertEqual(t, []string{tc.patched}, patchesOf(dyn.Actions()))
	}
	for op, want := range map[BulkOp]string{
		BulkCordon:   `{"metadata":{"uid":"u1"},"spec":{"unschedulable":true}}`,
		BulkUncordon: `{"metadata":{"uid":"u1"},"spec":{"unschedulable":false}}`,
	} {
		testza.AssertEqual(t, want, string(BulkRequest{}.patch(op, "u1")))
	}
}

func TestBulk_Expand(t *testing.T) {
	claim := func() *corev1.PersistentVolumeClaim {
		return &corev1.PersistentVolumeClaim{
			ObjectMeta: x,
			Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound, Capacity: corev1.ResourceList{corev1.ResourceStorage: apiresource.MustParse("10Gi")}},
		}
	}
	const gvr = "core.v1.persistentvolumeclaims"
	b, _, dyn := objectBulk(claim())
	testza.AssertEqual(t, "new size 5Gi must be larger than current size 10Gi", doTo(t, b, BulkExpand, "u1", BulkRequest{GVR: gvr, Size: "5Gi"}).Error)
	testza.AssertEqual(t, BulkReplaced, doTo(t, b, BulkExpand, "old", BulkRequest{GVR: gvr, Size: "20Gi"}).Status)
	testza.AssertLen(t, patchesOf(dyn.Actions()), 0)
	testza.AssertEqual(t, BulkOK, doTo(t, b, BulkExpand, "u1", BulkRequest{GVR: gvr, Size: "20Gi"}).Status)
	testza.AssertEqual(t, []string{`{"metadata":{"uid":"u1"},"spec":{"resources":{"requests":{"storage":"20Gi"}}}}`}, patchesOf(dyn.Actions()))
	_, err := b.Run(context.Background(), BulkExpand, BulkRequest{Context: "ctx", GVR: gvr})
	testza.AssertErrorIs(t, err, ErrBulkInvalid)
}

func TestBulk_Trigger(t *testing.T) {
	b, cs, _ := objectBulk(&batchv1.CronJob{ObjectMeta: x})
	jobs := func() int {
		list, err := cs.BatchV1().Jobs("ns").List(context.Background(), metav1.ListOptions{})
		testza.AssertNoError(t, err)
		return len(list.Items)
	}
	testza.AssertEqual(t, BulkReplaced, doTo(t, b, BulkTrigger, "old", BulkRequest{GVR: "batch.v1.cronjobs"}).Status)
	testza.AssertEqual(t, 0, jobs())
	testza.AssertEqual(t, BulkOK, doTo(t, b, BulkTrigger, "u1", BulkRequest{GVR: "batch.v1.cronjobs"}).Status)
	testza.AssertEqual(t, 1, jobs())
}

func TestBulk_RollbackIsOfTheObjectThatWasMeant(t *testing.T) {
	owned := []metav1.OwnerReference{{UID: "u1"}}
	revision := &appsv1.ControllerRevision{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "x-1", OwnerReferences: owned}, Revision: 1,
		Data: runtime.RawExtension{Raw: []byte(`{"spec":{"template":{"$patch":"replace"}}}`)},
	}
	replicaSet := &appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{
		Namespace: "ns", Name: "x-1", OwnerReferences: owned, Annotations: map[string]string{"deployment.kubernetes.io/revision": "1"},
	}}
	const byUID = `{"metadata":{"uid":"u1"},"spec":{"template":{"$patch":"replace"}}}`
	for _, tc := range []struct {
		gvr     string
		objects []runtime.Object
		patch   string
	}{
		{"apps.v1.deployments", []runtime.Object{&appsv1.Deployment{ObjectMeta: x}, replicaSet}, `{"op":"add","path":"/metadata/uid","value":"u1"}`},
		{"apps.v1.statefulsets", []runtime.Object{&appsv1.StatefulSet{ObjectMeta: x}, revision}, byUID},
		{"apps.v1.daemonsets", []runtime.Object{&appsv1.DaemonSet{ObjectMeta: x}, revision}, byUID},
	} {
		b, cs, _ := objectBulk(tc.objects...)
		testza.AssertEqual(t, BulkReplaced, doTo(t, b, BulkRollback, "old", BulkRequest{GVR: tc.gvr, Revision: 1}).Status, tc.gvr)
		testza.AssertLen(t, patchesOf(cs.Actions()), 0)
		testza.AssertEqual(t, "revision 7 not found", doTo(t, b, BulkRollback, "u1", BulkRequest{GVR: tc.gvr, Revision: 7}).Error)
		doTo(t, b, BulkRollback, "u1", BulkRequest{GVR: tc.gvr, Revision: 1})
		patches := patchesOf(cs.Actions())
		testza.AssertLen(t, patches, 1)
		testza.AssertContains(t, patches[0], tc.patch)
	}
}

// A custom kind says itself where its replicas are, so it is scaled through its
// subresource, which knows no UID: the version stands for it.
func TestBulk_ScaleOfACustomKind(t *testing.T) {
	version, conflicts := "7", 1
	dyn := dynfake.NewSimpleDynamicClient(runtime.NewScheme())
	dyn.PrependReactor("get", "widgets", func(a clienttesting.Action) (bool, runtime.Object, error) {
		testza.AssertEqual(t, "scale", a.GetSubresource())
		return true, &unstructured.Unstructured{Object: map[string]any{"apiVersion": "autoscaling/v1", "kind": "Scale", "metadata": map[string]any{"name": "x", "uid": "u1", "resourceVersion": version}}}, nil
	})
	dyn.PrependReactor("patch", "widgets", func(a clienttesting.Action) (bool, runtime.Object, error) {
		testza.AssertEqual(t, "scale", a.GetSubresource())
		if conflicts--; conflicts >= 0 {
			version = "8"
			return true, nil, apierrors.NewConflict(schema.GroupResource{}, "x", nil)
		}
		return true, &unstructured.Unstructured{Object: map[string]any{}}, nil
	})
	b := NewBulk(context.Background(), NewResourceServiceForTest(nil, nil, nil, nil).appService, func(string) (dynamic.Interface, error) { return dyn, nil })
	testza.AssertEqual(t, BulkReplaced, doTo(t, b, BulkScale, "old", BulkRequest{GVR: "example.com.v1.widgets", Replicas: new(int64(3))}).Status)
	testza.AssertLen(t, patchesOf(dyn.Actions()), 0)
	testza.AssertEqual(t, BulkOK, doTo(t, b, BulkScale, "u1", BulkRequest{GVR: "example.com.v1.widgets", Replicas: new(int64(3))}).Status)
	testza.AssertEqual(t, []string{`{"metadata":{"resourceVersion":"7"},"spec":{"replicas":3}}`, `{"metadata":{"resourceVersion":"8"},"spec":{"replicas":3}}`}, patchesOf(dyn.Actions()))
	// The group of one may begin as that of Deployments.
	testza.AssertEqual(t, BulkOK, doTo(t, b, BulkScale, "u1", BulkRequest{GVR: "apps.example.com.v1.widgets", Replicas: new(int64(3))}).Status)
}
