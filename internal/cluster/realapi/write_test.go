//go:build realapi && linux

package realapi_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/gorilla/websocket"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/klados/internal/cluster/realapi"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/server"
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

const toolsKind = `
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
`

// A manifest is applied kind by kind as the API server knows them: in a version
// that is not the preferred one too, and without the namespace of what has none.
func TestApplyManifest(t *testing.T) {
	a := connected(t, realapi.Admin)
	ns := a.namespace()
	a.put("apiextensions.k8s.io.v1.customresourcedefinitions", "", toolsKind)
	a.awaitKind("shop.example.com.v1.tools")
	apply := func(manifest string) string {
		t.Helper()
		page, says := a.applied(manifest)
		if len(says) > 1 || page.Stage != "done" {
			t.Fatal(page, says)
		}
		return says[0]
	}
	tool := "apiVersion: shop.example.com/v1beta1\nkind: Tool\nmetadata: {name: saw, namespace: " + ns + "}\nspec: {teeth: 3}\n"
	testza.AssertEqual(t, "Tool "+ns+"/saw created", apply(tool))
	testza.AssertEqual(t, "Tool "+ns+"/saw was so already", apply(tool))
	testza.AssertEqual(t, "Tool "+ns+"/saw changed", apply(strings.Replace(tool, "3", "4", 1)))
	testza.AssertEqual(t, "Deployment "+ns+"/web created", apply(in(ns, web)))
	testza.AssertEqual(t, "Deployment "+ns+"/web was so already", apply(in(ns, web)))
	testza.AssertEqual(t, "Namespace "+ns+"-made created", apply("apiVersion: v1\nkind: Namespace\nmetadata: {name: "+ns+"-made, namespace: default}\n"))
	testza.AssertEqual(t, "Deployment default/web created", apply(web))
	page, says := a.applied(in(ns, strings.Replace(web, "replicas:", "replica:", 1)))
	testza.AssertEqual(t, "asking", page.Stage)
	testza.AssertContains(t, says[0], "spec.replica is not a field of this kind")

	// Everything in the wrong order: the definition last, its objects first, in a
	// namespace that the text makes too.
	made := ns + "-all"
	page, says = a.applied(strings.NewReplacer("tools", "pots", "tool", "pot", "Tool", "Pot").Replace(`
{apiVersion: v1, kind: List, items: [
  {apiVersion: shop.example.com/v1beta1, kind: Tool, metadata: {name: hammer, namespace: `+made+`}, spec: {weight: 1}},
  {apiVersion: v1, kind: Secret, metadata: {name: s, namespace: `+made+`}, stringData: {password: hush}}]}
---
apiVersion: v1
kind: Namespace
metadata: {name: `+made+`}
---
`) + strings.NewReplacer("tools", "pots", "tool", "pot", "Tool", "Pot").Replace(toolsKind))
	testza.AssertEqual(t, "done", page.Stage)
	testza.AssertEqual(t, []string{"Namespace " + made + " created", "CustomResourceDefinition pots.shop.example.com created", "Pot " + made + "/hammer created", "Secret " + made + "/s created"}, says)
	testza.AssertTrue(t, page.Complete)
}

// draftPage is what the web app gets of a manifest (internal/server/manifest.go).
type draftPage struct {
	Stage, Send, Off string
	Complete         bool
}

// applied checks a text and sends what can be sent, over the websocket of the web app.
func (a *app) applied(text string) (page draftPage, says []string) {
	a.t.Helper()
	srv := server.New(a.ctx, a.hub, a.Deps, server.Options{})
	must(a.t, srv.Start(a.ctx))
	defer func() { _ = srv.Stop() }()
	conn, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d/ws/manifest", srv.Port()), nil)
	must(a.t, err)
	defer conn.Close()
	must(a.t, conn.SetReadDeadline(time.Now().Add(time.Minute)))
	must(a.t, conn.WriteJSON(map[string]any{"context": a.id, "namespace": "default", "text": text}))
	type item struct {
		ID          int
		Title, Says string
	}
	items, order, sent := map[int]item{}, []int{}, false
	for {
		var f struct {
			Seq   int
			Page  *draftPage
			Order []int
			Items []item
		}
		must(a.t, conn.ReadJSON(&f))
		must(a.t, conn.WriteJSON(map[string]any{"type": "taken"}))
		if f.Page != nil {
			page = *f.Page
		}
		if f.Order != nil {
			order = f.Order
		}
		for _, i := range f.Items {
			items[i.ID] = i
		}
		if page.Stage == "asking" && page.Off == "" && !sent {
			sent = true
			must(a.t, conn.WriteJSON(map[string]any{"type": "send", "seq": f.Seq}))
		} else if page.Stage == "done" || page.Stage == "asking" && page.Off != "" {
			break
		}
	}
	for _, id := range order {
		says = append(says, items[id].Title+" "+items[id].Says)
	}
	return page, says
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
	testza.AssertEqual(t, []services.FieldConflict{{Field: "spec.replicas", Manager: "autoscaler", From: "5", To: "2"}}, trial.Conflicts)
	testza.AssertEqual(t, int32(5), *a.deployment(ns).Spec.Replicas)
	rest, err := services.Without(deployments, object(t, in(ns, web)), []string{"spec.replicas"})
	must(t, err)
	left, err := a.Resource.TryApply(a.id, deployments, rest)
	must(t, err)
	testza.AssertLen(t, left.Conflicts, 0)
	testza.AssertEqual(t, int64(5), left.Result["spec"].(map[string]any)["replicas"])

	_, err = a.Resource.ApplyObject(a.id, deployments, obj, services.ManifestAnswer{})
	testza.AssertTrue(t, apierrors.IsConflict(err))
	_, err = a.Resource.ApplyObject(a.id, deployments, obj, services.ManifestAnswer{Ticket: trial.Ticket})
	must(t, err)
	testza.AssertEqual(t, int32(2), *a.deployment(ns).Spec.Replicas)
}

