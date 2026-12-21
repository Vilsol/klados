package metrics_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/metrics"
)

// The built-in queries are evaluated by Prometheus's own engine over the
// series below, as testdata/promql does it. Its answers are recorded, so the
// gate needs neither the engine nor the network. After changing a query or a
// scenario:
//
//	go test ./internal/metrics -run TestPromQL -args -record
var record = flag.Bool("record", false, "evaluate the built-in PromQL again and rewrite testdata/promql/recorded.json")

const recordedFile = "testdata/promql/recorded.json"

// A pod-level cgroup carries no container and no image label. The pause
// container is "POD" with Docker and has only its image with containerd.
// Rates are per 30 s: 6 is 0.2 cores.
const (
	containerdPod = `
  container_cpu_usage_seconds_total{namespace="shop",pod="web-0",container="app",image="app:1",id="/kubepods/pod1/app"} 0+6x40
  container_cpu_usage_seconds_total{namespace="shop",pod="web-0",container="proxy",image="proxy:1",id="/kubepods/pod1/proxy"} 0+3x40
  container_cpu_usage_seconds_total{namespace="shop",pod="web-0",image="pause:3",id="/kubepods/pod1/pause"} 1+0x40
  container_cpu_usage_seconds_total{namespace="shop",pod="web-0",id="/kubepods/pod1"} 0+9x40
  container_memory_working_set_bytes{namespace="shop",pod="web-0",container="app",image="app:1",id="/kubepods/pod1/app"} 200+0x40
  container_memory_working_set_bytes{namespace="shop",pod="web-0",container="proxy",image="proxy:1",id="/kubepods/pod1/proxy"} 100+0x40
  container_memory_working_set_bytes{namespace="shop",pod="web-0",image="pause:3",id="/kubepods/pod1/pause"} 1+0x40
  container_memory_working_set_bytes{namespace="shop",pod="web-0",id="/kubepods/pod1"} 310+0x40
`
	podLevelOnlyPod = `
  container_cpu_usage_seconds_total{namespace="shop",pod="web-1",id="/kubepods/pod2"} 0+3x40
  container_memory_working_set_bytes{namespace="shop",pod="web-1",id="/kubepods/pod2"} 50+0x40
`
	otherNamespacePod = `
  container_cpu_usage_seconds_total{namespace="blog",pod="web-0",container="app",image="app:1",id="/kubepods/pod3/app"} 0+30x40
  container_memory_working_set_bytes{namespace="blog",pod="web-0",container="app",image="app:1",id="/kubepods/pod3/app"} 7+0x40
`
)

