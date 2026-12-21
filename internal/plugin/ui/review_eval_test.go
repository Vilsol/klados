package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/cel-go/cel"

	"github.com/Vilsol/klados/internal/celenv"
)

func reviewEval(t *testing.T, tm *Template, b *Bindings, deadline time.Duration) (*Result, time.Duration, uint64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	before := ms.TotalAlloc
	start := time.Now()
	r := Evaluate(ctx, tm, b)
	took := time.Since(start)
	runtime.ReadMemStats(&ms)
	return r, took, ms.TotalAlloc - before
}

// Lists that share their elements grow exponentially when converted.
func TestReviewSharedListConversion(t *testing.T) {
	review(t)
	for _, n := range []int{14, 16, 18, 20} {
		var b strings.Builder
		b.WriteString("let:\n  a0: \"[1, 1]\"\n")
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, "  a%d: \"[let.a%d, let.a%d]\"\n", i, i-1, i-1)
		}
		fmt.Fprintf(&b, "blocks:\n  - code: \"let.a%d\"\n", n)
		tm := tmpl(t, "detailTab", "core.v1.pods", b.String())
		r, took, alloc := reviewEval(t, tm, baseBindings(), 20*time.Millisecond)
		t.Logf("%d let names: %s under a 20 ms deadline, %d MiB allocated, cost %d, tooExpensive %v", n+1, took, alloc>>20, r.Cost, r.TooExpensive)
	}
}

func TestReviewSharedListEquality(t *testing.T) {
	review(t)
	for _, n := range []int{16, 18, 20, 22} {
		var b strings.Builder
		b.WriteString("let:\n  a0: \"[1, 1]\"\n  b0: \"[1, 1]\"\n")
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, "  a%d: \"[let.a%d, let.a%d]\"\n  b%d: \"[let.b%d, let.b%d]\"\n", i, i-1, i-1, i, i-1, i-1)
		}
		fmt.Fprintf(&b, "blocks:\n  - text: \"${let.a%d == let.b%d}\"\n", n, n)
		tm := tmpl(t, "detailTab", "core.v1.pods", b.String())
		r, took, _ := reviewEval(t, tm, baseBindings(), 20*time.Millisecond)
		t.Logf("%d levels: %s under a 20 ms deadline, cost %d, tooExpensive %v", n+1, took, r.Cost, r.TooExpensive)
	}
}

func TestReviewUninterruptibleCalls(t *testing.T) {
	review(t)
	big := strings.Repeat("a", 200_000)
	for name, expr := range map[string]string{
		"matches":    `spec.big.matches('(.?){1000}b')`,
		"indexOf":    `spec.big.indexOf(spec.big.substring(100000) + 'b')`,
		"quantity":   `byteCount('1e30000000')`,
		"fromYaml":   `fromYaml(spec.bomb).size()`,
		"extractAll": `regex.extractAll(spec.big, '(.?){1000}b').size()`,
	} {
		tm := tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - repeat: \"["+expr+"]\"\n    blocks: [{text: \"${string(item)}\"}]\n")
		o := baseBindings()
		o.Object["spec"] = map[string]any{"big": big, "bomb": yamlBomb()}
		r, took, alloc := reviewEval(t, tm, o, 20*time.Millisecond)
		msg := ""
		if r.Model != nil && len(r.Model.Blocks) > 0 {
			msg = cutString(r.Model.Blocks[0].Error, 200)
		}
		t.Logf("%s: %s under a 20 ms deadline, %d MiB allocated, cost %d, tooExpensive %v, %s", name, took, alloc>>20, r.Cost, r.TooExpensive, msg)
	}
}

func yamlBomb() string {
	var b strings.Builder
	b.WriteString("a: &a [1,1,1,1,1,1,1,1,1,1]\n")
	prev := "a"
	for _, k := range []string{"b", "c", "d", "e"} {
		fmt.Fprintf(&b, "%s: &%s [%s]\n", k, k, strings.TrimSuffix(strings.Repeat("*"+prev+",", 10), ","))
		prev = k
	}
	return b.String()
}

