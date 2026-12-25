package projection_test

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
)

var update = flag.Bool("update", false, "rewrite testdata/golden.json")

type fixture struct {
	GVR    string          `json:"gvr"`
	Object json.RawMessage `json:"object"`
}

func loadFixtures(t testing.TB) []fixture {
	t.Helper()
	raw, err := os.ReadFile("testdata/objects.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var out []fixture
	if err := yaml.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func decode(t testing.TB, raw []byte) *unstructured.Unstructured {
	t.Helper()
	u := &unstructured.Unstructured{}
	if err := u.UnmarshalJSON(raw); err != nil {
		t.Fatal(err)
	}
	return u
}

// variants of one fixture: as given, with nothing but identity, every leaf
// of another JSON type, and every top-level field null.
func variants(t testing.TB, f fixture) map[string]*unstructured.Unstructured {
	full := decode(t, f.Object)
	bare := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": full.GetAPIVersion(), "kind": full.GetKind(),
		"metadata": map[string]any{"name": full.GetName(), "uid": string(full.GetUID())},
	}}
	odd := decode(t, f.Object)
	for k, v := range odd.Object {
		if k != "apiVersion" && k != "kind" {
			odd.Object[k] = mutate(v)
		}
	}
	null := decode(t, f.Object)
	for k := range null.Object {
		if k != "apiVersion" && k != "kind" {
			null.Object[k] = nil
		}
	}
	return map[string]*unstructured.Unstructured{"full": full, "bare": bare, "odd": odd, "null": null}
}

func mutate(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, x := range v {
			out[k] = mutate(x)
		}
		return out
	case []any:
		return map[string]any{"0": int64(len(v))}
	case string:
		return int64(len(v))
	case int64, float64:
		return fmt.Sprint(v)
	case bool:
		return []any{v}
	default:
		return "odd"
	}
}

func render(c realtime.Cell) string {
	switch c.Kind() {
	case realtime.CellNull:
		return "null"
	case realtime.CellString:
		return "s:" + c.Str()
	case realtime.CellInt:
		return fmt.Sprintf("i:%d", c.Int())
	case realtime.CellDouble:
		return fmt.Sprintf("d:%g", c.Double())
	case realtime.CellBool:
		return fmt.Sprintf("b:%t", c.Bool())
	case realtime.CellTime:
		return "t:" + c.Time().Format(time.RFC3339Nano)
	case realtime.CellJSON:
		return "json:" + string(c.JSON())
	case realtime.CellPending:
		return "pending"
	case realtime.CellUnavailable:
		return "unavailable"
	default:
		return "error"
	}
}

// onDemandIDs is every overview and action id the descriptor offers.
func onDemandIDs(d *resource.Descriptor) []string {
	var ids []string
	for _, f := range d.OverviewFields {
		ids = append(ids, "overview:"+f.Label)
	}
	for _, a := range d.Actions {
		ids = append(ids, "action:"+a.Name)
	}
	return ids
}

type goldenCells map[string]map[string]map[string]string

func projectAll(t *testing.T) goldenCells {
	reg, enr := builtins(t)
	p := projection.New(context.Background(), projection.Options{Descriptor: descriptorsOf(reg), Enrichers: enr})
	fixtures := loadFixtures(t)
	covered := map[string]bool{}
	out := goldenCells{}
	for _, f := range fixtures {
		covered[f.GVR] = true
		d, ok := reg.Get(f.GVR)
		if !ok {
			t.Fatalf("fixture for unknown kind %s", f.GVR)
		}
		release, err := p.Require(f.GVR, onDemandIDs(d))
		testza.AssertNoError(t, err)
		defer release()
		cols := p.Columns(f.GVR)
		out[f.GVR] = map[string]map[string]string{}
		for name, obj := range variants(t, f) {
			cells := p.Project("", f.GVR, cols, obj, nil)
			testza.AssertLen(t, cells, len(cols.IDs))
			row := map[string]string{}
			for i, id := range cols.IDs {
				row[id] = render(cells[i])
			}
			for _, id := range cols.IDs {
				if i, ok := cols.Index(realtime.SortCellID(id)); ok {
					row[realtime.SortCellID(id)] = render(cells[i])
				}
			}
			out[f.GVR][name] = row
		}
	}
	for _, d := range resource.BuiltinDescriptors() {
		if !covered[d.GVR()] {
			t.Errorf("no fixture for built-in kind %s", d.GVR())
		}
	}
	return out
}

// TestBuiltinGolden evaluates every built-in column, input, sort cell,
// overview field and action of every built-in kind with cel-go on a
// representative object and on bare, oddly typed and null variants of it.
// Run with -update to rewrite testdata/golden.json, then review the diff.
func TestBuiltinGolden(t *testing.T) {
	got := projectAll(t)
	for gvr, vs := range got {
		for id, cell := range vs["full"] {
			if cell == "error" || cell == "unavailable" {
				t.Errorf("%s %s on a representative object: %s", gvr, id, cell)
			}
		}
		for variant, row := range vs {
			allError := len(row) > 0
			for _, cell := range row {
				allError = allError && cell == "error"
			}
			if allError {
				t.Errorf("%s %s: every cell is an error (projection panicked)", gvr, variant)
			}
		}
	}
	raw, err := json.MarshalIndent(got, "", "  ")
	testza.AssertNoError(t, err)
	raw = append(raw, '\n')
	if *update {
		testza.AssertNoError(t, os.WriteFile("testdata/golden.json", raw, 0o644))
		return
	}
	want, err := os.ReadFile("testdata/golden.json")
	testza.AssertNoError(t, err)
	if string(want) != string(raw) {
		var w goldenCells
		testza.AssertNoError(t, json.Unmarshal(want, &w))
		for _, gvr := range slices.Sorted(maps.Keys(got)) {
			for _, variant := range slices.Sorted(maps.Keys(got[gvr])) {
				for _, id := range slices.Sorted(maps.Keys(got[gvr][variant])) {
					if g, e := got[gvr][variant][id], w[gvr][variant][id]; g != e {
						t.Errorf("%s %s %s: got %q, golden %q", gvr, variant, id, g, e)
					}
				}
			}
		}
		t.Fatal("golden mismatch; rerun with -update if intended")
	}
}

