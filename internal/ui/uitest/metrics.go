//go:build !release

package uitest

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/ui/boot"
)

// Prometheus is one that has made-up values for whatever object it is asked
// about: of each of Names, which are the containers of a pod or the pods of a
// workload.
type Prometheus struct {
	*httptest.Server
	Names []string
	// Limited: kube-state-metrics knows requests and limits.
	Limited bool

	mu     sync.Mutex
	ranges []string
	rows   [][]string
	slow   chan struct{}
	left   chan struct{}
}

func NewPrometheus(t testing.TB, names ...string) *Prometheus {
	p := &Prometheus{Names: names, Limited: true, left: make(chan struct{}, 1024)}
	p.Server = httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(p.Close)
	return p
}

// Slow keeps every answer about a range until the returned function is called.
// left gets one for each that nobody waited for any more.
func (p *Prometheus) Slow() (left <-chan struct{}, release func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	slow := make(chan struct{})
	p.slow = slow
	return p.left, sync.OnceFunc(func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.slow = nil
		close(slow)
	})
}

// Ranges is how many seconds each query about the CPU was about.
func (p *Prometheus) Ranges() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.ranges...)
}

// rowsAsked is what a query about some rows of the list of pods asks for.
var rowsAsked = regexp.MustCompile(`namespace=~"([^"]+)", pod=~"([^"]+)"`)

// Rows are the pods of each query about the CPU of rows.
func (p *Prometheus) Rows() [][]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.rows)
}

func (p *Prometheus) serve(w http.ResponseWriter, r *http.Request) {
	form := func(k string) float64 { v, _ := strconv.ParseFloat(r.FormValue(k), 64); return v }
	query, start, end, step := r.FormValue("query"), form("start"), form("end"), form("step")
	if r.URL.Path != "/api/v1/query_range" && strings.Contains(query, `namespace=~`) {
		// A list is sorted by it: the pods of the fake cluster, each in the namespace it has.
		var out []any
		for i := range 300 {
			v := 0.004 * float64(i*7919%300) * float64(i%7)
			if strings.Contains(query, "container_memory_working_set_bytes") {
				v = float64((20 + i*104729%600) << 20)
			}
			out = append(out, map[string]any{"metric": map[string]string{"namespace": fmt.Sprintf("ns-%03d", i%3), "pod": fmt.Sprintf("pod-%07d", i)}, "value": []any{time.Now().Unix(), strconv.FormatFloat(v, 'g', -1, 64)}})
		}
		answer(w, "vector", out...)
		return
	}
	if r.URL.Path != "/api/v1/query_range" {
		answer(w, "vector", map[string]any{"metric": map[string]string{}, "value": []any{time.Now().Unix(), "1"}})
		return
	}
	p.mu.Lock()
	cpu := strings.Contains(query, "container_cpu_usage_seconds_total")
	if cpu {
		p.ranges = append(p.ranges, strconv.Itoa(int(end-start)))
	}
	rows := rowsAsked.FindStringSubmatch(query)
	if cpu && rows != nil {
		p.rows = append(p.rows, strings.Split(rows[2], "|"))
	}
	slow := p.slow
	p.mu.Unlock()
	if slow != nil {
		select {
		case <-slow:
		case <-r.Context().Done():
			p.left <- struct{}{}
			return
		}
	}
	size, limit, label := 0.12, 0.0, "container"
	switch {
	case strings.Contains(query, "_resource_requests"):
		limit = 0.5
	case strings.Contains(query, "_resource_limits"):
		limit = 2
	case strings.Contains(query, "container_memory_working_set_bytes"):
		size = 180 << 20
	case !cpu:
		answer(w, "matrix")
		return
	}
	if strings.Contains(query, `resource="memory"`) {
		limit *= 256 << 20
	} else {
		limit *= 0.2
	}
	if strings.Contains(query, "by (pod") {
		label = "pod"
	}
	if limit > 0 && !p.Limited {
		answer(w, "matrix")
		return
	}
	var series []map[string]string
	for _, name := range p.Names {
		series = append(series, map[string]string{label: name})
	}
	if rows != nil {
		series = nil
		for _, pod := range strings.Split(rows[2], "|") {
			for _, namespace := range strings.Split(rows[1], "|") {
				series = append(series, map[string]string{"namespace": namespace, "pod": pod})
			}
		}
	}
	var out []any
	for i, metric := range series {
		var values []any
		for t := math.Ceil(start/step) * step; t <= end; t += step {
			v := limit
			if limit == 0 {
				v = size / float64(i+1) * (1 + 0.35*math.Sin(t/170+float64(i)) + 0.15*math.Sin(t/37) + 0.1*math.Sin(t*t))
			}
			values = append(values, []any{t, strconv.FormatFloat(v, 'g', -1, 64)})
		}
		out = append(out, map[string]any{"metric": metric, "values": values})
	}
	answer(w, "matrix", out...)
}

func answer(w http.ResponseWriter, kind string, results ...any) {
	if results == nil {
		results = []any{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": kind, "result": results}})
}

// UsePrometheus is the setting of the user for the cluster, before it is
// connected or later.
func (c *Cluster) UsePrometheus(t testing.TB, svc *boot.Services, p *Prometheus) {
	t.Helper()
	testza.AssertNoError(t, svc.Settings.Update(func(cfg *config.Config) {
		if cfg.Metrics == nil {
			cfg.Metrics = map[string]*config.MetricsConfig{}
		}
		cfg.Metrics[string(c.ID)] = &config.MetricsConfig{PrometheusURL: p.URL}
	}))
}

// ServeMetrics gives the cluster a metrics-server: every pod and node uses 250m
// and 64 MiB, a pod in each of the containers.
func (c *Cluster) ServeMetrics(containers ...string) {
	const group, usage = "metrics.k8s.io", `"usage":{"cpu":"250m","memory":"64Mi"}`
	c.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path, ours := strings.CutPrefix(r.URL.Path, "/apis/"+group+"/v1beta1")
			parts := strings.Split(strings.Trim(path, "/"), "/")
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.URL.Path == "/apis":
				rec := httptest.NewRecorder()
				api.ServeHTTP(rec, r)
				var list map[string]any
				_ = json.Unmarshal(rec.Body.Bytes(), &list)
				version := map[string]string{"groupVersion": group + "/v1beta1", "version": "v1beta1"}
				list["groups"] = append(list["groups"].([]any), map[string]any{"name": group, "versions": []any{version}, "preferredVersion": version})
				_ = json.NewEncoder(w).Encode(list)
			case !ours:
				w.Header().Del("Content-Type")
				api.ServeHTTP(w, r)
			case path == "":
				fmt.Fprintf(w, `{"kind":"APIResourceList","apiVersion":"v1","groupVersion":"%s/v1beta1","resources":[]}`, group)
			case parts[0] == "nodes":
				fmt.Fprintf(w, `{"kind":"NodeMetrics","apiVersion":"%s/v1beta1","metadata":{"name":%q},"timestamp":%q,%s}`, group, parts[1], time.Now().UTC().Format(time.RFC3339), usage)
			case len(parts) == 4:
				var each []string
				for _, name := range containers {
					each = append(each, fmt.Sprintf(`{"name":%q,%s}`, name, usage))
				}
				fmt.Fprintf(w, `{"kind":"PodMetrics","apiVersion":"%s/v1beta1","metadata":{"namespace":%q,"name":%q},"timestamp":%q,"containers":[%s]}`,
					group, parts[1], parts[3], time.Now().UTC().Format(time.RFC3339), strings.Join(each, ","))
			default:
				http.NotFound(w, r)
			}
		})
	})
}
