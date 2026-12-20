package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

// A hostile template cannot take meaningful CPU or memory from the host
// (sections 5.6 and 7.5). Each case is evaluated and measured: what it
// cost and allocated, which are what the budgets bound, and how long it
// took, against a bound that holds under the race detector on a busy
// machine; and what the user and the author see. No deadline is set: the
// cost budget decides, deterministically (TestHostileTimeBudget covers the
// deadline).

type hostileRun struct {
	r       *Result
	alloc   uint64
	elapsed time.Duration
	size    int
}

func runHostile(t *testing.T, tm *Template, b *Bindings) hostileRun {
	t.Helper()
	ctx := context.Background()
	var ms runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms)
	before := ms.TotalAlloc
	start := time.Now()
	r := Evaluate(ctx, tm, b)
	elapsed := time.Since(start)
	runtime.ReadMemStats(&ms)
	out := hostileRun{r: r, alloc: ms.TotalAlloc - before, elapsed: elapsed}
	if r.Model != nil {
		js, err := json.Marshal(r.Model)
		testza.AssertNoError(t, err)
		out.size = len(js)
		testza.AssertTrue(t, len(js) <= MaxModelBytes, fmt.Sprintf("model is %d bytes", len(js)))
		assertValidModel(t, js)
	}
	t.Logf("%s: %v, %d MiB allocated, model %d bytes, cost %d", t.Name(), elapsed, out.alloc>>20, out.size, r.Cost)
	testza.AssertTrue(t, out.alloc < 256<<20, fmt.Sprintf("allocated %d MiB", out.alloc>>20))
	testza.AssertTrue(t, elapsed < 10*time.Second, elapsed.String())
	return out
}

func globalBindings() *Bindings {
	b := baseBindings()
	b.Object = nil
	return b
}

// Repeat inside repeat, 200 by 200, each item a card of blocks: the node
// cap stops the work, not only the output.
func TestHostileRepeat(t *testing.T) {
	tm := tmpl(t, "page", "", `blocks:
  - repeat: "lists.range(200)"
    max: 200
    as: a
    blocks:
      - repeat: "lists.range(200)"
        max: 200
        as: b
        blocks:
          - card: {title: "${a}x${b}", blocks: [{text: "${a * b}"}, {text: "${a + b}"}]}
`)
	h := runHostile(t, tm, globalBindings())
	testza.AssertEqual(t, StatusOK, h.r.Status)
	testza.AssertContains(t, h.r.Model.Notices, "Content past 5000 elements is not shown.")
}

// An object with huge strings: each text is cut at 64 KiB, the model at
// 512 KiB, each with a notice.
func TestHostileStrings(t *testing.T) {
	var items []string
	for i := 0; i < 30; i++ {
		items = append(items, fmt.Sprintf("        - {label: F%d, value: {text: spec.big}}", i))
	}
	tm := tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - fields:\n      items:\n"+strings.Join(items, "\n")+"\n  - code: spec.big\n")
	b := baseBindings()
	b.Object["spec"] = map[string]any{"big": strings.Repeat("<\"x\">", 2<<20)}
	h := runHostile(t, tm, b)
	testza.AssertEqual(t, StatusOK, h.r.Status)
	testza.AssertContains(t, h.r.Model.Notices, "A text longer than 64 KiB was cut.")
	testza.AssertContains(t, h.r.Model.Notices, "Content past 512 KiB is not shown.")
}

