package realtime

import (
	"math"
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
func BoolCell(b bool) Cell {
	if b {
		return Cell{kind: CellBool, n: 1}
	}
	return Cell{kind: CellBool}
}
