package projection_test

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/resource"
)

// corpusExprs are expressions no descriptor holds: ones that fail to compile
// for every reason the Projector meets, and edge cases of the environment
// (free identifiers that collide with type names, namespaced functions,
// optionals, deep nesting).
var corpusExprs = []string{
	"",
	"spec.",
	"spec.x +",
	"(spec.x",
	"spec.x ? 1",
	"'unterminated",
	"spec.x == 1 == 2",
	"undefinedFn(spec.x)",
	"spec.x.undefinedMember()",
	"spec.items.size(1)",
	"size()",
	"1 + 'a'",
	"'a' - 'b'",
	"int('x', 1)",
	"spec.items.map(1, x)",
	"spec.items.all(x)",
	"has(spec)",
	"has(spec.x.y)",
	"type",
	"type == 'Warning'",
	"int",
	"string(spec.replicas)",
	"strings.quote(metadata.name)",
	"optional.of(spec.x).orValue('none')",
	"optional.none().hasValue()",
	"spec.?x.orValue(spec.?y.orValue('dflt'))",
	"spec[?'replicas'].orValue(0)",
	"cel.bind(r, spec.replicas, r * 2)",
	"'%s/%d'.format([metadata.name, spec.replicas])",
	"metadata.name.split('-').join('+')",
	"metadata.name.upperAscii()",
	"metadata.name.reverse()",
	"metadata.name.indexOf('w')",
	"metadata.name.matches('^w')",
	"spec.items.exists(i, has(i.id))",
	"spec.items.filter(i, has(i.name)).map(i, i.name)",
	"spec.items.exists_one(i, has(i.id))",
	"[1, 2, 3].map(x, x * spec.replicas)",
	"{'a': spec.replicas}",
	"timestamp('2026-01-02T03:04:05Z')",
	"timestamp(metadata.name)",
	"duration('90s')",
	"metadata.creationTimestamp",
	"dyn(spec.replicas) + 1.0",
	"spec.replicas / 0",
	"controllerRef(metadata)",
	"health(status)",
	"health(spec)",
	"((((((((((((((((((((spec.replicas))))))))))))))))))))",
	"spec.replicas + spec.replicas + spec.replicas + spec.replicas + spec.replicas + spec.replicas + spec.replicas + spec.replicas + spec.replicas + spec.replicas",
	"[[[[[[[[[[[[[[[[[[[[1]]]]]]]]]]]]]]]]]]]]",
	"plugins.x.y",
	"apiVersion + '/' + kind",
	"self",
	"self.metadata.name",
}

type corpusEntry struct {
	Compile string            `json:"compile"`
	Cells   map[string]string `json:"cells,omitempty"`
}

// corpusObjects are the CRD fixture objects of the discovery golden, every
// representative object of a built-in kind, and the same pod stripped to its
// metadata.
func corpusObjects(t *testing.T) map[string]*unstructured.Unstructured {
	raw, err := os.ReadFile("../../resource/testdata/discovery_descriptors.json")
	testza.AssertNoError(t, err)
	var f struct {
		Objects map[string]map[string]any `json:"objects"`
	}
	testza.AssertNoError(t, json.Unmarshal(raw, &f))
	out := map[string]*unstructured.Unstructured{}
	for name, obj := range f.Objects {
		b, err := json.Marshal(obj)
		testza.AssertNoError(t, err)
		u := &unstructured.Unstructured{}
		if err := u.UnmarshalJSON(b); err != nil {
			// UnmarshalJSON needs a kind; the fixture objects are plain maps.
			testza.AssertNoError(t, json.Unmarshal(b, &u.Object))
		}
		out["crd/"+name] = u
	}
	pod := benchPodT(t)
	out["pod"] = pod
	out["pod/metadata"] = &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": pod.Object["metadata"]}}
	return out
}

func benchPodT(t *testing.T) *unstructured.Unstructured {
	for _, f := range loadFixtures(t) {
		if f.GVR == "core.v1.pods" {
			return decode(t, f.Object)
		}
	}
	t.Fatal("no pod fixture")
	return nil
}

func compileResult(expr string) string {
	if err := projection.CheckExpr(expr); err != nil {
		return err.Error()
	}
	return "ok"
}

// projectDescriptor evaluates every cell of d (columns, inputs, sort cells,
// overview fields, actions) on every object.
func projectDescriptor(t *testing.T, d *resource.Descriptor, objs map[string]*unstructured.Unstructured) map[string]map[string]string {
	p := projection.New(context.Background(), projection.Options{Descriptor: func(string) *resource.Descriptor { return d }})
	release, err := p.Require(d.GVR(), onDemandIDs(d))
	testza.AssertNoError(t, err)
	defer release()
	cols := p.Columns(d.GVR())
	out := map[string]map[string]string{}
	for name, obj := range objs {
		cells := p.Project("", d.GVR(), cols, obj.DeepCopy(), nil)
		row := map[string]string{}
		for i, id := range cols.IDs {
			row[id] = render(cells[i])
		}
		out[name] = row
	}
	return out
}