// Splitting is charged 1 however long the string.
func TestReviewSplitMemory(t *testing.T) {
	review(t)
	tm := tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - repeat: \"lists.range(60).map(i, spec.big.split(''))\"\n    max: 1\n    blocks: [{text: \"${index}\"}]\n")
	b := baseBindings()
	b.Object["spec"] = map[string]any{"big": strings.Repeat("a", 1_000_000)}
	r, took, alloc := reviewEval(t, tm, b, 20*time.Millisecond)
	t.Logf("60 splits of 1 MB under a 20 ms deadline: %s, %d MiB allocated, cost %d, tooExpensive %v", took, alloc>>20, r.Cost, r.TooExpensive)
}

func modelSize(t *testing.T, r *Result) int {
	t.Helper()
	js, err := json.Marshal(r.Model)
	if err != nil {
		t.Errorf("the model does not serialise: %v", err)
	}
	return len(js)
}

// Strings the running count never sees put the model far past 512 KiB.
func TestReviewModelSizeLeaks(t *testing.T) {
	review(t)
	big := strings.Repeat("a", 100_000)
	points := make([]any, 10_000)
	for i := range points {
		points[i] = map[string]any{"t": int64(i), "v": 0.123456789}
	}
	series := strings.TrimSuffix(strings.Repeat("{label: s, data: spec.points}, ", 8), ", ")
	for name, body := range map[string]string{
		"sortBy":         "blocks:\n  - table:\n      rows: lists.range(200)\n      columns: [{label: A, value: {number: row}, sortBy: spec.big}]\n",
		"navigateParams": "blocks:\n  - repeat: lists.range(50)\n    blocks:\n      - actions: [{label: A, dialog: d, params: {x: spec.big}}]\ndialogs: {d: {title: D, blocks: [{text: x}]}}\n",
		"blockError":     "blocks:\n  - repeat: lists.range(50)\n    blocks: [{text: \"${regex.replace('a', '(' + spec.big, '')}\"}]\n",
		"chart":          "blocks:\n  - chart: {series: [" + series + "]}\n",
		"refNamespace":   "blocks:\n  - fields: {items: [{label: A, value: {ref: \"{'gvr': 'core.v1.pods', 'name': 'x', 'namespace': spec.huge}\"}}]}\n",
	} {
		tm := tmpl(t, "detailTab", "core.v1.pods", body)
		b := baseBindings()
		b.Object["spec"] = map[string]any{"big": big, "points": points, "huge": strings.Repeat("n", 1_000_000)}
		r, _, _ := reviewEval(t, tm, b, time.Hour)
		if r.Model == nil {
			t.Errorf("%s: no model: %s", name, r.Message)
			continue
		}
		if n := modelSize(t, r); n > MaxModelBytes {
			t.Errorf("%s: the model is %d KiB, limit %d KiB, notices %q", name, n>>10, MaxModelBytes>>10, r.Model.Notices)
		} else {
			t.Logf("%s: %d KiB %.300s", name, n>>10, jsonOf(t, r.Model))
		}
	}
}

// One NaN makes the whole model unserialisable.
func TestReviewNaN(t *testing.T) {
	review(t)
	for name, body := range map[string]string{
		"number":    "blocks:\n  - text: fine\n  - fields: {items: [{label: Used, value: {number: \"double(spec.used) / double(spec.total)\"}}]}\n",
		"sparkline": "blocks:\n  - text: fine\n  - fields: {items: [{label: Used, value: {sparkline: {series: \"[double(spec.used) / double(spec.total)]\"}}}]}\n",
		"meter":     "blocks:\n  - text: fine\n  - fields: {items: [{label: Used, value: {meter: {value: \"1.0 / double(spec.total)\", max: \"1.0\"}}}]}\n",
		"sortBy":    "blocks:\n  - table: {rows: \"[1]\", columns: [{label: A, value: {number: row}, sortBy: \"0.0 / 0.0\"}]}\n",
		"param":     "blocks:\n  - actions: [{label: A, dialog: d, params: {x: \"0.0 / 0.0\"}}]\ndialogs: {d: {title: D, blocks: [{text: x}]}}\n",
	} {
		tm := tmpl(t, "detailTab", "core.v1.pods", body)
		b := baseBindings()
		b.Object["spec"] = map[string]any{"used": int64(0), "total": int64(0)}
		r, _, _ := reviewEval(t, tm, b, time.Hour)
		if _, err := json.Marshal(r.Model); err != nil {
			t.Errorf("%s: the whole panel is lost: %v (diagnostics %v)", name, err, r.Diagnostics)
		} else {
			t.Logf("%s ok: %s", name, jsonOf(t, r.Model))
		}
	}
}

