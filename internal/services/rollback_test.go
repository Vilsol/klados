package services_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/MarvinJWendt/testza"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	kfake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const deployUID = types.UID("uid-deploy")

func podTemplate(labels map[string]string, nodeSelector map[string]string, containers ...corev1.Container) corev1.PodTemplateSpec {
	return corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Labels: labels},
		Spec:       corev1.PodSpec{Containers: containers, NodeSelector: nodeSelector},
	}
}

func ownedRS(name, revision string, annotations map[string]string, tmpl corev1.PodTemplateSpec) *appsv1.ReplicaSet {
	ann := map[string]string{"deployment.kubernetes.io/revision": revision}
	for k, v := range annotations {
		ann[k] = v
	}
	return &appsv1.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:            name,
			Namespace:       "default",
			Annotations:     ann,
			OwnerReferences: []metav1.OwnerReference{{UID: deployUID}},
		},
		Spec: appsv1.ReplicaSetSpec{Template: tmpl},
	}
}

func currentDeployment() *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "app",
			Namespace: "default",
			UID:       deployUID,
			Labels:    map[string]string{"team": "a"},
			Annotations: map[string]string{
				"deployment.kubernetes.io/revision":                "3",
				"kubernetes.io/change-cause":                       "add sidecar",
				"kubectl.kubernetes.io/last-applied-configuration": "{}",
				"added-after-v1":                                   "yes",
			},
		},
		Spec: appsv1.DeploymentSpec{
			Template: podTemplate(
				map[string]string{"app": "web", "tier": "new"},
				map[string]string{"disk": "ssd"},
				corev1.Container{Name: "web", Image: "web:v3", Env: []corev1.EnvVar{{Name: "NEW", Value: "1"}}},
				corev1.Container{Name: "sidecar", Image: "proxy:v1"},
			),
		},
	}
}

func v1Template(hash string) corev1.PodTemplateSpec {
	labels := map[string]string{"app": "web"}
	if hash != "" {
		labels["pod-template-hash"] = hash
	}
	return podTemplate(labels, nil, corev1.Container{Name: "web", Image: "web:v1"})
}

func TestRollbackToRevision_DeploymentRestoresExactTemplate(t *testing.T) {
	deploy := currentDeployment()
	current := deploy.Spec.Template.DeepCopy()
	current.Labels["pod-template-hash"] = "h3"
	svc, cs := newTestResourceService(
		deploy,
		ownedRS("app-h1", "1", map[string]string{
			"kubernetes.io/change-cause":                "initial",
			"deployment.kubernetes.io/desired-replicas": "2",
			"deployment.kubernetes.io/max-replicas":     "3",
		}, v1Template("h1")),
		ownedRS("app-h3", "3", nil, *current),
	)

	testza.AssertNoError(t, svc.RollbackToRevision("ctx", "apps.v1.deployments", "default", "app", 1))

	got, err := cs.AppsV1().Deployments("default").Get(context.Background(), "app", metav1.GetOptions{})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, v1Template(""), got.Spec.Template)
	testza.AssertEqual(t, map[string]string{
		"deployment.kubernetes.io/revision":                "3",
		"kubectl.kubernetes.io/last-applied-configuration": "{}",
		"kubernetes.io/change-cause":                       "initial",
	}, got.Annotations)
	testza.AssertEqual(t, map[string]string{"team": "a"}, got.Labels)
}

func TestRollbackToRevision_DeploymentPreviousSkipsMissingRevisions(t *testing.T) {
	deploy := currentDeployment()
	svc, cs := newTestResourceService(
		deploy,
		ownedRS("app-h1", "1", nil, v1Template("h1")),
		ownedRS("app-h3", "3", nil, deploy.Spec.Template),
	)

	testza.AssertNoError(t, svc.RollbackToRevision("ctx", "apps.v1.deployments", "default", "app", 0))

	got, err := cs.AppsV1().Deployments("default").Get(context.Background(), "app", metav1.GetOptions{})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, v1Template(""), got.Spec.Template)
}

func TestRollbackToRevision_DeploymentPausedRefused(t *testing.T) {
	deploy := currentDeployment()
	deploy.Spec.Paused = true
	svc, _ := newTestResourceService(deploy, ownedRS("app-h1", "1", nil, v1Template("h1")))

	testza.AssertNotNil(t, svc.RollbackToRevision("ctx", "apps.v1.deployments", "default", "app", 1))
}

func controllerRevision(name string, owner types.UID, revision int64, tmpl corev1.PodTemplateSpec) *appsv1.ControllerRevision {
	raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&tmpl)
	if err != nil {
		panic(err)
	}
	raw["$patch"] = "replace"
	data, err := json.Marshal(map[string]any{"spec": map[string]any{"template": raw}})
	if err != nil {
		panic(err)
	}
	return &appsv1.ControllerRevision{
		ObjectMeta: metav1.ObjectMeta{
			Name:            name,
			Namespace:       "default",
			OwnerReferences: []metav1.OwnerReference{{UID: owner}},
		},
		Revision: revision,
		Data:     runtime.RawExtension{Raw: data},
	}
}

