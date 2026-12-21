package ui

import (
	"reflect"
	"sync"

	"github.com/Vilsol/klados/internal/celenv"
)

// The size of a model is counted as it is built (ev.out), which stops the
// evaluation in time. That count is only as good as every place that sets a
// field, so the finished model is measured once more, whatever fields it
// has, before it is serialised: a string may be held by thousands of nodes
// and written by each.

// A measurer takes what a value adds to the JSON, at least, from *left; false
// once nothing is left.
type measurer func(v reflect.Value, left *int) bool

var measurers sync.Map // reflect.Type -> measurer

// modelBytes is about the JSON size of m; past limit it stops counting.
func modelBytes(m *Model, limit int) int {
	left := limit
	measurerOf(reflect.TypeFor[Model]())(reflect.ValueOf(m).Elem(), &left)
	return limit - left
}

func measurerOf(t reflect.Type) measurer {
	if f, ok := measurers.Load(t); ok {
		return f.(measurer)
	}
	// A type may hold itself (a block its blocks): it is looked up again
	// while it is made.
	var once sync.Once
	var made measurer
	self := measurer(func(v reflect.Value, left *int) bool {
		once.Do(func() { made = makeMeasurer(t) })
		return made(v, left)
	})
	f, _ := measurers.LoadOrStore(t, self)
	return f.(measurer)
}

func makeMeasurer(t reflect.Type) measurer {
	switch t.Kind() {
	case reflect.String:
		return func(v reflect.Value, left *int) bool {
			*left -= v.Len()
			return *left >= 0
		}
	case reflect.Pointer:
		elem := measurerOf(t.Elem())
		return func(v reflect.Value, left *int) bool { return v.IsNil() || elem(v.Elem(), left) }
	case reflect.Interface:
		return func(v reflect.Value, left *int) bool {
			if v.IsNil() {
				return true
			}
			switch x := v.Interface().(type) {
			case map[string]any, []any:
				*left -= int(celenv.SizeOf(x, int64(max(*left, 0))))
				return *left >= 0
			}
			return measurerOf(v.Elem().Type())(v.Elem(), left)
		}
	case reflect.Slice:
		elem, scalar := measurerOf(t.Elem()), isNumber(t.Elem())
		return func(v reflect.Value, left *int) bool {
			if *left -= v.Len(); scalar || *left < 0 {
				return *left >= 0
			}
			for i := range v.Len() {
				if !elem(v.Index(i), left) {
					return false
				}
			}
			return true
		}
	case reflect.Map:
		key, elem := measurerOf(t.Key()), measurerOf(t.Elem())
		return func(v reflect.Value, left *int) bool {
			for it := v.MapRange(); it.Next(); {
				if !key(it.Key(), left) || !elem(it.Value(), left) {
					return false
				}
			}
			return true
		}
	case reflect.Struct:
		type field struct {
			i int
			f measurer
		}
		var fields []field
		for i := range t.NumField() {
			if f := t.Field(i); (f.IsExported() || f.Anonymous) && !isNumber(f.Type) && !(f.Type.Kind() == reflect.Pointer && isNumber(f.Type.Elem())) {
				fields = append(fields, field{i, measurerOf(f.Type)})
			}
		}
		return func(v reflect.Value, left *int) bool {
			*left -= 2
			for _, f := range fields {
				if x := v.Field(f.i); !x.IsZero() && !f.f(x, left) {
					return false
				}
			}
			return *left >= 0
		}
	}
	return func(_ reflect.Value, left *int) bool { return *left >= 0 }
}

func isNumber(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int64, reflect.Float64, reflect.Uint8:
		return true
	}
	return false
}