// Map keys that print alike collapse in Go's map order.
func TestReviewKeyCollision(t *testing.T) {
	review(t)
	for name, expr := range map[string]string{"native": "{1: 'int', '1': 'string'}", "toJson": "toJson({1: 'int', '1': 'string'})", "toYaml": "toYaml({1: 'int', '1': 'string'})"} {
		tm := tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - code: \""+expr+"\"\n")
		seen := map[string]int{}
		for range 200 {
			r, _, _ := reviewEval(t, tm, baseBindings(), time.Hour)
			seen[r.Model.Blocks[0].Text]++
		}
		if len(seen) > 1 {
			t.Errorf("%s: %d models for one input: %v", name, len(seen), seen)
		}
	}
}

func TestReviewSelectorTruncationOrder(t *testing.T) {
	review(t)
	tm := tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - code: spec.fill\n  - logs: {selector: {namespace: \"'a'\", labels: spec.labels}}\n")
	b := baseBindings()
	b.Object["spec"] = map[string]any{"fill": strings.Repeat("a", 490_000), "labels": map[string]any{"a": strings.Repeat("1", 5000), "b": strings.Repeat("2", 5000), "c": strings.Repeat("3", 5000)}}
	seen := map[string]bool{}
	for range 50 {
		r, _, _ := reviewEval(t, tm, b, time.Hour)
		seen[jsonOf(t, r.Model)] = true
	}
	if len(seen) > 1 {
		t.Errorf("%d models for one input", len(seen))
	}
}

// The static check and the evaluator read different things from a map.
func TestReviewRefKindBypass(t *testing.T) {
	review(t)
	secretKind := fakeKinds{"/Secret": "core.v1.secrets"}
	for name, expr := range map[string]string{
		"object shape":  "{'gvr': 'core.v1.pods', 'apiVersion': 'v1', 'kind': 'ClusterRoleBinding', 'metadata': {'name': 'admin'}}",
		"computed key":  "{'gvr': 'core.v1.pods', 'gv' + 'r': 'rbac.authorization.k8s.io.v1.clusterrolebindings', 'name': 'admin'}",
		"duplicate key": "{'gvr': 'core.v1.pods', 'gvr': 'rbac.authorization.k8s.io.v1.clusterrolebindings', 'name': 'admin'}",
	} {
		src := podTab + "blocks:\n  - actions: [{label: Delete, delete: {}, target: \"" + expr + "\"}]\n"
		set, _ := reviewLoad(t, src)
		if len(set.Templates) != 1 {
			t.Logf("%s: refused: %s", name, problemLines(set.Problems))
			continue
		}
		b := baseBindings()
		b.Kinds = secretKind
		r, _, _ := reviewEval(t, set.Templates[0], b, time.Hour)
		t.Errorf("%s: loads with only pods declared; the model's target is %s", name, jsonOf(t, r.Model.Blocks[0].Actions[0]))
	}
}

type fakeKinds map[string]string

func (k fakeKinds) Resolve(group, kind string) (string, bool) {
	g, ok := k[group+"/"+kind]
	return g, ok
}
func (k fakeKinds) Served(string) bool { return true }

func TestReviewApplyKindBypass(t *testing.T) {
	review(t)
	js := strings.Replace(evalManifest, `{"group": "apps"`, `{"group": "", "version": "v1", "resource": "configmaps", "verbs": ["create"]}, {"group": "apps"`, 1)
	expr := "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'ki' + 'nd': 'Secret', 'metadata': {'name': 'x'}}"
	set := loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": podTab + "blocks:\n  - actions: [{label: Create, apply: {object: \"" + expr + "\"}}]\n"}), manifest(t, js))
	if len(set.Templates) != 1 {
		t.Logf("refused: %s", problemLines(set.Problems))
		return
	}
	e := set.Templates[0].Exprs["/blocks/0/actions/0/apply/object"]
	v, _, err := e.Program.Eval(context.Background(), cel.NoVars())
	if err != nil {
		t.Fatal(err)
	}
	n, _ := celenv.ToNative(v, nativeScalar)
	t.Errorf("loads with only create on configmaps; the object evaluates to %s", jsonOf(t, n))
}

func TestReviewOtherPluginsOutput(t *testing.T) {
	review(t)
	for name, body := range map[string]string{
		"panel": "blocks:\n  - text: \"${self.plugins.other.token}\"\n",
		"cell":  "blocks:\n  - table: {view: {gvr: core.v1.pods}, columns: [{label: A, value: {text: self.plugins.other.token}}, {label: B, value: {text: row.plugins.other.token}}]}\n",
	} {
		set, _ := reviewLoad(t, podTab+body)
		if len(set.Templates) == 1 {
			t.Errorf("%s: loads although it reads plugins.other", name)
		} else {
			t.Logf("%s: refused: %s", name, problemLines(set.Problems))
		}
	}
}

func TestReviewDuplicateActionIDs(t *testing.T) {
	review(t)
	for name, acts := range map[string]string{
		"same id":     "[{id: x, label: Refresh, refresh: true}, {id: x, label: Delete, delete: {}}]",
		"same label":  "[{label: Go, open: self}, {label: Go, delete: {}}]",
		"non latin":   "[{label: 更新, refresh: true}, {label: 删除, delete: {}}]",
		"interpolate": "[{label: \"${metadata.name}\", refresh: true}, {label: \"${metadata.name}\", delete: {}}]",
	} {
		set, _ := reviewLoad(t, podTab+"blocks:\n  - actions: "+acts+"\n")
		if len(set.Templates) != 1 {
			t.Logf("%s: refused: %s", name, problemLines(set.Problems))
			continue
		}
		r, _, _ := reviewEval(t, set.Templates[0], baseBindings(), time.Hour)
		a := r.Model.Blocks[0].Actions
		t.Logf("%s: keys %q and %q; problems %q", name, a[0].K, a[1].K, problemLines(set.Problems))
		if a[0].K == a[1].K {
			t.Errorf("%s: two actions share the key %q", name, a[0].K)
		}
	}
}

func TestReviewDuplicateKeys(t *testing.T) {
	review(t)
	tm := tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - text: a\n    key: \"'1'\"\n  - text: b\n  - table:\n      rows: \"['a', 'a~2', 'a']\"\n      rowKey: row\n      columns: [{label: 名, value: row}, {label: 前, value: row}]\n")
	r, _, _ := reviewEval(t, tm, baseBindings(), time.Hour)
	t.Logf("%s", jsonOf(t, r.Model))
}