const dns = `
apiVersion: v1
kind: Service
metadata: {name: dns, labels: {app.kubernetes.io/name: dns}}
spec:
  selector: {app: web}
  ports:
  - {name: tcp, port: 53, targetPort: 53}
  - {name: udp, port: 53, protocol: UDP, targetPort: 53}
`

// asked has the question about each object of a manifest that would change fields of
// others, by its kind.
func (a *app) asked(manifest string) map[string]services.Trial {
	a.t.Helper()
	out := map[string]services.Trial{}
	for _, text := range strings.Split(manifest, "\n---\n") {
		obj := object(a.t, text)
		trial, err := a.Resource.TryApply(a.id, a.gvrOf(obj), obj)
		must(a.t, err)
		out[obj["kind"].(string)] = trial
	}
	return out
}

func (a *app) gvrOf(obj map[string]any) string {
	a.t.Helper()
	gvr, _, err := a.Resource.FindKind(a.id, obj["apiVersion"].(string), obj["kind"].(string))
	must(a.t, err)
	return gvr
}

// answered applies the object of a kind in a manifest.
func (a *app) answered(manifest, kind string, answer services.ManifestAnswer) error {
	a.t.Helper()
	for _, text := range strings.Split(manifest, "\n---\n") {
		if obj := object(a.t, text); obj["kind"] == kind {
			gvr := a.gvrOf(obj)
			obj, err := services.Without(gvr, obj, answer.Left)
			if err == nil {
				_, err = a.Resource.ApplyObject(a.id, gvr, obj, answer)
			}
			return err
		}
	}
	return errors.New("there is no " + kind)
}

func fieldsOf(t services.Trial) (out []string) {
	for _, c := range t.Conflicts {
		out = append(out, c.Manager+" "+c.Field+" "+c.From+" "+c.To)
	}
	return out
}

// The fields of others are found in the object under the names that the API server
// has for them: they are shown, taken over, or left out of what is applied.
func TestApplyObject_FieldsOfOthers(t *testing.T) {
	for _, take := range []bool{false, true} {
		a := connected(t, realapi.Admin)
		ns := a.namespace()
		text := in(ns, web) + "\n---\n" + in(ns, dns)
		a.applied(text)
		theirs := metav1.PatchOptions{FieldManager: "deployer"}
		_, err := a.kube.AppsV1().Deployments(ns).Patch(a.ctx, "web", types.StrategicMergePatchType, []byte(`{"spec":{"replicas":5,"template":{"spec":{"containers":[{"name":"c","image":"nginx:2"}]}}}}`), theirs)
		must(t, err)
		_, err = a.kube.CoreV1().Services(ns).Patch(a.ctx, "dns", types.JSONPatchType, []byte(`[{"op":"replace","path":"/spec/ports/1/targetPort","value":5353},{"op":"replace","path":"/metadata/labels/app.kubernetes.io~1name","value":"theirs"},{"op":"replace","path":"/spec/selector","value":{"app":"theirs"}}]`), theirs)
		must(t, err)

		changed := strings.Replace(text, "replicas: 2", "replicas: 2\n  minReadySeconds: 7", 1)
		first := a.asked(changed)
		testza.AssertEqual(t, []string{`deployer spec.replicas 5 2`, `deployer spec.template.spec.containers[name="c"].image "nginx:2" "nginx"`}, fieldsOf(first["Deployment"]))
		testza.AssertEqual(t, []string{
			`deployer metadata.labels.app.kubernetes.io/name "theirs" "dns"`,
			`deployer spec.selector {"app":"theirs"} {"app":"web"}`,
			`deployer spec.ports[port=53,protocol="UDP"].targetPort 5353 53`,
		}, fieldsOf(first["Service"]))
		testza.AssertEqual(t, int32(0), a.deployment(ns).Spec.MinReadySeconds)

		// A controller that writes its status meanwhile is no reason to ask again.
		_, err = a.kube.AppsV1().Deployments(ns).Patch(a.ctx, "web", types.MergePatchType, []byte(`{"status":{"observedGeneration":2}}`), metav1.PatchOptions{FieldManager: "controller"}, "status")
		must(t, err)
		for kind, trial := range first {
			answer := services.ManifestAnswer{}
			if take {
				answer.Ticket = trial.Ticket
			} else {
				for _, c := range trial.Conflicts {
					answer.Left = append(answer.Left, c.Field)
				}
			}
			must(t, a.answered(changed, kind, answer))
		}
		d := a.deployment(ns)
		s, err := a.kube.CoreV1().Services(ns).Get(a.ctx, "dns", getOptions)
		must(t, err)
		testza.AssertEqual(t, int32(7), d.Spec.MinReadySeconds)
		is := []any{*d.Spec.Replicas, d.Spec.Template.Spec.Containers[0].Image, s.Labels["app.kubernetes.io/name"], s.Spec.Ports[1].TargetPort.IntValue(), s.Spec.Selector["app"]}
		if take {
			testza.AssertEqual(t, []any{int32(2), "nginx", "dns", 53, "web"}, is)
			testza.AssertLen(t, fieldsOf(a.asked(changed)["Service"]), 0)
		} else {
			testza.AssertEqual(t, []any{int32(5), "nginx:2", "theirs", 5353, "theirs"}, is)
			testza.AssertLen(t, fieldsOf(a.asked(changed)["Service"]), 3, "they are still those of others")
		}
	}
}

