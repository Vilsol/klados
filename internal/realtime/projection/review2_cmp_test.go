package projection_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
)

// Second review. This file uses nothing main lacks, so the same file runs in
// a tree of main: the two outputs are compared.

func benchPodTB(b testing.TB) *unstructured.Unstructured {
	for _, f := range loadFixtures(b) {
		if f.GVR == "core.v1.pods" {
			return decode(b, f.Object)
		}
	}
	b.Fatal("no pod fixture")
	return nil
}

type review2Source struct{ sinks chan realtime.Sink }

func (s *review2Source) Run(ctx context.Context, sink realtime.Sink) {
	s.sinks <- sink
	<-ctx.Done()
}

// 100,000 pods through a Store with the real Projector, enrichers and
// descriptors: what a user waits for.
func BenchmarkReview2Load100kPods(b *testing.B) {
	review2Only(b)
	reg, enr := builtins(b)
	const n, chunk = 100_000, 5_000
	for range b.N {
		b.StopTimer()
		ctx := context.Background()
		p := projection.New(ctx, projection.Options{Descriptor: descriptorsOf(reg), Enrichers: enr})
		src := &review2Source{sinks: make(chan realtime.Sink, 1)}
		stores := store.New(ctx, store.Config{Info: realtimetest.NewClusterInfo(), Projector: p, Budget: -1,
			Sources: func(realtime.SourceKey, realtime.LoadStep) (realtime.Source, error) { return src, nil }})
		acquired, release, err := stores.Acquire(ctx, realtime.SourceKey{Context: "c", GVR: "core.v1.pods"})
		if err != nil {
			b.Fatal(err)
		}
		st, sink := acquired.(*store.Store), <-src.sinks
		tmpl := benchPodTB(b)
		runtime.GC()
		for start := 0; start < n; start += chunk {
			b.StopTimer()
			objs := make([]*unstructured.Unstructured, chunk)
			for i := range objs {
				o := tmpl.DeepCopy()
				o.SetName(fmt.Sprintf("web-%06d", start+i))
				o.SetUID(types.UID(fmt.Sprintf("uid-%d", start+i)))
				o.SetResourceVersion(fmt.Sprint(start + i + 1))
				objs[i] = o
			}
			b.StartTimer()
			for _, o := range objs {
				sink.Upsert(o)
			}
			for st.Len() < start+chunk {
				time.Sleep(50 * time.Microsecond)
			}
		}
		b.StopTimer()
		release()
		stores.Close()
	}
}

// Every built-in kind, with its overview fields and actions, as a mixed ingest.
func BenchmarkReview2AllKinds(b *testing.B) {
	review2Only(b)
	reg, enr := builtins(b)
	p := projection.New(context.Background(), projection.Options{Descriptor: descriptorsOf(reg), Enrichers: enr})
	type job struct {
		gvr  string
		cols *realtime.ColumnSet
		obj  *unstructured.Unstructured
	}
	var jobs []job
	for _, f := range loadFixtures(b) {
		d, _ := reg.Get(f.GVR)
		release, err := p.Require(f.GVR, onDemandIDs(d))
		if err != nil {
			b.Fatal(err)
		}
		defer release()
		jobs = append(jobs, job{f.GVR, p.Columns(f.GVR), decode(b, f.Object)})
	}
	b.ResetTimer()
	for b.Loop() {
		for _, j := range jobs {
			p.Project("", j.gvr, j.cols, j.obj, nil)
		}
	}
}

