package schema

import (
	"strings"
	"testing"
)

const tabHead = "schema: ui/1.0\nslot: detailTab\nid: t\ngvr: apps.v1.deployments\n"

// block wraps one block (YAML, a flow map) into a detail tab.
func block(b string) string { return tabHead + "blocks:\n  - " + b + "\n" }

// TestInvalidTemplatesNameThePath checks that each mistake fails and that
// one violation points at the offending node; want names text a message
// there must contain (the key, when the node is the object that holds it).
func TestInvalidTemplatesNameThePath(t *testing.T) {
	cases := []struct {
		name, yaml, path, want string
	}{
		{"unknown root field", tabHead + "colour: red\nblocks: []\n", "", "colour"},
		{"spike schema word", "schema: ui.v1\nslot: page\nid: p\nblocks: []\n", "/schema", ""},
		{"slot that does not exist", "schema: ui/1.0\nslot: commandOverlay\nid: p\nblocks: []\n", "/slot", ""},
		{"bad template id", "schema: ui/1.0\nslot: page\nid: My_Page\nblocks: []\n", "/id", ""},
		{"per-object slot without gvr", "schema: ui/1.0\nslot: detailTab\nid: t\nblocks: []\n", "", "gvr"},
		{"global slot with gvr", "schema: ui/1.0\nslot: page\nid: p\ngvr: core.v1.pods\nblocks: []\n", "/gvr", ""},
		{"detail tab with a value", tabHead + "blocks: []\nvalue: {text: x}\n", "/value", ""},
		{"list column with blocks", "schema: ui/1.0\nslot: listColumn\nid: c\ngvr: core.v1.pods\nvalue: x\nblocks: []\n", "/blocks", ""},
		{"list column without a value", "schema: ui/1.0\nslot: listColumn\nid: c\ngvr: core.v1.pods\n", "", "value"},
		{"tick that is not a duration", tabHead + "tick: 5 seconds\nblocks: []\n", "/tick", ""},
		{"YAML 1.1 boolean as a label", "schema: ui/1.0\nslot: page\nid: p\nlabel: No\nblocks: []\n", "/label", ""},
		{"CEL field given a YAML boolean", block("{when: true, text: hi}"), "/blocks/0/when", ""},
		{"block without a type", block("{when: x}"), "/blocks/0", ""},
		{"unknown block type", block("{chart2: {}}"), "/blocks/0", ""},
		{"two block types", block("{text: a, markdown: b}"), "/blocks/0", ""},
		{"graph whose nodes have no id", block("{graph: {nodes: x, node: {label: b}}}"), "/blocks/0/graph", ""},
		{"graph of nodes and a source", block("{graph: {nodes: x, node: {id: a, label: b}, source: {ownership: {root: self, kinds: [core.v1.pods]}}}}"), "/blocks/0/graph", ""},
		{"a picture of another size", block("{picture: svg, size: huge}"), "/blocks/0/size", ""},
		{"tree source of two kinds", block("{tree: {source: {ownership: {root: self, kinds: [apps.v1.replicasets]}, schema: spec}}}"), "/blocks/0/tree/source", ""},
		{"search in objects", block("{tree: {source: {ownership: {root: self, kinds: [apps.v1.replicasets]}, search: spec.q}}}"), "/blocks/0/tree/source", "schema"},
		{"unknown field in a sibling-form block", block("{text: hi, colour: red}"), "/blocks/0", "colour"},
		{"object-form field outside the type key", block("{events: {}, compact: true}"), "/blocks/0", "compact"},
		{"unknown value field", block("{fields: {items: [{label: A, value: {text: x, colour: red}}]}}"), "/blocks/0/fields/items/0/value", "colour"},
		{"value with two types", block("{fields: {items: [{label: A, value: {badge: x, time: y}}]}}"), "/blocks/0/fields/items/0/value", ""},
		{"value without a type", block("{fields: {items: [{label: A, value: {tone: ok}}]}}"), "/blocks/0/fields/items/0/value", ""},
		{"field item without a label", block("{fields: {items: [{value: x}]}}"), "/blocks/0/fields/items/0", "label"},
		{"too many fields", block("{fields: {items: [" + strings.Repeat("{label: A, value: x},", 40) + "{label: A, value: x}]}}"), "/blocks/0/fields/items", ""},
		{"fields layout word", block("{fields: {layout: wide, items: [{label: A, value: x}]}}"), "/blocks/0/fields/layout", ""},
		{"unknown icon", block("{emptyState: {icon: unicorn, title: x}}"), "/blocks/0/emptyState/icon", ""},
		{"remote image", block("{fields: {items: [{label: A, value: {image: 'https://example.com/a.png', alt: a}}]}}"), "/blocks/0/fields/items/0/value/image", ""},
		{"progress value without max", block("{fields: {items: [{label: A, value: {value: x}}]}}"), "/blocks/0/fields/items/0/value", "max"},
		{"duration with since and until", block("{fields: {items: [{label: A, value: {since: a, until: b}}]}}"), "/blocks/0/fields/items/0/value", ""},
		{"bool labels that are not two", block("{fields: {items: [{label: A, value: {bool: x, labels: [On]}}]}}"), "/blocks/0/fields/items/0/value/labels", ""},
		{"table with view and rows", block("{table: {view: v, rows: x, columns: [{label: A, value: x}]}}"), "/blocks/0/table", ""},
		{"table without columns", block("{table: {rows: x}}"), "/blocks/0/table", "columns"},
		{"too many table columns", block("{table: {rows: x, columns: [" + strings.Repeat("{label: A, value: x},", 16) + "{label: A, value: x}]}}"), "/blocks/0/table/columns", ""},
		{"columns block with one column", block("{columns: [{width: 1, blocks: []}]}"), "/blocks/0/columns", ""},
		{"column width out of range", block("{columns: [{width: 5, blocks: []}, {width: 1, blocks: []}]}"), "/blocks/0/columns/0/width", ""},
		{"conditions column that does not exist", block("{conditions: x, columns: [type, colour]}"), "/blocks/0/columns/1", ""},
		{"repeat max over 200", block("{repeat: x, max: 500, blocks: []}"), "/blocks/0/max", ""},
		{"related for another object", block("{related: {for: data.other}}"), "/blocks/0/related/for", ""},
		{"action without a kind", block("{actions: [{label: Go}]}"), "/blocks/0/actions/0", ""},
		{"action with two kinds", block("{actions: [{label: Go, copy: x, external: y}]}"), "/blocks/0/actions/0", ""},
		{"action without a label", block("{actions: [{copy: x}]}"), "/blocks/0/actions/0", "label"},
		{"command without mutates", block("{actions: [{label: Renew, command: renew}]}"), "/blocks/0/actions/0", "mutates"},
		{"patch that claims not to mutate", block("{actions: [{label: Suspend, patch: {body: x}, mutates: false}]}"), "/blocks/0/actions/0/mutates", ""},
		{"disabledWhen without a reason", block("{actions: [{label: Go, copy: x, disabledWhen: y}]}"), "/blocks/0/actions/0", "disabledReason"},
		{"patch type word", block("{actions: [{label: Go, patch: {body: x, type: strategic}}]}"), "/blocks/0/actions/0/patch/type", ""},
		{"structural enum is words only", block("{table: {rows: x, select: many, columns: [{label: A, value: x}]}}"), "/blocks/0/table/select", ""},
		{"form without submit", block("{form: {id: f, inputs: [{id: a, label: A, type: text}]}}"), "/blocks/0/form", "submit"},
		{"input without a type", block("{form: {id: f, live: true, inputs: [{id: a, label: A}]}}"), "/blocks/0/form/inputs/0", "type"},
		{"input type that does not exist", block("{form: {id: f, live: true, inputs: [{id: a, label: A, type: slider}]}}"), "/blocks/0/form/inputs/0/type", ""},
		{"input field of another type", block("{form: {id: f, live: true, inputs: [{id: a, label: A, type: select, options: [x], rows: 3}]}}"), "/blocks/0/form/inputs/0/rows", ""},
		{"input id that is not an identifier", block("{form: {id: f, live: true, inputs: [{id: my-input, label: A, type: text}]}}"), "/blocks/0/form/inputs/0/id", ""},
		{"data source with two kinds", tabHead + "data: {x: {fn: f, const: 1}}\nblocks: []\n", "/data/x", ""},
		{"lookup without a name", tabHead + "data: {x: {lookup: {gvr: core.v1.secrets}}}\nblocks: []\n", "/data/x/lookup", "name"},
		{"lookupAll over 500", tabHead + "data: {x: {lookupAll: {gvr: core.v1.pods}, max: 1000}}\nblocks: []\n", "/data/x/max", ""},
		{"view with a bad GVR", tabHead + "views: {v: {gvr: pods}}\nblocks: []\n", "/views/v/gvr", ""},
		{"data name that is not an identifier", tabHead + "data: {my-data: {const: 1}}\nblocks: []\n", "/data", "my-data"},
		{"sidebar entry without a target", "schema: ui/1.0\nslot: sidebarEntry\nid: e\nentry: {category: A, label: B}\n", "/entry", "to"},
		{"command picker without a gvr", "schema: ui/1.0\nslot: command\nid: c\ntarget: picker\naction: {label: Go, copy: x}\n", "", "gvr"},
		{"dialog without a title", tabHead + "dialogs: {d: {blocks: []}}\nblocks: []\n", "/dialogs/d", "title"},
		{"dialog steps without submit", tabHead + "dialogs: {d: {title: T, steps: [{id: a, title: A, inputs: []}]}}\nblocks: []\n", "/dialogs/d", "submit"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			vs := validate(t, UIName, fromYAML(t, []byte(c.yaml)))
			if len(vs) == 0 {
				t.Fatalf("valid, want an error at %q", c.path)
			}
			var at []violation
			for _, v := range vs {
				if v.Path == c.path || (c.path == "" && v.Path == "/") {
					at = append(at, v)
				}
			}
			if len(at) == 0 {
				t.Fatalf("no violation at %q; got %v", c.path, vs)
			}
			if c.want != "" {
				var ok bool
				for _, v := range at {
					ok = ok || strings.Contains(v.Msg, c.want)
				}
				if !ok {
					t.Errorf("no message at %q mentions %q; got %v", c.path, c.want, at)
				}
			}
		})
	}
}

