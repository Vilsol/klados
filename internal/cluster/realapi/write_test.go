//go:build realapi && linux

package realapi_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/klados/internal/cluster/realapi"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
)

const web = `
apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  replicas: 2
  selector: {matchLabels: {app: web}}
  template:
    metadata: {labels: {app: web}}
    spec: {containers: [{name: c, image: nginx}]}
`

// A manifest is applied kind by kind as the API server knows them: in a version
// that is not the preferred one too, and without the namespace of what has none.
func TestApplyManifest(t *testing.T) {
	a := connected(t, realapi.Admin)
	ns := a.namespace()
	a.put("apiextensions.k8s.io.v1.customresourcedefinitions", "", `
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: tools.shop.example.com}
spec:
  group: shop.example.com
  scope: Namespaced
  names: {plural: tools, singular: tool, kind: Tool, listKind: ToolList}
  versions:
  - {name: v1, served: true, storage: true, schema: &any {openAPIV3Schema: {type: object, x-kubernetes-preserve-unknown-fields: true}}}
  - {name: v1beta1, served: true, storage: false, schema: *any}
`)
	a.awaitKind("shop.example.com.v1.tools")
	apply := func(manifest string) string {
		t.Helper()
		results, err := a.Resource.ApplyManifest(a.id, manifest)
		must(t, err)
		testza.AssertLen(t, results, 1)
		return results[0].Action + results[0].Error
	}
	tool := "apiVersion: shop.example.com/v1beta1\nkind: Tool\nmetadata: {name: saw, namespace: " + ns + "}\nspec: {teeth: 3}\n"
	testza.AssertEqual(t, "created", apply(tool))
	testza.AssertEqual(t, "unchanged", apply(tool))
	testza.AssertEqual(t, "configured", apply(strings.Replace(tool, "3", "4", 1)))
	testza.AssertEqual(t, "created", apply(in(ns, web)))
	testza.AssertEqual(t, "unchanged", apply(in(ns, web)))
	testza.AssertEqual(t, "created", apply("apiVersion: v1\nkind: Namespace\nmetadata: {name: "+ns+"-made, namespace: default}\n"))
	testza.AssertEqual(t, "Deployment web has no metadata.namespace", apply(web))
	testza.AssertContains(t, apply(in(ns, strings.Replace(web, "replicas:", "replica:", 1))), "field not declared in schema")
}

const (
	deployments  = "apps.v1.deployments"
	statefulSets = "apps.v1.statefulsets"
	pods         = "core.v1.pods"
)

func in(ns, manifest string) string {
	return strings.Replace(manifest, "metadata: {", "metadata: {namespace: "+ns+", ", 1)
}

// Whoever a field belongs to is named, whichever way he wrote it: an autoscaler
// writes the replicas through the scale subresource.
func TestTryApply_NamesWhoManagesWhat(t *testing.T) {
	a := connected(t, realapi.Admin)
	ns := a.namespace()
	a.put(deployments, ns, strings.Replace(web, "replicas: 2", "minReadySeconds: 1", 1))
	_, err := a.kube.AppsV1().Deployments(ns).UpdateScale(a.ctx, "web", &autoscalingv1.Scale{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: ns}, Spec: autoscalingv1.ScaleSpec{Replicas: 5}}, metav1.UpdateOptions{FieldManager: "autoscaler"})
	must(t, err)
	obj := object(t, in(ns, web))
	trial, err := a.Resource.TryApply(a.id, deployments, obj)
	must(t, err)
	testza.AssertEqual(t, []services.FieldConflict{{Field: "spec.replicas", Manager: "autoscaler"}}, trial.Conflicts)
	testza.AssertEqual(t, int32(5), *a.deployment(ns).Spec.Replicas)

	_, err = a.Resource.ApplyObject(a.id, deployments, obj, false)
	testza.AssertTrue(t, apierrors.IsConflict(err))
	_, err = a.Resource.ApplyObject(a.id, deployments, obj, true)
	must(t, err)
	testza.AssertEqual(t, int32(2), *a.deployment(ns).Spec.Replicas)
}

func (a *app) deployment(ns string) *appsv1.Deployment {
	a.t.Helper()
	d, err := a.kube.AppsV1().Deployments(ns).Get(a.ctx, "web", getOptions)
	must(a.t, err)
	return d
}

