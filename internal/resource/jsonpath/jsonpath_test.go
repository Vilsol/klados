package jsonpath_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utiljson "k8s.io/apimachinery/pkg/util/json"
	k8sjsonpath "k8s.io/client-go/util/jsonpath"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/resource/jsonpath"
)

// The fixture is written from jsonpath.ts by
// frontend/src/lib/registry/__tests__/generator.golden.test.ts: every path's
// translation there, and the objects to evaluate them on. Expected values
// come from client-go's evaluator, never from the fixture.
const goldenFile = "../testdata/discovery_descriptors.json"

type translation struct {
	JSONPath string `json:"jsonPath"`
	Expr     string `json:"expr"`
}

type golden struct {
	Objects    map[string]json.RawMessage `json:"objects"`
	JSONPaths  []translation              `json:"jsonPaths"`
	ScalePaths []struct {
		Path string `json:"path"`
		Expr string `json:"expr"`
	} `json:"scalePaths"`
}

func load(t *testing.T) (golden, map[string]map[string]any) {
	t.Helper()
	raw, err := os.ReadFile(goldenFile)
	testza.AssertNoError(t, err)
	var g golden
	testza.AssertNoError(t, json.Unmarshal(raw, &g))
	testza.AssertGreater(t, len(g.JSONPaths), 100)
	objects := map[string]map[string]any{}
	for name, rawObj := range g.Objects {
		// As the API machinery decodes objects: integers are int64.
		var obj map[string]any
		testza.AssertNoError(t, utiljson.Unmarshal(rawObj, &obj))
		objects[name] = obj
	}
	testza.AssertGreater(t, len(objects), 2)
	return g, objects
}

func TestTranslatesLikeTheFrontend(t *testing.T) {
	g, _ := load(t)
	for _, tr := range g.JSONPaths {
		testza.AssertEqual(t, tr.Expr, jsonpath.ToCEL(tr.JSONPath), tr.JSONPath)
	}
	testza.AssertGreater(t, len(g.ScalePaths), 5)
	for _, s := range g.ScalePaths {
		testza.AssertEqual(t, s.Expr, jsonpath.ScaleReplicasPathToCEL(s.Path), s.Path)
	}
}

const gvr = "example.com.v1.things"

// projector computes exprs on an object as the realtime list does for the
// printer columns of a derived descriptor.
func projector(t *testing.T, exprs []string) func(obj map[string]any) []realtime.Cell {
	t.Helper()
	return projectorOf(t, exprs, true)
}

func projectorOf(t *testing.T, exprs []string, fromJSONPath bool) func(obj map[string]any) []realtime.Cell {
	t.Helper()
	desc := &resource.Descriptor{Group: "example.com", Version: "v1", Resource: "things"}
	for i, e := range exprs {
		desc.Columns = append(desc.Columns, resource.Column{Name: "c" + strconv.Itoa(i), Expr: e, RenderType: resource.RenderText, FromJSONPath: fromJSONPath})
	}
	p := projection.New(context.Background(), projection.Options{Descriptor: func(string) *resource.Descriptor { return desc }})
	set := p.Columns(gvr)
	idx := make([]int, len(exprs))
	for i := range exprs {
		var ok bool
		idx[i], ok = set.Index("c" + strconv.Itoa(i))
		testza.AssertTrue(t, ok, exprs[i])
	}
	return func(obj map[string]any) []realtime.Cell {
		cells := p.Project("c", gvr, set, &unstructured.Unstructured{Object: obj}, nil)
		out := make([]realtime.Cell, len(exprs))
		for i, at := range idx {
			out[i] = cells[at]
		}
		return out
	}
}

func evaluate(t *testing.T, exprs []string, obj map[string]any) []realtime.Cell {
	t.Helper()
	return projector(t, exprs)(obj)
}

// plain turns a value into what encoding/json reads back, "" for none.
func plain(t *testing.T, v any) any {
	t.Helper()
	if v == nil {
		return ""
	}
	raw, err := json.Marshal(v)
	testza.AssertNoError(t, err)
	var out any
	testza.AssertNoError(t, json.Unmarshal(raw, &out))
	return out
}

