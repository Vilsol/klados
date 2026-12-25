//go:build realapi && linux

package realapi_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/cluster/realapi"
	"github.com/Vilsol/klados/internal/services"
)

// bind lets the limited user do what rules say: in ns, or everywhere without one.
func (a *app) bind(ns string, rules ...rbacv1.PolicyRule) {
	a.t.Helper()
	meta := metav1.ObjectMeta{GenerateName: "r-"}
	who := []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: "User", Name: realapi.Limited}}
	if ns == "" {
		role, err := a.kube.RbacV1().ClusterRoles().Create(a.ctx, &rbacv1.ClusterRole{ObjectMeta: meta, Rules: rules}, metav1.CreateOptions{})
		must(a.t, err)
		binding, err := a.kube.RbacV1().ClusterRoleBindings().Create(a.ctx, &rbacv1.ClusterRoleBinding{ObjectMeta: meta, RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role.Name}, Subjects: who}, metav1.CreateOptions{})
		must(a.t, err)
		a.t.Cleanup(func() {
			_ = a.kube.RbacV1().ClusterRoleBindings().Delete(context.Background(), binding.Name, metav1.DeleteOptions{})
		})
		return
	}
	role, err := a.kube.RbacV1().Roles(ns).Create(a.ctx, &rbacv1.Role{ObjectMeta: meta, Rules: rules}, metav1.CreateOptions{})
	must(a.t, err)
	_, err = a.kube.RbacV1().RoleBindings(ns).Create(a.ctx, &rbacv1.RoleBinding{ObjectMeta: meta, RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name}, Subjects: who}, metav1.CreateOptions{})
	must(a.t, err)
}

func policy(verbs, resources string, names ...string) rbacv1.PolicyRule {
	return rbacv1.PolicyRule{APIGroups: []string{"*"}, Verbs: strings.Fields(verbs), Resources: strings.Fields(resources), ResourceNames: names}
}