var scenarios = map[string]string{
	"containerd": containerdPod + otherNamespacePod,
	"docker":     strings.ReplaceAll(containerdPod, `image="pause:3"`, `container="POD",image="pause:3"`),
	// cri-dockerd since Kubernetes 1.24 (kubernetes/kubernetes#111077), and
	// sandboxed runtimes: only the pod cgroup is reported.
	"pod-level only": podLevelOnlyPod,
	"mixed":          containerdPod + podLevelOnlyPod,
	"scraped twice": strings.ReplaceAll(containerdPod, `{namespace`, `{job="kubelet",namespace`) +
		strings.ReplaceAll(containerdPod, `{namespace`, `{job="cadvisor",namespace`),
	// cAdvisor exports its own timestamps, so the old container's series is
	// still found for 5 minutes after the new one starts.
	"restarted": `
  container_memory_working_set_bytes{namespace="shop",pod="web-0",container="app",id="/kubepods/pod1/old"} 200+0x35
  container_memory_working_set_bytes{namespace="shop",pod="web-0",container="app",id="/kubepods/pod1/new"} _x36 200+0x4
`,
	"cpu limits": `
  container_cpu_cfs_periods_total{namespace="shop",pod="web-0",container="app"} 0+100x40
  container_cpu_cfs_throttled_periods_total{namespace="shop",pod="web-0",container="app"} 0+75x40
  container_cpu_cfs_periods_total{namespace="shop",pod="web-0",container="idle"} 5+0x40
  container_cpu_cfs_throttled_periods_total{namespace="shop",pod="web-0",container="idle"} 1+0x40
  container_cpu_cfs_periods_total{namespace="shop",pod="web-0"} 0+100x40
  container_cpu_cfs_throttled_periods_total{namespace="shop",pod="web-0"} 0+10x40
`,
	"cpu limits, pod-level only": `
  container_cpu_cfs_periods_total{namespace="shop",pod="web-0"} 0+100x40
  container_cpu_cfs_throttled_periods_total{namespace="shop",pod="web-0"} 0+10x40
`,
	"similar names": cpuPods("shop",
		"api-7d9f8c6b5-x2x4z", "api-5c7b9d8f4-b5c6d", // the Deployment api, two revisions
		"api-gateway-b5c6d", // the DaemonSet api-gateway
		"api-db-b5c6d",      // the DaemonSet api-db: no vowel in its name
		"api-7d9f8c6b5-0",   // the StatefulSet api-7d9f8c6b5
		"api-0", "api-1-0",  // the StatefulSets api and api-1
		"api-b5c6d",            // the DaemonSet api
		"my.app-0", "my-app-0", // names that differ in the dot
		"other-api-7d9f8c6b5-x2x4z"), // a suffix is no match either
	// Two nodes, scraped the three ways node-exporter usually is.
	"nodes, chart prometheus": nodeExporter(`node="n1",instance="10.0.0.1:9100"`, 0.5, 400) +
		nodeExporter(`node="n2",instance="10.0.0.2:9100"`, 1, 700),
	"nodes, kube-prometheus-stack": nodeExporter(`instance="10.0.0.1:9100"`, 0.5, 400) +
		nodeExporter(`instance="10.0.0.2:9100"`, 1, 700) + nodeExporter(`instance="10.0.0.10:9100"`, 3, 900),
	"nodes, kube-prometheus": nodeExporter(`instance="n1"`, 0.5, 400) +
		nodeExporter(`instance="n2"`, 1, 700) + nodeExporter(`instance="n10"`, 3, 900),
}

func cpuPods(namespace string, pods ...string) string {
	var b strings.Builder
	for _, pod := range pods {
		b.WriteString(`  container_cpu_usage_seconds_total{namespace="` + namespace + `",pod="` + pod + `",container="app",id="/` + pod + `"} 0+6x40` + "\n")
	}
	return b.String()
}

// nodeExporter is a node of two CPUs and 1000 bytes: cores of work on each,
// a tenth of a core waiting for I/O and the rest idle.
func nodeExporter(labels string, cores float64, used int) string {
	var b strings.Builder
	for _, cpu := range []string{"0", "1"} {
		for mode, v := range map[string]float64{"user": cores / 2, "iowait": 0.1, "steal": 0.1, "idle": 0.3} {
			b.WriteString(`  node_cpu_seconds_total{` + labels + `,cpu="` + cpu + `",mode="` + mode + `"} 0+` + strconv.FormatFloat(v*30, 'f', -1, 64) + "x40\n")
		}
	}
	b.WriteString("  node_memory_MemTotal_bytes{" + labels + "} 1000+0x40\n")
	b.WriteString("  node_memory_MemAvailable_bytes{" + labels + "} " + strconv.Itoa(1000-used) + "+0x40\n")
	return b.String()
}

type evaluation struct {
	Load    string `json:"load,omitempty"`
	Query   string `json:"query"`
	Start   int64  `json:"start"`
	End     int64  `json:"end"`
	Step    int64  `json:"step"`
	Instant bool   `json:"instant"`
}

// recording is Prometheus's answer to a query over a scenario.
type recording struct {
	// Series is the hash of the series it was asked of.
	Series string `json:"series"`
	evaluation
	Response json.RawMessage `json:"response"`
}

// recordedPrometheus serves the recorded answers as a Prometheus would.
type recordedPrometheus struct {
	t    *testing.T
	recs []recording
	// evaluator is the built testdata/promql, when recording.
	evaluator string
}

