package statefile

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
)

// Rules are what a merge has to know of the values.
type Rules struct {
	// Keys are the members that tell the objects of a list apart, the first of them
	// that an object has.
	Keys []string
	// Protects are the flags that are on if either one switched them on.
	Protects []string
	// Maps are the objects below the top whose members are values of their own. A file
	// leaves such a one out when it is empty, as any at the top.
	Maps []string
}

// Merge is one JSON value out of two that were both made from base. Value by
// value, the change of first holds, and the change of second where first has none.
// What first removed and second changed stays: something may be running by it. Of a
// list of strings, or of objects that Keys tell apart, each element is a value of
// its own; any other list is one value.
func (r Rules) Merge(base, first, second []byte) ([]byte, error) {
	var trees [3]any
	for i, data := range [][]byte{base, first, second} {
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		if err := d.Decode(&trees[i]); err != nil {
			return nil, err
		}
	}
	b, _ := trees[0].(map[string]any)
	f, _ := trees[1].(map[string]any)
	s, _ := trees[2].(map[string]any)
	for key := range b {
		emptied(key, b, f, s)
	}
	return json.Marshal(r.value(trees[0], trees[1], trees[2]))
}

// emptied puts an empty object where first or second left out one that the other changed.
func emptied(key string, base, first, second map[string]any) {
	was, ok := base[key].(map[string]any)
	switch {
	case !ok:
	case first != nil && first[key] == nil && second[key] != nil && !reflect.DeepEqual(second[key], was):
		first[key] = map[string]any{}
	case second != nil && second[key] == nil && first[key] != nil && !reflect.DeepEqual(first[key], was):
		second[key] = map[string]any{}
	}
}

// value has nil for a value that is not there.
func (r Rules) value(base, first, second any) any {
	switch {
	case reflect.DeepEqual(first, base):
		return second
	case reflect.DeepEqual(second, base):
		return first
	}
	fk, f := r.elements(first)
	sk, s := r.elements(second)
	_, b := r.elements(base)
	switch emptied := len(b) > 0 && (f != nil || s != nil); {
	case first == nil && !emptied:
		return second
	case second == nil && !emptied:
		return first
	case first != nil && second != nil && (f == nil || s == nil):
		return r.members(base, first, second)
	}
	out := []any{}
	for _, key := range append(fk, sk...) {
		v := f[key]
		if v == nil || b[key] != nil {
			v = r.value(b[key], f[key], s[key])
		}
		if v != nil {
			out = append(out, v)
		}
		delete(f, key) // a key of both comes twice
		delete(s, key)
		delete(b, key)
	}
	return out
}

func (r Rules) members(base, first, second any) any {
	f, ok := first.(map[string]any)
	s, too := second.(map[string]any)
	if !ok || !too {
		return first
	}
	b, _ := base.(map[string]any)
	out := map[string]any{}
	for _, in := range []map[string]any{f, s} {
		for key := range in {
			if slices.Contains(r.Maps, key) {
				emptied(key, b, f, s)
			}
			v := r.value(b[key], f[key], s[key])
			if s[key] == true && b[key] != true && slices.Contains(r.Protects, key) {
				v = true
			}
			if v != nil {
				out[key] = v
			}
		}
	}
	return out
}

// elements are those of a list by what tells them apart, nil if nothing does.
func (r Rules) elements(v any) (keys []string, byKey map[string]any) {
	list, ok := v.([]any)
	if !ok {
		return nil, nil
	}
	byKey = map[string]any{}
	for _, e := range list {
		key, _ := e.(string)
		if object, ok := e.(map[string]any); ok {
			for _, by := range r.Keys {
				if key, _ = object[by].(string); key != "" {
					break
				}
			}
		}
		if _, twice := byKey[key]; twice || key == "" {
			return nil, nil
		}
		keys = append(keys, key)
		byKey[key] = e
	}
	return keys, byKey
}
