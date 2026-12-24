// Package logstest serves pod logs from memory to a real clientset, so log
// tests exercise client-go's streaming without a cluster.
package logstest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/cluster"
)

const (
	Namespace = "ns"
	Pod       = "pod"
)

// Container holds the log one container serves. Chunks are flushed one at a
// time with a pause in between, so the client sees them as separate reads.
type Container struct {
	Chunks   [][]byte
	Previous [][]byte
	// Truncate declares a longer body than it sends, so the client's read
	// fails after the last chunk instead of reaching EOF.
	Truncate bool
	// Endless follows the chunks with lines until the client goes away.
	Endless bool
	// Init makes it an init container.
	Init bool
	// Open, if set, counts the container's log requests still being served.
	Open *atomic.Int32
}

type Provider struct {
	Conn *cluster.Connection
}

func (p Provider) GetConnection(string) (*cluster.Connection, error) {
	return p.Conn, nil
}

// Connection serves pod Namespace/Pod with the given containers.
func Connection(t *testing.T, containers map[string]Container) *cluster.Connection {
	t.Helper()
	names := make([]string, 0, len(containers))
	for name := range containers {
		names = append(names, name)
	}
	slices.Sort(names)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/namespaces/"+Namespace+"/pods/"+Pod, func(w http.ResponseWriter, _ *http.Request) {
		pod := corev1.Pod{
			TypeMeta:   metav1.TypeMeta{Kind: "Pod", APIVersion: "v1"},
			ObjectMeta: metav1.ObjectMeta{Name: Pod, Namespace: Namespace},
		}
		for _, name := range names {
			if containers[name].Init {
				pod.Spec.InitContainers = append(pod.Spec.InitContainers, corev1.Container{Name: name})
				continue
			}
			pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{Name: name})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(pod)
	})
	mux.HandleFunc("GET /api/v1/namespaces/"+Namespace+"/pods/"+Pod+"/log", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		c, ok := containers[q.Get("container")]
		chunks := c.Chunks
		if q.Get("previous") == "true" {
			chunks = c.Previous
		}
		if !ok || chunks == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(metav1.Status{
				TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
				Status:   metav1.StatusFailure,
				Message:  "no log for container " + q.Get("container"),
				Reason:   metav1.StatusReasonBadRequest,
				Code:     http.StatusBadRequest,
			})
			return
		}
		if n, err := strconv.Atoi(q.Get("tailLines")); err == nil {
			lines := bytes.SplitAfter(bytes.Join(chunks, nil), []byte("\n"))
			if len(lines[len(lines)-1]) == 0 {
				lines = lines[:len(lines)-1]
			}
			chunks = lines[max(len(lines)-n, 0):]
		}
		if c.Open != nil {
			c.Open.Add(1)
			defer c.Open.Add(-1)
		}
		w.Header().Set("Content-Type", "text/plain")
		if c.Truncate {
			total := 1
			for _, chunk := range chunks {
				total += len(chunk)
			}
			w.Header().Set("Content-Length", strconv.Itoa(total))
		}
		for _, chunk := range chunks {
			_, _ = w.Write(chunk)
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
		for c.Endless && r.Context().Err() == nil {
			_, _ = w.Write([]byte("line\n"))
			w.(http.Flusher).Flush()
		}
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	clientset, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return &cluster.Connection{Clientset: clientset}
}
