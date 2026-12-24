package services_test

import (
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	fakediscovery "k8s.io/client-go/discovery/fake"
	dynfake "k8s.io/client-go/dynamic/fake"
	kfake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	k8stesting "k8s.io/client-go/testing"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/services"
)

var fakeDiscoveryResources = []*metav1.APIResourceList{
	{
		GroupVersion: "v1",
		APIResources: []metav1.APIResource{
			{Name: "configmaps", Kind: "ConfigMap", Namespaced: true},
			{Name: "namespaces", Kind: "Namespace"},
			{Name: "namespaces/status", Kind: "Namespace"},
		},
	},
	// Not the preferred version of its group.
	{GroupVersion: "autoscaling/v1", APIResources: []metav1.APIResource{{Name: "horizontalpodautoscalers", Kind: "HorizontalPodAutoscaler", Namespaced: true}}},
}

func newApplyManifestService() *services.ResourceService {
	cs := kfake.NewSimpleClientset()
	fd := cs.Discovery().(*fakediscovery.FakeDiscovery)
	fd.Resources = fakeDiscoveryResources

	dynCS := dynfake.NewSimpleDynamicClient(scheme.Scheme)
	reg, _ := resource.NewRegistry()
	enricherReg := resource.NewEnricherRegistry()
	provider := &testConnProvider{conn: &cluster.Connection{
		Clientset: cs,
		Dynamic:   dynCS,
		Discovery: cs.Discovery(),
	}}
	eng := resource.NewResourceEngine(provider, enricherReg)
	return services.NewResourceServiceForApplyTest(cs, dynCS, cs.Discovery(), eng, reg, enricherReg)
}

const cmYAML = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test-cm
  namespace: default`

const cm2YAML = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test-cm-2
  namespace: default`

func TestApplyManifest_SingleDocument(t *testing.T) {
	svc := newApplyManifestService()
	results, err := svc.ApplyManifest("ctx", cmYAML)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, results.Objects, 1)
}

func TestApplyManifest_MultiDocument(t *testing.T) {
	svc := newApplyManifestService()
	yaml := cmYAML + "\n---\n" + cm2YAML
	results, err := svc.ApplyManifest("ctx", yaml)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, results.Objects, 2)
}

func TestApplyManifest_LeadingSeparator(t *testing.T) {
	svc := newApplyManifestService()
	yaml := "---\n" + cmYAML
	results, err := svc.ApplyManifest("ctx", yaml)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, results.Objects, 1)
}

func TestApplyManifest_TrailingSeparator(t *testing.T) {
	svc := newApplyManifestService()
	yaml := cmYAML + "\n---"
	results, err := svc.ApplyManifest("ctx", yaml)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, results.Objects, 1)
}

func TestApplyManifest_EmptyDocsBetweenSeparators(t *testing.T) {
	svc := newApplyManifestService()
	yaml := cmYAML + "\n---\n---\n" + cm2YAML
	results, err := svc.ApplyManifest("ctx", yaml)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, results.Objects, 2)
}

func TestApplyManifest_CommentOnlyDocSkipped(t *testing.T) {
	svc := newApplyManifestService()
	yaml := cmYAML + "\n---\n# just a comment\n---\n" + cm2YAML
	results, err := svc.ApplyManifest("ctx", yaml)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, results.Objects, 2)
}

func TestApplyManifest_UnknownKind_ErrorInResult(t *testing.T) {
	svc := newApplyManifestService()
	yaml := `apiVersion: v1
kind: UnknownThing
metadata:
  name: x`
	results, err := svc.ApplyManifest("ctx", yaml)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, results.Objects, 1)
	testza.AssertNotEqual(t, "", results.Objects[0].Error)
}

func TestApplyManifest_PartialFailureDoesNotAbort(t *testing.T) {
	svc := newApplyManifestService()
	// First doc: unknown kind (will fail), second doc: valid ConfigMap
	yaml := `apiVersion: v1
kind: UnknownThing
metadata:
  name: x
---
` + cmYAML
	results, err := svc.ApplyManifest("ctx", yaml)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, results.Objects, 2)
	testza.AssertNotEqual(t, "", results.Objects[0].Error) // first failed
	// second was still attempted (may have error from fake client but was processed)
}

func applyWithTimeout(t *testing.T, svc *services.ResourceService, yaml string) []services.ApplyResult {
	t.Helper()
	done := make(chan []services.ApplyResult, 1)
	go func() {
		results, _ := svc.ApplyManifest("ctx", yaml)
		done <- results.Objects
	}()
	select {
	case results := <-done:
		return results
	case <-time.After(30 * time.Second):
		t.Fatal("ApplyManifest did not return")
		return nil
	}
}

func TestApplyManifest_SyntaxErrorStopsDecoding(t *testing.T) {
	svc := newApplyManifestService()
	yaml := cmYAML + "\n---\n\tbad: [\n---\n" + cm2YAML
	results := applyWithTimeout(t, svc, yaml)
	testza.AssertLen(t, results, 1)
	testza.AssertContains(t, results[0].Error, "decode YAML")
}