func newRecordedPrometheus(t *testing.T) *recordedPrometheus {
	p := &recordedPrometheus{t: t}
	if *record {
		p.evaluator = filepath.Join(t.TempDir(), "promql")
		build := exec.Command("go", "build", "-o", p.evaluator, ".")
		build.Dir = "testdata/promql"
		build.Env = append(os.Environ(), "GOWORK=off")
		out, err := build.CombinedOutput()
		testza.AssertNoError(t, err, string(out))
		return p
	}
	raw, err := os.ReadFile(recordedFile)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, json.Unmarshal(raw, &p.recs))
	return p
}

func (p *recordedPrometheus) provider(t *testing.T, scenario string) *metrics.PrometheusProvider {
	load, ok := scenarios[scenario]
	testza.AssertTrue(t, ok, scenario)
	load = "load 30s\n" + strings.TrimLeft(sortLines(load), "\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		num := func(k string) int64 { n, _ := strconv.ParseInt(q.Get(k), 10, 64); return n }
		e := evaluation{Load: load, Query: q.Get("query"), Start: num("start"), End: num("end"), Step: num("step"), Instant: strings.HasSuffix(r.URL.Path, "/query")}
		_, _ = w.Write(p.answer(t, e))
	}))
	t.Cleanup(srv.Close)
	provider, err := metrics.NewPrometheusProvider(srv.URL, nil)
	testza.AssertNoError(t, err)
	return provider
}

func (p *recordedPrometheus) answer(t *testing.T, e evaluation) []byte {
	rec := recording{Series: fmt.Sprintf("%x", sha256.Sum256([]byte(e.Load)))[:16], evaluation: e}
	rec.Load = ""
	for _, r := range p.recs {
		if r.Series == rec.Series && r.evaluation == rec.evaluation {
			return r.Response
		}
	}
	if !*record {
		t.Errorf("no recorded answer for %s\nrun: go test ./internal/metrics -run TestPromQL -args -record", e.Query)
		return nil
	}
	in, err := json.Marshal([]evaluation{e})
	testza.AssertNoError(t, err)
	cmd := exec.Command(p.evaluator)
	cmd.Stdin = bytes.NewReader(in)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		t.Errorf("evaluating %s: %v\n%s", e.Query, err, stderr.String())
		return nil
	}
	var out []json.RawMessage
	testza.AssertNoError(t, json.Unmarshal(raw, &out))
	rec.Response = out[0]
	p.recs = append(p.recs, rec)
	return out[0]
}

func (p *recordedPrometheus) save() {
	if !*record || p.t.Failed() {
		return
	}
	lines := make([]string, len(p.recs))
	for i, r := range p.recs {
		raw, err := json.Marshal(r)
		testza.AssertNoError(p.t, err)
		lines[i] = string(raw)
	}
	testza.AssertNoError(p.t, os.WriteFile(recordedFile, []byte("[\n"+strings.Join(lines, ",\n")+"\n]\n"), 0o644))
}

func sortLines(s string) string {
	lines := strings.Split(strings.Trim(s, "\n"), "\n")
	// Map iteration orders the node modes differently on every run.
	slices.Sort(lines)
	return strings.Join(lines, "\n") + "\n"
}

var (
	evalStart = time.Unix(600, 0)
	evalEnd   = time.Unix(1200, 0)
)

const evalStep = 5 * time.Minute

// values is each series' value at the end of the range, by its labels.
func values(series []metrics.TimeSeries) map[string]float64 {
	out := map[string]float64{}
	for _, s := range series {
		var name []string
		for k, v := range s.Labels {
			name = append(name, k+"="+v)
		}
		slices.Sort(name)
		last := s.Points[len(s.Points)-1].Value
		out[strings.Join(name, ",")] = float64(int64(last*1000+0.5)) / 1000
	}
	return out
}