func cellValue(t *testing.T, c realtime.Cell) any {
	t.Helper()
	switch c.Kind() {
	case realtime.CellNull:
		return ""
	case realtime.CellString:
		return c.Str()
	case realtime.CellInt:
		return float64(c.Int())
	case realtime.CellDouble:
		return c.Double()
	case realtime.CellBool:
		return c.Bool()
	case realtime.CellJSON:
		var v any
		testza.AssertNoError(t, json.Unmarshal([]byte(c.Str()), &v))
		return plain(t, v)
	}
	return fmt.Sprintf("<cell kind %d>", c.Kind())
}

// kubectl is what kubectl get prints for jsonPath on obj: the API server's
// table convertor (apiextensions-apiserver tableconvertor.go) parses
// "{"+jsonPath+"}" with client-go's util/jsonpath, allowing missing keys, and
// takes the first result; an evaluation error prints nothing.
func kubectl(t *testing.T, jsonPath string, obj map[string]any) (any, error) {
	t.Helper()
	j := k8sjsonpath.New("column")
	testza.AssertNoError(t, j.Parse("{"+jsonPath+"}"), jsonPath)
	j.AllowMissingKeys(true)
	results, err := j.FindResults(obj)
	if err != nil {
		return "", err
	}
	if len(results) == 0 || len(results[0]) == 0 {
		return "", nil
	}
	return plain(t, results[0][0].Interface()), nil
}

// Every path the generators translate is one client-go parses and compiles
// in the Projector, and its value on each fixture object is what kubectl
// prints (nothing where kubectl fails).
func TestEvaluatesLikeKubectl(t *testing.T) {
	g, objects := load(t)
	var paths, exprs []string
	for _, tr := range g.JSONPaths {
		if tr.Expr != "" {
			testza.AssertNoError(t, projection.CheckExpr(tr.Expr), tr.JSONPath)
			paths = append(paths, tr.JSONPath)
			exprs = append(exprs, tr.Expr)
		}
	}
	for name, obj := range objects {
		cells := evaluate(t, exprs, obj)
		for i, p := range paths {
			want, err := kubectl(t, p, obj)
			if err != nil {
				want = ""
			}
			testza.AssertEqual(t, want, cellValue(t, cells[i]), "%s on %s (kubectl error: %v)", p, name, err)
		}
	}
}

// Paths outside the dialect are never passed through.
func TestUnsupportedPathsHaveNoTranslation(t *testing.T) {
	for _, p := range []string{
		"", ".", "$", "spec.x", "{.spec.x}", ".spec..x", ".spec[0:2]", ".spec[0,1]", `.spec["x"]`,
		".spec.x y", ".last-seen", ".in.x", ".namespace.x", ".spec.a\\", ".spec.a\x01b",
		`.spec.l[?(@.a=="x\"y")]`, `.spec.l[?(@.a==@.b)]`, `.spec.l[?(@.m[?(@.t=="x")].v=="y")]`,
		".spec.n.all(a, a > 0)", ".spec." + strings.Repeat("a", 600), ".spec.a" + strings.Repeat("[-1]", 12),
	} {
		_, err := jsonpath.Parse(p)
		expr := ""
		if err == nil {
			p2, _ := jsonpath.Parse(p)
			expr, err = p2.CEL()
		}
		testza.AssertEqual(t, jsonpath.ErrUnsupported, err, p)
		testza.AssertEqual(t, "", expr, p)
		testza.AssertEqual(t, "", jsonpath.ToCEL(p), p)
	}
}

// A path whose evaluation would run past the Projector's cost limit is cut
// off: an error cell, not a stalled ingest.
func TestCostLimit(t *testing.T) {
	expr := jsonpath.ToCEL(".spec.n[*].m[*].x")
	testza.AssertNotEqual(t, "", expr)
	inner := make([]any, 100)
	for i := range inner {
		inner[i] = map[string]any{"y": int64(i)}
	}
	outer := make([]any, 100)
	for i := range outer {
		outer[i] = map[string]any{"m": inner}
	}
	cells := evaluate(t, []string{expr}, map[string]any{"spec": map[string]any{"n": outer}})
	testza.AssertEqual(t, realtime.StateCell(realtime.CellError), cells[0])
	small := []any{map[string]any{"m": inner[:3]}, map[string]any{"m": []any{map[string]any{"x": int64(7)}}}}
	cells = evaluate(t, []string{expr}, map[string]any{"spec": map[string]any{"n": small}})
	testza.AssertEqual(t, realtime.IntCell(7), cells[0], "the same path on a small object")
}

