package celenv

import (
	"fmt"
	"testing"
	"time"
)

func review2Time(t *testing.T, expr string, lim Limits, vars map[string]any) (time.Duration, Usage, string) {
	t.Helper()
	prg, err := program(Default(), expr, lim)
	if err != nil {
		return 0, Usage{}, "compile: " + err.Error()[:min(120, len(err.Error()))]
	}
	best, msg := time.Hour, ""
	var used Usage
	for range 3 {
		s := time.Now()
		var v any
		v, used, err = run(prg, vars)
		best = min(best, time.Since(s))
		msg = fmt.Sprintf("ok %.30s", fmt.Sprint(v))
		if err != nil {
			msg = err.Error()[:min(110, len(err.Error()))]
		}
	}
	return best, used, msg
}

func TestReview2Expressions(t *testing.T) {
	review2Only(t)
	big := map[string]any{}
	for i := range 5_000 {
		big[fmt.Sprintf("key-%06d", i)] = int64(i)
	}
	items := make([]any, 600)
	for i := range items {
		items[i] = map[string]any{"name": fmt.Sprintf("h%d.example.com", i), "ready": i%2 == 0}
	}
	vars := map[string]any{"big": big, "items": items}
	for _, expr := range []string{
		"[1].transformMapEntry(i, v, big).size()",
		"items.transformMapEntry(i, v, {v.name: v.ready}).size()",
		"big.transformMapEntry(k, v, {k: v}).size()",
		"big.transformMap(k, v, v + 1).size()",
		"big == {}", "items == []", "items != []",
	} {
		d, used, msg := review2Time(t, expr, PanelLimits(PagedRowsCostLimit), vars)
		t.Logf("%-60s %10v cost %d work %d %s", expr, d, used.Cost, used.Work, msg)
	}
}