func TestScaleRestartAndPause(t *testing.T) {
	a := connected(t, realapi.Admin)
	withWidgets(a)
	ns := a.namespace()
	a.put(deployments, ns, web)
	a.put("shop.example.com.v1.widgets", ns, "apiVersion: shop.example.com/v1\nkind: Widget\nmetadata: {name: w}\nspec: {colour: red}\n")
	must(t, a.Resource.ScaleResource(a.id, deployments, ns, "web", 0))
	must(t, a.Resource.ScaleResource(a.id, "shop.example.com.v1.widgets", ns, "w", 3))
	must(t, a.Resource.RestartResource(a.id, deployments, ns, "web"))
	must(t, a.Resource.PauseRollout(a.id, ns, "web"))
	d := a.deployment(ns)
	testza.AssertEqual(t, int32(0), *d.Spec.Replicas)
	testza.AssertTrue(t, d.Spec.Paused)
	testza.AssertNotEqual(t, "", d.Spec.Template.Annotations["kubectl.kubernetes.io/restartedAt"])
	w := a.get("shop.example.com.v1.widgets", ns, "w").Object["spec"].(map[string]any)
	testza.AssertEqual(t, int64(3), w["replicas"])
}

func owned(kind, name string, uid types.UID) []metav1.OwnerReference {
	yes := true
	return []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: kind, Name: name, UID: uid, Controller: &yes}}
}

// The controllers' part of a rollout is written by hand: the revisions, which
// have the labels of their pods.
func TestRollback(t *testing.T) {
	a := connected(t, realapi.Admin)
	ns := a.namespace()
	a.put(deployments, ns, web)
	a.put(statefulSets, ns, strings.NewReplacer("Deployment", "StatefulSet", "spec:\n  replicas", "spec:\n  serviceName: web\n  replicas").Replace(web))
	d := a.deployment(ns)
	set, err := a.kube.AppsV1().StatefulSets(ns).Get(a.ctx, "web", getOptions)
	must(t, err)
	for i, image := range []string{"nginx:old", "nginx"} {
		template := *d.Spec.Template.DeepCopy()
		template.Spec.Containers[0].Image = image
		template.Labels["pod-template-hash"] = "h"
		_, err := a.kube.AppsV1().ReplicaSets(ns).Create(a.ctx, &appsv1.ReplicaSet{
			ObjectMeta: metav1.ObjectMeta{Name: []string{"web-1", "web-2"}[i], Labels: template.Labels, OwnerReferences: owned("Deployment", "web", d.UID), Annotations: map[string]string{"deployment.kubernetes.io/revision": []string{"1", "2"}[i]}},
			Spec:       appsv1.ReplicaSetSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "web", "pod-template-hash": "h"}}, Template: template},
		}, metav1.CreateOptions{})
		must(t, err)
		data, err := json.Marshal(map[string]any{"spec": map[string]any{"template": map[string]any{"$patch": "replace", "metadata": template.ObjectMeta, "spec": template.Spec}}})
		must(t, err)
		_, err = a.kube.AppsV1().ControllerRevisions(ns).Create(a.ctx, &appsv1.ControllerRevision{ObjectMeta: metav1.ObjectMeta{Name: []string{"r-1", "r-2"}[i], Labels: template.Labels, OwnerReferences: owned("StatefulSet", "web", set.UID)}, Revision: int64(i + 1), Data: runtime.RawExtension{Raw: data}}, metav1.CreateOptions{})
		must(t, err)
	}
	for _, gvr := range []string{deployments, statefulSets} {
		history, err := a.Resource.GetRolloutHistory(a.id, gvr, ns, "web")
		must(t, err)
		testza.AssertLen(t, history, 2)
		must(t, a.Resource.RollbackToRevision(a.id, gvr, ns, "web", 1))
		image, _, _ := nested(a.get(gvr, ns, "web").Object, "spec", "template", "spec", "containers")
		testza.AssertEqual(t, "nginx:old", image.([]any)[0].(map[string]any)["image"])
	}
}

func nested(obj map[string]any, path ...string) (any, bool, error) {
	var v any = obj
	for _, k := range path {
		v = v.(map[string]any)[k]
	}
	return v, true, nil
}

// What a finalizer holds stays in the list, on its way out.
func TestDelete(t *testing.T) {
	a := connected(t, realapi.Admin)
	ns := a.namespace()
	a.node("d-" + ns)
	a.put(pods, ns, pod("held", "", ""))
	a.put(pods, ns, pod("running", "d-"+ns, ""))
	_, err := a.kube.CoreV1().Pods(ns).Patch(a.ctx, "held", types.MergePatchType, []byte(`{"metadata":{"finalizers":["example.com/hold"]}}`), metav1.PatchOptions{})
	must(t, err)
	v := a.view(realtime.Query{Scope: realtime.Scope{GVR: pods, Namespaces: []string{ns}}})
	a.eventually("the pods", func() bool { return len(rows(v)) == 2 })
	must(t, a.Resource.DeleteResource(a.id, pods, ns, "held"))
	must(t, a.Resource.DeleteResource(a.id, pods, ns, "running"))
	a.eventually("both to be on their way", func() bool {
		return !slices.ContainsFunc([]string{"held", "running"}, func(name string) bool {
			r := rows(v)[name]
			if r == nil {
				return true
			}
			c, _ := r.Cell("Status")
			return c.Str() != "Terminating"
		})
	})
	must(t, a.Resource.ForceDeleteResource(a.id, pods, ns, "running"))
	_, err = a.kube.CoreV1().Pods(ns).Patch(a.ctx, "held", types.MergePatchType, []byte(`{"metadata":{"finalizers":null}}`), metav1.PatchOptions{})
	must(t, err)
	a.eventually("them to be gone", func() bool { return len(rows(v)) == 0 })
	testza.AssertTrue(t, apierrors.IsNotFound(a.Resource.DeleteResource(a.id, pods, ns, "held")))
}

