package celenv

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"k8s.io/apimachinery/pkg/api/resource"
	apiservercel "k8s.io/apiserver/pkg/cel"
)

const (
	// maxQuantityExponent and maxQuantityLength bound what is handed to
	// Kubernetes' parser: for 1e30000000 it works out a number of thirty
	// million digits, and for some larger exponents it does not end.
	maxQuantityExponent = 100
	maxQuantityLength   = 256
)

func checkQuantity(s string) error {
	s = strings.TrimSpace(s)
	if len(s) > maxQuantityLength {
		return fmt.Errorf("a quantity of %d characters is too long", len(s))
	}
	i := strings.IndexAny(s, "eE")
	if i < 0 {
		return nil
	}
	exp := strings.TrimLeft(strings.TrimLeft(s[i+1:], "+-"), "0")
	if exp == "" || exp[0] < '0' || exp[0] > '9' {
		return nil // E and Ei are suffixes
	}
	if n, err := strconv.Atoi(exp); err != nil || n > maxQuantityExponent {
		return fmt.Errorf("the exponent of %s is out of range", strconv.Quote(truncateRunes(s, 40)))
	}
	return nil
}

// ParseQuantity reads a Kubernetes quantity ("250m", "1.5Gi"), surrounding
// space allowed, in bounded time: plugin and cluster data is no trusted
// input for resource.ParseQuantity.
func ParseQuantity(s string) (resource.Quantity, error) {
	if err := checkQuantity(s); err != nil {
		return resource.Quantity{}, err
	}
	return resource.ParseQuantity(strings.TrimSpace(s))
}

// readQuantity reads a quantity string ("250m", "1.5Gi"), a number, or a
// Kubernetes quantity value (quantity('1Gi')).
func readQuantity(name string, v ref.Val) (resource.Quantity, ref.Val) {
	switch v := unopt(v).(type) {
	case types.String:
		if err := checkQuantity(string(v)); err != nil {
			return resource.Quantity{}, errorf("%s: %v", name, err)
		}
		q, err := resource.ParseQuantity(strings.TrimSpace(string(v)))
		if err != nil {
			return q, errorf("%s: %s is no quantity", name, describe(v))
		}
		return q, nil
	case types.Int:
		return *resource.NewQuantity(int64(v), resource.DecimalSI), nil
	case types.Uint:
		q, err := resource.ParseQuantity(strconv.FormatUint(uint64(v), 10))
		if err != nil {
			return q, errorf("%s: %v", name, err)
		}
		return q, nil
	case types.Double:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > 1e18 {
			return resource.Quantity{}, errorf("%s: %g is out of range", name, f)
		}
		q, err := resource.ParseQuantity(strconv.FormatFloat(f, 'f', -1, 64))
		if err != nil {
			return q, errorf("%s: %v", name, err)
		}
		return q, nil
	case apiservercel.Quantity:
		return *v.Quantity, nil
	}
	return resource.Quantity{}, errorf("%s: %s is no quantity", name, describe(v))
}

// readNumber is a quantity or number as a float.
func readNumber(name string, v ref.Val) (float64, ref.Val) {
	switch n := unopt(v).(type) {
	case types.Int:
		return float64(n), nil
	case types.Uint:
		return float64(n), nil
	case types.Double:
		if math.IsNaN(float64(n)) || math.IsInf(float64(n), 0) {
			return 0, errorf("%s: %g is no number", name, float64(n))
		}
		return float64(n), nil
	}
	q, err := readQuantity(name, v)
	if err != nil {
		return 0, err
	}
	return q.AsApproximateFloat64(), nil
}

// cores(dyn) -> double: cores('250m') is 0.25.
func cores(v ref.Val) ref.Val {
	f, err := readNumber("cores", v)
	if err != nil {
		return err
	}
	return types.Double(f)
}

var (
	maxInt64Quantity = *resource.NewQuantity(math.MaxInt64, resource.DecimalSI)
	minInt64Quantity = *resource.NewQuantity(math.MinInt64, resource.DecimalSI)
)

// byteCount(dyn) -> int: byteCount('1Gi') is 1073741824. A fraction of a
// byte rounds up, as Kubernetes rounds quantities.
func byteCount(v ref.Val) ref.Val {
	q, err := readQuantity("byteCount", v)
	if err != nil {
		return err
	}
	if q.Cmp(maxInt64Quantity) > 0 || q.Cmp(minInt64Quantity) < 0 {
		return errorf("byteCount: %s is out of range", q.String())
	}
	return types.Int(q.Value())
}