// Includes four deep, each a repeat of a fragment: bounded like repeat.
// (A cycle, or a fifth level, is refused at load: the problem corpus.)
func TestHostileIncludes(t *testing.T) {
	files := map[string]string{
		"ui/t.yaml":            "schema: ui/1.0\nslot: page\nid: t\nblocks:\n  - include: f1\n",
		"ui/fragments/f1.yaml": "schema: ui/1.0\nblocks:\n  - repeat: \"lists.range(200)\"\n    max: 200\n    blocks: [{include: f2}, {include: f2}]\n",
		"ui/fragments/f2.yaml": "schema: ui/1.0\nblocks:\n  - repeat: \"lists.range(200)\"\n    max: 200\n    as: inner\n    blocks: [{include: f3}, {include: f3}]\n",
		"ui/fragments/f3.yaml": "schema: ui/1.0\nblocks: [{include: f4}, {include: f4}, {include: f4}]\n",
		"ui/fragments/f4.yaml": "schema: ui/1.0\nblocks: [{text: \"${index}\"}, {text: \"${string(index) + 'x'}\"}]\n",
	}
	set := loadPlugin(t, plugin(t, files), manifest(t, evalManifest))
	testza.AssertEqual(t, "", problemLines(set.Problems))
	h := runHostile(t, set.Templates[0], globalBindings())
	testza.AssertContains(t, h.r.Model.Notices, "Content past 5000 elements is not shown.")
}

// Pathological CEL: one expression over its cost limit is that element's
// error, positioned; many expired budgets make the panel too expensive,
// naming the plugin, and stop the evaluation.
func TestHostileCEL(t *testing.T) {
	tm := tmpl(t, "page", "", `blocks:
  - text: "${lists.range(100000).map(i, i * i).size()}"
  - text: fine
  - text: "${lists.range(100000).filter(i, i % 7 == 0).size()}"
`)
	h := runHostile(t, tm, globalBindings())
	testza.AssertEqual(t, StatusOK, h.r.Status)
	testza.AssertEqual(t, "error", h.r.Model.Blocks[0].State)
	testza.AssertContains(t, h.r.Model.Blocks[0].Error, "ui/t.yaml:5:14: too expensive: the expression costs more than 10000")
	testza.AssertEqual(t, "fine", h.r.Model.Blocks[1].Text)
	testza.AssertEqual(t, "cost", h.r.Diagnostics[0].Kind)

	// 600 expressions near their limit: past the panel's 2,000,000.
	var b strings.Builder
	b.WriteString("blocks:\n  - repeat: \"lists.range(200)\"\n    max: 200\n    blocks:\n")
	for i := 0; i < 3; i++ {
		b.WriteString("      - text: \"${lists.range(3000).map(i, i + index).size()}\"\n")
	}
	h = runHostile(t, tmpl(t, "page", "", b.String()), globalBindings())
	testza.AssertTrue(t, h.r.TooExpensive)
	testza.AssertNil(t, h.r.Model)
	testza.AssertEqual(t, "This view is too expensive to draw: its expressions cost more than 2000000 (plugin test-plugin)", h.r.Message)
	testza.AssertTrue(t, h.r.Cost < 2_200_000, fmt.Sprint(h.r.Cost))
}

// The time budget: the panel manager's deadline interrupts a running
// comprehension and stops the evaluation.
func TestHostileTimeBudget(t *testing.T) {
	tm := tmpl(t, "page", "", "blocks:\n  - repeat: \"lists.range(200)\"\n    max: 200\n    blocks:\n      - text: \"${lists.range(5000).map(i, string(i) + string(index)).size()}\"\n")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	start := time.Now()
	r := Evaluate(ctx, tm, globalBindings())
	testza.AssertTrue(t, time.Since(start) < 5*time.Second, time.Since(start).String())
	testza.AssertTrue(t, r.TooExpensive)
	testza.AssertEqual(t, "This view is too expensive to draw: it took longer than its time budget (plugin test-plugin)", r.Message)
}

// A tree whose children never end, and a rows table at its caps.
func TestHostileCollections(t *testing.T) {
	tm := tmpl(t, "page", "", `blocks:
  - tree:
      roots: "[1, 2]"
      children: "[item, item, item]"
      node: {label: "${item}"}
      maxNodes: 2000
  - table:
      rows: "lists.range(50000)"
      paged: true
      columns: [{label: Num, value: {number: row}}]
`)
	h := runHostile(t, tm, globalBindings())
	tree := h.r.Model.Blocks[0]
	testza.AssertTrue(t, tree.Truncated)
	table := h.r.Model.Blocks[1]
	testza.AssertEqual(t, MaxPagedRows, *table.Total)
	testza.AssertEqual(t, DefaultWindow, len(table.Rows.([]TableRow)))
}
