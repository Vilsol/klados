// Package kubelet has the pods that a client makes in a fake cluster come to life,
// which the synthetic API server by itself does not do.
package kubelet

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// startup is how long a pod takes to run.
const startup = 1500 * time.Millisecond

// Handler starts the pods that are made through it. api is the server.
func Handler(api http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/namespaces/{namespace}/pods", func(w http.ResponseWriter, r *http.Request) {
		var pod corev1.Pod
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if json.Unmarshal(body, &pod) == nil && !r.URL.Query().Has("dryRun") {
			time.AfterFunc(startup, func() { _ = SetStatus(api, r.PathValue("namespace"), pod.Name, Running(&pod)) })
		}
		api.ServeHTTP(w, r)
	})
	mux.Handle("/", api)
	return mux
}

// SetStatus gives a pod a status.
func SetStatus(api http.Handler, namespace, name string, status corev1.PodStatus) error {
	patch, err := json.Marshal(map[string]any{"status": status})
	if err != nil {
		return err
	}
	r := httptest.NewRequest(http.MethodPatch, "/api/v1/namespaces/"+namespace+"/pods/"+name, bytes.NewReader(patch))
	r.Header.Set("Content-Type", string(types.MergePatchType))
	w := httptest.NewRecorder()
	if api.ServeHTTP(w, r); w.Code != http.StatusOK {
		return fmt.Errorf("setting the status of %s: %s", name, w.Body)
	}
	return nil
}

// Running is the status of a pod whose containers all run.
func Running(pod *corev1.Pod) corev1.PodStatus {
	now, yes := metav1.Now(), true
	status := corev1.PodStatus{Phase: corev1.PodRunning, StartTime: &now, PodIP: "10.1.255.1"}
	for _, c := range pod.Spec.Containers {
		status.ContainerStatuses = append(status.ContainerStatuses, corev1.ContainerStatus{
			Name: c.Name, Image: c.Image, Ready: true, Started: &yes, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: now}},
		})
	}
	return status
}
