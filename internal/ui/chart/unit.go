package chart

import (
	"math"
	"strconv"
	"strings"

	"github.com/Vilsol/klados/internal/ui/list"
)

// Unit is what the values of a chart are. Any other than these is a number.
type Unit string

const (
	Count Unit = "count"
	Cores Unit = "cores"
	Bytes Unit = "bytes"
	Ratio Unit = "ratio" // 1 is 100%
)

var sizes = []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}

// Format is a value as it is read: "250m", "1.5 GiB", "12.5%".
func (u Unit) Format(v float64) string {
	if !finite(v) {
		return "—"
	}
	abs := math.Abs(v)
	switch u {
	case Cores:
		if abs >= 1 {
			return number(v, 2)
		}
		if m := abs * 1000; m > 0 && m < 1 {
			return strconv.FormatFloat(v*1000, 'g', 2, 64) + "m"
		}
		return number(v*1000, 2) + "m"
	case Bytes:
		i := 0
		for ; i < len(sizes)-1 && abs >= 1024; i++ {
			abs, v = abs/1024, v/1024
		}
		return number(v, 2) + " " + sizes[i]
	case Ratio:
		return number(v*100, 1) + "%"
	}
	if abs > 0 && abs < 0.01 {
		return strconv.FormatFloat(v, 'g', 2, 64)
	}
	return number(v, 2)
}

// number has no more than so many digits after the point, and no zeros there.
func number(v float64, digits int) string {
	s := strconv.FormatFloat(v, 'f', digits, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "-0" {
		return "0"
	}
	whole, rest, _ := strings.Cut(strings.TrimPrefix(s, "-"), ".")
	if n, err := strconv.Atoi(whole); err == nil && len(whole) > 3 {
		sign := ""
		if v < 0 {
			sign = "-"
		}
		s = sign + list.Count(n)
		if rest != "" {
			s += "." + rest
		}
	}
	return s
}

// least is the height of an axis on which nothing happens.
func (u Unit) least() float64 {
	switch u {
	case Cores:
		return 0.01
	case Bytes:
		return 1024
	case Ratio:
		return 0.01
	}
	return 1
}

// Tick is a line of a scale with its label.
type Tick struct {
	At    float64
	Label string
}

// Ticks are at most n round values in r, all in one unit.
func (u Unit) Ticks(r Range, n int) []Tick {
	step := u.step((r.To - r.From) / float64(max(n, 1)))
	if step <= 0 || !finite(step) {
		return nil
	}
	label := u.labels(max(math.Abs(r.From), math.Abs(r.To)), step)
	var out []Tick
	first := math.Ceil(r.From/step - 1e-9)
	for i := range n + 1 {
		at := (first + float64(i)) * step
		if at > r.To+step*1e-9 || i > 0 && at <= out[i-1].At { // there are no numbers between two very large ones
			break
		}
		out = append(out, Tick{at, label(at)})
	}
	return out
}

// step is the least round one that is no smaller than raw: a power of two of
// bytes, else 1, 2 or 5 with zeros.
func (u Unit) step(raw float64) float64 {
	if u == Bytes {
		return math.Pow(2, math.Ceil(math.Log2(max(raw, 1))-1e-9))
	}
	ten := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, m := range []float64{1, 2, 5} {
		if m*ten >= raw*(1-1e-9) {
			return m * ten
		}
	}
	return 10 * ten
}

func (u Unit) labels(top, step float64) func(float64) string {
	in := func(size float64, digits int, unit string) func(float64) string {
		return func(v float64) string {
			if v == 0 {
				return "0"
			}
			return number(v/size, digits) + unit
		}
	}
	digits := func(step float64) int { return max(0, int(math.Ceil(-math.Log10(step)-1e-9))) }
	switch u {
	case Cores:
		if top >= 1 && step >= 0.01*(1-1e-9) {
			return in(1, 2, "")
		}
		return in(0.001, digits(step*1000), "m")
	case Bytes:
		size, i := 1.0, 0
		// An eighth of the larger unit is still easy to read.
		for ; i < len(sizes)-1 && top >= size*1024 && step*8 >= size*1024; i++ {
			size *= 1024
		}
		return in(size, 3, " "+sizes[i])
	case Ratio:
		return in(0.01, digits(step*100), "%")
	}
	return in(1, digits(step), "")
}