// A plan deeper than 128 levels loses its tail.
func TestReviewDeepIncludes(t *testing.T) {
	review(t)
	nest := func(n int, inner string) string {
		var b strings.Builder
		ind := ""
		for range n {
			b.WriteString(ind + "- section:\n" + ind + "    blocks:\n")
			ind += "      "
		}
		b.WriteString(ind + inner + "\n")
		return b.String()
	}
	files := map[string]string{
		"ui/t.yaml":            podTab + "blocks:\n" + nest(18, "- include: f1"),
		"ui/fragments/f1.yaml": "schema: ui/1.0\nblocks:\n" + nest(18, "- include: f2"),
		"ui/fragments/f2.yaml": "schema: ui/1.0\nblocks:\n" + nest(18, "- text: \"${1 + 1}\""),
	}
	set := loadPlugin(t, plugin(t, files), manifest(t, evalManifest))
	t.Logf("problems: %q", problemLines(set.Problems))
	if len(set.Templates) != 1 {
		return
	}
	r, _, _ := reviewEval(t, set.Templates[0], baseBindings(), time.Hour)
	js := jsonOf(t, r.Model)
	if r.Model == nil || !strings.Contains(js, `"text":"2"`) {
		t.Errorf("loads clean, but gives status %d, message %q, model %.200s", r.Status, r.Message, js[max(0, len(js)-200):])
	}
}

// An expression cut off at its limit must still count against the panel.
func TestReviewCutOffCost(t *testing.T) {
	review(t)
	tm := tmpl(t, "page", "", "blocks:\n  - repeat: \"lists.range(200)\"\n    max: 200\n    blocks:\n      - fields: {items: [{label: A, value: {chips: \"lists.range(50000).map(i, i + index)\"}}]}\n")
	r, took, _ := reviewEval(t, tm, globalBindings(), time.Hour)
	t.Logf("200 expressions cut off at 100000: %s, cost %d, tooExpensive %v", took, r.Cost, r.TooExpensive)
}

