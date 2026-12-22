package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// Second review of the loader and the evaluator.

func review2Eval(t *testing.T, body string, spec map[string]any, deadline time.Duration) (*Result, time.Duration) {
	t.Helper()
	tm := tmpl(t, "detailTab", "core.v1.pods", body)
	b := baseBindings()
	b.Object["spec"] = spec
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	s := time.Now()
	r := Evaluate(ctx, tm, b)
	return r, time.Since(s)
}

func review2Items(n int) []any {
	items := make([]any, n)
	for i := range items {
		items[i] = map[string]any{"n": int64(i)}
	}
	return items
}

// Comparisons that are measured and not charged, under a panel's deadline.
func TestReview2UnchargedComparisonsInAPanel(t *testing.T) {
	review2Only(t)
	flat := "blocks:\n  - code: \"cel.bind(a,dyn([spec.items,spec.items,spec.items,spec.items,spec.items,spec.items,spec.items,spec.items]),[" + strings.TrimSuffix(strings.Repeat("a=={},", 600), ",") + "].size())\"\n"
	for name, body := range map[string]string{
		"flat":   strings.ReplaceAll(flat, "=={}", "==[]"),
		"loop":   "blocks:\n  - code: \"lists.range(20000).filter(i, spec.items == []).size()\"\n",
		"honest": "blocks:\n  - text: \"${spec.items == [] ? 'none' : 'some'}\"\n",
	} {
		r, d := review2Eval(t, body, map[string]any{"items": review2Items(30_000)}, 100*time.Millisecond)
		t.Logf("%-7s %v, cost %d, too expensive %v %s", name, d.Round(time.Millisecond), r.Cost, r.TooExpensive, fmt.Sprintf("%s %.250s", r.Message, r.JSON))
		if d > time.Second {
			t.Errorf("%s: %v under a deadline of 100 ms", name, d)
		}
	}
}

// Every place whose kind the loader checks records it for the evaluator.
func TestReview2TargetsAreRecorded(t *testing.T) {
	review2Only(t)
	refs := map[string]string{"ref()": "ref('core.v1.pods', 'a', 'b')", "map": "{'gvr': 'core.v1.pods', 'name': 'x'}", "self": "self"}
	for place, body := range map[string]string{
		"delete":     "blocks:\n  - actions: [{label: Delete, delete: {}, target: \"%s\"}]\n",
		"patch":      "blocks:\n  - actions: [{label: Patch, patch: {body: \"{}\"}, target: \"%s\"}]\n",
		"source":     "blocks:\n  - source: {ref: \"%s\"}\n",
		"yaml":       "blocks:\n  - yaml: {for: \"%s\"}\n",
		"code":       "blocks:\n  - code: {source: {ref: \"%s\"}}\n",
		"repeat":     "blocks:\n  - repeat: spec.items\n    blocks: [{actions: [{label: Delete, delete: {}, target: \"%s\"}]}]\n",
		"row":        "blocks:\n  - table: {rows: spec.items, columns: [{label: A, value: row}], rowActions: [{label: Delete, delete: {}, target: \"%s\"}]}\n",
		"events":     "blocks:\n  - events: {for: \"%s\"}\n",
		"logs":       "blocks:\n  - logs: {for: \"%s\"}\n",
		"terminal":   "blocks:\n  - terminal: {for: \"%s\"}\n",
		"metrics":    "blocks:\n  - metrics: {for: \"%s\"}\n",
		"conditions": "blocks:\n  - conditions: {for: \"%s\"}\n",
	} {
		for how, ref := range refs {
			set := loadBody(t, podTab+fmt.Sprintf(body, ref))
			if len(set.Templates) == 0 {
				p := problemLines(set.Problems)
				t.Logf("%s %s: refused: %.150s", place, how, p)
				continue
			}
			got := []string{}
			for ptr, e := range set.Templates[0].Exprs {
				if e.Source == ref {
					got = append(got, ptr+" -> "+e.Target)
				}
			}
			t.Logf("%s %s: %v", place, how, got)
		}
	}
	for _, k := range [][2]string{{"gateway.networking.k8s.io/v1", "Gateway"}, {"v1", "Endpoints"}, {"networking.k8s.io/v1", "Ingress"}, {"networking.k8s.io/v1", "NetworkPolicy"}, {"traefik.io/v1alpha1", "IngressRoute"}, {"monitoring.coreos.com/v1", "Prometheus"}} {
		g, _ := gvrOfKind(k[0], k[1])
		t.Logf("gvrOfKind(%s %s) = %s", k[0], k[1], g)
	}
}

