package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

const resolveManifest = `{"schemaVersion":1,"name":"pp","version":"1.0.0","displayName":"PP","minHostVersion":"1.0.0",
"permissions":{"resources":[{"group":"","version":"v1","resource":"pods","verbs":["get","list","watch","patch","delete"]},{"group":"","version":"v1","resource":"configmaps","verbs":["get","create"]}]},
"extensions":{"ui":["ui"],"enrichers":{"wasm":"p.wasm","gvrs":["core.v1.pods"]}}}`

func resolveTemplate(t *testing.T, rest string) *Template {
	t.Helper()
	dir := plugin(t, map[string]string{"ui/t.yaml": "schema: ui/1.0\nslot: detailTab\nid: t\nlabel: T\ngvr: core.v1.pods\n" + rest})
	set := loadPlugin(t, dir, manifest(t, resolveManifest))
	if len(set.Problems) > 0 {
		t.Fatal(problemLines(set.Problems))
	}
	return set.Templates[0]
}

func podInputs(spec map[string]any) *Bindings {
	return &Bindings{
		Object: map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "web", "namespace": "default", "uid": "u1"}, "spec": spec},
		Host:   Host{ClusterID: "k1", Plugin: "pp", Now: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)},
	}
}

func resolveIt(t *testing.T, tmpl *Template, in *Bindings, key string, row *Row) *ResolvedAction {
	t.Helper()
	a, err := ResolveAction(context.Background(), tmpl, "", in, key, row)
	testza.AssertNoError(t, err)
	if err != nil {
		t.FailNow()
	}
	return a
}

// An action is found by the key it has in the model: every action a model
// holds, and nothing else.
func TestResolveAction_FindsWhatIsDrawn(t *testing.T) {
	tmpl := resolveTemplate(t, `blocks:
  - repeat: spec.items
    blocks:
      - actions:
          - {label: Kill, target: "ref('core.v1.pods', 'default', item)", delete: {}}
  - list:
      items: spec.items
      item: {title: item, onClick: {label: Go, copy: item}, actions: [{label: Copy, copy: item}]}
  - tabs:
      - {id: a, label: A, blocks: [{actions: [{label: Shown, copy: "'a'"}]}]}
      - {id: b, label: B, blocks: [{actions: [{label: Hidden, copy: "'b'"}]}]}
`)
	in := podInputs(map[string]any{"items": []any{"x", "y"}})
	for key, want := range map[string]string{"1[1]:onClick:go": "y", "1[0]:copy": "x", "2/a.0:shown": "a"} {
		testza.AssertEqual(t, want, resolveIt(t, tmpl, in, key, nil).Effect.Text, key)
	}
	for _, key := range []string{"2/b.0:hidden", "nope", "", "1[2]:copy", "0"} {
		_, err := ResolveAction(context.Background(), tmpl, "", in, key, nil)
		testza.AssertErrorIs(t, err, ErrNoAction, key)
	}

	// A key is a place: another item in it is another target.
	was := resolveIt(t, tmpl, in, "1[0]:copy", nil)
	now := resolveIt(t, tmpl, podInputs(map[string]any{"items": []any{"y", "x"}}), "1[0]:copy", nil)
	testza.AssertNotEqual(t, was.Does(), now.Does())
	testza.AssertEqual(t, was.Does(), resolveIt(t, tmpl, podInputs(map[string]any{"items": []any{"x", "z"}}), "1[0]:copy", nil).Does())
}

func TestResolveAction_Ambiguous(t *testing.T) {
	tmpl := resolveTemplate(t, "blocks:\n  - actions:\n      - {id: a, label: A, copy: \"'a'\"}\n      - {id: b, label: B, delete: {}}\n")
	acts := tmpl.getPlan().root.list("blocks")[0].list("actions")
	acts[1].f["id"] = acts[0].f["id"]
	_, err := ResolveAction(context.Background(), tmpl, "", podInputs(nil), "0:a", nil)
	testza.AssertErrorIs(t, err, ErrAmbiguousAction)
}

// What the model had no room for was not shown.
func TestResolveAction_NotWhatWasCut(t *testing.T) {
	tmpl := resolveTemplate(t, "blocks:\n  - repeat: lists.range(50)\n    blocks:\n      - text: \"${spec.big}\"\n  - actions:\n      - {label: Kill, delete: {}}\n")
	small := resolveIt(t, tmpl, podInputs(map[string]any{"big": "x"}), "1:kill", nil)
	testza.AssertEqual(t, "delete", small.Kind)
	_, err := ResolveAction(context.Background(), tmpl, "", podInputs(map[string]any{"big": strings.Repeat("x", 40_000)}), "1:kill", nil)
	testza.AssertErrorIs(t, err, ErrNoAction)
}

