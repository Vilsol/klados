package ui

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/celenv"
	"github.com/Vilsol/klados/internal/testenv"
)

// The fuzz targets take a short string of choices, not a file or an object:
// Go shrinks every input that reaches new code, for up to a minute each, so
// with inputs of a few kilobytes that took milliseconds to run, fuzzing for
// a minute ran little more than the seeds. A choice also changes one thing
// in a document that otherwise stays valid, where a changed byte mostly
// makes one that does not parse.
//
//	go test ./internal/plugin/ui -run xxx -fuzz FuzzEvaluate -fuzztime 5m

// choices gives a fuzz input's bytes one by one, then zeros.
type choices struct{ b []byte }

func (c *choices) next() int {
	if len(c.b) == 0 {
		return 0
	}
	x := c.b[0]
	c.b = c.b[1:]
	return int(x)
}

// maxChoices is the most bytes of an input that are read.
const maxChoices = 128

func newChoices(b []byte) *choices { return &choices{b[:min(len(b), maxChoices)]} }

var oddValues = []any{nil, "", "x", int64(0), int64(-1), int64(math.MaxInt64), int64(math.MinInt64), 0.5, 1e308, 5e-324, "\xff\xfe", "\u202e\u2028\x00", strings.Repeat("é", 300), strings.Repeat("a", 70_000),
	[]any{}, []any{nil, []any{nil}}, []any{int64(1), "a", true}, map[string]any{}, map[string]any{"": nil, "a.b/c": int64(1)}, true, false, "9999-12-31T23:59:59Z", "2026-01-01T00:00:00Z", "1e30000000", "NaN", "250m", "1536Mi", "True",
	"javascript:alert(1)", "https://example.com/<x>", map[string]any{"metadata": map[string]any{"name": "a"}, "kind": "Secret"}}

// mutate changes parts of a value: a zero byte leaves a part as it is.
func (c *choices) mutate(v any) any {
	if len(c.b) == 0 {
		return v
	}
	if n := c.next(); n%4 == 3 {
		return oddValues[c.next()%len(oddValues)]
	}
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for _, k := range sortedKeys(x) {
			out[k] = c.mutate(x[k])
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = c.mutate(x[i])
		}
		return out
	}
	return v
}

// checkResult is what holds for every evaluation, whatever went in.
func checkResult(t *testing.T, name string, eval func() *Result) {
	t.Helper()
	var r *Result
	took := testenv.CPU(t, func() { r = eval() })
	// A cost unit is about 40 ns; the margin is for the instruments a fuzzed
	// program carries. Work nobody is charged for passes any margin.
	allowed := 200*time.Millisecond + 50*time.Duration(r.Cost)*40*time.Nanosecond
	for range 3 {
		if took <= allowed {
			break
		}
		took = min(took, testenv.CPU(t, func() { eval() }))
	}
	if took > allowed {
		t.Fatalf("%s: %v of CPU time for a cost of %d", name, took, r.Cost)
	}
	if strings.Contains(r.Message, "the evaluator failed") || strings.Contains(r.Message, "cannot be drawn") {
		t.Fatalf("%s: %s", name, r.Message)
	}
	if r.Cost > celenv.PanelCostBudget+celenv.PagedRowsCostLimit {
		t.Fatalf("%s: cost %d", name, r.Cost)
	}
	if r.Model == nil {
		return
	}
	if len(r.JSON) > MaxModelBytes {
		t.Fatalf("%s: the model is %d bytes", name, len(r.JSON))
	}
	assertValidModel(t, r.JSON)
	if again := eval(); string(again.JSON) != string(r.JSON) {
		t.Fatalf("%s: two models for one input:\n%s\n%s", name, r.JSON, again.JSON)
	}
}

// The evaluator over the conformance cases with parts of their objects,
// output and data replaced by odd values: no panic, and one valid model
// within its limits for an input.
func FuzzEvaluate(f *testing.F) {
	jobs := detJobs(f)
	for i := range jobs {
		f.Add(uint16(i), int64(0), []byte{})
		f.Add(uint16(i), int64(3), []byte{0, 0, 3, 2, 0, 0, 0, 3, 5, 0, 7, 9, 3, 11})
	}
	f.Fuzz(func(t *testing.T, job uint16, now int64, input []byte) {
		j := jobs[int(job)%len(jobs)]
		c := newChoices(input)
		b := *j.b
		if j.b.Object != nil {
			b.Object, _ = c.mutate(j.b.Object).(map[string]any)
		}
		b.Output.Value = c.mutate(b.Output.Value)
		b.Data = map[string]DataResult{}
		for _, name := range sortedKeys(j.b.Data) {
			d := j.b.Data[name]
			d.Value = c.mutate(d.Value)
			b.Data[name] = d
		}
		if now != 0 {
			b.Host.Now = time.Unix(now%(1<<40), 0).UTC()
			b.Host.ReadOnly = now%2 == 0
			b.Output.State = OutputState(uint64(now) % 6)
		}
		checkResult(t, j.name, func() *Result {
			if j.d != "" {
				return EvaluateDialog(context.Background(), j.tm, j.d, &b)
			}
			return Evaluate(context.Background(), j.tm, &b)
		})
	})
}

