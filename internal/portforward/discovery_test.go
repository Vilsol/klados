package portforward

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestSelectBestPod(t *testing.T) {
	now := time.Now()
	terminating := makePod("terminating", corev1.PodRunning, true, now.Add(time.Minute))
	terminating.DeletionTimestamp = &metav1.Time{Time: now}

	cases := []struct {
		name string
		pods []*corev1.Pod
		want string
	}{
		{"prefers running", []*corev1.Pod{makePod("pending", corev1.PodPending, false, now), makePod("running", corev1.PodRunning, false, now)}, "running"},
		{"prefers ready", []*corev1.Pod{makePod("not-ready", corev1.PodRunning, false, now), makePod("ready", corev1.PodRunning, true, now)}, "ready"},
		{"newest breaks ties", []*corev1.Pod{makePod("older", corev1.PodRunning, true, now.Add(-5*time.Minute)), makePod("newer", corev1.PodRunning, true, now)}, "newer"},
		{"skips terminating", []*corev1.Pod{terminating, makePod("live", corev1.PodRunning, true, now)}, "live"},
		{"skips terminated", []*corev1.Pod{makePod("done", corev1.PodSucceeded, false, now)}, ""},
		{"none", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var pods []corev1.Pod
			for _, p := range tc.pods {
				pods = append(pods, *p)
			}
			got := selectBestPod(pods)
			if tc.want == "" {
				testza.AssertNil(t, got)
				return
			}
			testza.AssertEqual(t, tc.want, got.Name)
		})
	}
}

func TestServicePodPort(t *testing.T) {
	pod := withPort(makePod("p", corev1.PodRunning, true, time.Now()), "http", 8080)
	cases := []struct {
		name       string
		targetPort intstr.IntOrString
		protocol   corev1.Protocol
		remote     int
		want       int
		wantErr    bool
	}{
		{name: "numeric targetPort", targetPort: intstr.FromInt32(8080), remote: 80, want: 8080},
		{name: "unset targetPort means port", targetPort: intstr.IntOrString{}, remote: 80, want: 80},
		{name: "named targetPort", targetPort: intstr.FromString("http"), remote: 80, want: 8080},
		{name: "unknown named targetPort", targetPort: intstr.FromString("grpc"), remote: 80, wantErr: true},
		{name: "no matching service port uses it as-is", targetPort: intstr.FromInt32(8080), remote: 9000, want: 9000},
		{name: "udp service port is not a match", targetPort: intstr.FromInt32(5353), protocol: corev1.ProtocolUDP, remote: 80, want: 80},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := webService(tc.targetPort)
			svc.Spec.Ports[0].Protocol = tc.protocol
			got, err := servicePodPort(svc, pod, tc.remote)
			if tc.wantErr {
				testza.AssertNotNil(t, err)
				return
			}
			testza.AssertNoError(t, err)
			testza.AssertEqual(t, tc.want, got)
		})
	}
}

func TestResolveNamedPod(t *testing.T) {
	terminating := makePod("api-x", corev1.PodRunning, true, time.Now())
	terminating.DeletionTimestamp = &metav1.Time{Time: time.Now()}
	stsTerminating := ownedBy(makePod("db-0", corev1.PodRunning, true, time.Now()), "StatefulSet", "db", "uid")
	stsTerminating.DeletionTimestamp = &metav1.Time{Time: time.Now()}

	cases := []struct {
		name     string
		pod      *corev1.Pod
		kind     TargetKind
		target   string
		wantGone bool
		wantErr  bool
	}{
		{name: "generated pod missing is gone", kind: TargetKindPod, target: "api-x", wantGone: true},
		{name: "generated pod terminating is gone", pod: terminating, kind: TargetKindPod, target: "api-x", wantGone: true},
		{name: "stateful pod missing is transient", kind: TargetKindStatefulPod, target: "db-0", wantErr: true},
		{name: "statefulset-owned pod terminating is transient", pod: stsTerminating, kind: TargetKindPod, target: "db-0", wantErr: true},
		{name: "present", pod: makePod("api-x", corev1.PodRunning, true, time.Now()), kind: TargetKindPod, target: "api-x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn := fakeConn()
			if tc.pod != nil {
				conn = fakeConn(tc.pod)
			}
			tgt, err := resolveTarget(context.Background(), conn, ForwardSpec{Namespace: "default", TargetKind: tc.kind, TargetName: tc.target, RemotePort: 80})
			var gone *targetGoneError
			switch {
			case tc.wantGone:
				testza.AssertTrue(t, errors.As(err, &gone), "want targetGoneError, got %v", err)
			case tc.wantErr:
				testza.AssertNotNil(t, err)
				testza.AssertFalse(t, errors.As(err, &gone))
			default:
				testza.AssertNoError(t, err)
				testza.AssertEqual(t, target{pod: tc.target, port: 80}, tgt)
			}
		})
	}
}

func TestWorkloadSelector_MatchExpressions(t *testing.T) {
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: "default", UID: "sts-uid"},
		Spec: appsv1.StatefulSetSpec{Selector: &metav1.LabelSelector{
			MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "app", Operator: metav1.LabelSelectorOpIn, Values: []string{"test"}}},
		}},
	}
	pod := ownedBy(makePod("db-0", corev1.PodRunning, true, time.Now()), "StatefulSet", "db", "sts-uid")
	tgt, err := resolveTarget(context.Background(), fakeConn(sts, pod), ForwardSpec{Namespace: "default", TargetKind: TargetKindSelector, TargetGVR: "apps.v1.statefulsets", TargetName: "db", RemotePort: 5432})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, target{pod: "db-0", port: 5432, stable: true}, tgt)
}

func TestParseGVR(t *testing.T) {
	tests := []struct {
		input   string
		group   string
		version string
		res     string
		wantErr bool
	}{
		{"core.v1.services", "", "v1", "services", false},
		{"apps.v1.deployments", "apps", "v1", "deployments", false},
		{"networking.k8s.io.v1.ingresses", "networking.k8s.io", "v1", "ingresses", false},
		{"invalid", "", "", "", true},
		{"a.b", "", "", "", true},
	}
	for _, tc := range tests {
		gvr, err := parseGVR(tc.input)
		if tc.wantErr {
			testza.AssertNotNil(t, err)
			continue
		}
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, tc.group, gvr.Group)
		testza.AssertEqual(t, tc.version, gvr.Version)
		testza.AssertEqual(t, tc.res, gvr.Resource)
	}
}