func TestReviewQuantityValue(t *testing.T) {
	review(t)
	for _, q := range []string{"1e30000", "1e30000000", "1e2000000000", "1.5e2000000000", "123456789012345678901e200000000", "1e-2000000000"} {
		for _, v := range []string{"{quantity: spec.q}", "{quantity: \"'1'\", of: spec.q}", "{text: \"formatQuantity(spec.q)\"}", "{text: \"string(cores(spec.q))\"}", "{meter: {value: spec.q, max: \"'1'\"}}"} {
			b := baseBindings()
			b.Object["spec"] = map[string]any{"q": q}
			tm := tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - stats: {items: [{label: V, value: "+v+"}]}\n")
			done := make(chan string, 1)
			start := time.Now()
			go func() {
				r := Evaluate(context.Background(), tm, b)
				js, err := json.Marshal(r.Model)
				done <- fmt.Sprintf("%.160s %v", js, err)
			}()
			select {
			case s := <-done:
				if d := time.Since(start); d > 100*time.Millisecond || strings.Contains(s, "unsupported") {
					t.Errorf("%s with %s: %s, %s", v, q, d, s)
				}
			case <-time.After(3 * time.Second):
				t.Errorf("%s with %s: still running after 3 s", v, q)
				return
			}
		}
	}
}

type bareResolver struct{}

func (bareResolver) Get(context.Context, ObjectRef) (map[string]any, error) {
	return map[string]any{"metadata": map[string]any{"name": "db"}, "data": map[string]any{"password": "aHVudGVyMg=="}}, nil
}

func (bareResolver) List(context.Context, ListQuery) ([]map[string]any, error) {
	o, _ := bareResolver{}.Get(nil, ObjectRef{})
	return []map[string]any{o}, nil
}

// A Secret whose TypeMeta the resolver did not fill keeps its values.
func TestReviewSecretWithoutKind(t *testing.T) {
	review(t)
	tm := tmpl(t, "detailTab", "core.v1.pods", "data:\n  s: {lookup: {gvr: core.v1.secrets, namespace: metadata.namespace, name: \"'db'\"}}\n  l: {lookupAll: {gvr: core.v1.secrets}}\nblocks:\n  - text: \"${data.s.data.password} ${data.l[0].data.password}\"\n")
	b := baseBindings()
	b.Data = ResolveSources(context.Background(), Sources(context.Background(), tm, b), bareResolver{}, func(string, string) bool { return true })
	r, _, _ := reviewEval(t, tm, b, time.Hour)
	if strings.Contains(jsonOf(t, r.Model), "aHVudGVyMg") {
		t.Errorf("the model holds the Secret's value: %s", jsonOf(t, r.Model))
	}
}

// Error text is not counted: 200 errors of one long string each.
func TestReviewErrorText(t *testing.T) {
	review(t)
	for name, body := range map[string]string{
		"block error":  "blocks:\n  - repeat: lists.range(200)\n    max: 200\n    blocks: [{text: \"${regex.replace('a', 'a', spec.big + '\\\\\\\\x')}\"}]\n",
		"action error": "blocks:\n  - repeat: lists.range(200)\n    max: 200\n    blocks: [{actions: [{label: A, copy: \"regex.replace('a', 'a', spec.big + '\\\\\\\\x')\"}]}]\n",
	} {
		tm := tmpl(t, "detailTab", "core.v1.pods", body)
		b := baseBindings()
		b.Object["spec"] = map[string]any{"big": strings.Repeat("a", 60_000)}
		r, _, _ := reviewEval(t, tm, b, time.Hour)
		if r.Model == nil {
			t.Logf("%s: %s", name, r.Message)
			continue
		}
		n := modelSize(t, r)
		if n > MaxModelBytes {
			t.Errorf("%s: the model is %d KiB, limit %d KiB", name, n>>10, MaxModelBytes>>10)
		} else {
			t.Logf("%s: %d KiB: %.300s", name, n>>10, jsonOf(t, r.Model))
		}
	}
}

