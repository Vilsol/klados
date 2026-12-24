package realtime

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CellKind is the type of a Cell's value. The zero Cell is null.
type CellKind uint8

const (
	CellNull CellKind = iota
	CellString
	CellInt
	CellDouble
	CellBool
	CellTime
	CellJSON
	CellPending
	CellUnavailable
	CellError
)

// Cell is one computed, typed value (section 6.2), kept to 32 bytes because a
// Store holds one per column per object. Build cells with the constructors;
// the zero value is null.
type Cell struct {
	kind CellKind
	n    uint64
	s    string
}

func StringCell(s string) Cell     { return Cell{kind: CellString, s: s} }
func IntCell(i int64) Cell         { return Cell{kind: CellInt, n: uint64(i)} }
func DoubleCell(d float64) Cell    { return Cell{kind: CellDouble, n: math.Float64bits(d)} }
func TimeCell(t time.Time) Cell    { return Cell{kind: CellTime, n: uint64(t.UnixNano())} }
func JSONCell(raw []byte) Cell     { return Cell{kind: CellJSON, s: string(raw)} }
func StateCell(kind CellKind) Cell { return Cell{kind: kind} }
func (c Cell) Kind() CellKind      { return c.kind }
func (c Cell) Str() string         { return c.s }
func (c Cell) Int() int64          { return int64(c.n) }
func (c Cell) Double() float64     { return math.Float64frombits(c.n) }
func (c Cell) Bool() bool          { return c.n != 0 }
func (c Cell) Time() time.Time     { return time.Unix(0, int64(c.n)).UTC() }
func (c Cell) JSON() []byte        { return []byte(c.s) }
func (c Cell) IsState() bool       { return c.kind >= CellPending }
func (c Cell) IsNull() bool        { return c.kind == CellNull }

// WithStr is c with s, which is equal to its own text, in its place.
func (c Cell) WithStr(s string) Cell {
	c.s = s
	return c
}

func BoolCell(b bool) Cell {
	if b {
		return Cell{kind: CellBool, n: 1}
	}
	return Cell{kind: CellBool}
}

// FacetItems are the values under which FacetItems counts c: that of
// FacetValue, or of a list those of its items; ok is false when c, or one of
// them, has none.
func (c Cell) FacetItems() (vs []string, ok bool) {
	if c.kind != CellJSON {
		v, ok := c.FacetValue()
		return []string{v}, ok
	}
	if json.Unmarshal([]byte(c.s), &vs) == nil && vs != nil {
		return vs, !slices.ContainsFunc(vs, func(v string) bool { return len(v) > maxFacetValue })
	}
	var items []any
	dec := json.NewDecoder(strings.NewReader(c.s))
	dec.UseNumber()
	if dec.Decode(&items) != nil || items == nil {
		return nil, false
	}
	vs = make([]string, len(items))
	for i, item := range items {
		switch t := item.(type) {
		case nil:
		case string:
			vs[i] = t
		case json.Number:
			vs[i] = t.String()
		case bool:
			vs[i] = strconv.FormatBool(t)
		default:
			return nil, false
		}
		if len(vs[i]) > maxFacetValue {
			return nil, false
		}
	}
	return vs, true
}

// maxFacetValue is the longest text that is a value to count or filter by.
const maxFacetValue = 256

// FacetValue is c as FacetCell counts it and FilterCell matches it
// (klados.v1.FacetRequest.KIND_CELL); ok is false for a cell without such a
// value.
func (c Cell) FacetValue() (v string, ok bool) {
	switch c.kind {
	case CellNull:
		return "", true
	case CellString:
		return c.s, len(c.s) <= maxFacetValue
	case CellInt:
		return strconv.FormatInt(c.Int(), 10), true
	case CellDouble:
		return strconv.FormatFloat(c.Double(), 'g', -1, 64), true
	case CellBool:
		return strconv.FormatBool(c.Bool()), true
	default:
		return "", false
	}
}
