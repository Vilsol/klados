package kubelet

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestAPodStarts(t *testing.T) {
	srv := httptest.NewServer(Handler(synthetic.New(synthetic.Config{}).Handler()))
	defer srv.Close()
	client, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL, ContentConfig: rest.ContentConfig{ContentType: "application/json"}})
	testza.AssertNoError(t, err)
	pods, ctx := client.CoreV1().Pods("ns-000"), context.Background()
	events, err := pods.Watch(ctx, metav1.ListOptions{})
	testza.AssertNoError(t, err)
	defer events.Stop()
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "helper"}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "browser", Image: "alpine"}}}}
	_, err = pods.Create(ctx, pod, metav1.CreateOptions{})
	testza.AssertNoError(t, err)
	testza.AssertLen(t, (<-events.ResultChan()).Object.(*corev1.Pod).Status.ContainerStatuses, 0)
	now := (<-events.ResultChan()).Object.(*corev1.Pod)
	testza.AssertEqual(t, corev1.PodRunning, now.Status.Phase)
	testza.AssertEqual(t, "browser", now.Status.ContainerStatuses[0].Name)
	testza.AssertTrue(t, now.Status.ContainerStatuses[0].Ready)
}