// Three built-in expressions cel-js rendered blank (docs/REALTIME_REDESIGN.md,
// section 6.1) have values.
func TestExpressionsCelJSRenderedBlank(t *testing.T) {
	got := projectAll(t)
	testza.AssertEqual(t, "s:wd, wds", got["apiextensions.k8s.io.v1.customresourcedefinitions"]["full"]["overview:Short Names"])
	testza.AssertEqual(t, "s:true", got["storage.k8s.io.v1.csidrivers"]["full"]["Attach Required"])
	testza.AssertEqual(t, "s:true", got["storage.k8s.io.v1.csidrivers"]["full"]["overview:Attach Required"])
	testza.AssertEqual(t, "s:Pod/web-1", got["core.v1.events"]["full"]["Object"])
}

func TestRendererCells(t *testing.T) {
	got := projectAll(t)
	pod := got["core.v1.pods"]["full"]
	testza.AssertEqual(t, "i:3", pod["sort:Containers"])
	testza.AssertTrue(t, strings.HasPrefix(pod["Containers"], `json:{"containers":[{"group":"init","message":"terminated · Completed (0) — success\nFinished at: 2026-11-01T10:00:05Z","name":"migrate","restarts":0,"state":"completed"},{"group":"main","message":"running · ready\nStarted at: 2026-11-01T10:00:06Z","name":"app","restarts":2,"state":"healthy"}`), pod["Containers"])
	testza.AssertTrue(t, strings.HasSuffix(pod["Containers"], `"terminating":false}`), pod["Containers"])
	testza.AssertEqual(t, `json:{"level":"healthy","reason":"positive conditions met"}`, got["core.v1.nodes"]["full"]["Name:health"])
	testza.AssertEqual(t, `json:{"level":"healthy","reason":"positive conditions met"}`, got["batch.v1.jobs"]["full"]["Name:health"])
	testza.AssertEqual(t, "null", pod["Name:health"])
	testza.AssertEqual(t, `json:{"apiVersion":"apps/v1","kind":"ReplicaSet","name":"web-7d9f","uid":"rs-uid"}`, pod["Controlled By"])
	testza.AssertEqual(t, "s:ReplicaSet/web-7d9f", pod["sort:Controlled By"])
	testza.AssertEqual(t, "null", got["core.v1.pods"]["bare"]["Controlled By"])
	testza.AssertEqual(t, "t:2026-11-01T10:00:00Z", pod["Age"])
	testza.AssertEqual(t, "t:2026-11-29T09:59:50.123456Z", got["coordination.k8s.io.v1.leases"]["full"]["Renew"])
	testza.AssertEqual(t, "b:true", got["apps.v1.deployments"]["full"]["action:pause"])
	testza.AssertEqual(t, "b:false", got["apps.v1.deployments"]["full"]["action:resume"])
	testza.AssertEqual(t, "b:false", got["apps.v1.deployments"]["full"]["action:delete"])
	testza.AssertEqual(t, "b:false", got["apps.v1.deployments"]["bare"]["action:pause"])
}

// An object says nothing of a switch that nobody touched: paused is not there,
// and neither is there anything to resume.
func TestActions_TheWayBackIsOffWhileNothingIsOn(t *testing.T) {
	reg, enr := builtins(t)
	p := projection.New(context.Background(), projection.Options{Descriptor: descriptorsOf(reg), Enrichers: enr})
	for gvr, of := range map[string]struct{ on, back, field string }{
		"apps.v1.deployments": {"pause", "resume", "paused"},
		"batch.v1.cronjobs":   {"suspend", "resume", "suspend"},
		"core.v1.nodes":       {"cordon", "uncordon", "unschedulable"},
	} {
		release, err := p.Require(gvr, []string{"action:" + of.on, "action:" + of.back})
		testza.AssertNoError(t, err)
		cols := p.Columns(gvr)
		off := func(spec map[string]any, action string) bool {
			obj := realtimetest.Obj("u", "ns", "web", "1", 0)
			obj.Object["spec"] = spec
			return cellOf(cols, p.Project("", gvr, cols, obj, nil), "action:"+action).Bool()
		}
		testza.AssertTrue(t, off(map[string]any{}, of.back), gvr)
		testza.AssertFalse(t, off(map[string]any{}, of.on), gvr)
		testza.AssertTrue(t, off(map[string]any{of.field: false}, of.back), gvr)
		testza.AssertFalse(t, off(map[string]any{of.field: true}, of.back), gvr)
		testza.AssertTrue(t, off(map[string]any{of.field: true}, of.on), gvr)
		release()
	}
}
