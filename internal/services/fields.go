package services

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// stepsTo finds a field in v, named as the API server names it in a conflict:
// .spec.containers[name="web"].image. A name may have dots in it, so what there
// is says where it ends. Not found is also what more than one could be.
func stepsTo(v any, field string) (steps []string, ok bool) {
	if field == "" {
		return nil, true
	}
	found := 0
	next := func(step string, child any, rest string) {
		if more, ok := stepsTo(child, rest); ok {
			steps = append([]string{step}, more...)
			found++
		}
	}
	switch v := v.(type) {
	case map[string]any:
		for name, child := range v {
			rest, is := strings.CutPrefix(field, "."+name)
			if is && (rest == "" || rest[0] == '.' || rest[0] == '[') {
				next(name, child, rest)
			}
		}
	case []any:
		is, rest := itemOf(field)
		if is == nil {
			return nil, false
		}
		for _, exactly := range []bool{true, false} {
			there := false
			for i, item := range v {
				if is(i, item, exactly) {
					there = true
					next(strconv.Itoa(i), item, rest)
				}
			}
			if there {
				break
			}
		}
	}
	return steps, found == 1
}

// itemOf reads the item of a list that a field begins with: by its keys, its
// value or its index. Unless exactly, an item may not have all of the keys: those
// have their defaults.
func itemOf(field string) (is func(i int, item any, exactly bool) bool, rest string) {
	in, ok := strings.CutPrefix(field, "[")
	if !ok {
		return nil, ""
	}
	keys := map[string]string{}
	for {
		name, after, ok := strings.Cut(in, "=")
		if end := strings.IndexByte(in, ']'); !ok || end >= 0 && end < len(name) {
			index, rest, _ := strings.Cut(in, "]")
			return func(i int, _ any, _ bool) bool { return strconv.Itoa(i) == index }, rest
		}
		value, err := strconv.QuotedPrefix(after)
		if err != nil {
			end := strings.IndexAny(after, ",]")
			if end < 0 {
				return nil, ""
			}
			value = after[:end]
		}
		keys[name], in = value, after[len(value):]
		if in, ok = strings.CutPrefix(in, ","); ok {
			continue
		}
		rest, ok = strings.CutPrefix(in, "]")
		if !ok {
			return nil, ""
		}
		return func(_ int, item any, exactly bool) bool {
			if want, ok := keys[""]; ok {
				return printed(item) == want
			}
			obj, ok := item.(map[string]any)
			for name, want := range keys {
				if v, has := obj[name]; has && printed(v) != want || !has && exactly {
					return false
				}
			}
			return ok
		}, rest
	}
}

func printed(v any) string {
	if s, ok := v.(string); ok {
		return strconv.Quote(s)
	}
	return fmt.Sprint(v)
}

// fieldValue is the value of a field, nil if there is none.
func fieldValue(obj map[string]any, field string) any {
	if path, ok := stepsTo(obj, field); ok {
		return valueAt(obj, path)
	}
	return nil
}

// Without takes fields out of obj, which it changes: those of others, by the names
// that a FieldConflict has for them. What it returns is what is to be applied.
func Without(gvr string, obj map[string]any, fields []string) (map[string]any, error) {
	obj = asStored(gvr, obj)
	return obj, leaveOut(obj, fields)
}

// leaveOut takes fields out of obj. One that is not there is an error.
func leaveOut(obj map[string]any, fields []string) error {
	paths := make([][]string, len(fields))
	for i, field := range fields {
		var ok bool
		if paths[i], ok = stepsTo(obj, "."+field); !ok {
			return fmt.Errorf("%s cannot be left out: the object has no field of that name, which may be that of another version of its kind. Remove what stands for it from the text, or take the field over", field)
		}
	}
	// The last item of a list first, and what is in an item before the item, so
	// that no path changes before its turn.
	slices.SortFunc(paths, func(a, b []string) int {
		return slices.CompareFunc(b, a, func(b, a string) int {
			return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(b, a))
		})
	})
	for _, path := range slices.CompactFunc(paths, slices.Equal) {
		without(obj, path)
	}
	return nil
}

func without(v any, steps []string) any {
	switch v := v.(type) {
	case map[string]any:
		if len(steps) == 1 {
			delete(v, steps[0])
		} else {
			v[steps[0]] = without(v[steps[0]], steps[1:])
		}
	case []any:
		i, _ := strconv.Atoi(steps[0])
		if len(steps) == 1 {
			return slices.Delete(v, i, i+1)
		}
		v[i] = without(v[i], steps[1:])
	}
	return v
}

// mostShown is how much of a value a question shows, in characters.
const mostShown = 200

// shown are two values of a field as JSON, "" for none. Of long ones it is what
// is around their first difference.
func shown(is, becomes any) (from, to string) {
	text := func(v any) []rune {
		if v == nil {
			return nil
		}
		return []rune(jsonText(v))
	}
	a, b := text(is), text(becomes)
	if len(a) <= mostShown && len(b) <= mostShown {
		return string(a), string(b)
	}
	same := 0
	for same < min(len(a), len(b)) && a[same] == b[same] {
		same++
	}
	part := func(of []rune) string {
		start := min(max(same-mostShown/4, 0), max(len(of)-mostShown, 0))
		end := min(start+mostShown, len(of))
		out := string(of[start:end])
		if start > 0 {
			out = "…" + out
		}
		if end < len(of) {
			out += "…"
		}
		return out
	}
	return part(a), part(b)
}