// What an action sends is exact, or it is an error: the model cuts what it
// shows, an effect is never cut.
func TestResolveAction_EffectsAreExact(t *testing.T) {
	tmpl := resolveTemplate(t, `blocks:
  - actions:
      - {label: Copy, copy: spec.text}
      - {label: Patch, patch: {body: "{'spec': {'v': spec.text}}"}}
`)
	long := strings.Repeat("é", MaxStringBytes)
	in := podInputs(map[string]any{"text": long})
	testza.AssertTrue(t, resolveIt(t, tmpl, in, "0:copy", nil).Effect.Text == long)
	body := resolveIt(t, tmpl, in, "0:patch", nil).Effect.Patch.Body.(map[string]any)
	testza.AssertTrue(t, body["spec"].(map[string]any)["v"] == long)

	in = podInputs(map[string]any{"text": strings.Repeat("x", maxEffectWork+1)})
	_, err := ResolveAction(context.Background(), tmpl, "", in, "0:patch", nil)
	testza.AssertNotNil(t, err)

	deep := any("x")
	for range 300 {
		deep = []any{deep}
	}
	_, err = exactJSON(deep)
	testza.AssertNotNil(t, err)
	_, err = exactJSON(map[string]any{"f": func() {}})
	testza.AssertNotNil(t, err)
}

// Every part of an action is part of what is compared.
func TestResolvedAction_DoesCoversEverything(t *testing.T) {
	variants := []string{
		"{label: A, patch: {body: \"{'a': 1}\"}}",
		"{label: B, id: a, patch: {body: \"{'a': 1}\"}}",
		"{label: A, patch: {body: \"{'a': 2}\"}}",
		"{label: A, patch: {body: \"dyn({'a': 3})\"}}",
		"{label: A, patch: {body: \"dyn({'a': 3})\", subresource: status}}",
		"{label: A, patch: {body: \"{'a': 1}\", ifUnchanged: true}}",
		"{label: A, patch: {body: \"{'a': 1}\", undo: {body: \"{'a': 0}\"}}}",
		"{label: A, patch: {body: \"[{'op': 'remove', 'path': '/a'}]\", type: json}}",
		"{label: A, target: \"ref('core.v1.pods', 'default', 'db')\", patch: {body: \"{'a': 1}\"}}",
		"{label: A, delete: {}}",
		"{label: A, delete: {propagation: orphan}}",
		"{label: A, command: x, mutates: true}",
		"{label: A, command: x, mutates: false}",
		"{label: A, command: z, mutates: true}",
		"{label: A, command: x, mutates: true, args: {k: \"1\"}}",
		"{label: A, copy: \"'x'\"}",
		"{label: A, external: \"'https://a.example/1'\"}",
		"{label: A, external: \"'https://a.example/2'\"}",
		"{label: A, open: \"ref('core.v1.pods', 'default', 'db')\"}",
		"{label: A, open: \"ref('core.v1.pods', 'default', 'db')\", in: page}",
		"{label: A, navigate: {to: overview}}",
		"{label: A, navigate: {to: events}}",
		"{label: A, openPanel: yaml}",
		"{label: A, openPanel: edit}",
		"{label: A, refresh: true}",
		"{label: A, download: {content: \"'x'\", filename: a}}",
		"{label: A, download: {content: \"'y'\", filename: a}}",
	}
	seen := map[string]string{}
	for _, v := range variants {
		d := resolveIt(t, resolveTemplate(t, "blocks:\n  - actions:\n      - "+v+"\n"), podInputs(nil), "0:a", nil).Does()
		testza.AssertEqual(t, "", seen[d], v)
		seen[d] = v
	}
}

