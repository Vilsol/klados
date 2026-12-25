//go:build realapi && linux

package realapi_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"
	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/cluster/realapi"
	"github.com/Vilsol/klados/internal/resource"
)

// deploy/kubernetes/klados.yaml: the API server takes it as it is, a pod of it
// is as restricted as its namespace asks for, and its ServiceAccount may read
// all that klados has a page for but Secrets, and change nothing.
func TestManifest(t *testing.T) {
	a := connected(t, realapi.Admin)
	text, err := os.ReadFile("../../../deploy/kubernetes/klados.yaml")
	must(t, err)
	var deployment appsv1.Deployment
	docs := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(text), 4096)
	groups, err := a.kube.Discovery().ServerPreferredResources()
	must(t, err)
	for {
		obj := &unstructured.Unstructured{}
		if err := docs.Decode(&obj.Object); errors.Is(err, io.EOF) {
			break
		} else {
			must(t, err)
		}
		gv := obj.GroupVersionKind().GroupVersion()
		var into *metav1.APIResource
		for _, list := range groups {
			if i := slices.IndexFunc(list.APIResources, func(r metav1.APIResource) bool { return r.Kind == obj.GetKind() }); i >= 0 && list.GroupVersion == gv.String() {
				into = &list.APIResources[i]
			}
		}
		testza.AssertNotNil(t, into, obj.GetKind())
		_, err := a.dyn.Resource(gv.WithResource(into.Name)).Namespace(obj.GetNamespace()).Create(a.ctx, obj, metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict})
		must(t, err)
		if obj.GetKind() == "Deployment" {
			must(t, runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &deployment))
		}
	}
	t.Cleanup(func() {
		_ = a.kube.CoreV1().Namespaces().Delete(context.Background(), "klados", metav1.DeleteOptions{})
	})

	// No controller runs here that would make the pod of the Deployment.
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "klados", Labels: deployment.Spec.Template.Labels}, Spec: deployment.Spec.Template.Spec}
	_, err = a.kube.CoreV1().Pods("klados").Create(a.ctx, pod, metav1.CreateOptions{})
	must(t, err)
	if sc := pod.Spec.SecurityContext; sc == nil || sc.FSGroup == nil {
		t.Error("without an fsGroup the volume belongs to root")
	}

	// Nor one that fills the role `view` with this one's rules.
	view, err := a.kube.RbacV1().ClusterRoles().Get(a.ctx, "view", metav1.GetOptions{})
	must(t, err)
	rules, err := a.kube.RbacV1().ClusterRoles().Get(a.ctx, "system:aggregate-to-view", metav1.GetOptions{})
	must(t, err)
	view.Rules = rules.Rules
	_, err = a.kube.RbacV1().ClusterRoles().Update(a.ctx, view, metav1.UpdateOptions{})
	must(t, err)

	cfg := a.api.Config(realapi.Admin)
	cfg.Impersonate = rest.ImpersonationConfig{UserName: "system:serviceaccount:klados:klados", Groups: []string{"system:serviceaccounts", "system:serviceaccounts:klados", "system:authenticated"}}
	klados, err := kubernetes.NewForConfig(cfg)
	must(t, err)
	may := func(verb, group, resource, sub string) bool {
		review, err := klados.AuthorizationV1().SelfSubjectAccessReviews().Create(a.ctx, &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{
			ResourceAttributes: &authorizationv1.ResourceAttributes{Verb: verb, Group: group, Resource: resource, Subresource: sub, Namespace: "default"},
		}}, metav1.CreateOptions{})
		must(t, err)
		return review.Status.Allowed
	}
	served, err := discovery.GroupVersionResources(groups)
	must(t, err)
	for _, d := range resource.BuiltinDescriptors() {
		gvr, err := resource.ParseGVR(d.GVR())
		must(t, err)
		if _, ok := served[gvr]; !ok {
			continue
		}
		for _, verb := range []string{"get", "list", "watch"} {
			if got := may(verb, gvr.Group, gvr.Resource, ""); got != (gvr.Resource != "secrets") {
				t.Errorf("%s %s: allowed is %v", verb, d.GVR(), got)
			}
		}
		for _, verb := range []string{"create", "update", "patch", "delete"} {
			testza.AssertFalse(t, may(verb, gvr.Group, gvr.Resource, ""), verb, d.GVR())
		}
	}
	testza.AssertTrue(t, may("get", "", "pods", "log"))
	testza.AssertFalse(t, may("create", "", "pods", "exec"))
}
