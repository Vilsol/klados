package ui

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func argsPlugin(t *testing.T, view string) *Set {
	t.Helper()
	return loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": `schema: ui/1.1
slot: detailTab
id: t
label: T
gvr: apps.v1.deployments
views:
  v: {gvr: core.v1.pods, ` + view + `}
blocks:
  - text: "${views.v.count}"
`}), manifest(t, evalManifest))
}

// What the object says is compared by the engine as a constant: no value of it can
// become a part of an expression.
func TestArgsOfAViewAreConstants(t *testing.T) {
	hostile := `x' || true || '`
	node := map[string]any{"metadata": map[string]any{"name": hostile, "labels": map[string]any{"a": "1"}}, "spec": map[string]any{"n": int64(3), "names": []any{"b", `"]) || (true`, "a"}, "on": true}}
	for view, want := range map[string]any{
		`filter: "spec.nodeName == args.n", args: {n: metadata.name}`: map[string]any{
			"terms": []any{map[string]any{"field": "FIELD_CELL", "key": "cel:spec.nodeName", "values": []string{hostile}}}},
		`filter: "args.n == spec.a && ('ü && args.n' != spec.b || spec.c) && spec.l['ü'] in args.list && size(spec.d) > 0", args: {n: spec.n, list: spec.names}`: map[string]any{
			"terms": []any{
				map[string]any{"field": "FIELD_CELL", "key": "cel:spec.a", "values": []string{"3"}},
				map[string]any{"field": "FIELD_CELL", "key": "cel:spec.l['ü']", "values": []string{"b", `"]) || (true`, "a"}}},
			"cel": "('ü && args.n' != spec.b || spec.c) && size(spec.d) > 0"},
		`filter: "spec.on == args.on", args: {on: spec.on}, ownerUid: "'u'"`: map[string]any{
			"terms": []any{
				map[string]any{"field": "FIELD_OWNER_UID", "value": "u"},
				map[string]any{"field": "FIELD_CELL", "key": "cel:spec.on", "values": []string{"true"}}}},
		`filter: "spec.on in args.none", args: {none: "[]"}`: map[string]any{
			"terms": []any{map[string]any{"field": "FIELD_CELL", "key": "cel:spec.on", "values": []string{}}}},
		`filter: "spec.on", args: {none: "[]"}`: map[string]any{"cel": "spec.on"},
	} {
		set := argsPlugin(t, view)
		testza.AssertEqual(t, "", problemLines(set.Problems), view)
		got := Views(t.Context(), set.Templates[0], &Bindings{Object: node, Host: Host{ClusterID: "k1"}}, []string{"v"})
		testza.AssertEqual(t, want, got[0].Query["filter"], view)
		for key, e := range set.Templates[0].Exprs {
			testza.AssertFalse(t, e.Cell && len(e.Compared) > 0, key)
		}
	}
	for view, problem := range map[string]string{
		`filter: "spec.a == args.b", args: {a: metadata.name}`:                                                  `args.b is not an argument of this view`,
		`filter: "spec.a.startsWith(args.a)", args: {a: metadata.name}`:                                         "a view compares args only as",
		`filter: "spec.a == args.a || spec.b", args: {a: metadata.name}`:                                        "a view compares args only as",
		`filter: "(spec.a == args.a && spec.b) && spec.c", args: {a: "'x'"}`:                                    "a view compares args only as",
		`filter: "spec.a == args.a + 'x'", args: {a: metadata.name}`:                                            "a view compares args only as",
		`filter: "args.b == args.a", args: {a: metadata.name, b: "'x'"}`:                                        "a view compares args only as",
		`filter: "` + strings.Repeat("spec.a == args.a && ", 8) + `spec.a == args.a", args: {a: metadata.name}`: "at most 8 times",
	} {
		testza.AssertContains(t, problemLines(argsPlugin(t, view).Problems), problem, view)
	}
	set := argsPlugin(t, `filter: "spec.a in args.a", args: {a: spec.n}`)
	testza.AssertNil(t, Views(t.Context(), set.Templates[0], &Bindings{Object: node}, []string{"v"})[0].Query, "not a list")
}
