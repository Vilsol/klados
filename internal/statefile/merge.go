package statefile

import (
	"bytes"
	"encoding/json"
	"reflect"
)

// Merge is one JSON value out of two that were both made from base. Value by
// value, the change of first holds, and the change of second where first has none.
// What first removed and second changed stays: something may be running by it. Of a
// list of strings, or of objects with an "id", each element is a value of its own;
// any other list is one value.
func Merge(base, first, second []byte) ([]byte, error) {
	var trees [3]any
	for i, data := range [][]byte{base, first, second} {
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		if err := d.Decode(&trees[i]); err != nil {
			return nil, err
		}
	}
	return json.Marshal(mergeValue(trees[0], trees[1], trees[2]))
}

// mergeValue has nil for a value that is not there.
func mergeValue(base, first, second any) any {
	switch {
	case reflect.DeepEqual(first, base), first == nil && !reflect.DeepEqual(second, base):
		return second
	case second == nil:
		return first
	}
	if f, ok := first.(map[string]any); ok {
		if s, ok := second.(map[string]any); ok {
			b, _ := base.(map[string]any)
			out := map[string]any{}
			for _, in := range []map[string]any{f, s} {
				for key := range in {
					if v := mergeValue(b[key], f[key], s[key]); v != nil {
						out[key] = v
					}
				}
			}
			return out
		}
	}
	fk, f := elements(first)
	sk, s := elements(second)
	if f == nil || s == nil {
		return first
	}
	_, b := elements(base)
	out := []any{}
	for _, key := range append(fk, sk...) {
		if v := mergeValue(b[key], f[key], s[key]); v != nil {
			out = append(out, v)
		}
		delete(f, key) // a key of both comes twice
		delete(s, key)
		delete(b, key)
	}
	return out
}

// elements are those of a list by what tells them apart, nil if nothing does.
func elements(v any) (keys []string, byKey map[string]any) {
	list, ok := v.([]any)
	if !ok {
		return nil, nil
	}
	byKey = map[string]any{}
	for _, e := range list {
		key, _ := e.(string)
		if object, ok := e.(map[string]any); ok {
			key, _ = object["id"].(string)
		}
		if _, twice := byKey[key]; twice || key == "" {
			return nil, nil
		}
		keys = append(keys, key)
		byKey[key] = e
	}
	return keys, byKey
}