func descriptorExprs(d *resource.Descriptor) []string {
	var out []string
	for _, c := range d.Columns {
		out = append(out, c.Expr)
		if c.SortExpr != "" {
			out = append(out, c.SortExpr)
		}
		for _, k := range slices.Sorted(maps.Keys(c.Inputs)) {
			out = append(out, c.Inputs[k])
		}
	}
	for _, f := range d.OverviewFields {
		out = append(out, f.Expr)
	}
	for _, a := range d.Actions {
		out = append(out, a.DisabledWhen)
	}
	return out
}

func buildCorpus(t *testing.T) map[string]any {
	objs := corpusObjects(t)

	compile := map[string]string{}
	for _, d := range resource.BuiltinDescriptors() {
		for _, e := range descriptorExprs(d) {
			compile[e] = compileResult(e)
		}
	}

	crds := map[string]any{}
	raw, err := os.ReadFile("../../resource/testdata/discovery_descriptors.json")
	testza.AssertNoError(t, err)
	var f struct {
		Cases []struct {
			Name  string              `json:"name"`
			Input cluster.APIResource `json:"input"`
		} `json:"cases"`
		JSONPaths  []struct{ Expr string } `json:"jsonPaths"`
		ScalePaths []struct{ Expr string } `json:"scalePaths"`
	}
	testza.AssertNoError(t, json.Unmarshal(raw, &f))
	for _, c := range f.Cases {
		derived := resource.NewDiscoveryDescriptors(projection.CheckExpr)
		derived.Update("c", []cluster.APIResource{c.Input})
		d := derived.Get(c.Input.GVR)
		testza.AssertNotNil(t, d, c.Name)
		for _, e := range descriptorExprs(d) {
			compile[e] = compileResult(e)
		}
		crds[c.Name] = projectDescriptor(t, d, objs)
	}
	var extra []string
	for _, p := range f.JSONPaths {
		extra = append(extra, p.Expr)
	}
	for _, p := range f.ScalePaths {
		extra = append(extra, p.Expr)
	}
	extra = append(extra, corpusExprs...)

	exprs := map[string]corpusEntry{}
	adhoc := &resource.Descriptor{Group: "corpus.klados.dev", Version: "v1", Resource: "things"}
	for _, e := range extra {
		exprs[e] = corpusEntry{Compile: compileResult(e)}
	}
	for i, e := range slices.Sorted(maps.Keys(exprs)) {
		adhoc.Columns = append(adhoc.Columns, resource.Column{Name: "c" + string(rune('A'+i/26)) + string(rune('a'+i%26)), Expr: e})
	}
	cells := projectDescriptor(t, adhoc, objs)
	for _, c := range adhoc.Columns {
		entry := exprs[c.Expr]
		entry.Cells = map[string]string{}
		for obj, row := range cells {
			entry.Cells[obj] = row[c.Name]
		}
		exprs[c.Expr] = entry
	}
	return map[string]any{"compile": compile, "crdDescriptors": crds, "expressions": exprs}
}

// TestExpressionCorpusGolden pins the compile outcome (with its message) of
// every built-in and CRD-derived expression and of a corpus of failing and
// edge-case ones, and the cells of every CRD fixture descriptor and corpus
// expression on the fixture objects. Captured before the shared CEL
// environment (internal/celenv) replaced the Projector's own: a change of
// environment must leave this file as it is. Run with -update to rewrite.
func TestExpressionCorpusGolden(t *testing.T) {
	got, err := json.MarshalIndent(buildCorpus(t), "", "  ")
	testza.AssertNoError(t, err)
	got = append(got, '\n')
	const file = "testdata/corpus_golden.json"
	if *update {
		testza.AssertNoError(t, os.WriteFile(file, got, 0o644))
		return
	}
	want, err := os.ReadFile(file)
	testza.AssertNoError(t, err)
	if string(want) != string(got) {
		var w, g map[string]any
		testza.AssertNoError(t, json.Unmarshal(want, &w))
		testza.AssertNoError(t, json.Unmarshal(got, &g))
		diffJSON(t, "", w, g)
		t.Fatal("corpus golden mismatch; rerun with -update if intended")
	}
}

func diffJSON(t *testing.T, path string, want, got any) {
	wm, wok := want.(map[string]any)
	gm, gok := got.(map[string]any)
	if wok && gok {
		keys := map[string]bool{}
		for k := range wm {
			keys[k] = true
		}
		for k := range gm {
			keys[k] = true
		}
		for _, k := range slices.Sorted(maps.Keys(keys)) {
			diffJSON(t, path+"/"+k, wm[k], gm[k])
		}
		return
	}
	w, _ := json.Marshal(want)
	g, _ := json.Marshal(got)
	if string(w) != string(g) {
		t.Errorf("%s: golden %s, got %s", path, w, g)
	}
}
