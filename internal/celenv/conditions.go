package celenv

import (
	"strings"

	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
)

// conditionsOf finds the conditions list: an object's status.conditions, a
// status's conditions, or the list itself.
func conditionsOf(v ref.Val) []any {
	v = unopt(v)
	if m, ok := asMap(v); ok {
		if status, ok := m["status"].(map[string]any); ok {
			if c, ok := status["conditions"].([]any); ok {
				return c
			}
		}
		c, _ := m["conditions"].([]any)
		return c
	}
	if l, ok := v.Value().([]any); ok {
		return l
	}
	if _, ok := v.(traits.Lister); ok {
		if n, err := toNative(v); err == nil {
			l, _ := n.([]any)
			return l
		}
	}
	return nil
}

func findCondition(conds []any, typ string) map[string]any {
	for _, raw := range conds {
		if c, ok := raw.(map[string]any); ok && c["type"] == typ {
			return c
		}
	}
	return nil
}

func str0(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

// condition(obj, type) -> optional<map>: the condition of that type.
func condition(obj, typ ref.Val) ref.Val {
	if c := findCondition(conditionsOf(obj), string(typ.(types.String))); c != nil {
		return types.OptionalOf(types.DefaultTypeAdapter.NativeToValue(c))
	}
	return types.OptionalNone
}

// conditionStatus(obj, type) -> string: True, False, Unknown, or "" when
// the condition is absent.
func conditionStatus(obj, typ ref.Val) ref.Val {
	return types.String(str0(findCondition(conditionsOf(obj), string(typ.(types.String))), "status"))
}

// isTrue(obj, type) -> bool: the condition is present with status True.
func isTrue(obj, typ ref.Val) ref.Val {
	return types.Bool(str0(findCondition(conditionsOf(obj), string(typ.(types.String))), "status") == "True")
}

// progressingReasons are the reasons of a Ready=False condition that mean
// the controller is still at work (Flux: Progressing, ProgressingWithRetry).
var progressingReasons = map[string]bool{"Progressing": true, "ProgressingWithRetry": true, "Reconciling": true}

var stateTones = map[string]string{"Ready": "ok", "Reconciling": "info", "Failed": "error", "Suspended": "warn", "Unknown": "neutral"}

// readiness(obj) -> {state, tone, reason, message}. state, first match:
//
//  1. Suspended: spec.suspend is true (Flux, Argo CD's suspend-likes).
//  2. Failed: Stalled is True (kstatus).
//  3. Reconciling: Reconciling is True (kstatus).
//  4. With a Ready condition: Ready=True is Ready, unless a condition of
//     negative polarity is True or another of positive polarity is False
//     (Crossplane's Synced=False), which is Failed; Ready=Unknown, or False
//     with a progressing reason, is Reconciling; else Failed.
//  5. Without one: the host's health (phase, polarity maps): healthy is
//     Ready, unhealthy Failed, progressing Reconciling.
//  6. Unknown.
//
// reason and message come from the condition that decided, else "".
func readiness(obj ref.Val) ref.Val {
	state, c := readinessOf(obj)
	out := map[string]string{"state": state, "tone": stateTones[state], "reason": str0(c, "reason"), "message": str0(c, "message")}
	return types.DefaultTypeAdapter.NativeToValue(out)
}

func readinessOf(obj ref.Val) (string, map[string]any) {
	m, _ := asMap(unopt(obj))
	if spec, ok := m["spec"].(map[string]any); ok && spec["suspend"] == true {
		return "Suspended", map[string]any{"reason": "Suspended"}
	}
	conds := conditionsOf(obj)
	if c := findCondition(conds, "Stalled"); str0(c, "status") == "True" {
		return "Failed", c
	}
	if c := findCondition(conds, "Reconciling"); str0(c, "status") == "True" {
		return "Reconciling", c
	}
	if ready := findCondition(conds, "Ready"); ready != nil {
		switch str0(ready, "status") {
		case "True":
			for _, raw := range conds {
				c, _ := raw.(map[string]any)
				typ, st := str0(c, "type"), str0(c, "status")
				if typ != "Ready" && ((negativeConditions[typ] && st == "True") || (positiveConditions[typ] && st == "False")) {
					return "Failed", c
				}
			}
			return "Ready", ready
		case "False":
			if progressingReasons[str0(ready, "reason")] {
				return "Reconciling", ready
			}
			return "Failed", ready
		}
		return "Reconciling", ready
	}
	status, _ := m["status"].(map[string]any)
	if status == nil && m["conditions"] != nil {
		status = m
	}
	switch level, reason := computeHealth(status); level {
	case "healthy":
		return "Ready", map[string]any{"reason": reason}
	case "unhealthy":
		return "Failed", map[string]any{"reason": reason}
	case "progressing":
		return "Reconciling", map[string]any{"reason": reason}
	}
	return "Unknown", nil
}

// conditionTone(map cond, map polarity = {}) -> string. polarity maps a
// condition type to positive (the default), negative or progressing; types
// it lacks take the host's polarity maps (projection health: Degraded,
// MemoryPressure, Stalled... are negative, Progressing and Reconciling
// progressing).
//
//	status    positive  negative  progressing
//	True      ok        error     info
//	False     error     ok        neutral
//	Unknown   warn      warn      warn
//	other     neutral   neutral   neutral
func conditionTone(cond, polarity ref.Val) ref.Val {
	c, ok := asMap(unopt(cond))
	if !ok {
		return types.String("neutral")
	}
	typ := str0(c, "type")
	pol := "positive"
	switch {
	case negativeConditions[typ]:
		pol = "negative"
	case progressingConditions[typ]:
		pol = "progressing"
	}
	if p, ok := asMap(unopt(polarity)); ok {
		if raw, found := p[typ]; found {
			s, _ := raw.(string)
			switch s {
			case "positive", "negative", "progressing":
				pol = s
			default:
				return errorf("conditionTone: polarity of %q is %v, not positive, negative or progressing", typ, raw)
			}
		}
	}
	switch status := str0(c, "status"); {
	case status == "Unknown":
		return types.String("warn")
	case status == "True" && pol == "positive", status == "False" && pol == "negative":
		return types.String("ok")
	case status == "False" && pol == "positive", status == "True" && pol == "negative":
		return types.String("error")
	case status == "True" && pol == "progressing":
		return types.String("info")
	}
	return types.String("neutral")
}

// toneWords is the one table of tones (section 5.3), lower case.
var toneWords = func() map[string]string {
	out := map[string]string{}
	for tone, words := range map[string]string{
		"ok":    "running ready true bound active available succeeded completed healthy synced normal established",
		"info":  "pending progressing reconciling issuing containercreating updating scaling inprogress",
		"warn":  "warning degraded suspended paused terminating unknown partiallyfailed outofsync",
		"error": "false failed error crashloopbackoff oomkilled imagepullbackoff errimagepull stalled evicted missing",
	} {
		for _, w := range strings.Fields(words) {
			out[w] = tone
		}
	}
	return out
}()

// longestTone is longer than every word of the table.
const longestTone = 64

var healthTones = map[string]string{"healthy": "ok", "unhealthy": "error", "progressing": "info"}

// toneOf(dyn) -> string: a word by the table, case-insensitively; a bool by
// its word; a health() map by its level; a map with a tone (readiness())
// by that tone; anything else neutral.
func toneOf(v ref.Val) ref.Val {
	switch v := unopt(v).(type) {
	case types.String:
		if len(v) > longestTone {
			break
		}
		if t, ok := toneWords[strings.ToLower(string(v))]; ok {
			return types.String(t)
		}
	case types.Bool:
		if v {
			return types.String("ok")
		}
		return types.String("error")
	default:
		if m, ok := asMap(v); ok {
			if t, ok := healthTones[str0(m, "level")]; ok {
				return types.String(t)
			}
			switch t := str0(m, "tone"); t {
			case "ok", "info", "warn", "error", "neutral":
				return types.String(t)
			}
		}
	}
	return types.String("neutral")
}