// ratio(a, b) -> double: a / b of quantities or numbers; 0 when b is 0.
func ratio(a, b ref.Val) ref.Val {
	r, err := ratioOf("ratio", a, b)
	if err != nil {
		return err
	}
	return types.Double(r)
}

func ratioOf(name string, a, b ref.Val) (float64, ref.Val) {
	fa, err := readNumber(name, a)
	if err != nil {
		return 0, err
	}
	fb, err := readNumber(name, b)
	if err != nil {
		return 0, err
	}
	if fb == 0 {
		return 0, nil
	}
	r := fa / fb
	if math.IsInf(r, 0) || math.IsNaN(r) {
		return 0, errorf("%s: out of range", name)
	}
	return r, nil
}

// percent(a, b) -> int: 100 a / b, truncated toward zero as integer
// division is; 0 when b is 0. Not clamped.
func percent(a, b ref.Val) ref.Val {
	ia, aInt := unopt(a).(types.Int)
	ib, bInt := unopt(b).(types.Int)
	if aInt && bInt && ia > math.MinInt64/100 && ia < math.MaxInt64/100 {
		if ib == 0 {
			return types.Int(0)
		}
		return ia * 100 / ib
	}
	r, err := ratioOf("percent", a, b)
	if err != nil {
		return err
	}
	// 0.29 * 100 is 28.999999999999996: allow for the float's last bits.
	p := math.Trunc(r*100 + math.Copysign(1e-9, r))
	if p >= math.MaxInt64 || p <= math.MinInt64 {
		return errorf("percent: out of range")
	}
	return types.Int(p)
}

var (
	binaryUnits  = []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	decimalUnits = []string{"B", "kB", "MB", "GB", "TB", "PB", "EB"}
)

// formatQuantity(dyn, string unit = 'auto') -> string. Units:
//   - binary: bytes in powers of 1024, "1.5 GiB"
//   - decimal: bytes in powers of 1000, "1.5 GB"
//   - cores: a count with milli below 1, "250m", "1.5", "4"
//   - auto: binary for a binary-suffixed quantity (Ki, Mi, ...), decimal for
//     a decimal-suffixed one (k, M, G, ...), cores for the rest
//   - cpu, bytes, count: the units of a quantity in a template; cores, binary,
//     and a number as humanize writes it
//
// One decimal at most for bytes, two for cores; trailing zeros dropped.
func formatQuantity(v, unit ref.Val) ref.Val {
	q, err := readQuantity("formatQuantity", v)
	if err != nil {
		return err
	}
	u := string(unit.(types.String))
	if u == "auto" {
		u = autoUnit(q)
	}
	f := q.AsApproximateFloat64()
	switch u {
	case "binary", "bytes":
		return types.String(scaled(f, 1024, binaryUnits, " "))
	case "decimal":
		return types.String(scaled(f, 1000, decimalUnits, " "))
	case "cores", "cpu":
		return types.String(coresText(f))
	case "count":
		return humanize(types.Double(f))
	}
	return errorf("formatQuantity: unknown unit %q (auto, bytes or binary, decimal, cpu or cores, count)", u)
}

func autoUnit(q resource.Quantity) string {
	if q.Format == resource.BinarySI {
		return "binary"
	}
	s := q.String()
	if q.Format == resource.DecimalSI && s != "" && strings.ContainsAny(s[len(s)-1:], "kMGTPE") {
		return "decimal"
	}
	return "cores"
}

// scaled writes f in the largest unit it reaches, one decimal at most.
func scaled(f, base float64, units []string, sep string) string {
	sign := ""
	if f < 0 {
		sign, f = "-", -f
	}
	i := 0
	for f >= base && i < len(units)-1 {
		f /= base
		i++
	}
	r := math.Round(f*10) / 10
	if r >= base && i < len(units)-1 {
		r = math.Round(r/base*10) / 10
		i++
	}
	return sign + strconv.FormatFloat(r, 'f', -1, 64) + sep + units[i]
}

func coresText(f float64) string {
	sign := ""
	if f < 0 {
		sign, f = "-", -f
	}
	if f > 0 && f < 1 {
		if m := math.Round(f * 1000); m < 1000 {
			return sign + strconv.FormatFloat(m, 'f', -1, 64) + "m"
		}
	}
	return sign + strconv.FormatFloat(math.Round(f*100)/100, 'f', -1, 64)
}