func TestApplyManifest_TypeErrorDoesNotAbort(t *testing.T) {
	svc := newApplyManifestService()
	yaml := "- not\n- a map\n---\n" + cmYAML
	results := applyWithTimeout(t, svc, yaml)
	testza.AssertLen(t, results, 2)
	testza.AssertContains(t, results[0].Error, "decode YAML")
	testza.AssertNotContains(t, results[1].Error, "decode YAML")
}

func TestApplyManifest_MissingApiVersion_ErrorInResult(t *testing.T) {
	svc := newApplyManifestService()
	yaml := `kind: ConfigMap
metadata:
  name: x`
	results, err := svc.ApplyManifest("ctx", yaml)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, results.Objects, 1)
	testza.AssertNotEqual(t, "", results.Objects[0].Error)
}

// sentTo applies yaml on a cluster that answers patches with the object, and
// returns what it was sent.
func sentTo(t *testing.T, before error, yaml string) ([]services.ApplyResult, []*unstructured.Unstructured) {
	t.Helper()
	cs := kfake.NewSimpleClientset()
	cs.Discovery().(*fakediscovery.FakeDiscovery).Resources = fakeDiscoveryResources
	dyn := dynfake.NewSimpleDynamicClient(scheme.Scheme)
	var sent []*unstructured.Unstructured
	dyn.PrependReactor("get", "*", func(k8stesting.Action) (bool, runtime.Object, error) {
		live := &unstructured.Unstructured{Object: map[string]any{}}
		live.SetResourceVersion("7")
		return true, live, before
	})
	dyn.PrependReactor("patch", "*", func(a k8stesting.Action) (bool, runtime.Object, error) {
		patch := a.(k8stesting.PatchAction)
		obj := &unstructured.Unstructured{}
		testza.AssertNoError(t, obj.UnmarshalJSON(patch.GetPatch()))
		testza.AssertEqual(t, obj.GetNamespace(), patch.GetNamespace())
		if len(a.(k8stesting.PatchActionImpl).PatchOptions.DryRun) > 0 {
			return true, obj, nil
		}
		sent = append(sent, obj)
		after := obj.DeepCopy()
		after.SetResourceVersion(map[bool]string{true: "7", false: "8"}[obj.GetName() == "same"])
		return true, after, nil
	})
	reg, _ := resource.NewRegistry()
	enrichers := resource.NewEnricherRegistry()
	conn := &cluster.Connection{Clientset: cs, Dynamic: dyn, Discovery: cs.Discovery()}
	eng := resource.NewResourceEngine(&testConnProvider{conn: conn}, enrichers)
	results, err := services.NewResourceServiceForApplyTest(cs, dyn, cs.Discovery(), eng, reg, enrichers).ApplyManifest("ctx", yaml)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, results.Sent)
	return results.Objects, sent
}

func TestApplyManifest_ValuesAsWritten(t *testing.T) {
	_, sent := sentTo(t, nil, cmYAML+`
data:
  released: 2024-01-01
  80: http
mode: 0644`)
	testza.AssertLen(t, sent, 1)
	testza.AssertEqual(t, map[string]any{"released": "2024-01-01", "80": "http"}, sent[0].Object["data"])
	testza.AssertEqual(t, int64(420), sent[0].Object["mode"])
}

func TestApplyManifest_AnyServedVersion(t *testing.T) {
	results, sent := sentTo(t, nil, "apiVersion: autoscaling/v1\nkind: HorizontalPodAutoscaler\nmetadata: {name: web, namespace: default}")
	testza.AssertLen(t, sent, 1)
	testza.AssertEqual(t, "autoscaling.v1.horizontalpodautoscalers", results[0].GVR)
}

func TestApplyManifest_Namespaces(t *testing.T) {
	results, sent := sentTo(t, nil, "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: lost}\n---\napiVersion: v1\nkind: Namespace\nmetadata: {name: team, namespace: default}")
	testza.AssertEqual(t, "ConfigMap lost has no metadata.namespace", results[0].Error)
	testza.AssertEqual(t, "", results[1].Error)
	testza.AssertLen(t, sent, 1)
	testza.AssertEqual(t, "team", sent[0].GetName())
}

func TestApplyManifest_SaysWhatHappened(t *testing.T) {
	missing := k8serrors.NewNotFound(schema.GroupResource{Resource: "configmaps"}, "x")
	denied := k8serrors.NewForbidden(schema.GroupResource{Resource: "configmaps"}, "x", nil)
	for _, tc := range []struct {
		before     error
		name, want string
	}{{missing, "x", "created"}, {nil, "x", "configured"}, {nil, "same", "unchanged"}, {denied, "x", "applied"}} {
		results, _ := sentTo(t, tc.before, "apiVersion: v1\nkind: ConfigMap\nmetadata: {namespace: default, name: "+tc.name+"}")
		testza.AssertEqual(t, tc.want, results[0].Action)
	}
}