// A value of the wrong type under a path is an empty cell, as kubectl prints
// nothing, only in a column translated from a JSONPath; the same expression
// in any other column (built-in, plugin, user) is an error cell, because
// there it points at a bug.
func TestMistypedValueIsEmptyOnlyInDerivedColumns(t *testing.T) {
	exprs := []string{jsonpath.ToCEL(".spec.items[*].name"), jsonpath.ToCEL(".spec.l[0].x"), jsonpath.ToCEL(".spec.m.x")}
	for _, e := range exprs {
		testza.AssertNotEqual(t, "", e)
	}
	obj := map[string]any{"spec": map[string]any{"items": int64(7), "l": int64(5), "m": []any{map[string]any{"x": "in a list"}}}}
	for i, c := range projectorOf(t, exprs, true)(obj) {
		testza.AssertEqual(t, realtime.Cell{}, c, exprs[i])
	}
	for i, c := range projectorOf(t, exprs, false)(obj) {
		testza.AssertEqual(t, realtime.StateCell(realtime.CellError), c, exprs[i])
	}
}

// Random objects shaped by each translated path (keys present or missing,
// nulls, values of the wrong type, lists of every length, filter values that
// match or not) evaluate in
// the Projector to what kubectl prints, whenever kubectl evaluates without an
// error. Values of the wrong type stay out of lists a wildcard or filter
// iterates (see the package comment). One client-go quirk is left out: [*] is the slice [:], whose
// evalArray stops at the first empty list among several candidates (after an
// earlier wildcard or filter), dropping the matches of later ones; klados
// keeps looking, so such a list is never empty here.
func TestRandomObjectsMatchKubectl(t *testing.T) {
	g, _ := load(t)
	r := rand.New(rand.NewPCG(1, 2))
	compared := 0
	for _, tr := range g.JSONPaths {
		if tr.Expr == "" {
			continue
		}
		path, err := jsonpath.Parse(tr.JSONPath)
		testza.AssertNoError(t, err)
		project := projector(t, []string{tr.Expr})
		for range 200 {
			obj := map[string]any{path[0].Key: shaped(r, path[1:], false)}
			want, err := kubectl(t, tr.JSONPath, obj)
			if err != nil {
				continue
			}
			got := cellValue(t, project(obj)[0])
			if !reflect.DeepEqual(want, got) {
				raw, _ := json.Marshal(obj)
				t.Fatalf("%s on %s: kubectl %#v, Projector %#v", tr.JSONPath, raw, want, got)
			}
			compared++
		}
	}
	testza.AssertGreater(t, compared, 10000)
}

// shaped is a random value on which steps may or may not have results;
// several is whether an earlier step is a wildcard or filter.
func shaped(r *rand.Rand, steps []jsonpath.Step, several bool) any {
	if r.IntN(10) == 0 {
		return nil
	}
	if len(steps) == 0 {
		return leaf(r)
	}
	s, rest := steps[0], steps[1:]
	if !several && r.IntN(12) == 0 {
		return wrongType(r, s, steps, several)
	}
	switch s.Kind {
	case jsonpath.Field:
		m := map[string]any{"other": leaf(r)}
		if r.IntN(5) > 0 {
			m[s.Key] = shaped(r, rest, several)
		}
		return m
	case jsonpath.Index:
		n := s.Index
		if n < 0 {
			n = -n - 1
		}
		return list(r, 0, n+2, func() any { return shaped(r, rest, several) })
	case jsonpath.Wildcard:
		least := 0
		if several {
			least = 1
		}
		return list(r, least, 3, func() any { return shaped(r, rest, true) })
	}
	return list(r, 0, 4, func() any { return element(r, s, rest) })
}

