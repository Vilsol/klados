package synthetic

import (
	"math"
	"net/http"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer/protobuf"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsscheme "k8s.io/metrics/pkg/client/clientset/versioned/scheme"
)

const metricsVersion = "metrics.k8s.io/v1beta1"

type use struct{ cores, bytes float64 }

// Uses is what a pod or a node of that name uses from now on, for a cluster with
// Config.Metrics. With negative cores nothing is known of it.
func (c *Cluster) Uses(name string, cores, bytes float64) { c.uses.Store(name, use{cores, bytes}) }

// Measured is how many lists of metrics were asked for.
func (c *Cluster) Measured() int64 { return c.measured.Load() }

func (c *Cluster) use(name string, i int) use {
	if own, ok := c.uses.Load(name); ok {
		return own.(use)
	}
	wave := 1.0
	if c.cfg.Churn > 0 {
		wave += 0.3 * math.Sin(float64(i)+float64(time.Now().Unix()/15)/3)
	}
	return use{wave * math.Pow(float64(i*7919%1000)/1000, 6) * 2, wave * float64(32+i*104729%900) * (1 << 20)}
}

func (u use) list() corev1.ResourceList {
	return corev1.ResourceList{"cpu": *resource.NewScaledQuantity(int64(u.cores*1e9), resource.Nano), "memory": *resource.NewQuantity(int64(u.bytes), resource.BinarySI)}
}

func (c *Cluster) serveMetrics(mux *http.ServeMux) {
	const at = "GET /apis/" + metricsVersion
	mux.HandleFunc(at, func(w http.ResponseWriter, _ *http.Request) {
		verbs := []string{"get", "list"}
		writeJSON(w, http.StatusOK, map[string]any{"kind": "APIResourceList", "apiVersion": "v1", "groupVersion": metricsVersion, "resources": []any{
			map[string]any{"name": "pods", "namespaced": true, "kind": "PodMetrics", "verbs": verbs},
			map[string]any{"name": "nodes", "namespaced": false, "kind": "NodeMetrics", "verbs": verbs},
		}})
	})
	list := func(w http.ResponseWriter, r *http.Request) {
		c.measured.Add(1)
		c.metricsOf(w, r, r.PathValue("namespace"), "")
	}
	one := func(w http.ResponseWriter, r *http.Request) {
		c.metricsOf(w, r, r.PathValue("namespace"), r.PathValue("name"))
	}
	mux.HandleFunc(at+"/pods", list)
	mux.HandleFunc(at+"/namespaces/{namespace}/pods", list)
	mux.HandleFunc(at+"/namespaces/{namespace}/pods/{name}", one)
	mux.HandleFunc(at+"/nodes", list)
	mux.HandleFunc(at+"/nodes/{name}", one)
}

// metricsOf answers with those of one object, or with a list without a name.
func (c *Cluster) metricsOf(w http.ResponseWriter, r *http.Request, namespace, name string) {
	kind := kindPods
	if strings.Contains(r.URL.Path, metricsVersion+"/nodes") {
		kind = kindNodes
	}
	pods, nodes := metricsv1beta1.PodMetricsList{Items: []metricsv1beta1.PodMetrics{}}, metricsv1beta1.NodeMetricsList{Items: []metricsv1beta1.NodeMetrics{}}
	now, window := metav1.Now(), metav1.Duration{Duration: 15 * time.Second}
	c.mu.Lock()
	down := c.down
	for i, e := range c.entries[kind] {
		if own := c.name(kind, i); e.alive && !down && (name == "" || name == own) && (kind == kindNodes || namespace == "" || c.namespace(kind, i) == namespace) {
			u := c.use(own, i)
			if u.cores < 0 {
				continue
			}
			meta := metav1.ObjectMeta{Name: own, CreationTimestamp: now}
			if kind == kindNodes {
				nodes.Items = append(nodes.Items, metricsv1beta1.NodeMetrics{ObjectMeta: meta, Timestamp: now, Window: window, Usage: u.list()})
				continue
			}
			meta.Namespace = c.namespace(kind, i)
			pods.Items = append(pods.Items, metricsv1beta1.PodMetrics{ObjectMeta: meta, Timestamp: now, Window: window, Containers: []metricsv1beta1.ContainerMetrics{{Name: "app", Usage: u.list()}}})
		}
	}
	c.mu.Unlock()
	gvk := metricsv1beta1.SchemeGroupVersion.WithKind
	var out runtime.Object
	switch {
	case down:
		writeStatus(w, ErrDown)
		return
	case name == "" && kind == kindNodes:
		nodes.SetGroupVersionKind(gvk("NodeMetricsList"))
		out = &nodes
	case name == "":
		pods.SetGroupVersionKind(gvk("PodMetricsList"))
		out = &pods
	case len(nodes.Items) > 0:
		nodes.Items[0].SetGroupVersionKind(gvk("NodeMetrics"))
		out = &nodes.Items[0]
	case len(pods.Items) > 0:
		pods.Items[0].SetGroupVersionKind(gvk("PodMetrics"))
		out = &pods.Items[0]
	default:
		writeStatus(w, apierrors.NewNotFound(metricsv1beta1.Resource(kinds[kind].resource), name))
		return
	}
	if !strings.Contains(r.Header.Get("Accept"), runtime.ContentTypeProtobuf) {
		writeJSON(w, http.StatusOK, out)
		return
	}
	w.Header().Set("Content-Type", runtime.ContentTypeProtobuf)
	_ = protobuf.NewSerializer(metricsscheme.Scheme, metricsscheme.Scheme).Encode(out, w)
}