func review2Objects() map[string]map[string]any {
	many := func(n int, f func(i int) any) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = f(i)
		}
		return out
	}
	data := map[string]any{}
	for i := range 40 {
		data[fmt.Sprintf("file-%02d.conf", i)] = strings.Repeat(fmt.Sprintf("key%d = value\n", i), 1_800)
	}
	keys := map[string]any{}
	for i := range 900 {
		keys[fmt.Sprintf("example.com/annotation-%04d", i)] = strings.Repeat("v", 200)
	}
	meta := func(ann map[string]any) map[string]any {
		return map[string]any{"name": "obj-1", "namespace": "prod", "creationTimestamp": "2024-01-01T00:00:00Z", "labels": map[string]any{"app": "web", "tier": "front"}, "annotations": ann, "ownerReferences": []any{map[string]any{"kind": "ReplicaSet", "name": "web", "controller": true}}}
	}
	return map[string]map[string]any{
		"configmap1MB": {"apiVersion": "v1", "kind": "ConfigMap", "metadata": meta(map[string]any{}), "data": data},
		"annotated":    {"apiVersion": "v1", "kind": "ConfigMap", "metadata": meta(map[string]any{"last-applied": strings.Repeat(`{"a":1},`, 30_000), "x": "y"}), "data": keys},
		"crd600hosts": {"apiVersion": "example.com/v1", "kind": "Route", "metadata": meta(map[string]any{}), "spec": map[string]any{
			"hosts": many(600, func(i int) any { return fmt.Sprintf("host-%04d.example.com", i) }),
			"rules": many(600, func(i int) any {
				return map[string]any{"host": fmt.Sprintf("host-%04d.example.com", i), "weight": int64(i % 7), "paths": []any{map[string]any{"path": "/", "backend": "b"}}}
			})}},
		"pod200": {"apiVersion": "v1", "kind": "Pod", "metadata": meta(map[string]any{}),
			"spec": map[string]any{"nodeName": "n1", "containers": many(200, func(i int) any {
				return map[string]any{"name": fmt.Sprintf("c%d", i), "image": fmt.Sprintf("registry.example.com:5000/team/app-%d:v1.2.%d", i, i), "resources": map[string]any{"requests": map[string]any{"cpu": "250m", "memory": "128Mi"}}, "env": many(20, func(j int) any { return map[string]any{"name": fmt.Sprintf("E%d", j), "value": "x"} })}
			})},
			"status": map[string]any{"phase": "Running", "conditions": many(12, func(i int) any { return map[string]any{"type": fmt.Sprintf("C%d", i), "status": "True"} }),
				"containerStatuses": many(200, func(i int) any {
					return map[string]any{"name": fmt.Sprintf("c%d", i), "ready": i%5 != 0, "restartCount": int64(i % 4), "state": map[string]any{"running": map[string]any{"startedAt": "2024-01-01T00:00:00Z"}}}
				})}},
	}
}

