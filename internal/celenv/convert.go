package celenv

import (
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
)

var (
	errSameKey = errors.New("two keys of a map are the same as text")
	errKeyType = errors.New("a map key must be a string, a number or a bool")
)

// ToNative converts a CEL value to plain Go of JSON's shapes: nil for null
// and an empty optional, []any, map[string]any, and for any other value what
// scalar gives. Lists and maps straight from an object are returned as they
// are. Two keys of a map that become the same string are an error.
//
// It walks everything v holds, shared parts again each time, so v must have
// been measured: a value Program.Eval returned is, and an argument of a
// function that converts it is by the function's work bound.
func ToNative(v ref.Val, scalar func(ref.Val) (any, error)) (any, error) {
	if fromInput(v) {
		return plainInput(v.Value(), scalar)
	}
	switch t := v.(type) {
	case types.Null:
		return nil, nil
	case *types.Optional:
		if !t.HasValue() {
			return nil, nil
		}
		return ToNative(t.GetValue(), scalar)
	case *types.Err:
		return nil, t
	case traits.Mapper:
		out := make(map[string]any, sizeOfList(t))
		for it := t.Iterator(); it.HasNext() == types.True; {
			k := it.Next()
			item, err := ToNative(t.Get(k), scalar)
			if err != nil {
				return nil, err
			}
			name, ok := k.(types.String)
			if !ok && !isScalar(k) {
				return nil, errKeyType
			}
			if !ok {
				name = types.String(fmt.Sprint(k.Value()))
			}
			if _, dup := out[string(name)]; dup {
				return nil, errSameKey
			}
			out[string(name)] = item
		}
		return out, nil
	case traits.Lister:
		n := types.Int(sizeOfList(t))
		out := make([]any, 0, n)
		for i := types.Int(0); i < n; i++ {
			item, err := ToNative(t.Get(i), scalar)
			if err != nil {
				return nil, err
			}
			out = append(out, item)
		}
		return out, nil
	}
	return scalar(v)
}

// plainInput is a list or map of the caller's, converted only where the
// caller put CEL values into it (the let names of a template).
func plainInput(v any, scalar func(ref.Val) (any, error)) (any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return v, nil
	}
	var out map[string]any
	for k, x := range m {
		val, ok := x.(ref.Val)
		if !ok {
			continue
		}
		n, err := ToNative(val, scalar)
		if err != nil {
			return nil, err
		}
		if out == nil {
			out = make(map[string]any, len(m))
			for k, x := range m {
				out[k] = x
			}
		}
		out[k] = n
	}
	if out == nil {
		return m, nil
	}
	return out, nil
}

// JSONScalar writes a scalar as JSON does: timestamps are RFC 3339 strings,
// durations Go duration strings, bytes base64, and any other value (a
// Kubernetes quantity, a URL) its string form.
func JSONScalar(val ref.Val) (any, error) {
	switch v := val.(type) {
	case types.Bool:
		return bool(v), nil
	case types.Int:
		return int64(v), nil
	case types.Uint:
		return uint64(v), nil
	case types.Double:
		return float64(v), nil
	case types.String:
		return string(v), nil
	case types.Bytes:
		return base64.StdEncoding.EncodeToString(v), nil
	case types.Timestamp:
		return v.Time.UTC().Format(time.RFC3339Nano), nil
	case types.Duration:
		return v.Duration.String(), nil
	}
	return fmt.Sprint(val.Value()), nil
}

func toNative(val ref.Val) (any, error) { return ToNative(val, JSONScalar) }

// asMap is v as a map with string keys: an object's map as it is, a CEL map
// literal converted.
func asMap(v ref.Val) (map[string]any, bool) {
	if m, ok := v.Value().(map[string]any); ok {
		return m, true
	}
	if _, ok := v.(traits.Mapper); !ok {
		return nil, false
	}
	n, err := toNative(v)
	m, ok := n.(map[string]any)
	return m, ok && err == nil
}

// NativeWithin is ToNative for a value kept from an earlier evaluation (a
// template's let name): it is measured first, against at most work units.
func NativeWithin(v ref.Val, work int64, scalar func(ref.Val) (any, error)) (any, int64, error) {
	m := meter{left: work}
	if err := m.chargeResult(v); err != nil {
		return nil, work - m.left, err
	}
	n, err := ToNative(v, scalar)
	return n, work - m.left, err
}