// A drain says why a pod is not let go: its budget, or that nobody has worked out
// the budget yet, which the API server answers with a time to come back.
func TestDrain_DisruptionBudget(t *testing.T) {
	a := connected(t, realapi.Admin)
	ns := a.namespace()
	node := "drained-" + ns
	a.node(node)
	set := a.put("apps.v1.replicasets", ns, "apiVersion: apps/v1\nkind: ReplicaSet\nmetadata: {name: rs}\nspec: {replicas: 1, selector: {matchLabels: {app: x}}, template: {metadata: {labels: {app: x}}, spec: {containers: [{name: a, image: b}]}}}\n")
	p := a.put(pods, ns, strings.Replace(pod("one", node, ", terminationGracePeriodSeconds: 0"), "labels:", "ownerReferences: [{apiVersion: apps/v1, kind: ReplicaSet, name: rs, uid: "+string(set.GetUID())+", controller: true}], labels:", 1))
	_, err := a.kube.CoreV1().Pods(ns).Patch(a.ctx, p.GetName(), types.StrategicMergePatchType, []byte(`{"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}}`), metav1.PatchOptions{}, "status")
	must(t, err)
	a.put("policy.v1.poddisruptionbudgets", ns, "apiVersion: policy/v1\nkind: PodDisruptionBudget\nmetadata: {name: b}\nspec: {minAvailable: 1, selector: {matchLabels: {app: x}}}\n")
	budget := func(allowed int32) {
		b, err := a.kube.PolicyV1().PodDisruptionBudgets(ns).Get(a.ctx, "b", getOptions)
		must(t, err)
		b.Status.ObservedGeneration, b.Status.DesiredHealthy, b.Status.CurrentHealthy, b.Status.ExpectedPods, b.Status.DisruptionsAllowed = b.Generation, 1, 1, 1, allowed
		_, err = a.kube.PolicyV1().PodDisruptionBudgets(ns).UpdateStatus(a.ctx, b, updateOptions)
		must(t, err)
	}
	log := func() string { r, _ := a.Drain.Report(a.id, node); return strings.Join(r.Log, "\n") }

	must(t, a.Drain.StartDrain(a.id, node))
	start := time.Now()
	a.eventually("the word that the budget is not worked out", func() bool { return strings.Contains(log(), "still being processed") })
	testza.AssertTrue(t, time.Since(start) < 5*time.Second)
	budget(0)
	a.eventually("the word of the budget", func() bool { return strings.Contains(log(), "needs 1 healthy pods and has 1 currently") })
	budget(1)
	a.eventually("the end", func() bool { return !a.Drain.IsActive(a.id, node) })
	r, _ := a.Drain.Report(a.id, node)
	testza.AssertEqual(t, 1, r.Gone, "%+v", r)
	n, err := a.kube.CoreV1().Nodes().Get(a.ctx, node, getOptions)
	must(t, err)
	testza.AssertTrue(t, n.Spec.Unschedulable)
}

// Objects up to what etcd takes pass, whole.
func TestLargeObjects(t *testing.T) {
	a := connected(t, realapi.Admin)
	ns := a.namespace()
	v := a.view(realtime.Query{Scope: realtime.Scope{GVR: "core.v1.configmaps", Namespaces: []string{ns}}})
	a.eventually("the list", func() bool { return v.Status().State == realtime.StateLive })
	big := strings.Repeat("x", 1<<20-100)
	apply := func(data string) string {
		results, err := a.Resource.ApplyManifest(a.id, "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: big, namespace: "+ns+"}\ndata: {"+data+"}\n")
		must(t, err)
		return results[0].Error
	}
	testza.AssertEqual(t, "", apply("a: "+big))
	a.eventually("the big one", func() bool { return rows(v)["big"] != nil })
	testza.AssertContains(t, apply("a: "+big+", b: "+big), "may not be more than 1048576 bytes")
}