// Honest columns.
var review2Exprs = map[string][]string{
	"configmap1MB": {
		"size(data)", "data.size() > 0 ? 'yes' : 'no'", "data.map(k, k).join(', ')", "data.map(k, size(data[k])).size()", "data.exists(k, k.endsWith('.conf'))",
		"data.exists(k, data[k].contains('nothing'))", "data.filter(k, data[k].size() > 100).size()", "data == {}", "data != {}", "has(data) && data != {}",
		"data['file-01.conf'].split('\\n').size()", "data['file-01.conf'].split('\\n')[0]", "data['file-01.conf'].substring(0, 40)", "data['file-01.conf'].lowerAscii().contains('error')",
		"data['file-01.conf'].matches('(?m)^key[0-9]+ = v')", "data.map(k, data[k].split('\\n').size()).size()", "data.all(k, data[k].matches('^[a-z0-9 =\\n]*$'))", "data.map(k, data[k].substring(0, 20)).join(' ')",
		"data", "data.map(k, data[k])", "metadata == {}", "data.map(k, k + ': ' + string(size(data[k]))).join(', ')", "data.exists(k, data[k] == data['file-39.conf'])",
	},
	"annotated": {
		"size(data)", "data.map(k, k).size()", "data.filter(k, k.startsWith('example.com/')).size()", "data.map(k, k + '=' + data[k]).size()", "data.map(k, k).join(',')", "data.exists(k, data[k] == 'x')",
		"metadata.annotations['last-applied'].size()", "metadata.annotations['last-applied'].contains('kubectl')", "metadata.annotations.map(k, k + '=' + metadata.annotations[k]).join(', ')",
		"metadata.annotations['last-applied'].replace('a', 'b').size()", "metadata.annotations['last-applied'].substring(0, 80)", "metadata.annotations['last-applied'].matches('\"b\":[0-9]+')", "metadata.annotations.exists(k, k == 'x')",
	},
	"crd600hosts": {
		"spec.hosts.join(', ')", "spec.hosts.size()", "spec.hosts[0]", "spec.hosts", "spec.rules", "'host-0500.example.com' in spec.hosts", "spec.hosts.exists(h, h.startsWith('host-0100'))", "spec.hosts.filter(h, h.endsWith('.com')).size()",
		"spec.rules.map(r, r.host).join(', ')", "spec.rules.map(r, r.host)", "spec.hosts == []", "spec.hosts != []", "spec.rules == []", "spec.rules.exists(r, r.weight > 5)", "spec.rules.all(r, has(r.host))", "spec.rules.map(r, size(r.paths)).size()", "spec == {}", "spec.hosts + spec.hosts",
		"spec.rules.filter(r, r.host in spec.hosts).size()", "spec.rules.filter(r, r.weight == 3).map(r, r.host)",
	},
	"pod200": {
		"spec.containers.map(c, c.image).join(', ')", "spec.containers.map(c, c.name + '=' + c.image)", "status.containerStatuses.filter(c, c.ready).size()", "string(status.containerStatuses.filter(c, c.ready).size()) + '/' + string(size(status.containerStatuses))",
		"status.containerStatuses.all(c, c.ready)", "status.containerStatuses.map(c, c.restartCount)", "controllerRef(metadata)", "health(status)", "status.conditions.exists(c, c.type == 'C5' && c.status == 'True')", "status.conditions.filter(c, c.status != 'True').map(c, c.type).join(', ')",
		"spec.containers.map(c, c.env.size()).size()", "spec.containers", "status == {}", "spec == status", "status.containerStatuses == []", "metadata.labels == {'app': 'web', 'tier': 'front'}", "metadata.labels.map(k, k + '=' + metadata.labels[k]).join(',')",
		"spec.containers.map(c, c.image.split(':')[0]).join(' ')", "spec.containers.exists(c, c.env.exists(e, e.name == 'E19'))",
	},
}

// TestReview2Dump writes every value to $REVIEW2_DUMP.
func TestReview2Dump(t *testing.T) {
	review2Only(t)
	path := os.Getenv("REVIEW2_DUMP")
	if path == "" {
		t.Skip()
	}
	p := projection.New(context.Background(), projection.Options{})
	out := map[string]string{}
	for name, obj := range review2Objects() {
		gvr := "example.com.v1." + name
		for _, e := range review2Exprs[name] {
			id := "cel:" + e
			release, err := p.Require(gvr, []string{id})
			if err != nil {
				out[name+" "+e] = "compile: " + err.Error()
				continue
			}
			cols := p.Columns(gvr)
			i, _ := cols.Index(id)
			v := render(p.Project("", gvr, cols, &unstructured.Unstructured{Object: obj}, nil)[i])
			if len(v) > 200 {
				v = fmt.Sprintf("%.60s… %d bytes %x", v, len(v), review2Hash(v))
			}
			out[name+" "+e] = v
			release()
		}
	}
	raw, _ := json.MarshalIndent(out, "", " ")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func review2Hash(s string) uint64 {
	h := uint64(14695981039346656037)
	for i := range len(s) {
		h = (h ^ uint64(s[i])) * 1099511628211
	}
	return h
}

func BenchmarkReview2Expr(b *testing.B) {
	review2Only(b)
	p := projection.New(context.Background(), projection.Options{})
	for name, obj := range review2Objects() {
		gvr := "example.com.v1." + name
		for _, e := range review2Exprs[name] {
			release, err := p.Require(gvr, []string{"cel:" + e})
			if err != nil {
				continue
			}
			cols := p.Columns(gvr)
			b.Run(name+"/"+strings.ReplaceAll(e, " ", ""), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					p.Project("", gvr, cols, &unstructured.Unstructured{Object: obj}, nil)
				}
			})
			release()
		}
	}
}

// review2Only: the tests of the second review run with KLADOS_REVIEW=1. One
// that fails shows a defect; some only log.
func review2Only(t testing.TB) {
	if os.Getenv("KLADOS_REVIEW") == "" {
		t.Skip("KLADOS_REVIEW is not set")
	}
}