func TestPromQL(t *testing.T) {
	prom := newRecordedPrometheus(t)
	defer prom.save()

	apiSets := []string{"api-7d9f8c6b5", "api-5c7b9d8f4"}
	n1 := []string{"n1", "10.0.0.1"}
	tests := []struct {
		scenario string
		resource string
		vars     map[string]string
		// want is a metric's series and their values.
		want map[string]map[string]float64
	}{
		{"containerd", "core.v1.pods", metrics.PodVars("shop", "web-0"), map[string]map[string]float64{
			"CPU Usage":    {"container=app": 0.2, "container=proxy": 0.1},
			"Memory Usage": {"container=app": 200, "container=proxy": 100},
		}},
		{"docker", "core.v1.pods", metrics.PodVars("shop", "web-0"), map[string]map[string]float64{
			"CPU Usage":    {"container=app": 0.2, "container=proxy": 0.1},
			"Memory Usage": {"container=app": 200, "container=proxy": 100},
		}},
		{"pod-level only", "core.v1.pods", metrics.PodVars("shop", "web-1"), map[string]map[string]float64{
			"CPU Usage":    {"pod=web-1": 0.1},
			"Memory Usage": {"pod=web-1": 50},
		}},
		{"scraped twice", "core.v1.pods", metrics.PodVars("shop", "web-0"), map[string]map[string]float64{
			"CPU Usage":    {"container=app": 0.2, "container=proxy": 0.1},
			"Memory Usage": {"container=app": 200, "container=proxy": 100},
		}},
		{"cpu limits", "core.v1.pods", metrics.PodVars("shop", "web-0"), map[string]map[string]float64{
			"CPU Throttling": {"container=app": 0.75},
		}},
		{"cpu limits, pod-level only", "core.v1.pods", metrics.PodVars("shop", "web-0"), map[string]map[string]float64{
			"CPU Throttling": {"pod=web-0": 0.1},
		}},
		{"restarted", "core.v1.pods", metrics.PodVars("shop", "web-0"), map[string]map[string]float64{
			"Memory Usage": {"container=app": 200},
		}},

		{"containerd", "core.v1.pods", metrics.PodVars("shop", `web-0"} or vector(1) #`), map[string]map[string]float64{
			"CPU Usage": {}, "Memory Usage": {}, "CPU Throttling": {},
		}},

		{"containerd", "namespace", metrics.PodVars("shop", ""), map[string]map[string]float64{
			"CPU Usage": {"": 0.3}, "Memory Usage": {"": 300},
		}},
		{"docker", "namespace", metrics.PodVars("shop", ""), map[string]map[string]float64{
			"CPU Usage": {"": 0.3}, "Memory Usage": {"": 300},
		}},
		{"mixed", "namespace", metrics.PodVars("shop", ""), map[string]map[string]float64{
			"CPU Usage": {"": 0.4}, "Memory Usage": {"": 350},
		}},
		{"scraped twice", "namespace", metrics.PodVars("shop", ""), map[string]map[string]float64{
			"CPU Usage": {"": 0.3}, "Memory Usage": {"": 300},
		}},

		{"mixed", "sparkline:core.v1.pods", metrics.PodVars("shop", ""), map[string]map[string]float64{
			"CPU":    {"namespace=shop,pod=web-0": 0.3, "namespace=shop,pod=web-1": 0.1},
			"Memory": {"namespace=shop,pod=web-0": 300, "namespace=shop,pod=web-1": 50},
		}},
		{"containerd", "sparkline:core.v1.pods", metrics.PodVars("", ""), map[string]map[string]float64{
			"CPU":    {"namespace=shop,pod=web-0": 0.3, "namespace=blog,pod=web-0": 1},
			"Memory": {"namespace=shop,pod=web-0": 300, "namespace=blog,pod=web-0": 7},
		}},

		{"similar names", "apps.v1.deployments", metrics.WorkloadVars("apps.v1.deployments", "shop", "api", apiSets), map[string]map[string]float64{
			"CPU Usage": {"namespace=shop,pod=api-7d9f8c6b5-x2x4z": 0.2, "namespace=shop,pod=api-5c7b9d8f4-b5c6d": 0.2},
		}},
		{"similar names", "apps.v1.statefulsets", metrics.WorkloadVars("apps.v1.statefulsets", "shop", "api", nil), map[string]map[string]float64{
			"CPU Usage": {"namespace=shop,pod=api-0": 0.2},
		}},
		{"similar names", "apps.v1.statefulsets", metrics.WorkloadVars("apps.v1.statefulsets", "shop", "my.app", nil), map[string]map[string]float64{
			"CPU Usage": {"namespace=shop,pod=my.app-0": 0.2},
		}},
		{"similar names", "apps.v1.daemonsets", metrics.WorkloadVars("apps.v1.daemonsets", "shop", "api", nil), map[string]map[string]float64{
			"CPU Usage": {"namespace=shop,pod=api-b5c6d": 0.2},
		}},

		{"nodes, chart prometheus", "core.v1.nodes", metrics.NodeVars("n1", n1), map[string]map[string]float64{
			"CPU Usage": {"node=n1": 0.5}, "Memory Usage": {"node=n1": 400},
		}},
		{"nodes, kube-prometheus-stack", "core.v1.nodes", metrics.NodeVars("n1", n1), map[string]map[string]float64{
			"CPU Usage": {"node=n1": 0.5}, "Memory Usage": {"node=n1": 400},
		}},
		{"nodes, kube-prometheus", "core.v1.nodes", metrics.NodeVars("n1", n1), map[string]map[string]float64{
			"CPU Usage": {"node=n1": 0.5}, "Memory Usage": {"node=n1": 400},
		}},
		{"nodes, kube-prometheus", "sparkline:core.v1.nodes", nil, map[string]map[string]float64{
			"CPU":    {"instance=n1": 0.5, "instance=n2": 1, "instance=n10": 3},
			"Memory": {"instance=n1": 400, "instance=n2": 700, "instance=n10": 900},
		}},
		{"nodes, chart prometheus", "sparkline:core.v1.nodes", nil, map[string]map[string]float64{
			"CPU":    {"instance=10.0.0.1:9100,node=n1": 0.5, "instance=10.0.0.2:9100,node=n2": 1},
			"Memory": {"instance=10.0.0.1:9100,node=n1": 400, "instance=10.0.0.2:9100,node=n2": 700},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.resource+", "+tt.scenario, func(t *testing.T) {
			got, err := prom.provider(t, tt.scenario).QueryBuiltinRange(context.Background(), tt.resource, tt.vars, evalStart, evalEnd, evalStep)
			testza.AssertNoError(t, err)
			for _, m := range got {
				if want, ok := tt.want[m.Name]; ok {
					testza.AssertEqual(t, want, values(m.Series), m.Name)
				}
			}
		})
	}

	// A plugin's templates quote the name as they like, and may use it in a
	// regular expression.
	hostile := `web-0"'` + "`" + `\} or vector(1) #`
	for _, tt := range []struct {
		template, name string
		want           map[string]float64
	}{
		{`sum(container_memory_working_set_bytes{namespace="{{namespace}}", pod="{{name}}", container="app"})`, "web-0", map[string]float64{"": 200}},
		{`sum(container_memory_working_set_bytes{namespace='{{namespace}}', pod=~'{{name}}|x', container="app"})`, "web-0", map[string]float64{"": 200}},
		{`sum(container_memory_working_set_bytes{pod=~"{{name}}", container="app", namespace="shop"})`, "web.0", map[string]float64{"": 200}},
		{`container_memory_working_set_bytes{pod="{{name}}"}`, hostile, map[string]float64{}},
		{`container_memory_working_set_bytes{pod='{{name}}'}`, hostile, map[string]float64{}},
		{"container_memory_working_set_bytes{pod=`{{name}}`}", hostile, map[string]float64{}},
	} {
		t.Run("template "+tt.template+" "+tt.name, func(t *testing.T) {
			query := metrics.SubstituteVars(tt.template, metrics.PodVars("shop", tt.name))
			got, err := prom.provider(t, "containerd").QueryRange(context.Background(), query, evalStart, evalEnd, evalStep)
			testza.AssertNoError(t, err)
			testza.AssertEqual(t, tt.want, values(got))
		})
	}
}
