package synthetic

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"net/http/httptest"
)

// An object that a client makes is one like the others: lists and watches have it
// under its own name, it can be changed, and it is gone once it is deleted.
func TestMadeObjects(t *testing.T) {
	c := New(Config{Count: map[string]int{GVRPods: 2}, Namespaces: 2})
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	client, err := dynamic.NewForConfig(&rest.Config{Host: srv.URL})
	testza.AssertNoError(t, err)
	ctx, gvr := context.Background(), schema.GroupVersionResource{Version: "v1", Resource: "pods"}
	events, err := client.Resource(gvr).Watch(ctx, metav1.ListOptions{LabelSelector: "made=yes"})
	testza.AssertNoError(t, err)
	defer events.Stop()
	next := func(typ watch.EventType) *unstructured.Unstructured {
		t.Helper()
		e := <-events.ResultChan()
		testza.AssertEqual(t, typ, e.Type)
		return e.Object.(*unstructured.Unstructured)
	}
	names := func(namespace string) (out []string) {
		list, err := client.Resource(gvr).Namespace(namespace).List(ctx, metav1.ListOptions{})
		testza.AssertNoError(t, err)
		for _, o := range list.Items {
			out = append(out, o.GetName())
		}
		return out
	}

	pod := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "helper", "labels": map[string]any{"made": "yes"}}, "spec": map[string]any{},
	}}
	inNS := client.Resource(gvr).Namespace("ns-001")
	created, err := inNS.Create(ctx, pod, metav1.CreateOptions{})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, created.GetUID(), next(watch.Added).GetUID())
	testza.AssertEqual(t, []string{"pod-0000001", "helper"}, names("ns-001"))
	testza.AssertEqual(t, []string{"pod-0000000"}, names("ns-000"))
	_, err = inNS.Create(ctx, pod, metav1.CreateOptions{})
	testza.AssertNotNil(t, err)

	_, err = inNS.Patch(ctx, "helper", types.MergePatchType, []byte(`{"status":{"phase":"Running"}}`), metav1.PatchOptions{})
	testza.AssertNoError(t, err)
	phase, _, _ := unstructured.NestedString(next(watch.Modified).Object, "status", "phase")
	testza.AssertEqual(t, "Running", phase)
	uid := created.GetUID()
	testza.AssertNoError(t, inNS.Delete(ctx, "helper", metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}}))
	next(watch.Deleted)
	testza.AssertEqual(t, []string{"pod-0000001"}, names("ns-001"))
	_, err = inNS.Get(ctx, "helper", metav1.GetOptions{})
	testza.AssertNotNil(t, err)
}

// An apply is refused for the fields that an object says others manage, and has
// them given up with force.
func TestApply_FieldsOfOthers(t *testing.T) {
	c := New(Config{Namespaces: 1})
	srv := httptest.NewServer(c.Handler())
	defer srv.Close()
	client, err := dynamic.NewForConfig(&rest.Config{Host: srv.URL})
	testza.AssertNoError(t, err)
	maps := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}).Namespace("ns-000")
	cm := func(size string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "x"}, "data": map[string]any{"size": size, "mine": size}}}
	}
	made := cm("5")
	made.SetAnnotations(map[string]string{ManagersAnnotation: `{"data.size":"hpa"}`})
	_, err = maps.Create(t.Context(), made, metav1.CreateOptions{})
	testza.AssertNoError(t, err)
	apply := func(size string, force bool) error {
		_, err := maps.Apply(t.Context(), "x", cm(size), metav1.ApplyOptions{FieldManager: "me", Force: force})
		return err
	}
	testza.AssertNoError(t, apply("5", false))
	err = apply("3", false)
	testza.AssertTrue(t, apierrors.HasStatusCause(err, metav1.CauseTypeFieldManagerConflict), "%v", err)
	testza.AssertNoError(t, apply("3", true))
	testza.AssertNoError(t, apply("4", false))
}