// What klados says of an action of a user with a Role is what the API server says
// when it is done: a user who may only read is told that they may not, and one who
// has the right that the action needs, and no other to write, may.
func TestRights(t *testing.T) {
	a := connected(t, realapi.Limited)
	a.bind("", policy("get list watch", "*"))
	a.eventually("the rights to read", func() bool {
		_, err := a.Resource.GetResource(a.id, "core.v1.namespaces", "", "default")
		return err == nil
	})
	node, err := a.kube.CoreV1().Nodes().Create(a.ctx, &corev1.Node{ObjectMeta: metav1.ObjectMeta{GenerateName: "node-"}}, metav1.CreateOptions{})
	must(t, err)

	const cronjobs = "batch.v1.cronjobs"
	template := corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "web"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "i", Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{"cpu": resource.MustParse("1m")}}}}}}
	work := services.NewBulkForApp(a.App)
	bulk := func(op services.BulkOp) func(gvr, ns, name string) error {
		return func(gvr, ns, name string) error {
			req := services.BulkRequest{Context: a.id, GVR: gvr, Targets: []services.BulkTarget{{Namespace: ns, Name: name, UID: string(a.get(gvr, ns, name).GetUID())}}, Replicas: new(int64(2)), Set: map[string]string{"a": "b"}}
			done, err := work.Run(a.ctx, op, req)
			must(t, err)
			return done[0].Err
		}
	}
	for _, c := range []struct {
		action, gvr string
		needs       rbacv1.PolicyRule
		do          func(gvr, ns, name string) error
	}{
		{"delete", pods, policy("delete", "pods"), func(gvr, ns, name string) error { return a.Resource.DeleteResource(a.id, gvr, ns, name) }},
		{"force-delete", pods, policy("delete", "pods", "web"), func(gvr, ns, name string) error { return a.Resource.ForceDeleteResource(a.id, gvr, ns, name) }},
		{"delete", pods, policy("delete", "pods"), bulk(services.BulkDelete)},
		{"edit", deployments, policy("update", "deployments"), func(gvr, ns, name string) error {
			_, err := a.Resource.UpdateResourceRaw(a.id, gvr, ns, a.get(gvr, ns, name).Object)
			return err
		}},
		{"scale", deployments, policy("patch", "deployments deployments/scale"), func(gvr, ns, name string) error { return a.Resource.ScaleResource(a.id, gvr, ns, name, 2) }},
		{"bulk-scale", deployments, policy("patch", "deployments"), bulk(services.BulkScale)},
		{"label", pods, policy("patch", "pods"), bulk(services.BulkLabel)},
		{"annotate", pods, policy("patch", "pods"), bulk(services.BulkAnnotate)},
		{"restart", deployments, policy("patch", "deployments"), func(gvr, ns, name string) error { return a.Resource.RestartResource(a.id, gvr, ns, name) }},
		{"pause", deployments, policy("patch", "deployments"), func(_, ns, name string) error { return a.Resource.PauseRollout(a.id, ns, name) }},
		{"suspend", cronjobs, policy("patch", "cronjobs"), func(_, ns, name string) error { return a.Resource.SuspendCronJob(a.id, ns, name) }},
		{"trigger", cronjobs, policy("create", "jobs"), func(_, ns, name string) error { return a.Resource.TriggerCronJob(a.id, ns, name) }},
		{"create", "core.v1.configmaps", policy("create", "configmaps"), func(gvr, ns, _ string) error {
			_, err := a.Resource.CreateResource(a.id, gvr, ns, map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "new"}})
			return err
		}},
		{"cordon", "core.v1.nodes", policy("patch", "nodes"), func(_, _, name string) error { return a.Drain.CordonNode(a.ctx, a.id, name) }},
		{"delete", "core.v1.namespaces", policy("delete", "namespaces"), func(_, ns, _ string) error { return a.Cluster.DeleteNamespace(a.id, ns) }},
	} {
		t.Run(c.action+" "+c.gvr, func(t *testing.T) {
			a := *a
			a.t = t
			ns, name := a.namespace(), "web"
			_, err := a.kube.CoreV1().Pods(ns).Create(a.ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: template.Spec}, metav1.CreateOptions{})
			must(t, err)
			_, err = a.kube.AppsV1().Deployments(ns).Create(a.ctx, &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: template.Labels}, Template: template}}, metav1.CreateOptions{})
			must(t, err)
			a.put(cronjobs, ns, "apiVersion: batch/v1\nkind: CronJob\nmetadata: {name: web}\nspec: {schedule: '0 0 1 1 *', jobTemplate: {spec: {template: {spec: {restartPolicy: Never, containers: [{name: c, image: i}]}}}}}\n")
			at, of := ns, services.ObjectName{Namespace: ns, Name: name}
			switch c.gvr {
			case "core.v1.nodes":
				name, at, of = node.Name, "", services.ObjectName{Name: node.Name}
			case "core.v1.namespaces":
				name, at, of = ns, ns, services.ObjectName{Name: ns}
			}
			why := func() string { return a.App.Refusal(a.ctx, a.id, c.action, c.gvr, of) }
			testza.AssertContains(t, why(), "The cluster does not let you ")
			err = c.do(c.gvr, at, name)
			testza.AssertTrue(t, apierrors.IsForbidden(err), "%v", err)

			a.bind(at, c.needs) // a ClusterRole for a kind without namespaces
			// The API server hears of a Role a moment later, and klados after that.
			testza.AssertNoError(t, eventuallyNil(func() error { return c.do(c.gvr, at, name) }))
			mgr := a.App.ClusterManager()
			must(t, mgr.Disconnect(a.id))
			must(t, mgr.Connect(a.ctx, a.id))
			must(t, a.Cluster.Activate(a.id))
			a.awaitDiscovery()
			testza.AssertEqual(t, "", why())
		})
	}
	for action, want := range map[string]string{
		"exec": "The cluster does not let you open a shell in pods in namespace default", "forward-port": "The cluster does not let you forward ports of pods in namespace default", "logs": "",
	} {
		testza.AssertEqual(t, want, a.App.Refusal(a.ctx, a.id, action, pods, services.ObjectName{Namespace: "default", Name: "x"}), action)
	}
}

func eventuallyNil(do func() error) (err error) {
	for range 100 {
		if err = do(); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}