// onSuccess is evaluated after the action, within a budget of its own.
func TestResolvedAction_Succeeded(t *testing.T) {
	tmpl := resolveTemplate(t, `blocks:
  - actions:
      - {label: A, delete: {}, onSuccess: {toast: "Got ${result.n}", close: true, navigate: {label: x, navigate: {to: overview}}}}
      - {label: Docs, external: "'https://example.com/'"}
`)
	ctx, cancel := context.WithCancel(context.Background())
	a, err := ResolveAction(ctx, tmpl, "", podInputs(nil), "0:a", nil)
	testza.AssertNoError(t, err)
	cancel()
	got := a.Succeeded(context.Background(), map[string]any{"n": int64(3)})
	testza.AssertEqual(t, Success{Toast: "Got 3", Close: true, Then: &Perform{Kind: "navigate", Navigate: &Navigate{To: "overview"}}}, got)

	// A link opens on a click only, also in a template that the loader let pass.
	then := a.n.child("onSuccess").child("navigate").f
	delete(then, "navigate")
	then["external"] = tmpl.getPlan().root.list("blocks")[0].list("actions")[1].f["external"]
	testza.AssertNil(t, a.Succeeded(context.Background(), nil).Then)

	a.s = nil
	testza.AssertEqual(t, Success{}, a.Succeeded(context.Background(), nil), "the action was done, whatever fails now")
}

func TestResolveAction_Budget(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := ResolveAction(ctx, resolveTemplate(t, "blocks:\n  - actions:\n      - {label: A, copy: spec.x + 'y'}\n"), "", podInputs(nil), "0:a", nil)
	testza.AssertNotNil(t, err)
	testza.AssertFalse(t, errors.Is(err, ErrNoAction))
}

// An action whose effect cannot depend on the row does the same whatever the
// window showed of it; every way in which it can is known.
func TestResolvedAction_ReadsRow(t *testing.T) {
	for action, want := range map[string]bool{
		`{label: A, patch: {body: "{'a': 1}"}}`: false,
		`{label: A, delete: {}}`:                false,
		`{label: A, patch: {body: "{'a': spec.x}"}, when: row.spec.on, disabledWhen: row.spec.off, disabledReason: "${row.spec.why}", confirm: "Sure of ${row.spec.x}?", onSuccess: {toast: "${row.metadata.name}"}}`: false,
		`{label: A, patch: {body: "{'a': row.spec.x}"}}`:                                      true,
		`{label: A, patch: {body: "{'a': plugins.pp.x}"}}`:                                    true,
		`{label: A, patch: {body: "{'a': let.x}"}}`:                                           true,
		`{label: A, patch: {body: "{'a': 1}", undo: {body: "{'a': row.spec.x}"}}}`:            true,
		`{label: A, target: "ref('core.v1.pods', 'default', row.spec.x)", delete: {}}`:        true,
		`{label: A, command: x, mutates: true, args: {n: row.spec.x}}`:                        true,
		`{label: A, copy: row.spec.x}`:                                                        true,
		`{label: A, navigate: {to: list, gvr: core.v1.pods, namespaces: "[row.metadata.x]"}}`: true,
		`{label: A, download: {content: "'x'", filename: "${row.metadata.name}.txt"}}`:        true,
	} {
		tmpl := resolveTemplate(t, "let: {x: metadata.name}\nviews:\n  pods: {gvr: core.v1.pods}\nblocks:\n  - table:\n      view: pods\n      columns: [{label: Name, value: metadata.name}]\n      rowActions:\n        - "+action+"\n")
		testza.AssertEqual(t, want, resolveIt(t, tmpl, podInputs(nil), "0:row:a", nil).ReadsRow(), action)
	}
	testza.AssertFalse(t, resolveIt(t, resolveTemplate(t, "blocks:\n  - actions:\n      - {label: A, patch: {body: \"{'a': let.x}\"}}\nlet: {x: metadata.name}\n"), podInputs(nil), "0:a", nil).ReadsRow(), "it has no row")
}

// The kind of an object to apply is the one the loader checked the plugin's
// verbs for, whatever the expression makes.
func TestResolveAction_ApplyIsOfTheCheckedKind(t *testing.T) {
	tmpl := resolveTemplate(t, "blocks:\n  - actions:\n      - {label: A, apply: {object: \"{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'x', 'namespace': 'default'}}\"}}\n")
	testza.AssertEqual(t, "core.v1.configmaps", resolveIt(t, tmpl, podInputs(nil), "0:a", nil).Target.GVR)
	tmpl.getPlan().root.list("blocks")[0].list("actions")[0].child("apply").get("object").expr.Target = "core.v1.secrets"
	_, err := ResolveAction(context.Background(), tmpl, "", podInputs(nil), "0:a", nil)
	testza.AssertNotNil(t, err)
}