func TestReviewDeepPlan(t *testing.T) {
	review(t)
	nest := func(n int, inner string) string {
		return strings.Repeat("{section: {blocks: [", n) + inner + strings.Repeat("]}}", n)
	}
	const n = 16
	files := map[string]string{
		"ui/t.yaml":            podTab + "blocks: [" + nest(n, "{include: f1}") + "]\n",
		"ui/fragments/f1.yaml": "schema: ui/1.0\nblocks: [" + nest(n, "{include: f2}") + "]\n",
		"ui/fragments/f2.yaml": "schema: ui/1.0\nblocks: [" + nest(n, "{include: f3}") + "]\n",
		"ui/fragments/f3.yaml": "schema: ui/1.0\nblocks: [" + nest(n, "{text: \"${1 + 1}\"}") + "]\n",
	}
	set := loadPlugin(t, plugin(t, files), manifest(t, evalManifest))
	t.Logf("problems: %q", problemLines(set.Problems))
	if len(set.Templates) != 1 {
		return
	}
	r, _, _ := reviewEval(t, set.Templates[0], baseBindings(), time.Hour)
	js, _ := json.Marshal(r.Model)
	if !strings.Contains(string(js), `"text":"2"`) {
		t.Errorf("loads clean, but gives status %d, message %q, model …%s, notices %v", r.Status, r.Message, js[max(0, len(js)-250):], r.Model != nil && len(r.Model.Notices) > 0)
	}
}

func TestReviewLetInTripleQuotes(t *testing.T) {
	review(t)
	for name, expr := range map[string]string{"triple": `'''it's let''' + let.a`, "raw": `r'\' + let.a`, "comment": "let.a // don't"} {
		p, err := templateEnv().Parse(expr)
		if err != nil {
			t.Logf("%s: %q: %v", name, expr, err)
			continue
		}
		t.Logf("%s: %q is read as %q, reads %v", name, expr, p.Text, p.Free)
	}
}

// What the model tells a renderer about a view table's columns.
func TestReviewViewTableModel(t *testing.T) {
	review(t)
	tm := tmpl(t, "page", "", `blocks:
  - table:
      view: {gvr: core.v1.pods}
      columns:
        - {label: State, value: {badge: status.phase, tone: "toneOf(status.phase)", tooltip: status.message}, sortBy: "size(status.phase)"}
        - {label: Age, value: {time: metadata.creationTimestamp, format: date}}
        - {label: Life, value: {timeRange: {start: status.a, end: status.b}}}
        - {label: Use, value: {meter: {value: status.a, max: status.b}}}
`)
	r, _, _ := reviewEval(t, tm, globalBindings(), time.Hour)
	js := jsonOf(t, r.Model)
	for _, want := range []string{"badge", "toneOf", "status.message", "size(status.phase)", `"date"`, "status.b"} {
		if !strings.Contains(js, want) {
			t.Errorf("the model does not mention %s", want)
		}
	}
	t.Logf("%s", js)
}

// Fields the schema accepts and the loader passes without a word.
func TestReviewSilentlyIgnored(t *testing.T) {
	review(t)
	tm := tmpl(t, "detailTab", "core.v1.pods", `views: {v: {gvr: core.v1.pods}}
blocks:
  - {source: {ref: self, path: "'status'"}, language: yaml}
  - list: {view: v, item: {title: "${item.metadata.name}"}}
  - actions: [{label: Delete, delete: {}, target: "{'gvr': 'core.v1.pods', 'namespace': 'prod', 'name': 'db-0', 'text': 'scratch-pod'}", confirm: "Delete scratch-pod?"}]
`)
	r, _, _ := reviewEval(t, tm, baseBindings(), time.Hour)
	for _, b := range r.Model.Blocks {
		t.Logf("%s", jsonOf(t, b))
	}
}

// YAML error positions.
func TestReviewYAMLPositions(t *testing.T) {
	review(t)
	for name, c := range map[string]struct {
		body string
		line int
	}{
		"tab indent":     {podTab + "blocks:\n\t- text: x\n", 6},
		"open quote":     {podTab + "blocks:\n  - text: \"abc\n  - text: d\n", 6},
		"bad indent":     {podTab + "blocks:\n  - text: a\n   - text: b\n", 7},
		"open bracket":   {podTab + "blocks: [{text: a}\nlabel: x\n", 6},
		"colon in plain": {podTab + "label: a: b\nblocks: []\n", 5},
		"block scalar":   {podTab + "blocks:\n  - text: |\n      line one\n      ${spec.}\n", 8},
		"crlf":           {strings.ReplaceAll(podTab+"blocks:\n  - text: \"é ${spec.}\"\n", "\n", "\r\n"), 6},
		"bom":            {"\ufeff" + podTab + "blocks:\n  - txt: a\n", 6},
	} {
		set, _ := reviewLoad(t, c.body)
		if len(set.Problems) == 0 {
			t.Errorf("%s: no problem", name)
			continue
		}
		p := set.Problems[0]
		if p.Line != c.line {
			t.Errorf("%s: reported at line %d, the mistake is on line %d: %s", name, p.Line, c.line, p.String())
		} else {
			t.Logf("%s: %s", name, p.String())
		}
	}
}

