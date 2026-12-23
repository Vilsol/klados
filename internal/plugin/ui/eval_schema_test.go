package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// wide is a schema of n fields in each of depth levels below each other.
func wide(n, depth int) map[string]any {
	props := map[string]any{}
	for i := range n {
		f := map[string]any{"type": "string", "description": strings.Repeat("what it is for. ", 20)}
		if i == 0 && depth > 1 {
			f = map[string]any{"type": "array", "items": wide(n, depth-1)}
		}
		props[fmt.Sprintf("field%04d", i)] = f
	}
	return map[string]any{"type": "object", "properties": props}
}

func schemaOf(t *testing.T, schema map[string]any, search string, tabs map[string]string) (*Block, *Result) {
	t.Helper()
	tmpl := Load(Input{App: os.DirFS("builtin")}).Template("detailTab", "crd-schema")
	crd := map[string]any{"metadata": map[string]any{"name": "x"}, "spec": map[string]any{"versions": []any{map[string]any{"name": "v1", "served": true, "storage": true, "schema": map[string]any{"openAPIV3Schema": schema}}}}}
	r := Evaluate(context.Background(), tmpl, &Bindings{Object: crd, Host: Host{Plugin: App, Now: fixedNow}, Tabs: tabs, Forms: map[string]FormValues{"view": {Rev: 1, Values: map[string]any{"version": "v1", "search": search}}}})
	if r.Model == nil {
		t.Fatalf("no model: %s", r.Message)
	}
	assertValidModel(t, r.JSON)
	for _, b := range r.Model.Blocks {
		if b.T == "tree" {
			return b, r
		}
	}
	t.Fatal("no tree")
	return nil, nil
}

func names(nodes []*TreeNode) (out []string) {
	for _, n := range nodes {
		out = append(out, n.K)
		out = append(out, names(n.Children)...)
	}
	return out
}

// A schema of 10,000 fields shows what is at the top; the rest is a click or a
// search away, however many are open.
func TestSchemaTree_TenThousandFields(t *testing.T) {
	schema := wide(500, 20)
	b, r := schemaOf(t, schema, "", nil)
	testza.AssertEqual(t, []int{500, 500, 500}, []int{len(b.Nodes), len(b.Nodes[0].Children), b.Nodes[0].Children[0].More})
	testza.AssertFalse(t, b.Truncated)
	testza.AssertTrue(t, len(r.JSON) < MaxModelBytes)

	deep := strings.TrimSuffix(strings.Repeat("field0000.", 19), ".") + ".field0499"
	b, _ = schemaOf(t, schema, "field0499", nil)
	testza.AssertContains(t, names(b.Nodes), deep)
	testza.AssertLen(t, names(b.Nodes), 19+20)
	testza.AssertFalse(t, b.Truncated)

	small := wide(5, 8)
	tabs := map[string]string{}
	for i := 2; i <= 6; i++ {
		tabs["2["+strings.TrimSuffix(strings.Repeat("field0000.", i), ".")+"]"] = OpenNode
	}
	b, _ = schemaOf(t, small, "", tabs)
	testza.AssertLen(t, names(b.Nodes), 5*7)
}

// More fields than an evaluation looks at, and a schema deeper than any, end.
func TestSchemaTree_Bounds(t *testing.T) {
	b, _ := schemaOf(t, wide(MaxSchemaFields/10, 12), "nothing has this", nil)
	testza.AssertTrue(t, b.Truncated)
	testza.AssertLen(t, b.Nodes, 0)
	b, _ = schemaOf(t, wide(2, 100), "field0001", nil)
	testza.AssertTrue(t, b.Truncated)
	testza.AssertTrue(t, len(names(b.Nodes)) < 2*maxSchemaDepth+2)
}

func TestSchemaTree_FieldTypes(t *testing.T) {
	for want, schema := range map[string]map[string]any{
		"string (date-time)":        {"type": "string", "format": "date-time"},
		"[][]integer":               {"type": "array", "items": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}},
		"map[string][]string":       {"type": "object", "additionalProperties": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}},
		"object with any fields":    {"type": "object", "x-kubernetes-preserve-unknown-fields": true},
		"any type":                  {},
		"integer or string or null": {"x-kubernetes-int-or-string": true, "nullable": true},
		"io.k8s.JSONSchemaProps":    {"$ref": "#/definitions/io.k8s.JSONSchemaProps"},
	} {
		testza.AssertEqual(t, want, fieldType(schema, 0))
	}
	about := aboutField(map[string]any{"type": "array", "items": map[string]any{"enum": []any{"a", "", int64(3)}}, "default": []any{}, "description": "One\n  line."})
	testza.AssertEqual(t, "Default: []\nOne of: a, \"\", 3\nOne line.", about)
}

func BenchmarkSchemaTree(b *testing.B) {
	schema := wide(500, 20)
	tmpl := Load(Input{App: os.DirFS("builtin")}).Template("detailTab", "crd-schema")
	crd := map[string]any{"metadata": map[string]any{"name": "x"}, "spec": map[string]any{"versions": []any{map[string]any{"name": "v1", "served": true, "storage": true, "schema": map[string]any{"openAPIV3Schema": schema}}}}}
	for _, search := range []string{"", "field0499"} {
		b.Run("search="+search, func(b *testing.B) {
			for range b.N {
				Evaluate(context.Background(), tmpl, &Bindings{Object: crd, Host: Host{Plugin: App, Now: fixedNow}, Forms: map[string]FormValues{"view": {Rev: 1, Values: map[string]any{"version": "v1", "search": search}}}})
			}
		})
	}
}