// A row shows no plugin's output but this one's, under its own name.
func TestResolveAction_RowHidesOtherPlugins(t *testing.T) {
	tmpl := resolveTemplate(t, "views:\n  pods: {gvr: core.v1.pods}\nblocks:\n  - table:\n      view: pods\n      columns: [{label: Name, value: metadata.name}]\n      rowActions:\n        - {label: A, copy: \"has(row.plugins) ? 'seen' : 'hidden'\"}\n")
	row := podInputs(nil).Object
	row["plugins"] = map[string]any{"other": map[string]any{"token": "x"}}
	testza.AssertEqual(t, "hidden", resolveIt(t, tmpl, podInputs(nil), "0:row:a", &Row{Object: row}).Effect.Text)
}

const chained = `label: T
blocks:
  - actions:
      - label: Both
        target: "ref('core.v1.pods', 'shop', 'db')"
        patch: {body: "{'a': 1}"}
        onSuccess:
          run:
            label: Own
            when: "!spec.?alone.orValue(false)"
            disabledWhen: spec.?off.orValue(false)
            disabledReason: It is off
            patch: {body: "{'b': metadata.name}"}
`

// What follows an action is in the model under it, has a key of its own, and is found
// by it. What is in its way is in the way of the first.
func TestResolveAction_WhatFollows(t *testing.T) {
	tm := tmpl(t, "detailTab", gvrPods, chained)
	with := func(spec map[string]any) *Bindings {
		return &Bindings{Object: map[string]any{"metadata": map[string]any{"name": "web", "namespace": "shop"}, "spec": spec}}
	}
	first, err := ResolveAction(t.Context(), tm, "", with(map[string]any{}), "0:both", nil)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, first.Step)
	testza.AssertEqual(t, "0:both:then:own", first.Then.K)
	then, err := ResolveAction(t.Context(), tm, "", with(map[string]any{}), first.Then.K, nil)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, then.Step)
	testza.AssertEqual(t, map[string]any{"b": "web"}, then.Effect.Patch.Body)
	testza.AssertEqual(t, "web", then.Target.Name)

	alone, err := ResolveAction(t.Context(), tm, "", with(map[string]any{"alone": true}), "0:both", nil)
	testza.AssertNoError(t, err)
	testza.AssertNil(t, alone.Then)
	off, err := ResolveAction(t.Context(), tm, "", with(map[string]any{"off": true}), "0:both", nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "Own: It is off", off.DisabledReason)
}

// A bulk action is evaluated once for all rows, and resolved for each.
func TestFindAction_Bulk(t *testing.T) {
	tm := tmpl(t, "detailTab", gvrPods, `label: T
blocks:
  - table:
      rows: spec.names
      rowKey: row
      select: multi
      let: {upper: row.upperAscii()}
      columns: [{label: Name, value: row}]
      bulkActions:
        - label: Suspend
          target: "ref('core.v1.pods', 'shop', row)"
          patch: {body: "{'name': let.upper}"}
          when: row != 'hidden'
          confirm: {title: "Suspend ${total}?", typeToConfirm: "'yes'"}
          onSuccess: {toast: "Suspended ${row}"}
`)
	b := &Bindings{Object: map[string]any{"metadata": map[string]any{"name": "web"}, "spec": map[string]any{"names": []any{"a", "b", "hidden"}}}}
	_, err := ResolveAction(t.Context(), tm, "", b, "0:bulk:suspend", nil)
	testza.AssertErrorIs(t, err, ErrBulkAction)
	f, err := FindAction(t.Context(), tm, "", b, "0:bulk:suspend")
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, f.Bulk())
	testza.AssertEqual(t, []string{"a", "b", "hidden"}, f.Rows)
	for _, name := range []string{"a", "b"} {
		r, err := f.Resolve(t.Context(), name, nil)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, name, r.Target.Name)
		testza.AssertEqual(t, map[string]any{"name": strings.ToUpper(name)}, r.Effect.Patch.Body)
	}
	_, err = f.Resolve(t.Context(), "hidden", nil)
	testza.AssertErrorIs(t, err, ErrNoAction)
	_, err = f.Resolve(t.Context(), "gone", nil)
	testza.AssertErrorIs(t, err, ErrRowGone)
	q, err := f.Asked(t.Context(), 2)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, &Confirm{Title: "Suspend 2?", TypeToConfirm: "yes"}, q.Confirm)
	testza.AssertEqual(t, "", q.Succeeded(t.Context(), nil).Toast, "it is about one row")
}
