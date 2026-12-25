package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

const (
	phaseFragment = "schema: ui/1.1\nparams:\n  word: {type: string}\n  why: {type: string, required: false, default: \"''\"}\n" +
		"value:\n  badge: \"params.word == '' ? 'Unknown' : params.word\"\n  tone: \"{'Running': 'ok', 'Failed': 'error'}[?params.word].orValue('neutral')\"\n  tooltip: params.why\n"
	holdFragment = "schema: ui/1.1\nparams:\n  of: {type: map}\n  key: {type: string, required: false, default: \"'example.com/hold'\"}\n" +
		"action:\n  label: Hold\n  target: params.of\n  patch: {body: \"{'metadata': {'annotations': {params.key: params.of.metadata.name}}}\"}\n" +
		"  disabledWhen: \"has(params.of.metadata.deletionTimestamp)\"\n  disabledReason: \"${params.of.metadata.name} is being deleted\"\n" +
		"  confirm: \"Hold ${params.of.metadata.name}?\"\n  onSuccess: {toast: \"Held ${params.of.metadata.name}\"}\n"
)

func loadFiles(t testing.TB, files map[string]string) *Set {
	t.Helper()
	return loadPlugin(t, plugin(t, files), manifest(t, evalManifest))
}

func loadOne(t testing.TB, files map[string]string) *Template {
	t.Helper()
	set := loadFiles(t, files)
	if len(set.Templates) != 1 || len(set.Problems) > 0 {
		t.Fatalf("does not load clean:\n%s", problemLines(set.Problems))
	}
	return set.Templates[0]
}

const podTab11 = "schema: ui/1.1\nslot: detailTab\nid: t\ngvr: core.v1.pods\n"

