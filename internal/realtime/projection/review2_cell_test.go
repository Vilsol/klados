package projection

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
)

// Second review: a template cell of a hostile plugin on an ordinary small
// pod, under the governor's budget of 1,000 an object. What == and distinct
// measure is not charged, so the governor does not see it.
func TestReview2CellUnderTheGovernor(t *testing.T) {
	review2Only(t)
	tree := "[1, 1, 1, 1, 1, 1, 1, 1]"
	for i := range 5 {
		tree = fmt.Sprintf("cel.bind(x%d, %s, [x%d, x%d, x%d, x%d, x%d, x%d, x%d, x%d])", i, tree, i, i, i, i, i, i, i, i)
	}
	obj := map[string]any{"metadata": map[string]any{"name": "a"}, "spec": map[string]any{}}
	for _, expr := range []string{
		"cel.bind(b, dyn(" + tree + "), lists.range(140).filter(i, b == []).size())",
		"cel.bind(b, dyn(" + tree + "), lists.range(60).filter(i, [b].distinct().size() == 2).size())",
	} {
		ev, err := newCompiler(0).compile("", "cel:x", expr, kindValue)
		if err != nil {
			t.Fatal(err)
		}
		best, cost := time.Hour, int64(0)
		for range 3 {
			s := time.Now()
			_, cost = ev.evalCost(obj, testLog())
			best = min(best, time.Since(s))
		}
		t.Logf("%v for one object, charged %d", best, cost)
		if best > 10*time.Millisecond && cost < 1_000 {
			t.Errorf("%v an object, 100,000 objects %v, and the governor (budget 1,000) sees %d", best, best*100_000, cost)
		}
	}
}

// The idiom that shows a long text in a list column.
func TestReview2TruncateInACell(t *testing.T) {
	review2Only(t)
	for _, n := range []int{80_000, 90_000, 250_000} {
		obj := map[string]any{"metadata": map[string]any{"name": "a", "annotations": map[string]any{"note": strings.Repeat("aaaaaaa\n", n/8)}}}
		for _, e := range []string{"truncate(metadata.annotations.note, 80)", "metadata.annotations.note.substring(0, 80)", "metadata.annotations.note.charAt(0)"} {
			ev, err := newCompiler(0).compile("", "", e, kindValue)
			if err != nil {
				t.Fatal(err)
			}
			if c := ev.eval(obj, testLog()); c.Kind() == realtime.CellError {
				t.Errorf("%d bytes: %s is an error", n, e)
			}
		}
	}
}

// A column's text cells sort as text: "250m" of cpu after "1".
func TestReview2QuantityTextCell(t *testing.T) {
	review2Only(t)
	ev, err := newCompiler(0).compile("", "cel:spec.cpu", "spec.cpu", kindValue)
	if err != nil {
		t.Fatal(err)
	}
	c := ev.eval(map[string]any{"spec": map[string]any{"cpu": "250m"}}, testLog())
	t.Logf("cell kind string: %v", c.Kind() == realtime.CellString)
}

// review2Only: the tests of the second review run with KLADOS_REVIEW=1. One
// that fails shows a defect; some only log.
func review2Only(t testing.TB) {
	if os.Getenv("KLADOS_REVIEW") == "" {
		t.Skip("KLADOS_REVIEW is not set")
	}
}