// Every conformance template, concurrently, over one shared object.
func TestReviewNoMutation(t *testing.T) {
	review(t)
	jobs := detJobs(t)
	type snap struct {
		want, obj string
	}
	snaps := make([]snap, len(jobs))
	for i, j := range jobs {
		snaps[i] = snap{obj: jsonOf(t, j.b), want: j.run(t)}
	}
	done := make(chan struct{})
	for range 6 {
		go func() {
			defer func() { done <- struct{}{} }()
			for range 5 {
				for i, j := range jobs {
					if got := j.run(t); got != snaps[i].want {
						t.Errorf("job %d: another model", i)
					}
				}
			}
		}()
	}
	for range 6 {
		<-done
	}
	for i, j := range jobs {
		if jsonOf(t, j.b) != snaps[i].obj {
			t.Errorf("job %d: its bindings changed", i)
		}
	}
	t.Logf("%d templates and cases", len(jobs))
}

// Odd values in random places of every conformance case's object: no panic,
// and every model serialises and is valid.
func TestReviewOddValues(t *testing.T) {
	review(t)
	odd := []any{nil, "", int64(math.MaxInt64), int64(math.MinInt64), 1e308, -0.0, 5e-324, "\xff\xfe", "\u202e\u2028\x00", strings.Repeat("é", 300), []any{}, []any{nil, []any{nil}}, map[string]any{}, map[string]any{"": nil, "a.b/c": int64(1)}, true, "9999-12-31T23:59:59Z", "1e30000", "NaN", "0", "-1", "Infinity"}
	rnd := rand.New(rand.NewSource(1))
	var mutate func(v any) any
	mutate = func(v any) any {
		if rnd.Intn(9) == 0 {
			return odd[rnd.Intn(len(odd))]
		}
		switch x := v.(type) {
		case map[string]any:
			out := map[string]any{}
			for _, k := range sortedKeys(x) {
				out[k] = mutate(x[k])
			}
			return out
		case []any:
			out := make([]any, len(x))
			for i := range x {
				out[i] = mutate(x[i])
			}
			return out
		}
		return v
	}
	jobs, runs, bad := detJobs(t), 0, map[string]int{}
	start := time.Now()
	for time.Since(start) < 40*time.Second {
		for _, j := range jobs {
			b := *j.b
			if o, ok := mutate(j.b.Object).(map[string]any); ok && j.b.Object != nil {
				b.Object = o
			}
			b.Output.Value = mutate(j.b.Output.Value)
			var r *Result
			if j.d != "" {
				r = EvaluateDialog(context.Background(), j.tm, j.d, &b)
			} else {
				r = Evaluate(context.Background(), j.tm, &b)
			}
			runs++
			if strings.Contains(r.Message, "the evaluator failed") {
				bad[j.name+": "+r.Message]++
				continue
			}
			if r.Model == nil {
				continue
			}
			js, err := json.Marshal(r.Model)
			if err != nil {
				bad[j.name+": "+err.Error()]++
				continue
			}
			var v any
			_ = json.Unmarshal(js, &v)
			if err := modelSchema(t).Validate(v); err != nil {
				for _, l := range strings.Split(err.Error(), "\n") {
					if strings.Contains(l, "match pattern") || strings.Contains(l, "minimum") || strings.Contains(l, "format") {
						bad["invalid: "+strings.TrimSpace(l)]++
					}
				}
			}
		}
	}
	for _, k := range sortedKeys(bad) {
		t.Errorf("%d times %.300s", bad[k], k)
	}
	t.Logf("%d evaluations", runs)
}

// Seconds past the year 9999 give a time no reader of RFC 3339 takes.
func TestReviewTimeRange(t *testing.T) {
	review(t)
	tm := tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - fields: {items: [{label: A, value: {time: spec.at}}]}\n")
	b := baseBindings()
	b.Object["spec"] = map[string]any{"at": int64(1_766_000_000_000)}
	r, _, _ := reviewEval(t, tm, b, time.Hour)
	at := r.Model.Blocks[0].Items.([]FieldItem)[0].Value.At
	if _, err := time.Parse(time.RFC3339, at); err != nil {
		t.Errorf("at is %q: %v", at, err)
	}
}