// templateWords are put in the place of values and keys by FuzzLoad.
var templateWords = []string{"", "x", "true", "3", "null", "[]", "{}", "[1, 2]", "{text: x}", "{badge: status.phase}", "self", "row", "\"${metadata.name}\"", "\"${\"", "\"${let.a}\"", "\"spec.\"", "\"'a' + 1\"", "\"1 / 0\"", "\"0.0 / 0.0\"",
	"\"{'gvr': 'core.v1.pods', 'gv' + 'r': 'core.v1.secrets', 'name': 'a'}\"", "\"spec.?a.optMap(x, x).optMap(x, x)\"", "core.v1.pods", "core.v1.secrets", "\"*\"", "detailTab", "page", "listColumn", "ui/1.0", "ui/1.99", "ui/2",
	"blocks", "when", "let", "key", "fallback", "include", "section", "table", "view", "rows", "columns", "actions", "delete", "target", "{include: frag}", "&a", "*a", "|", "\"\\u0000\"", "- - -", "\t"}

// edit changes a template line by line; four bytes make one change.
func (c *choices) edit(src string) string {
	lines := strings.Split(src, "\n")
	for len(c.b) >= 4 && len(lines) > 0 {
		at := (c.next()<<8 | c.next()) % len(lines)
		op, word := c.next()%8, templateWords[c.next()%len(templateWords)]
		line := lines[at]
		indent := line[:len(line)-len(strings.TrimLeft(line, " "))]
		switch op {
		case 0:
			lines = append(lines[:at:at], lines[at+1:]...)
		case 1:
			lines = append(lines[:at+1:at+1], lines[at:]...)
		case 2:
			if at+1 < len(lines) {
				lines[at], lines[at+1] = lines[at+1], line
			}
		case 3:
			if key, _, ok := strings.Cut(line, ": "); ok {
				lines[at] = key + ": " + word
			}
		case 4:
			if _, val, ok := strings.Cut(line, ": "); ok {
				lines[at] = indent + word + ": " + val
			}
		case 5:
			lines[at] = "  " + line
		case 6:
			lines[at] = strings.TrimPrefix(line, "  ")
		case 7:
			lines = append(lines[:at+1:at+1], append([]string{indent + word + ": " + word}, lines[at+1:]...)...)
		}
	}
	return strings.Join(lines, "\n")
}

// The loader over changed templates, as a template and as a fragment: no
// panic, every problem has a file and a message, and what loads evaluates.
func FuzzLoad(f *testing.F) {
	var sources []string
	for _, g := range []string{"templates/*/*.yaml", "problems/*/ui/*.yaml", "problems/*/ui/fragments/*.yaml"} {
		files, _ := filepath.Glob(conformanceDir(f, filepath.FromSlash(g)))
		for _, p := range files {
			if b, err := os.ReadFile(p); err == nil {
				sources = append(sources, string(b))
			}
		}
	}
	for i := range sources {
		f.Add(uint16(i), []byte{})
		f.Add(uint16(i), []byte{0, 7, 3, 12, 0, 9, 7, 30, 0, 11, 1, 0})
	}
	m := manifest(f, evalManifest)
	f.Fuzz(func(t *testing.T, source uint16, input []byte) {
		src := newChoices(input).edit(sources[int(source)%len(sources)])
		set := loadPlugin(t, plugin(t, map[string]string{"ui/tab.yaml": src, "ui/fragments/frag.yaml": src}), m)
		if len(set.Problems) > MaxProblems+1 {
			t.Fatalf("%d problems", len(set.Problems))
		}
		for _, p := range set.Problems {
			if strings.Contains(p.Message, "cannot be loaded") {
				t.Fatalf("%s\n%s", p.Message, src)
			}
			if p.File == "" || p.Message == "" {
				t.Fatalf("problem without a file or message: %+v", p)
			}
		}
		for _, tm := range set.Templates {
			b := baseBindings()
			b.Host.GVR = "core.v1.pods"
			checkResult(t, src, func() *Result { return Evaluate(context.Background(), tm, b) })
		}
	})
}
