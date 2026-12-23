package view

import (
	"math"
	"math/big"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/Vilsol/klados/internal/celenv"
	"github.com/Vilsol/klados/internal/realtime"
)

// exactSum adds numbers and takes them back without an error that builds up:
// integers and quantities as billionths, which is as fine as a quantity is,
// and doubles as multiples of the smallest one, 2^-1074.
type exactSum struct {
	nanos, doubles big.Int
	// How many of the numbers are doubles, quantities, and quantities in
	// powers of two.
	nDouble, nQuantity, nBinary int
}

var (
	billion    = big.NewInt(1_000_000_000)
	doubleUnit = new(big.Int).Lsh(big.NewInt(1), 1074)
)

// add adds c (d is 1) or takes it back (-1); false when c is no number.
func (s *exactSum) add(c realtime.Cell, d int) bool {
	var x big.Int
	into := &s.nanos
	switch c.Kind() {
	case realtime.CellNull:
		return true
	case realtime.CellInt:
		x.Mul(x.SetInt64(c.Int()), billion)
	case realtime.CellDouble:
		f := c.Double()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return false
		}
		bits := math.Float64bits(f)
		mant, exp := bits&(1<<52-1), uint(bits>>52&0x7ff)
		if exp == 0 {
			exp = 1
		} else {
			mant |= 1 << 52
		}
		x.Lsh(x.SetUint64(mant), exp-1)
		if f < 0 {
			x.Neg(&x)
		}
		into = &s.doubles
		s.nDouble += d
	case realtime.CellString, realtime.CellJSON:
		text := c.Str()
		if c.Kind() == realtime.CellJSON {
			text = strings.Trim(text, `"`) // of quantity('1Gi')
		}
		if text == "" {
			return true
		}
		q, err := celenv.ParseQuantity(text)
		if err != nil {
			return false
		}
		dec := q.AsDec()
		x.Mul(dec.UnscaledBig(), new(big.Int).Exp(big.NewInt(10), big.NewInt(9-int64(dec.Scale())), nil))
		s.nQuantity += d
		if q.Format == resource.BinarySI {
			s.nBinary += d
		}
	default:
		return false
	}
	if d < 0 {
		into.Sub(into, &x)
	} else {
		into.Add(into, &x)
	}
	return true
}

func (s *exactSum) merge(o *exactSum) {
	s.nanos.Add(&s.nanos, &o.nanos)
	s.doubles.Add(&s.doubles, &o.doubles)
	s.nDouble += o.nDouble
	s.nQuantity += o.nQuantity
	s.nBinary += o.nBinary
}

// compare orders two sums by their values.
func (s *exactSum) compare(o *exactSum) int {
	if s.nDouble == 0 && o.nDouble == 0 {
		return s.nanos.Cmp(&o.nanos)
	}
	return s.rat().Cmp(o.rat())
}

func (s *exactSum) rat() *big.Rat {
	if s.nDouble == 0 {
		return new(big.Rat).SetFrac(&s.nanos, billion)
	}
	return new(big.Rat).SetFloat64(s.value().Double())
}

func (s *exactSum) value() realtime.Cell {
	if s.nDouble > 0 {
		sum := new(big.Rat).SetFrac(&s.doubles, doubleUnit)
		f, _ := sum.Add(sum, new(big.Rat).SetFrac(&s.nanos, billion)).Float64()
		return realtime.DoubleCell(f)
	}
	if whole, frac := new(big.Int).QuoRem(&s.nanos, billion, new(big.Int)); s.nQuantity == 0 && frac.Sign() == 0 && whole.IsInt64() {
		return realtime.IntCell(whole.Int64())
	}
	q := resource.Quantity{Format: resource.DecimalSI}
	if s.nBinary > 0 {
		q.Format = resource.BinarySI
	}
	q.AsDec().SetUnscaledBig(new(big.Int).Set(&s.nanos)).SetScale(9)
	return realtime.StringCell(q.String())
}
