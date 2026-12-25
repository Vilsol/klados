package cluster

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

func fakeConnWith(client *fake.Clientset) *Connection {
	return &Connection{Clientset: client}
}

// It is asked every ten seconds, and the nodes of a large cluster are megabytes.
func TestCheckHealth_ListsNoNodes(t *testing.T) {
	client := fake.NewSimpleClientset()
	CheckHealth(context.Background(), fakeConnWith(client))
	for _, a := range client.Actions() {
		testza.AssertNotEqual(t, "nodes", a.GetResource().Resource)
	}
}

func TestCheckHealth_ComponentStatuses404_Empty(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("list", "componentstatuses", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.NewNotFound(schema.GroupResource{Resource: "componentstatuses"}, "")
	})

	h := CheckHealth(context.Background(), fakeConnWith(client))

	testza.AssertLen(t, h.Components, 0)
}

func TestCheckHealth_EmptyComponentStatuses_Empty(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("list", "componentstatuses", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, &corev1.ComponentStatusList{
			TypeMeta: metav1.TypeMeta{Kind: "ComponentStatusList"},
			Items:    []corev1.ComponentStatus{},
		}, nil
	})

	h := CheckHealth(context.Background(), fakeConnWith(client))

	testza.AssertLen(t, h.Components, 0)
}

// A user who may not read the health endpoints learns nothing about them:
// they are not degraded.
func TestCheckHealth_ForbiddenEndpointsAreUnknown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	cs, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL})
	testza.AssertNoError(t, err)

	h := CheckHealth(context.Background(), &Connection{Clientset: cs})
	testza.AssertEqual(t, APIServerHealth{Livez: HealthUnknown, Readyz: HealthUnknown, Healthz: HealthUnknown}, h.APIServer)
}

// The API server looks for the scheduler and the controller manager on its own
// machine only. Many clusters have them elsewhere.
func TestCheckHealth_AComponentThatNobodyReachesIsUnknown(t *testing.T) {
	status := func(name string, healthy corev1.ConditionStatus, message string) corev1.ComponentStatus {
		return corev1.ComponentStatus{ObjectMeta: metav1.ObjectMeta{Name: name},
			Conditions: []corev1.ComponentCondition{{Type: corev1.ComponentHealthy, Status: healthy, Message: message}}}
	}
	refused := `Get "https://127.0.0.1:10259/healthz": dial tcp 127.0.0.1:10259: connect: connection refused`
	client := fake.NewSimpleClientset()
	client.PrependReactor("list", "componentstatuses", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, &corev1.ComponentStatusList{Items: []corev1.ComponentStatus{
			status("scheduler", corev1.ConditionFalse, refused),
			status("controller-manager", corev1.ConditionFalse, "HTTP probe failed with statuscode: 500"),
			status("etcd-0", corev1.ConditionTrue, "ok"),
		}}, nil
	})
	testza.AssertEqual(t, []ComponentHealth{
		{Name: "scheduler", Status: HealthUnknown, Message: refused},
		{Name: "controller-manager", Status: HealthDegraded, Message: "HTTP probe failed with statuscode: 500"},
		{Name: "etcd-0", Status: HealthOK},
	}, CheckHealth(context.Background(), fakeConnWith(client)).Components)
}