// TestValidTemplateShapes covers shapes the spec allows that its examples
// do not show.
func TestValidTemplateShapes(t *testing.T) {
	cases := map[string]string{
		"x- keys everywhere": tabHead + "x-note: a\nblocks:\n  - {x-why: b, text: hi}\n  - {fields: {x-c: 1, items: [{label: A, value: {text: x, x-d: 2}}]}}\n  - {actions: [{label: Go, copy: x, x-e: 3}]}\n",
		"value shorthand":    block("{fields: {items: [{label: Name, value: metadata.name}]}}"),
		"conditions default": block("{conditions: null, show: problems, columns: [type, message]}"),
		"link text":          block("{fields: {items: [{label: Docs, value: {link: \"'https://x'\", text: Docs}}]}}"),
		"bool labels":        block("{fields: {items: [{label: Enabled, value: {bool: x, labels: [Enabled, Disabled]}}]}}"),
		"progress value":     block("{fields: {items: [{label: Done, value: {value: a, max: b, label: \"${a} of ${b}\"}}]}}"),
		"table by view name": tabHead + "views: {pods: {gvr: core.v1.pods, ownerUid: metadata.uid}}\nblocks:\n  - {table: {view: pods, columns: [{label: Name, value: metadata.name}], rowActions: [{label: Logs, openPanel: logs}]}}\n",
		"include":            block("{include: source-ref, params: {ref: spec.sourceRef}}"),
		"fallback":           block("{chart: {series: [{label: CPU, usage: cpu}]}, fallback: {text: Needs a newer klados}}"),
		"live form":          block("{form: {id: f, live: true, inputs: [{id: warnings, label: Warnings only, type: toggle}]}}"),
		"context submenu":    "schema: ui/1.0\nslot: contextMenu\nid: m\ngvr: core.v1.pods\ngroup: Debug\nactions: [{label: A, copy: x}, {label: B, copy: z}]\n",
		"command picker":     "schema: ui/1.0\nslot: command\nid: c\ntarget: picker\ngvr: core.v1.pods\nkeywords: [shell]\naction: {label: Shell, openPanel: terminal}\n",
		"status bar click":   "schema: ui/1.0\nslot: statusBar\nid: s\nvalue: {badge: \"'ok'\"}\nonClick: {label: Open, navigate: {to: page, page: overview}}\n",
		"settings form":      "schema: ui/1.0\nslot: settings\nid: s\nblocks:\n  - {form: {id: s, inputs: [{id: interval, label: Interval, type: duration}], submit: {label: Save, saveSettings: true}}}\n",
		"create form steps":  "schema: ui/1.0\nslot: createForm\nid: c\ngvr: velero.io.v1.schedules\nsteps: [{id: a, title: What, inputs: [{id: name, label: Name, type: text}]}]\nsubmit: {label: Create, apply: {object: \"{'apiVersion': 'velero.io/v1', 'kind': 'Schedule'}\"}}\n",
		"every kind":         "schema: ui/1.0\nslot: detailTab\nid: yaml\ngvr: \"*\"\nblocks: [{yaml: {}}, {metadata: {for: self}}, {related: {}}]\n",
		"data sources":       tabHead + "data:\n  a: {fn: f, args: {n: metadata.name}, when: \"true\"}\n  b: {lookupAll: {gvr: core.v1.pods, labelSelector: spec.selector}, max: 50}\n  c: {metric: {usage: cpu}, refresh: 1m}\n  d: {const: [1, 2]}\nblocks: []\n",
		"minor version":      "schema: ui/1.3\nslot: page\nid: p\nblocks: []\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			for _, v := range validate(t, UIName, fromYAML(t, []byte(src))) {
				t.Error(v)
			}
		})
	}
}
