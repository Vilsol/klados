package celenv

import (
	"encoding/base64"
	"fmt"
	"time"

	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
)

// toNative converts a CEL value to plain Go of JSON's shapes: nil, bool,
// int64, uint64, float64, string, []any and map[string]any. Timestamps
// become RFC 3339 strings, durations Go duration strings, bytes base64, an
// empty optional nil, and any other value (a Kubernetes quantity, a URL) its
// string form. Lists and maps straight from an object are returned as they
// are.
func toNative(val ref.Val) (any, error) {
	switch n := val.Value().(type) {
	case map[string]any, []any:
		return n, nil
	}
	switch v := val.(type) {
	case types.Null:
		return nil, nil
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
	case *types.Optional:
		if !v.HasValue() {
			return nil, nil
		}
		return toNative(v.GetValue())
	case *types.Err:
		return nil, v
	case traits.Mapper:
		out := map[string]any{}
		for it := v.Iterator(); it.HasNext() == types.True; {
			k := it.Next()
			item, err := toNative(v.Get(k))
			if err != nil {
				return nil, err
			}
			if s, ok := k.(types.String); ok {
				out[string(s)] = item
			} else {
				out[fmt.Sprint(k.Value())] = item
			}
		}
		return out, nil
	case traits.Lister:
		out := []any{}
		for it := v.Iterator(); it.HasNext() == types.True; {
			item, err := toNative(it.Next())
			if err != nil {
				return nil, err
			}
			out = append(out, item)
		}
		return out, nil
	}
	if s, ok := val.Value().(fmt.Stringer); ok {
		return s.String(), nil
	}
	return fmt.Sprint(val.Value()), nil
}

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