// An include in the place of a value or an action is the template that has what
// the fragment has written out: its model, its cells, its uses, its actions.
func TestInclude_IsWhatItStandsFor(t *testing.T) {
	const body = `views:
  pods: {gvr: core.v1.pods}
let: {phase: status.phase}
blocks:
  - fields:
      items:
        - {label: Phase, value: %[1]s}
        - {label: Reason, value: %[2]s}
  - table:
      rows: "[{'name': 'a', 'phase': 'Failed'}, {'name': 'b', 'phase': ''}]"
      columns:
        - {label: Phase, value: %[3]s}
  - table:
      view: pods
      columns:
        - {label: Phase, value: %[4]s}
      rowActions: [%[5]s]
  - repeat: "['x', 'y']"
    as: params_
    blocks:
      - actions: [%[6]s]
`
	included := loadOne(t, map[string]string{
		"ui/fragments/phase.yaml": phaseFragment, "ui/fragments/hold.yaml": holdFragment,
		"ui/t.yaml": podTab11 + fmt.Sprintf(body,
			"{include: phase, params: {word: let.phase}}",
			"{include: phase, params: {word: \"status.?reason.orValue('')\", why: \"'because ' + let.phase // of the kubelet\"}}",
			"{include: phase, params: {word: row.phase}}",
			"{include: phase, params: {word: status.phase}}",
			"{include: hold, params: {of: row}}",
			"{include: hold, params: {of: self}}, {include: hold, id: hold-long, params: {of: self, key: \"'example.com/long'\"}}"),
	})
	phase := func(word, why string) string {
		return fmt.Sprintf(`{badge: "%[1]s == '' ? 'Unknown' : %[1]s", tone: "{'Running': 'ok', 'Failed': 'error'}[?%[1]s].orValue('neutral')", tooltip: "%[2]s"}`, word, why)
	}
	hold := func(id, of, key string) string {
		return fmt.Sprintf(`{%[1]slabel: Hold, target: %[2]s, patch: {body: "{'metadata': {'annotations': {%[3]s: %[2]s.metadata.name}}}"}, disabledWhen: "has(%[2]s.metadata.deletionTimestamp)",
        disabledReason: "${%[2]s.metadata.name} is being deleted", confirm: "Hold ${%[2]s.metadata.name}?", onSuccess: {toast: "Held ${%[2]s.metadata.name}"}}`, id, of, key)
	}
	written := loadOne(t, map[string]string{"ui/t.yaml": podTab11 + fmt.Sprintf(body,
		phase("let.phase", "''"), phase("(status.?reason.orValue(''))", "('because ' + let.phase)"), phase("row.phase", "''"), phase("status.phase", "''"),
		hold("", "row", "'example.com/hold'"), hold("", "self", "'example.com/hold'")+", "+hold("id: hold-long, ", "self", "'example.com/long'"))})

	a, b := Evaluate(t.Context(), included, baseBindings()), Evaluate(t.Context(), written, baseBindings())
	eq(t, string(b.JSON), string(a.JSON))
	testza.AssertContains(t, string(a.JSON), `"because Running"`)
	testza.AssertEqual(t, b.Cost, a.Cost)
	testza.AssertEqual(t, written.Uses, included.Uses)
	testza.AssertEqual(t, []string{`metadata.annotations["example.com/hold"]`}, included.Uses[slices.IndexFunc(included.Uses, func(u Use) bool { return u.Verb == "patch" })].Fields)
	cells := func(tm *Template) (out []string) {
		for _, e := range tm.Exprs {
			if e.Cell {
				out = append(out, e.Source)
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	testza.AssertEqual(t, cells(written), cells(included))

	for _, key := range []string{"3[0].0:hold", "3[1].0:hold-long"} {
		x, y := resolveIt(t, included, baseBindings(), key, nil), resolveIt(t, written, baseBindings(), key, nil)
		eq(t, jsonOf(t, y.Effect), jsonOf(t, x.Effect))
		testza.AssertEqual(t, y.Does(), x.Does())
	}
}

// A fragment whose value or action is an include itself, one in an action of
// another, and blocks that hand on what they were given.
func TestInclude_Nests(t *testing.T) {
	tm := loadOne(t, map[string]string{
		"ui/t.yaml":                 podTab11 + "blocks:\n  - include: line\n    params: {word: status.phase}\n",
		"ui/fragments/line.yaml":    "schema: ui/1.1\nparams: {word: {type: string}}\nblocks:\n  - fields: {items: [{label: L, value: {include: outer, params: {w: \"params.word + '!'\"}}}]}\n",
		"ui/fragments/outer.yaml":   "schema: ui/1.1\nparams: {w: {}}\nvalue: {include: inner, params: {w: \"params.w + params.w\", go: \"'to ' + params.w\"}}\n",
		"ui/fragments/inner.yaml":   "schema: ui/1.1\nparams: {w: {}, go: {}}\nvalue: {text: \"'<' + params.w + '>'\", onClick: {include: copy, params: {what: params.go}}}\n",
		"ui/fragments/copy.yaml":    "schema: ui/1.1\nparams: {what: {}}\naction: {label: \"Copy ${params.what}\", copy: params.what}\n",
		"ui/fragments/note.yaml.md": "",
	})
	js := string(Evaluate(t.Context(), tm, baseBindings()).JSON)
	testza.AssertContains(t, js, `"text":"\u003cRunning!Running!\u003e"`)
	testza.AssertContains(t, js, `"label":"Copy to Running!"`)
}

// What stands in a fragment is found there, at its place, and what is given at the
// include.
func TestInclude_ProblemsHaveTheirPlace(t *testing.T) {
	const fragment = "schema: ui/1.1\nparams: {word: {type: string}}\nvalue:\n  badge: params.word\n  tooltip: \"'a' + params.word + nope(params.word)\"\n"
	set := loadFiles(t, map[string]string{
		"ui/fragments/f.yaml": fragment,
		"ui/t.yaml":           podTab11 + "blocks:\n  - fields:\n      items:\n        - {label: A, value: {include: f, params: {word: \"status.?phase.orValue('')\"}}}\n        - {label: B, value: {include: f, params: {word: metadata.name}}}\n",
	})
	testza.AssertEqual(t, 1, len(set.Problems), problemLines(set.Problems))
	eq(t, "ui/fragments/f.yaml:5:33: /value/tooltip: unknown function nope (included from ui/t.yaml:8:29, and 1 more place); docs/plugin-ui/functions.md lists them\n", problemLines(set.Problems))

	tm := loadOne(t, map[string]string{
		"ui/fragments/f.yaml": strings.Replace(fragment, "nope(params.word)", "string(1 / int(params.word))", 1),
		"ui/t.yaml":           podTab11 + "blocks:\n  - fields: {items: [{label: A, value: {include: f, params: {word: \"'0'\"}}}]}\n",
	})
	r := Evaluate(t.Context(), tm, baseBindings())
	testza.AssertEqual(t, 1, len(r.Diagnostics))
	testza.AssertEqual(t, "ui/fragments/f.yaml:5:13", fmt.Sprintf("%s:%d:%d", r.Diagnostics[0].File, r.Diagnostics[0].Line, r.Diagnostics[0].Column))
}

// The text of a parameter never changes what is around it.
func TestInclude_ArgumentsKeepToThemselves(t *testing.T) {
	for name, tc := range map[string]struct{ fragment, given, want string }{
		"precedence":              {"params.x * 2", "1 + 2", "6"},
		"comment":                 {"params.x + 1", "2 // * 100", "3"},
		"comment sign in a text":  {"params.x + '!'", "'http://a' + ''", "http://a!"},
		"its name in a text":      {"'params.x ' + params.x", "'y'", "params.x y"},
		"its name as a field":     {"{'params': {'x': 'field'}}.params.x + params.x", "'y'", "fieldy"},
		"spaces":                  {"params . x + 'z'", "'y'", "yz"},
		"twice":                   {"params.x + params.x", "string(size('abc'))", "33"},
		"a name that starts so":   {"[1].map(params_x, string(params_x) + params.x)[0]", "'y'", "1y"},
		"an item of its own name": {"['a'].map(i, i + params.x)[0]", "['b'].map(i, i + 'c')[0]", "abc"},
	} {
		t.Run(name, func(t *testing.T) {
			set := loadFiles(t, map[string]string{
				"ui/fragments/f.yaml": "schema: ui/1.1\nparams: {x: {}}\nvalue:\n  text: |-\n    " + tc.fragment + "\n",
				"ui/t.yaml":           podTab11 + "blocks:\n  - fields:\n      items:\n        - label: A\n          value:\n            include: f\n            params:\n              x: |-\n                " + tc.given + "\n",
			})
			testza.AssertEqual(t, 0, set.Errors(), problemLines(set.Problems))
			r := Evaluate(t.Context(), set.Templates[0], baseBindings())
			testza.AssertContains(t, string(r.JSON), `"text":`+jsonOf(t, tc.want))
		})
	}
}

// Nor does it end the ${} that it stands in, or go on behind it.
func TestInclude_ArgumentsStayInTheirPartOfAText(t *testing.T) {
	for given, want := range map[string]string{
		`r'\'`:                  `\`,
		`r"\" + "a"`:            `\a`,
		`'''it's}'''`:           `it's}`,
		`"}" + '{' + "${"`:      `}{${`,
		`{'a': {'b': '}'}}.a.b`: `}`,
	} {
		t.Run(given, func(t *testing.T) {
			set := loadFiles(t, map[string]string{
				"ui/fragments/f.yaml": "schema: ui/1.1\nparams: {x: {}}\naction:\n  label: \"Get ${params.x} of ${metadata.name}'s\"\n  copy: \"'a'\"\n",
				"ui/t.yaml":           podTab11 + "blocks:\n  - actions:\n      - include: f\n        params:\n          x: |-\n            " + given + "\n",
			})
			testza.AssertEqual(t, 0, set.Errors(), problemLines(set.Problems))
			if len(set.Templates) == 1 {
				r := Evaluate(t.Context(), set.Templates[0], baseBindings())
				testza.AssertContains(t, string(r.JSON), `"label":`+jsonOf(t, "Get "+want+" of web-1's"))
			}
		})
	}
}

// What a fragment binds itself cannot be what an argument reads.
func TestInclude_CapturedNamesAreRefused(t *testing.T) {
	for name, tc := range map[string]struct{ fragment, given, says string }{
		"item of a macro":   {"text: \"metadata.finalizers.filter(status, status != params.x).join(',')\"", "status.phase", "the parameter x reads status, and in this place of the fragment status is something else"},
		"item of chips":     {"{chips: \"['a']\", item: {text: \"item + params.x\"}}", "item", "the parameter x reads item, and in this place"},
		"params of its own": {"text: \"[1].map(params, 2)[0] + params.x\"", "1", "an item cannot be called params here"},
		"has":               {"text: \"has(params.x) ? 1 : 2\"", "1", "a parameter is always there"},
		"all of them":       {"text: \"size(params)\"", "1", "not params as a whole"},
		"a computed name":   {"text: \"params[metadata.name]\"", "1", "not params as a whole"},
		"one it has not":    {"text: \"params.y\"", "1", "params.y is not a parameter of this fragment"},
	} {
		t.Run(name, func(t *testing.T) {
			value := tc.fragment
			if !strings.HasPrefix(value, "{") {
				value = "{" + value + "}"
			}
			set := loadFiles(t, map[string]string{
				"ui/fragments/f.yaml": "schema: ui/1.1\nparams: {x: {}}\nvalue: " + value + "\n",
				"ui/t.yaml":           podTab11 + "blocks:\n  - repeat: \"['b']\"\n    blocks:\n      - fields: {items: [{label: A, value: {include: f, params: {x: \"" + tc.given + "\"}}}]}\n",
			})
			testza.AssertEqual(t, 1, len(set.Problems), problemLines(set.Problems))
			testza.AssertContains(t, problemLines(set.Problems), tc.says)
			testza.AssertEqual(t, 0, len(set.Templates))
		})
	}
}

// An action of a fragment needs what it would need where it stands, and the kinds
// that a place takes are those of the action that is there.
func TestInclude_IsHeldToItsPlace(t *testing.T) {
	of := func(kind string) string { return "ref('" + kind + "', 'a', 'b')" }
	for name, tc := range map[string]struct{ body, says string }{
		"a kind that the plugin may not change": {"blocks:\n  - actions: [{include: drop, params: {of: \"" + of("core.v1.secrets") + "\"}}]\n", `a delete action needs the "delete" verb on v1 secrets`},
		"a kind that is computed":               {"blocks:\n  - actions: [{include: drop, params: {of: \"ref(spec.kind, 'a', 'b')\"}}]\n", "must name its kind as a constant"},
		"a click":                               {"blocks:\n  - fields: {items: [{label: A, value: {text: \"'x'\", onClick: {include: hold, params: {of: self}}}}]}\n", "an onClick cannot be a patch action"},
		"two of one id":                         {"blocks:\n  - actions: [{include: hold, params: {of: self}}, {include: hold, params: {of: self}}]\n", "two actions here have the id hold"},
		"a value":                               {"blocks:\n  - fields: {items: [{label: A, value: {include: hold, params: {of: self}}}]}\n", "fragment hold has no value, and here stands one"},
		"a block":                               {"blocks:\n  - {include: hold, params: {of: self}}\n", "fragment hold has no blocks"},
		"what the scope lacks":                  {"blocks:\n  - actions: [{include: hold, params: {of: row}}]\n", "row is only bound in a table's columns"},
		"what it lacks":                         {"blocks:\n  - actions: [{include: hold}]\n", "fragment hold needs the parameter of"},
		"another type":                          {"blocks:\n  - actions: [{include: hold, params: {of: \"'x'\"}}]\n", "parameter of of fragment hold is map"},
	} {
		t.Run(name, func(t *testing.T) {
			set := loadFiles(t, map[string]string{"ui/fragments/hold.yaml": holdFragment, "ui/t.yaml": podTab11 + tc.body,
				"ui/fragments/drop.yaml": "schema: ui/1.1\nparams: {of: {type: map}}\naction: {label: Drop, target: params.of, delete: {}}\n"})
			set.Problems = slices.DeleteFunc(set.Problems, func(p Problem) bool { return strings.Contains(p.Message, "is not included by any template") })
			testza.AssertEqual(t, 1, len(set.Problems), problemLines(set.Problems))
			testza.AssertContains(t, problemLines(set.Problems), tc.says)
			testza.AssertEqual(t, 0, len(set.Templates))
		})
	}
}

// A list column has the cells of the fragment, over the object alone.
func TestInclude_InAListColumn(t *testing.T) {
	column := func(word string) map[string]string {
		return map[string]string{"ui/fragments/phase.yaml": phaseFragment, "ui/c.yaml": "schema: ui/1.1\nslot: listColumn\nid: c\ngvr: core.v1.pods\nlabel: C\nvalue: {include: phase, params: {word: " + word + "}}\n"}
	}
	tm := loadOne(t, column("status.phase"))
	testza.AssertEqual(t, "status.phase == '' ? 'Unknown' : status.phase", tm.Exprs["/value/badge"].Source)
	testza.AssertTrue(t, tm.Exprs["/value/tone"].Cell)
	set := loadFiles(t, column("host.cluster.name"))
	testza.AssertEqual(t, 1, len(set.Problems), problemLines(set.Problems))
	testza.AssertContains(t, set.Problems[0].Message, "is computed for each object")
}

// Every level of includes doubles its parameter, or repeats a value many times: the
// loader stops at its limits, whatever a plugin makes of them.
func TestHostileIncludesOfValues(t *testing.T) {
	chain := func(of string) map[string]string {
		files := map[string]string{}
		for i := range MaxIncludeDepth {
			next := fmt.Sprintf("{include: f%d, params: {x: \"%s\"}}", i+1, of)
			if i == MaxIncludeDepth-1 {
				next = "{text: params.x}"
			}
			files[fmt.Sprintf("ui/fragments/f%d.yaml", i)] = "schema: ui/1.1\nparams: {x: {}}\nvalue: " + next + "\n"
		}
		return files
	}
	t.Run("doubled", func(t *testing.T) {
		files := chain("[" + strings.TrimSuffix(strings.Repeat("params.x, ", 60), ", ") + "]")
		files["ui/tab.yaml"] = strings.Replace(tabHead, "ui/1.0", "ui/1.1", 1) + "blocks:\n  - fields: {items: [{label: A, value: {include: f0, params: {x: metadata.name}}}]}\n"
		set := bounded(t, plugin(t, files), 10, 64<<20, 10*time.Second)
		onlyProblem(t, set, "with its parameters the expression is longer than 4096 characters")
	})
	t.Run("many", func(t *testing.T) {
		// 10,000 nodes in each of 2,000 places would be 20 million.
		files := map[string]string{"ui/fragments/big.yaml": "schema: ui/1.1\nparams: {x: {}}\nvalue:\n  text: params.x\n  x-notes: [" + strings.Repeat("a, ", 10_000) + "a]\n"}
		var b strings.Builder
		b.WriteString(strings.Replace(tabHead, "ui/1.0", "ui/1.1", 1) + "blocks:\n")
		for range 50 {
			b.WriteString("  - fields:\n      items:\n" + strings.Repeat("        - {label: A, value: {include: big, params: {x: metadata.name}}}\n", 40))
		}
		files["ui/tab.yaml"] = b.String()
		set := bounded(t, plugin(t, files), MaxExpressions, 256<<20, 60*time.Second)
		testza.AssertEqual(t, 0, len(set.Templates))
		testza.AssertContains(t, problemLines(set.Problems), "exceed 2 MiB together, with what their includes put in")
		testza.AssertTrue(t, len(set.Problems) <= MaxFileProblems+2, fmt.Sprint(len(set.Problems)))
	})
	t.Run("many small ones", func(t *testing.T) {
		files := map[string]string{"ui/fragments/f.yaml": "schema: ui/1.1\nparams: {x: {}}\nvalue: {text: \"params.x + params.x + params.x\", tooltip: \"params.x + '!'\"}\n"}
		for f := range 6 {
			var b strings.Builder
			fmt.Fprintf(&b, "schema: ui/1.1\nslot: detailTab\nid: t%d\ngvr: apps.v1.deployments\nblocks:\n", f)
			for i := range 4_000 {
				if i%40 == 0 {
					b.WriteString("  - fields:\n      items:\n")
				}
				fmt.Fprintf(&b, "        - {label: A, value: {include: f, params: {x: a%d}}}\n", f*10_000+i)
			}
			files[fmt.Sprintf("ui/t%d.yaml", f)] = b.String()
		}
		set := bounded(t, plugin(t, files), MaxPluginCompiles, 256<<20, 60*time.Second)
		testza.AssertEqual(t, 0, len(set.Templates))
	})
	t.Run("in a circle", func(t *testing.T) {
		set := bounded(t, plugin(t, map[string]string{
			"ui/tab.yaml":         strings.Replace(tabHead, "ui/1.0", "ui/1.1", 1) + "blocks:\n  - fields: {items: [{label: A, value: {include: a}}]}\n",
			"ui/fragments/a.yaml": "schema: ui/1.1\nvalue: {text: \"'a'\", onClick: {include: b}}\n",
			"ui/fragments/b.yaml": "schema: ui/1.1\naction: {label: B, copy: \"'b'\", onSuccess: {navigate: {include: b}}}\n",
		}), 10, 16<<20, 5*time.Second)
		onlyProblem(t, set, "include cycle: a → b → b")
	})
	t.Run("too deep", func(t *testing.T) {
		files := chain("params.x")
		files["ui/fragments/f3.yaml"] = "schema: ui/1.1\nparams: {x: {}}\nvalue: {include: f4, params: {x: params.x}}\n"
		files["ui/fragments/f4.yaml"] = "schema: ui/1.1\nparams: {x: {}}\nvalue: {text: params.x}\n"
		files["ui/tab.yaml"] = strings.Replace(tabHead, "ui/1.0", "ui/1.1", 1) + "blocks:\n  - fields: {items: [{label: A, value: {include: f0, params: {x: metadata.name}}}]}\n"
		onlyProblem(t, bounded(t, plugin(t, files), 10, 16<<20, 5*time.Second), "includes nest deeper than 4")
	})
	t.Run("more expressions than a template may have", func(t *testing.T) {
		files := map[string]string{"ui/fragments/f.yaml": "schema: ui/1.1\nparams: {x: {}}\nvalue: {text: \"params.x + 'a'\", tooltip: \"params.x + 'b'\"}\n"}
		var b strings.Builder
		b.WriteString(strings.Replace(tabHead, "ui/1.0", "ui/1.1", 1) + "blocks:\n")
		for i := range 600 {
			if i%40 == 0 {
				b.WriteString("  - fields:\n      items:\n")
			}
			fmt.Fprintf(&b, "        - {label: A, value: {include: f, params: {x: \"'%d'\"}}}\n", i)
		}
		files["ui/tab.yaml"] = b.String()
		set := bounded(t, plugin(t, files), MaxExpressions, 128<<20, 60*time.Second)
		onlyProblem(t, set, "more than 1000 expressions")
	})
	// What an argument costs, it costs in each place.
	t.Run("costly", func(t *testing.T) {
		set := loadFiles(t, map[string]string{
			"ui/fragments/f.yaml": "schema: ui/1.1\nparams: {x: {}}\nvalue: {text: \"params.x + params.x\"}\n",
			"ui/t.yaml":           podTab11 + "blocks:\n  - fields: {items: [{label: A, value: {include: f, params: {x: \"string(size([" + strings.TrimSuffix(strings.Repeat("0,", 90), ",") + "].map(a, [1,2,3,4,5,6,7,8,9].map(b, a + b))))\"}}}]}\n",
		})
		testza.AssertEqual(t, 0, set.Errors(), problemLines(set.Problems))
		r := Evaluate(t.Context(), set.Templates[0], baseBindings())
		testza.AssertContains(t, string(r.JSON), "too expensive")
	})
}
