package celenv

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// Every way an expression can observe the order of a map gives one order:
// its keys sorted. Go iterates maps in a random order, so each form runs
// 200 times over a map of 20 keys (from the input, and built by the
// expression) and must give the same bytes every time.
func TestMapIterationIsOrdered(t *testing.T) {
	m := map[string]any{}
	for i := 0; i < 20; i++ {
		m[fmt.Sprintf("k%02d", (i*7)%20)] = int64(i)
	}
	vars := map[string]any{"m": m}
	lit := "{'b': 1, 'a': 2, 'd': 3, 'c': 4, 'f': 5, 'e': 6, 'h': 7, 'g': 8, 'j': 9, 'i': 10, 'l': 11, 'k': 12, 'n': 13, 'm': 14, 'p': 15, 'o': 16, 'r': 17, 'q': 18, 't': 19, 's': 20}"
	exprs := []string{
		"m.map(k, k)",
		"m.map(k, m[k])",
		"m.filter(k, m[k] % 2 == 0)",
		"m.map(k, m[k] > 3, k)",
		"[m.exists(k, int(m[k]) / 0 == 1)]",
		"[m.all(k, int(m[k]) / (m[k] - 7) >= -100)]",
		"[m.exists_one(k, k == 'k03' || int(m[k]) / (m[k] - 5) > 100)]",
		"m.transformList(k, v, k + string(v))",
		"m.transformList(k, v, v > 5, k)",
		"m.transformMapEntry(k, v, {v: k}).map(x, x)",
		"[m.all(k, v, v / (v - 3) < 100)]",
		"m.transformMap(k, v, v * 2).map(k, k)",
		lit + ".map(k, k)",
		lit + ".transformList(k, v, k)",
		"m.map(k, k).sort()",
		"[1, 2].map(x, m.map(k, k + string(x)))",
		"m.map(k, k).groupBy(x, x.substring(0, 2)).map(g, g)",
		"cel.bind(c, m.map(k, k).countBy(x, x), c.map(k, k))",
		"m.map(k, k).join(',')",
		"'%s'.format([m])",
		"toJson(m)",
	}
	for _, expr := range exprs {
		first := ""
		prg, err := program(Default(), expr, PanelLimits(PanelScalarCostLimit))
		testza.AssertNoError(t, err, expr)
		for i := 0; i < 200; i++ {
			v, _, err := run(prg, vars)
			got := ""
			if err != nil {
				got = "error: " + err.Error()
			} else {
				n, err := toNative(v)
				testza.AssertNoError(t, err, expr)
				b, _ := json.Marshal(n)
				got = string(b)
			}
			if i == 0 {
				first = got
				continue
			}
			if got != first {
				t.Errorf("%s: run %d gave\n%s\nrun 0 gave\n%s", expr, i, got, first)
				break
			}
		}
	}
	// The order is the keys sorted.
	v, err := eval(t, Default(), lit+".map(k, k).join('')", nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "abcdefghijklmnopqrst", string(v.Value().(string)))
}