// Other ways to read another plugin's output.
func TestReview2PluginsBare(t *testing.T) {
	review2Only(t)
	for _, e := range []string{"toJson(plugins)", "plugins['other'].x", "plugins[spec.image].x", "dig(plugins, 'other.x')", "[plugins].map(p, p.other.x)", "cel.bind(p, plugins, p.other.x)", "plugins.map(k, k)", "plugins.?other.x", "plugins.testPlugin.n", "has(plugins.other)", "size(plugins)", "spec == plugins", "{'a': plugins}", "plugins[?'other'].hasValue()", "true ? plugins : plugins"} {
		for where, body := range map[string]string{
			"block": "blocks:\n  - text: \"${" + e + "}\"\n",
			"cell":  "blocks:\n  - table: {view: {gvr: core.v1.pods}, columns: [{label: A, value: {text: \"" + e + "\"}}]}\n",
		} {
			set := loadBody(t, podTab+body)
			if len(set.Templates) > 0 && e != "plugins.testPlugin.n" {
				t.Errorf("%s in a %s loads", e, where)
			}
		}
	}
}

// self is the panel's object, whatever fields the object has: anyone who may
// create a custom resource chooses them.
func TestReview2SelfWithRefFields(t *testing.T) {
	review2Only(t)
	for name, body := range map[string]string{
		"yaml for self":  "blocks:\n  - yaml: {for: self, editable: true}\n",
		"yaml":           "blocks:\n  - yaml: {editable: true}\n",
		"delete self":    "blocks:\n  - actions: [{label: Delete, delete: {}, target: self}]\n",
		"delete default": "blocks:\n  - actions: [{label: Delete, delete: {}}]\n",
		"source self":    "blocks:\n  - source: {ref: self}\n",
		"events self":    "blocks:\n  - events: {for: self}\n",
		"open self":      "blocks:\n  - actions: [{label: Open, open: self}]\n",
	} {
		tm := tmpl(t, "detailTab", "core.v1.pods", body)
		b := baseBindings()
		b.Object["gvr"], b.Object["name"], b.Object["namespace"] = "core.v1.secrets", "admin-token", "kube-system"
		r := Evaluate(context.Background(), tm, b)
		js := string(r.JSON)
		if strings.Contains(js, "admin-token") {
			t.Errorf("%s: the model points at another object: %.400s", name, js)
		} else {
			t.Logf("%s: %.300s", name, js)
		}
	}
}

// What a view table's column says to a renderer.
func TestReview2ViewColumnContract(t *testing.T) {
	review2Only(t)
	body := `blocks:
  - table:
      view: {gvr: core.v1.pods}
      columns:
        - {label: Use, value: {meter: {value: spec.cpu, max: spec.limit}, unit: cpu}}
        - {label: Every, value: {duration: spec.interval}}
        - {label: Done, value: {value: status.a, max: status.b}}
        - {label: Mem, value: {quantity: spec.used, of: spec.cap}}
        - {label: Copy, value: {text: spec.x, copy: spec.y}}
`
	tm := tmpl(t, "page", "", body)
	for _, missing := range [][]string{nil, {"meter", "quantity"}} {
		b := globalBindings()
		b.Missing = missing
		r := Evaluate(context.Background(), tm, b)
		for _, c := range r.Model.Blocks[0].Columns.([]TableColumn) {
			t.Logf("missing %v: %s: %s sort %q", missing, c.ID, jsonOf(t, c.Cell), c.Sort)
		}
	}
	// The same meter in a table of rows sorts by its fraction.
	tm = tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - table:\n      rows: \"[{'c': '250m', 'm': '500m'}, {'c': '1', 'm': '8'}]\"\n      columns: [{label: Use, value: {meter: {value: row.c, max: row.m}, unit: cpu}}, {label: Every, value: {duration: \"'90m'\"}}]\n")
	t.Logf("rows: %.900s", Evaluate(context.Background(), tm, baseBindings()).JSON)
}

// A long text cut short, the ordinary way to show one.
func TestReview2TruncateLongText(t *testing.T) {
	review2Only(t)
	for _, n := range []int{50_000, 86_000, 90_000, 250_000} {
		for _, e := range []string{"truncate(spec.note, 80)", "spec.note.substring(0, 80)", "spec.note.contains('x')", "spec.note.split('\\\\n')[0]"} {
			r, _ := review2Eval(t, "blocks:\n  - text: \"${"+e+"}\"\n", map[string]any{"note": strings.Repeat("aaaaaaa\n", n/8)}, time.Minute)
			if strings.Contains(string(r.JSON), "error") {
				t.Errorf("panel %d %s: %.200s", n, e, r.JSON)
			}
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
