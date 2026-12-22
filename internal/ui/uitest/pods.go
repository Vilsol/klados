//go:build !release

package uitest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// Pod names the i-th pod.
func (c *Cluster) Pod(i int) (namespace, name string) {
	return c.API.Namespace(synthetic.GVRPods, i), c.API.Name(synthetic.GVRPods, i)
}

// SetPod changes the i-th pod for good, as its kubelet would: the synthetic
// cluster shows no change but its own to lists and watches. Its containers have
// not been restarted unless change says so.
func (c *Cluster) SetPod(t testing.TB, i int, change func(*corev1.Pod)) {
	t.Helper()
	namespace, name := c.Pod(i)
	c.pods.mu.Lock()
	if c.pods.changes == nil {
		c.pods.changes = map[string][]func(*corev1.Pod){}
	}
	key := namespace + "/" + name
	c.pods.changes[key] = append(c.pods.changes[key], change)
	c.pods.mu.Unlock()
	testza.AssertNoError(t, c.API.Update(synthetic.GVRPods, i))
}

// kubelet changes pods in the answers of an API server.
type kubelet struct {
	mu      sync.Mutex
	changes map[string][]func(*corev1.Pod)
}

func (k *kubelet) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, "/api/v1/") || !strings.Contains(r.URL.Path, "/pods") {
			next.ServeHTTP(w, r)
			return
		}
		r.Header.Del("Accept-Encoding")
		if r.URL.Query().Get("watch") != "" {
			next.ServeHTTP(&lines{ResponseWriter: w, k: k}, r)
			return
		}
		if !k.busy() {
			next.ServeHTTP(w, r)
			return
		}
		answer := httptest.NewRecorder()
		next.ServeHTTP(answer, r)
		body := answer.Body.Bytes()
		var list struct {
			Items []json.RawMessage `json:"items"`
		}
		if json.Unmarshal(body, &list) == nil && list.Items != nil {
			for _, item := range list.Items {
				if pod := k.pod(item); !bytes.Equal(pod, item) {
					body = bytes.Replace(body, item, pod, 1)
				}
			}
		} else {
			body = k.pod(body)
		}
		for name, values := range answer.Header() {
			w.Header()[name] = values
		}
		w.Header().Del("Content-Length")
		w.WriteHeader(answer.Code)
		_, _ = w.Write(body)
	})
}

// busy says whether there are any changes.
func (k *kubelet) busy() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.changes) > 0
}

func (k *kubelet) event(line []byte) []byte {
	var e struct {
		Object json.RawMessage `json:"object"`
	}
	if json.Unmarshal(line, &e) != nil || len(e.Object) == 0 {
		return line
	}
	return bytes.Replace(line, e.Object, k.pod(e.Object), 1)
}

func (k *kubelet) pod(body []byte) []byte {
	var pod corev1.Pod
	if json.Unmarshal(body, &pod) != nil || pod.Kind != "Pod" && pod.Kind != "" {
		return body
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	changes := k.changes[pod.Namespace+"/"+pod.Name]
	if changes == nil {
		return body
	}
	for i := range pod.Status.ContainerStatuses {
		pod.Status.ContainerStatuses[i].RestartCount = 0
	}
	for _, change := range changes {
		change(&pod)
	}
	out, err := json.Marshal(pod)
	if err != nil {
		return body
	}
	return out
}

// lines passes on what a watch writes, line by line, each changed.
type lines struct {
	http.ResponseWriter
	k    *kubelet
	rest []byte
}

func (l *lines) Write(b []byte) (int, error) {
	if len(l.rest) == 0 && bytes.HasSuffix(b, []byte("\n")) && !l.k.busy() {
		return l.ResponseWriter.Write(b)
	}
	l.rest = append(l.rest, b...)
	for {
		i := bytes.IndexByte(l.rest, '\n')
		if i < 0 {
			return len(b), nil
		}
		line := append(l.k.event(l.rest[:i]), '\n')
		if _, err := l.ResponseWriter.Write(line); err != nil {
			return 0, err
		}
		l.rest = bytes.Clone(l.rest[i+1:])
	}
}

func (l *lines) Flush() { l.ResponseWriter.(http.Flusher).Flush() }
