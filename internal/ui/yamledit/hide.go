package yamledit

import (
	"maps"
	"reflect"
	"slices"
)

const (
	hidden  = "(hidden)"
	another = "(hidden, changed)"
)

// plain are the fields of a Secret that hold no value of it.
var plain = []string{"apiVersion", "kind", "type", "immutable"}

// Hide is two versions of an object, the old one nil for none, as a user sees them who did
// not ask for the values of a Secret. The keys stay, and a value that is another one in the
// new version says so. Hidden are also the copy that kubectl apply keeps, and what is in a
// field that no Secret has, such as a "stringdata". hid: there is something hidden.
func Hide(old, now map[string]any) (a, b map[string]any, hid bool) {
	if now["apiVersion"] != "v1" || now["kind"] != "Secret" {
		return old, now, false
	}
	value := func(of, was map[string]any, key string) any {
		before, had := was[key]
		switch v := of[key]; {
		case v == nil:
			return nil
		case had && !reflect.DeepEqual(v, before):
			hid = true
			return another
		}
		hid = true
		return hidden
	}
	without := func(o, was map[string]any) map[string]any {
		out := maps.Clone(o)
		for field := range o {
			values, isMap := o[field].(map[string]any)
			before, _ := was[field].(map[string]any)
			switch {
			case slices.Contains(plain, field):
			case field == "metadata" && isMap:
				if notes := notesOf(o); notes[LastApplied] != nil {
					values, notes = maps.Clone(values), maps.Clone(notes)
					notes[LastApplied] = value(notes, notesOf(was), LastApplied)
					values["annotations"], out[field] = notes, values
				}
			case isMap:
				keys := map[string]any{}
				for key := range values {
					keys[key] = value(values, before, key)
				}
				out[field] = keys
			default:
				out[field] = value(o, was, field)
			}
		}
		return out
	}
	return without(old, nil), without(now, old), hid
}

func notesOf(o map[string]any) map[string]any {
	meta, _ := o["metadata"].(map[string]any)
	notes, _ := meta["annotations"].(map[string]any)
	return notes
}

// Objects compares two versions of an object, the old one nil for none. values are the
// lines with the values of a Secret, nil if none are hidden in lines.
func Objects(old, now map[string]any) (lines, values []Line, err error) {
	compared := func(old, now map[string]any) []Line {
		var texts [2]string
		for i, o := range []map[string]any{old, now} {
			if o != nil && err == nil {
				texts[i], err = Encode(o)
			}
		}
		return Compare(texts[0], texts[1], false)
	}
	a, b, hid := Hide(old, now)
	if hid {
		values = compared(old, now)
	}
	return compared(a, b), values, err
}

// Whole has all lines of an object, as one that is compared with nothing. values are as
// those of Objects.
func Whole(obj map[string]any) (lines, values []Line, err error) {
	all := func(obj map[string]any) (out []Line) {
		var text string
		if err == nil {
			text, err = Encode(obj)
		}
		for i, line := range linesOf(text) {
			out = append(out, Line{Old: i + 1, New: i + 1, Text: line})
		}
		return out
	}
	_, b, hid := Hide(nil, obj)
	if hid {
		values = all(obj)
	}
	return all(b), values, err
}