// A Secret is asked about without its values, also when they are written as text,
// which the API server moves to where they are kept after it looked for conflicts.
func TestApplyObject_SecretOfOthers(t *testing.T) {
	a := connected(t, realapi.Admin)
	ns := a.namespace()
	a.put("core.v1.secrets", ns, "apiVersion: v1\nkind: Secret\nmetadata: {name: s}\ndata: {password: dGhlaXJz}\n")
	for _, text := range []string{"data: {password: b3Vycw==}", "stringData: {password: ours}"} {
		text = "apiVersion: v1\nkind: Secret\nmetadata: {name: s, namespace: " + ns + "}\n" + text + "\n"
		o := a.asked(text)["Secret"]
		testza.AssertEqual(t, []services.FieldConflict{{Field: "data.password", Manager: "realapi.test", Hidden: true}}, o.Conflicts)
		must(t, a.answered(text, "Secret", services.ManifestAnswer{Left: []string{"data.password"}}))
		is, err := a.kube.CoreV1().Secrets(ns).Get(a.ctx, "s", getOptions)
		must(t, err)
		testza.AssertEqual(t, "theirs", string(is.Data["password"]))
	}
}

// Somebody else writes the object in another version, which has the field under
// another name: the user is told that it differs, and asked again when it changed.
func TestApplyObject_FieldOfAnotherVersion(t *testing.T) {
	a := connected(t, realapi.Admin)
	ns := a.namespace()
	theirs := func(cpu string) {
		yes := true
		_, err := a.dyn.Resource(parse(t, "autoscaling.v1.horizontalpodautoscalers")).Namespace(ns).Patch(a.ctx, "h", types.ApplyPatchType, []byte(`{"apiVersion":"autoscaling/v1","kind":"HorizontalPodAutoscaler","metadata":{"name":"h"},
			"spec":{"maxReplicas":5,"scaleTargetRef":{"apiVersion":"apps/v1","kind":"Deployment","name":"web"},"targetCPUUtilizationPercentage":`+cpu+`}}`), metav1.PatchOptions{FieldManager: "ops", Force: &yes})
		must(t, err)
	}
	theirs("50")
	text := in(ns, `
apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata: {name: h}
spec:
  maxReplicas: 5
  scaleTargetRef: {apiVersion: apps/v1, kind: Deployment, name: web}
  metrics: [{type: Resource, resource: {name: cpu, target: {type: Utilization, averageUtilization: 80}}}]
`)
	first := a.asked(text)["HorizontalPodAutoscaler"]
	testza.AssertEqual(t, []services.FieldConflict{{Field: "spec.targetCPUUtilizationPercentage", Manager: "ops", Hidden: true, Unnamed: true}}, first.Conflicts)
	testza.AssertContains(t, fmt.Sprint(a.answered(text, "HorizontalPodAutoscaler", services.ManifestAnswer{Left: []string{first.Conflicts[0].Field}})), "cannot be left out")
	theirs("20")
	second, asked := errors.AsType[*services.OthersError](a.answered(text, "HorizontalPodAutoscaler", services.ManifestAnswer{Ticket: first.Ticket}))
	testza.AssertTrue(t, asked, "it was asked about 50, and not about 20")
	must(t, a.answered(text, "HorizontalPodAutoscaler", services.ManifestAnswer{Ticket: second.Ticket}))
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
		_, says := a.applied("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: big, namespace: " + ns + "}\ndata: {" + data + "}\n")
		return says[0]
	}
	testza.AssertEqual(t, "ConfigMap "+ns+"/big created", apply("a: "+big))
	a.eventually("the big one", func() bool { return rows(v)["big"] != nil })
	testza.AssertContains(t, apply("a: "+big+", b: "+big), "may not be more than 1048576 bytes")
}
