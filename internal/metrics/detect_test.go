package metrics_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/slox"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	fakediscovery "k8s.io/client-go/discovery/fake"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	fakekube "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

func TestDetectPrometheus_ManualURLTakesPrecedence(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	clientset := fakekube.NewSimpleClientset()

	url, found := metrics.DetectPrometheus(context.Background(), clientset, clientset.Discovery(), nil, nil, srv.URL)
	testza.AssertTrue(t, found)
	testza.AssertEqual(t, srv.URL, url)
}

// apiServer answers the service proxy of an API server: only the given
// service and port lead to a Prometheus. It records the paths asked for.
func apiServer(t *testing.T, proxied string) (*rest.Config, *[]string) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if !strings.HasPrefix(r.URL.Path, "/api/v1/namespaces/"+proxied+"/proxy/") {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1,"3"]}]}}`)
	}))
	t.Cleanup(srv.Close)
	return &rest.Config{Host: srv.URL}, &paths
}

func service(ns, name string, ports ...corev1.ServicePort) *corev1.Service {
	return &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}, Spec: corev1.ServiceSpec{Ports: ports}}
}

func TestDetectPrometheus_WellKnownServicePort(t *testing.T) {
	for _, tt := range []struct {
		name  string
		ports []corev1.ServicePort
		want  string
	}{
		{"community chart", []corev1.ServicePort{{Name: "http", Port: 80}}, "80"},
		{"kube-prometheus-stack", []corev1.ServicePort{{Name: "reloader-web", Port: 8080}, {Name: "http-web", Port: 9090}}, "9090"},
		{"custom port", []corev1.ServicePort{{Name: "grpc", Port: 10901}, {Name: "web", Port: 9091}}, "9091"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clientset := fakekube.NewClientset(service("monitoring", "prometheus-server", tt.ports...))
			cfg, _ := apiServer(t, "monitoring/services/http:prometheus-server:"+tt.want)
			c := metrics.Detect(context.Background(), clientset, clientset.Discovery(), nil, cfg, "")
			testza.AssertTrue(t, c.HasPrometheus)
			testza.AssertTrue(t, c.HasKSM)
			testza.AssertTrue(t, strings.HasSuffix(c.PrometheusURL, "http:prometheus-server:"+tt.want+"/proxy"), c.PrometheusURL)
		})
	}
}

func TestDetectPrometheus_ManualURLOnTheAPIServerHasCredentials(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	clientset := fakekube.NewClientset()
	_, found := metrics.DetectPrometheus(context.Background(), clientset, clientset.Discovery(), nil, &rest.Config{Host: srv.URL, BearerToken: "t"}, srv.URL+"/proxy")
	testza.AssertTrue(t, found)
}

func TestDetectPrometheus_StopsWithItsContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("asked after the connection ended") }))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	clientset := fakekube.NewClientset()
	_, found := metrics.DetectPrometheus(ctx, clientset, clientset.Discovery(), nil, nil, srv.URL)
	testza.AssertFalse(t, found)
}

func TestDetectPrometheus_DoesNotLogCredentials(t *testing.T) {
	var logs bytes.Buffer
	ctx := slox.Into(context.Background(), slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	clientset := fakekube.NewClientset()
	metrics.DetectPrometheus(ctx, clientset, clientset.Discovery(), nil, nil, "http://token:secret@127.0.0.1:1/p")
	testza.AssertContains(t, logs.String(), "127.0.0.1:1/p")
	testza.AssertNotContains(t, logs.String(), "secret")
	testza.AssertNotContains(t, logs.String(), "token")
}

func TestDetectPrometheus_OperatorCRD(t *testing.T) {
	clientset := fakekube.NewSimpleClientset()
	fd := clientset.Discovery().(*fakediscovery.FakeDiscovery)
	fd.Resources = []*metav1.APIResourceList{
		{
			GroupVersion: "monitoring.coreos.com/v1",
			APIResources: []metav1.APIResource{
				{Name: "prometheuses", Kind: "Prometheus"},
			},
		},
	}

	promCR := &unstructured.Unstructured{}
	promCR.SetGroupVersionKind(schema.GroupVersionKind{
		Group:   "monitoring.coreos.com",
		Version: "v1",
		Kind:    "Prometheus",
	})
	promCR.SetName("k8s")
	promCR.SetNamespace("monitoring")

	promGVR := schema.GroupVersionResource{Group: "monitoring.coreos.com", Version: "v1", Resource: "prometheuses"}
	scheme := runtime.NewScheme()
	dynClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme,
		map[schema.GroupVersionResource]string{promGVR: "PrometheusList"},
		promCR,
	)

	_, err := clientset.CoreV1().Services("monitoring").Create(context.Background(), service("monitoring", "prometheus-k8s", corev1.ServicePort{Name: "web", Port: 9095}), metav1.CreateOptions{})
	testza.AssertNoError(t, err)
	cfg, paths := apiServer(t, "monitoring/services/http:prometheus-k8s:9095")
	url, found := metrics.DetectPrometheus(context.Background(), clientset, fd, dynClient, cfg, "")
	testza.AssertTrue(t, found)
	testza.AssertEqual(t, cfg.Host+"/api/v1/namespaces/monitoring/services/http:prometheus-k8s:9095/proxy", url)
	testza.AssertLen(t, *paths, 1)
}

func TestDetectPrometheus_NoPrometheus(t *testing.T) {
	clientset := fakekube.NewSimpleClientset()
	fd := clientset.Discovery().(*fakediscovery.FakeDiscovery)
	fd.Resources = []*metav1.APIResourceList{
		{GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: "pods", Kind: "Pod"}}},
	}

	scheme := runtime.NewScheme()
	dynClient := dynamicfake.NewSimpleDynamicClient(scheme)

	url, found := metrics.DetectPrometheus(context.Background(), clientset, fd, dynClient, nil, "")
	testza.AssertFalse(t, found)
	testza.AssertEqual(t, "", url)
}

func TestDetectPrometheus_ManualURLUnreachableFallsThrough(t *testing.T) {
	clientset := fakekube.NewSimpleClientset()
	fd := clientset.Discovery().(*fakediscovery.FakeDiscovery)
	fd.Resources = []*metav1.APIResourceList{}

	scheme := runtime.NewScheme()
	dynClient := dynamicfake.NewSimpleDynamicClient(scheme)

	url, found := metrics.DetectPrometheus(context.Background(), clientset, fd, dynClient, nil, "http://127.0.0.1:1/nope")
	testza.AssertFalse(t, found)
	testza.AssertEqual(t, "", url)
}
