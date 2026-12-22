package panelview

import (
	"reflect"
	"time"
)

// Share gives the parts of next that say what they said in prev, the model
// shown before, the identity they had there: the same *Block and *Value, down
// to the smallest. Siblings are matched by their k, id or label, so an element
// that moved is still itself. What a renderer keeps for a part is right as long
// as it gets the same pointer. prev may be nil; next must not be in use yet.
func Share(prev, next *Model) *Model {
	if prev == nil {
		return next
	}
	if share(reflect.ValueOf(prev).Elem(), reflect.ValueOf(next).Elem()) {
		return prev
	}
	return next
}

// share says whether next equals prev, and puts prev's parts in next where
// they do.
func share(prev, next reflect.Value) bool {
	switch next.Kind() {
	case reflect.Interface, reflect.Pointer:
		if next.IsNil() || prev.IsNil() {
			return next.IsNil() && prev.IsNil()
		}
		a, b := prev.Elem(), next.Elem()
		if a.Type() != b.Type() || !share(a, b) {
			return false
		}
		if next.CanSet() {
			next.Set(prev)
		}
		return true
	case reflect.Struct:
		if next.Type() == timeType {
			return prev.Interface().(time.Time).Equal(next.Interface().(time.Time))
		}
		same := true
		for i := range next.NumField() {
			same = share(prev.Field(i), next.Field(i)) && same
		}
		return same
	case reflect.Slice:
		if !shareSlice(prev, next) {
			return false
		}
		if next.CanSet() {
			next.Set(prev)
		}
		return true
	default:
		// Maps and what JSON left untyped are small: equal or not.
		return reflect.DeepEqual(prev.Interface(), next.Interface())
	}
}

func shareSlice(prev, next reflect.Value) bool {
	if next.Type().Elem().Kind() == reflect.Float64 {
		return reflect.DeepEqual(prev.Interface(), next.Interface())
	}
	same := prev.Len() == next.Len() && prev.IsNil() == next.IsNil()
	var byKey map[string]int
	for i := range next.Len() {
		at := i
		if key := siblingKey(next.Index(i)); key != "" && (i >= prev.Len() || siblingKey(prev.Index(i)) != key) {
			if byKey == nil {
				byKey = map[string]int{}
				for j := range prev.Len() {
					if k := siblingKey(prev.Index(j)); k != "" {
						if _, ok := byKey[k]; !ok {
							byKey[k] = j
						}
					}
				}
			}
			found, ok := byKey[key]
			if !ok {
				same = false
				continue
			}
			at = found
		}
		same = at < prev.Len() && share(prev.Index(at), next.Index(i)) && same && at == i
	}
	return same
}

func siblingKey(v reflect.Value) string {
	for v.Kind() == reflect.Interface || v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return ""
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return ""
	}
	if b, ok := v.Addr().Interface().(*Block); ok {
		return b.Key
	}
	if i := fieldsOf(v.Type()).key; i >= 0 {
		return v.Field(i).String()
	}
	return ""
}