func newerTemplate() corev1.PodTemplateSpec {
	return podTemplate(
		map[string]string{"app": "web", "tier": "new"},
		map[string]string{"disk": "ssd"},
		corev1.Container{Name: "web", Image: "web:v3", Env: []corev1.EnvVar{{Name: "NEW", Value: "1"}}},
		corev1.Container{Name: "sidecar", Image: "proxy:v1"},
	)
}

func TestRollbackToRevision_ControllerRevisionsRestoreExactTemplate(t *testing.T) {
	const uid = types.UID("uid-set")
	meta := metav1.ObjectMeta{Name: "app", Namespace: "default", UID: uid, Annotations: map[string]string{"note": "kept"}}
	cases := []struct {
		gvr    string
		object runtime.Object
		get    func(*testing.T, *kfake.Clientset) corev1.PodTemplateSpec
	}{
		{
			gvr:    "apps.v1.statefulsets",
			object: &appsv1.StatefulSet{ObjectMeta: meta, Spec: appsv1.StatefulSetSpec{Template: newerTemplate()}},
			get: func(t *testing.T, c *kfake.Clientset) corev1.PodTemplateSpec {
				obj, err := c.AppsV1().StatefulSets("default").Get(context.Background(), "app", metav1.GetOptions{})
				testza.AssertNoError(t, err)
				testza.AssertEqual(t, map[string]string{"note": "kept"}, obj.Annotations)
				return obj.Spec.Template
			},
		},
		{
			gvr:    "apps.v1.daemonsets",
			object: &appsv1.DaemonSet{ObjectMeta: meta, Spec: appsv1.DaemonSetSpec{Template: newerTemplate()}},
			get: func(t *testing.T, c *kfake.Clientset) corev1.PodTemplateSpec {
				obj, err := c.AppsV1().DaemonSets("default").Get(context.Background(), "app", metav1.GetOptions{})
				testza.AssertNoError(t, err)
				testza.AssertEqual(t, map[string]string{"note": "kept"}, obj.Annotations)
				return obj.Spec.Template
			},
		},
	}
	for _, tc := range cases {
		for _, revision := range []int64{1, 0} {
			t.Run(fmt.Sprintf("%s/%d", tc.gvr, revision), func(t *testing.T) {
				svc, cs := newTestResourceService(
					tc.object.DeepCopyObject(),
					controllerRevision("app-1", uid, 1, v1Template("")),
					controllerRevision("app-3", uid, 3, newerTemplate()),
					controllerRevision("other-2", "uid-other", 2, v1Template("")),
				)

				testza.AssertNoError(t, svc.RollbackToRevision("ctx", tc.gvr, "default", "app", revision))
				testza.AssertEqual(t, v1Template(""), tc.get(t, cs))
			})
		}
	}
}

func TestRollbackToRevision_MissingRevision(t *testing.T) {
	deploy := currentDeployment()
	svc, _ := newTestResourceService(deploy, ownedRS("app-h3", "3", nil, deploy.Spec.Template))

	testza.AssertNotNil(t, svc.RollbackToRevision("ctx", "apps.v1.deployments", "default", "app", 2))
	testza.AssertNotNil(t, svc.RollbackToRevision("ctx", "apps.v1.deployments", "default", "app", 0))
}

// A namespace can have thousands of replica sets, each with a pod template.
func TestRevisions_OnlyThoseOfTheWorkloadAreRead(t *testing.T) {
	const uid = types.UID("uid-set")
	labels := map[string]string{"app": "web"}
	selector := &metav1.LabelSelector{MatchLabels: labels}
	meta := metav1.ObjectMeta{Name: "app", Namespace: "default", UID: uid}
	rs := ownedRS("app-1", "1", nil, v1Template("h1"))
	rs.Labels, rs.OwnerReferences[0].UID = labels, uid
	cr := controllerRevision("app-1", uid, 1, newerTemplate())
	cr.Labels = labels
	svc, cs := newTestResourceService(rs, cr,
		&appsv1.Deployment{ObjectMeta: meta, Spec: appsv1.DeploymentSpec{Selector: selector}},
		&appsv1.StatefulSet{ObjectMeta: meta, Spec: appsv1.StatefulSetSpec{Selector: selector}},
		&appsv1.DaemonSet{ObjectMeta: meta, Spec: appsv1.DaemonSetSpec{Selector: selector}})
	for _, gvr := range []string{"apps.v1.deployments", "apps.v1.statefulsets", "apps.v1.daemonsets"} {
		history, err := svc.GetRolloutHistory("ctx", gvr, "default", "app")
		testza.AssertNoError(t, err)
		testza.AssertLen(t, history, 1)
		testza.AssertNoError(t, svc.RollbackToRevision("ctx", gvr, "default", "app", 1))
	}
	lists := 0
	for _, a := range cs.Actions() {
		if list, ok := a.(k8stesting.ListAction); ok {
			lists++
			testza.AssertEqual(t, "app=web", list.GetListRestrictions().Labels.String())
		}
	}
	testza.AssertEqual(t, 6, lists)
}
