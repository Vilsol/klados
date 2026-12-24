package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/interpreter"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/celenv"
)

// Formatting on the host (section 4.3): values carry their text, so two
// renderers cannot format differently. Where a klados helper formats the
// same thing (toneOf, formatDuration, formatQuantity, humanize), the value
// type calls that helper, so a template's ${formatDuration(x)} and a
// duration value agree.

// helper is a klados helper compiled once: x, y are its arguments.
type helper struct{ prg *celenv.Program }

type helperArgs struct{ x, y any }

func (a *helperArgs) ResolveName(name string) (any, bool) {
	switch name {
	case "x":
		return a.x, true
	case "y":
		return a.y, a.y != nil
	}
	return nil, false
}

func (a *helperArgs) Parent() interpreter.Activation { return nil }

func compileHelper(src string) func() *helper {
	return sync.OnceValue(func() *helper {
		env := templateEnv().Full()
		e, err := env.Extend(cel.Variable("x", cel.DynType), cel.Variable("y", cel.DynType))
		if err != nil {
			panic(err)
		}
		a, iss := e.Compile(src)
		if iss != nil && iss.Err() != nil {
			panic(iss.Err())
		}
		prg, err := celenv.Plan(e, a, celenv.PanelLimits(celenv.PanelScalarCostLimit))
		if err != nil {
			panic(err)
		}
		return &helper{prg}
	})
}

var (
	toneOfHelper         = compileHelper("toneOf(x)")
	formatDurationHelper = compileHelper("formatDuration(x, y)")
	formatQuantityHelper = compileHelper("formatQuantity(x, y)")
	humanizeHelper       = compileHelper("humanize(x)")
	conditionToneHelper  = compileHelper("conditionTone(x, y)")
)

func (h *helper) call(x, y any) (string, error) {
	v, _, err := h.prg.Eval(context.Background(), &helperArgs{x, y})
	if err != nil {
		return "", err
	}
	s, ok := v.Value().(string)
	if !ok {
		return "", fmt.Errorf("not a string: %v", v.Value())
	}
	return s, nil
}

var tones = map[string]bool{"neutral": true, "ok": true, "warn": true, "error": true, "info": true}

func toneOf(v any) string {
	s, err := toneOfHelper().call(v, nil)
	if err != nil {
		return ""
	}
	return s
}

func formatDuration(d time.Duration, precision int) string {
	s, err := formatDurationHelper().call(d, int64(precision))
	if err != nil {
		return d.String()
	}
	return s
}

// textOf is a value's display text (4.3.1): strings as they are, numbers
// formatted by the locale, lists joined with ", ", maps as compact JSON.
func (ev *ev) textOf(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case int64, uint64, int:
		return ev.formatNumber(v, "integer", 0)
	case float64:
		if t == math.Trunc(t) && math.Abs(t) < 1e15 {
			return ev.formatNumber(t, "integer", 0)
		}
		return ev.formatNumber(t, "decimal", 2)
	case time.Time:
		return t.UTC().Format(time.RFC3339)
	case time.Duration:
		return formatDuration(t, 2)
	case []byte:
		return string(t)
	case []any:
		var b strings.Builder
		ev.joined(&b, t)
		return b.String()
	}
	if !ev.spendOn(v, jsonWork) {
		return "{…}"
	}
	b, err := json.Marshal(jsonSafe(v, 0))
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// jsonWork and yamlWork are the work of writing a value as JSON or YAML, for
// each unit of its size.
const (
	jsonWork = 8
	yamlWork = 30
)

// joined writes a list's items, up to what the longest text of a model
// takes.
func (ev *ev) joined(b *strings.Builder, list []any) {
	for i, x := range list {
		if b.Len() > MaxCodeBytes || ev.stopMsg != "" {
			return
		}
		ev.spend(12)
		if i > 0 {
			b.WriteString(", ")
		}
		if sub, ok := x.([]any); ok {
			ev.joined(b, sub)
			continue
		}
		b.WriteString(ev.textOf(x))
	}
}

// jsonSafe converts values json cannot write (times, durations, bytes) for
// a map shown as JSON.
func jsonSafe(v any, depth int) any {
	if depth > 64 {
		return nil
	}
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = jsonSafe(x, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = jsonSafe(x, depth+1)
		}
		return out
	case time.Time:
		return t.UTC().Format(time.RFC3339)
	case time.Duration:
		return t.String()
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return fmt.Sprint(t)
		}
	}
	return v
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case int:
		return float64(n), true
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

// formatNumber writes a number (4.3.5): integer, decimal, percent (0.42 is
// 42%) or compact (1.2k), grouped by the locale.
func (ev *ev) formatNumber(v any, format string, precision int) string {
	f, _ := toFloat(v)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	p := ev.print()
	switch format {
	case "percent":
		return p.Sprintf("%.*f%%", precision, f*100)
	case "compact":
		s, err := humanizeHelper().call(f, nil)
		if err != nil {
			return strconv.FormatFloat(f, 'g', -1, 64)
		}
		return s
	case "decimal":
		return p.Sprintf("%.*f", precision, f)
	}
	if i, ok := v.(int64); ok {
		return p.Sprintf("%d", i)
	}
	return p.Sprintf("%.*f", precision, math.Round(f*math.Pow10(precision))/math.Pow10(precision))
}