// wrongType is a value of another type than step s reads: a list (holding
// what the field would) or a string for a field, a number for a wildcard
// (kubectl's .* also iterates maps and strings), a map or a string for an
// index or filter.
func wrongType(r *rand.Rand, s jsonpath.Step, steps []jsonpath.Step, several bool) any {
	switch s.Kind {
	case jsonpath.Field:
		if r.IntN(2) == 0 {
			return []any{shaped(r, steps, several)}
		}
		return "s"
	case jsonpath.Wildcard:
		return int64(3)
	}
	if r.IntN(2) == 0 {
		return map[string]any{"0": leaf(r)}
	}
	return "s"
}

func list(r *rand.Rand, least, most int, each func() any) []any {
	out := make([]any, least+r.IntN(most-least+1))
	for i := range out {
		out[i] = each()
	}
	return out
}

// element is a list element for filter s: its operand holds the literal or
// another value of the same type (or is missing), and rest may have results.
func element(r *rand.Rand, s jsonpath.Step, rest []jsonpath.Step) any {
	var compared any
	if s.Op != "" {
		compared = s.Value
		if r.IntN(2) == 0 {
			compared = differentFrom(s.Value)
		}
	} else {
		compared = leaf(r)
	}
	if len(s.Operand) == 0 {
		if len(rest) == 0 {
			return compared
		}
		return shaped(r, rest, true)
	}
	operand := withValue(r, s.Operand, compared)
	om, ok := operand.(map[string]any)
	if !ok {
		return operand
	}
	if tm, ok := shaped(r, rest, true).(map[string]any); ok {
		return merge(om, tm)
	}
	return om
}

// withValue is a value on which steps (fields and indexes) may lead to v.
func withValue(r *rand.Rand, steps []jsonpath.Step, v any) any {
	if len(steps) == 0 {
		return v
	}
	s, rest := steps[0], steps[1:]
	if s.Kind == jsonpath.Field {
		m := map[string]any{"other": leaf(r)}
		if r.IntN(6) > 0 {
			m[s.Key] = withValue(r, rest, v)
		}
		return m
	}
	n := s.Index
	if n < 0 {
		n = -n - 1
	}
	out := make([]any, n+r.IntN(2))
	for i := range out {
		out[i] = withValue(r, rest, differentFrom(v))
	}
	if len(out) > n {
		at := n
		if s.Index < 0 {
			at = len(out) - 1 - n
		}
		out[at] = withValue(r, rest, v)
	}
	return out
}

func merge(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range b {
		out[k] = v
	}
	for k, v := range a {
		am, aok := v.(map[string]any)
		bm, bok := out[k].(map[string]any)
		if aok && bok {
			out[k] = merge(am, bm)
		} else {
			out[k] = v
		}
	}
	return out
}

func differentFrom(v any) any {
	switch v := v.(type) {
	case string:
		return v + "-not"
	case int64:
		return v + 1
	case float64:
		return v + 0.25
	case bool:
		return !v
	}
	return "x"
}

func leaf(r *rand.Rand) any {
	switch r.IntN(6) {
	case 0:
		return "s" + strconv.Itoa(r.IntN(3))
	case 1:
		return int64(r.IntN(5) - 2)
	case 2:
		return float64(r.IntN(5)) + 0.5
	case 3:
		return r.IntN(2) == 0
	case 4:
		return map[string]any{"k": "v"}
	}
	return []any{"a", int64(1)}
}

// The fixture exercises every step kind and filter operator.
func TestFixtureCoversEveryStepKind(t *testing.T) {
	g, _ := load(t)
	kinds := map[jsonpath.Kind]bool{}
	ops := map[string]bool{}
	for _, tr := range g.JSONPaths {
		p, err := jsonpath.Parse(tr.JSONPath)
		if err != nil {
			continue
		}
		for _, s := range p {
			kinds[s.Kind] = true
			if s.Kind == jsonpath.Filter {
				ops[s.Op] = true
			}
		}
	}
	testza.AssertEqual(t, 4, len(kinds))
	var got []string
	for op := range ops {
		got = append(got, op)
	}
	slices.Sort(got)
	testza.AssertEqual(t, []string{"", "!=", "<", "<=", "==", ">", ">="}, got)
}
