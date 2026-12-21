package celenv

import (
	"errors"
	"math"
	"reflect"

	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	apiservercel "k8s.io/apiserver/pkg/cel"
)

// The expanded size of a value: what walking it, all the way down, handles.
// CEL values share their parts ([x, x] holds x once), so a value of a few
// hundred bytes may expand to terabytes; a walk that has not been measured
// first is not bounded.

const (
	// nodeWork is what one value counts, beside its bytes.
	nodeWork = 32
	// convertFactor is what converting a value to plain Go costs, per unit
	// of its size.
	convertFactor = 3
	// MaxValueDepth is how deep a value an expression builds may nest.
	MaxValueDepth = 200
)

var errTooDeep = errors.New("the value nests too deeply")

// measure is the expanded size of v. It stops at the first unit past limit.
func measure(v ref.Val, limit int64) (int64, error) {
	s := sizer{left: limit}
	s.val(v, 0)
	if s.deep {
		return 0, errTooDeep
	}
	return limit - s.left, nil
}

// measureResult is measure for a value that leaves an evaluation (see
// sizer.result).
func measureResult(v ref.Val, limit int64) (int64, error) {
	s := sizer{left: limit, result: true}
	s.val(v, 0)
	if s.deep {
		return 0, errTooDeep
	}
	return limit - s.left, nil
}

// measureCompared is the work of comparing v with another value; more than
// limit, the largest number.
func measureCompared(v ref.Val, limit int64) int64 {
	s := sizer{left: limit, compared: true}
	if !s.val(v, 0) {
		return math.MaxInt64
	}
	return limit - s.left
}

// SizeOf is the expanded size of a plain Go value of JSON's shapes, in work
// units; past limit it stops counting.
func SizeOf(v any, limit int64) int64 {
	s := sizer{left: limit, native: true}
	s.any(v, 0)
	return limit - s.left
}

type sizer struct {
	left int64
	deep bool
	// native: the value is an input, whose depth is what it is.
	native bool
	// result: the value goes to a caller, which takes the parts of an input
	// object as they are: one counts as one node, and in full only where it
	// is repeated. seen holds the ones met.
	result bool
	seen   map[inputPart]bool
	// compared: the value is compared with another. Strings of different
	// lengths are told apart at once, and equal lengths are compared many
	// bytes at a time.
	compared bool
}

// inputPart identifies a list or map of an input object.
type inputPart struct {
	at uintptr
	n  int
}

// firstMet reports whether v is a part of an input met for the first time
// in a result.
func (s *sizer) firstMet(v any) bool {
	if !s.result {
		return false
	}
	var p inputPart
	switch v := v.(type) {
	case map[string]any:
		p = inputPart{reflect.ValueOf(v).Pointer(), len(v)}
	case []any:
		p = inputPart{reflect.ValueOf(v).Pointer(), len(v)}
	default:
		return false
	}
	if s.seen[p] {
		return false
	}
	if s.seen == nil {
		s.seen = map[inputPart]bool{}
	}
	s.seen[p] = true
	return true
}

func (s *sizer) add(n int) bool {
	if s.compared {
		n /= 8
	}
	s.left -= int64(n) + nodeWork
	return s.left >= 0
}

func (s *sizer) val(v ref.Val, depth int) bool {
	if depth > MaxValueDepth {
		s.deep = true
		return false
	}
	switch t := v.(type) {
	case types.String:
		return s.add(len(t))
	case types.Bytes:
		return s.add(len(t))
	case types.Int, types.Uint, types.Double, types.Bool, types.Null, types.Timestamp, types.Duration:
		return s.add(0)
	case *types.Optional:
		return !t.HasValue() && s.add(0) || t.HasValue() && s.val(t.GetValue(), depth+1)
	case traits.MutableLister, traits.MutableMapper:
	case traits.Mapper, traits.Lister:
		switch n := v.Value().(type) {
		case map[string]any, []any, map[string]string, []string:
			return s.any(n, depth)
		case []ref.Val:
			if !s.add(0) {
				return false
			}
			for _, x := range n {
				if !s.val(x, depth+1) {
					return false
				}
			}
			return true
		case map[ref.Val]ref.Val:
			if !s.add(0) {
				return false
			}
			for k, x := range n {
				if !s.val(k, depth+1) || !s.val(x, depth+1) {
					return false
				}
			}
			return true
		}
	}
	switch t := v.(type) {
	case traits.Mapper:
		if !s.add(0) {
			return false
		}
		for it := t.Iterator(); it.HasNext() == types.True; {
			k := it.Next()
			if !s.val(k, depth+1) || !s.val(t.Get(k), depth+1) {
				return false
			}
		}
		return true
	case traits.Lister:
		if !s.add(0) {
			return false
		}
		n, _ := t.Size().(types.Int)
		for i := types.Int(0); i < n; i++ {
			if !s.val(t.Get(i), depth+1) {
				return false
			}
		}
		return true
	}
	return s.add(opaqueSize(v))
}

func (s *sizer) any(v any, depth int) bool {
	if depth > MaxValueDepth && !s.native {
		s.deep = true
		return false
	}
	switch t := v.(type) {
	case map[string]any:
		if !s.add(0) {
			return false
		}
		if s.firstMet(t) {
			return true
		}
		for k, x := range t {
			if !s.add(len(k)) || !s.any(x, depth+1) {
				return false
			}
		}
		return true
	case []any:
		if !s.add(0) {
			return false
		}
		if s.firstMet(t) {
			return true
		}
		for _, x := range t {
			if !s.any(x, depth+1) {
				return false
			}
		}
		return true
	case string:
		return s.add(len(t))
	case []byte:
		return s.add(len(t))
	case map[string]string:
		for k, x := range t {
			if !s.add(len(k)) || !s.add(len(x)) {
				return false
			}
		}
	case []string:
		for _, x := range t {
			if !s.add(len(x)) {
				return false
			}
		}
	case ref.Val:
		return s.val(t, depth)
	}
	return s.add(0)
}

// opaqueSize is what a value of a Kubernetes type holds: a URL and a
// semantic version keep the text they were read from.
func opaqueSize(v ref.Val) int {
	switch t := v.(type) {
	case apiservercel.URL:
		if t.URL == nil {
			return 0
		}
		return 64 + len(t.Scheme) + len(t.Host) + 2*len(t.Path) + len(t.RawPath) + len(t.RawQuery) + len(t.Fragment) + len(t.Opaque)
	case apiservercel.Semver:
		n := 64
		for _, p := range t.Pre {
			n += 32 + len(p.VersionStr)
		}
		for _, b := range t.Build {
			n += 16 + len(b)
		}
		return n
	}
	return 64
}

func isScalar(v ref.Val) bool {
	switch v.(type) {
	case types.String, types.Int, types.Double, types.Bool, types.Null, types.Uint, types.Bytes, types.Timestamp, types.Duration, *types.Err:
		return true
	}
	return false
}

// fromInput reports whether v is a list or map straight from an input
// object, not one the expression built.
func fromInput(v ref.Val) bool {
	switch v.(type) {
	case traits.MutableLister, traits.MutableMapper:
		return false
	case traits.Mapper, traits.Lister:
	default:
		return false
	}
	switch v.Value().(type) {
	case map[string]any, []any:
		return true
	}
	return false
}