// quantityText formats a quantity (4.3.6) in unit: cpu below one core
// reads 250m, above 1.5 cores; bytes 1.5 GiB (binary) or 1.5 GB (decimal);
// count 1.2k.
func quantityText(q resource.Quantity, unit, base string) string {
	f := q.AsApproximateFloat64()
	if unit == "auto" || unit == "" {
		switch q.Format {
		case resource.BinarySI:
			unit, base = "bytes", orText(base, "binary")
		case resource.DecimalSI:
			s := q.String()
			if s != "" && strings.ContainsAny(s[len(s)-1:], "kMGTPE") {
				unit, base = "bytes", orText(base, "decimal")
			} else if strings.HasSuffix(s, "m") {
				unit = "cpu"
			} else {
				unit = "count"
			}
		default:
			unit = "count"
		}
	}
	switch unit {
	case "bytes":
		s, err := formatQuantityHelper().call(q.String(), orText(base, "binary"))
		if err == nil {
			return s
		}
	case "cpu":
		s, err := formatQuantityHelper().call(q.String(), "cores")
		if err == nil {
			if f >= 1 || f <= -1 {
				if f == 1 {
					return s + " core"
				}
				return s + " cores"
			}
			return s
		}
	}
	s, err := humanizeHelper().call(f, nil)
	if err != nil {
		return q.String()
	}
	return s
}

// splitUnit cuts "1.5 GiB" into "1.5" and "GiB".
func splitUnit(s string) (string, string) {
	if i := strings.LastIndexByte(s, ' '); i > 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

// readQuantity reads a quantity value: a quantity string, a number, or a
// Kubernetes quantity.
func readQuantity(v any) (resource.Quantity, error) {
	switch t := v.(type) {
	case string:
		return celenv.ParseQuantity(t)
	case int64:
		return *resource.NewQuantity(t, resource.DecimalSI), nil
	case float64:
		if math.Abs(t) > 1e100 {
			return resource.Quantity{}, fmt.Errorf("%g is out of range", t)
		}
		return resource.ParseQuantity(strconv.FormatFloat(t, 'f', -1, 64))
	case fmt.Stringer:
		return celenv.ParseQuantity(t.String())
	}
	return resource.Quantity{}, fmt.Errorf("%s is not a quantity", describeValue(v))
}

func describeValue(v any) string {
	switch t := v.(type) {
	case string:
		return strconv.Quote(cutString(t, 40))
	case nil:
		return "null"
	case bool:
		return "a bool"
	case int64, float64, uint64:
		return "a number"
	case []any:
		return "a list"
	case map[string]any:
		return "a map"
	case time.Time:
		return "a timestamp"
	case time.Duration:
		return "a duration"
	}
	return fmt.Sprintf("%T", v)
}

// readTime reads a time: a timestamp, an RFC 3339 string with or without
// fractions or an offset, or Unix seconds (the helper t's rules, 5.9).
func readTime(v any) (time.Time, error) {
	t, err := parseTime(v)
	if err == nil && (t.Year() < 1 || t.Year() > 9999) {
		return time.Time{}, fmt.Errorf("%s is not a time: it is outside the years 1 to 9999 (seconds are expected, not milliseconds)", describeValue(v))
	}
	return t, err
}

func parseTime(v any) (time.Time, error) {
	switch t := v.(type) {
	case time.Time:
		return t.UTC(), nil
	case string:
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
			if p, err := time.Parse(layout, strings.TrimSpace(t)); err == nil {
				return p.UTC(), nil
			}
		}
	case int64:
		return time.Unix(t, 0).UTC(), nil
	case float64:
		if t == math.Trunc(t) && math.Abs(t) < 1e12 {
			return time.Unix(int64(t), 0).UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("%s is not a time", describeValue(v))
}

// readDuration reads a duration: a duration, seconds, or a Go duration
// string ("10m", "2160h", "1h30m").
func readDuration(v any) (time.Duration, error) {
	switch t := v.(type) {
	case time.Duration:
		return t, nil
	case int64:
		return time.Duration(t) * time.Second, nil
	case float64:
		if math.Abs(t) < float64(math.MaxInt64)/float64(time.Second) {
			return time.Duration(t * float64(time.Second)), nil
		}
	case string:
		if d, err := time.ParseDuration(strings.TrimSpace(t)); err == nil {
			return d, nil
		}
	}
	return 0, fmt.Errorf("%s is not a duration", describeValue(v))
}

// isEmpty is the empty state's test: null, "" or an empty list or map.
func isEmpty(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return t == ""
	case []any:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	}
	return false
}

// toYAML writes a value as YAML with sorted keys, as code and diff show
// objects (4.4.7).
func (ev *ev) toYAML(v any) (string, error) {
	if !ev.spendOn(v, yamlWork) {
		return "", errors.New("the value is too large to show as YAML")
	}
	b, err := yaml.Marshal(jsonSafe(v, 0))
	if err != nil {
		return "", err
	}
	return string(b), nil
}
