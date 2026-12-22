package celenv

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/interpreter"
)

// Second review. TestReview2* log measurements or fail where a promise is
// broken; run under ulimit -v and timeout.

func review2Object(nodes int) map[string]any {
	items := make([]any, nodes)
	for i := range items {
		items[i] = map[string]any{"n": int64(i)}
	}
	return map[string]any{"items": items}
}

// Work a call does before it is charged: what it measures but does not bill.
func TestReview2MeasuringIsCharged(t *testing.T) {
	review2Only(t)
	tree := "[1, 1, 1, 1, 1, 1, 1, 1, 1, 1]"
	for i := range 5 {
		tree = fmt.Sprintf("cel.bind(x%d, %s, [x%d, x%d, x%d, x%d, x%d, x%d, x%d, x%d])", i, tree, i, i, i, i, i, i, i, i)
	}
	vars := map[string]any{"self": review2Object(30_000), "l": func() []any {
		l := make([]any, 300)
		for i := range l {
			l[i] = int64(i)
		}
		return l
	}()}
	for _, body := range []string{
		"i == 1", "self == {}", "self != {'a': 1}", "self in []", "self in [1]", "[self].distinct().size() == 1", "sets.contains([self], [])", "sets.contains([self], [1])",
		"b == []", "b in []", "b in [1]", "[b].distinct().size() == 1", "sets.intersects([b], [])", "[b, 1].distinct().size() == 1",
	} {
		expr := "cel.bind(b, " + tree + ", l.filter(i, " + body + ").size())"
		prg, err := program(Default(), expr, CellLimits(CellCostLimit))
		if err != nil {
			t.Logf("%s: %v", body, err)
			continue
		}
		start := time.Now()
		_, used, err := run(prg, vars)
		d := time.Since(start)
		msg := ""
		if err != nil {
			msg = err.Error()[:min(90, len(err.Error()))]
		}
		t.Logf("%-40s %8.1f ms, charged %.3f ms (cost %d work %d) %s", body, float64(d.Microseconds())/1000, float64(used.Total())*40/1e6, used.Cost, used.Work, msg)
		if d > 50*time.Millisecond && float64(d.Nanoseconds()) > 40*float64(used.Total())*40 {
			t.Errorf("%s: took %v, charged %v", body, d, time.Duration(used.Total()*40))
		}
	}
}

// Every overload with hostile arguments: time against charged work. Fastest
// of three runs, so noise does not make a finding.
func TestReview2TimeWithinWork(t *testing.T) {
	review2Only(t)
	impls, err := implementationsOf(Default().Full())
	if err != nil {
		t.Fatal(err)
	}
	plan := meterCalls(impls)
	conds := make([]any, 20_000)
	for i := range conds {
		conds[i] = map[string]any{"type": fmt.Sprintf("T%d", i), "status": "True", "name": "x", "image": "a", "ready": true, "state": map[string]any{}}
	}
	status := map[string]any{"conditions": conds, "containerStatuses": conds, "initContainerStatuses": conds, "replicas": int64(3)}
	object := map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "x", "ownerReferences": conds}, "ownerReferences": conds, "spec": map[string]any{"containers": conds, "initContainers": conds, "conditions": conds}, "status": status, "conditions": conds}
	tree := ref.Val(types.NewRefValList(types.DefaultTypeAdapter, []ref.Val{types.Int(1), types.Int(1)}))
	for range 12 {
		tree = types.NewRefValList(types.DefaultTypeAdapter, []ref.Val{tree, tree})
	}
	extra := []any{object, status, conds, tree, []any{}, map[string]any{}, []any{object}, []any{object, object}, types.NewRefValMap(types.DefaultTypeAdapter, map[ref.Val]ref.Val{types.String("a"): tree}), "", "Ready"}
	type worst struct {
		d    time.Duration
		work int64
		args string
	}
	calls := 0
	for _, name := range Default().Functions() {
		if name == orderedFn || name == "cel.@block" {
			continue
		}
		for _, o := range Default().Full().Functions()[name].OverloadDecls() {
			if impls[o.ID()] == nil && impls[name] == nil && name != "_==_" && name != "_!=_" {
				continue
			}
			var w worst
			var each func(args []any)
			each = func(args []any) {
				if len(args) < len(o.ArgTypes()) {
					ty := o.ArgTypes()[len(args)]
					xs := hostileArgs(ty, 30_000)
					switch ty.Kind() {
					case types.DynKind, types.TypeParamKind, types.ListKind, types.MapKind, types.AnyKind:
						xs = append(xs, extra...)
					}
					if len(o.ArgTypes()) > 2 {
						xs = append(xs[:min(len(xs), 2)], xs[len(xs)/2])
					}
					for _, x := range xs {
						each(append(append([]any{}, args...), x))
					}
					return
				}
				in := make([]interpreter.Interpretable, len(args))
				for i, a := range args {
					in[i] = interpreter.NewConstValue(int64(i+2), types.DefaultTypeAdapter.NativeToValue(a))
				}
				var node interpreter.Interpretable
				node, err := plan(interpreter.NewCall(1, name, o.ID(), in, func(args ...ref.Val) ref.Val { return types.True }))
				if err != nil {
					return
				}
				if works[name].free {
					if impls[o.ID()] == nil {
						return
					}
					node = &meteredCall{id: 1, function: name, overload: o.ID(), args: in, impl: impls[o.ID()], work: strs}
				}
				calls++
				best, used, ended := time.Hour, int64(0), false
				for range 3 {
					m := &meter{vars: interpreter.EmptyActivation(), left: CellWorkLimit}
					func() {
						defer func() { ended = recover() != nil }()
						s := time.Now()
						defer func() { best = min(best, time.Since(s)) }()
						node.Eval(m)
					}()
					used = CellWorkLimit - m.left
				}
				if !ended && best > 100*time.Microsecond && best.Nanoseconds() > 20*(used+1000) && best > w.d {
					types := []string{}
					for _, a := range args {
						types = append(types, fmt.Sprintf("%.25q", fmt.Sprintf("%T:%.20s", a, fmt.Sprint(a))))
					}
					w = worst{best, used, strings.Join(types, ", ")}
				}
			}
			each(nil)
			if w.d > 0 {
				t.Errorf("%-34s %9v for %8d work: %s", o.ID(), w.d, w.work, w.args)
			}
		}
	}
	t.Logf("%d calls", calls)
}

// review2Only: the tests of the second review run with KLADOS_REVIEW=1. One
// that fails shows a defect; some only log.
func review2Only(t testing.TB) {
	if os.Getenv("KLADOS_REVIEW") == "" {
		t.Skip("KLADOS_REVIEW is not set")
	}
}
