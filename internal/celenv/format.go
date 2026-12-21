package celenv

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
)

// numberText writes an int, uint or double; a whole double as an int.
func numberText(name string, v ref.Val) (string, ref.Val) {
	switch n := unopt(v).(type) {
	case types.Int:
		return strconv.FormatInt(int64(n), 10), nil
	case types.Uint:
		return strconv.FormatUint(uint64(n), 10), nil
	case types.Double:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return "", errorf("%s: %g is no number", name, f)
		}
		return strconv.FormatFloat(f, 'f', -1, 64), nil
	}
	return "", errorf("%s: %s is no number", name, describe(v))
}

// plural(n, one, many = one + 's') -> string: "1 node", "3 nodes".
func plural(n, one, many ref.Val) ref.Val {
	text, err := numberText("plural", n)
	if err != nil {
		return err
	}
	word := many
	if text == "1" {
		word = one
	}
	return types.String(text + " " + string(word.(types.String)))
}

func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	seen, cut := 0, 0
	for i := range s {
		if seen == n-1 {
			cut = i
		}
		if seen == n {
			return strings.ToValidUTF8(s[:cut], string(utf8.RuneError)) + "…"
		}
		seen++
	}
	return s
}

// truncate(string, int) -> string: at most n characters, the last of them
// "…" when the string was cut. n below 1 gives "".
func truncate(s, n ref.Val) ref.Val {
	return types.String(truncateRunes(string(s.(types.String)), int(min(max(int64(n.(types.Int)), 0), math.MaxInt32))))
}

var countUnits = []string{"", "k", "M", "G", "T", "P", "E"}

// humanize(number) -> string: a count in SI units, one decimal at most,
// "12.3k", "1M", "999"; below 1000 as written, with one decimal at most.
func humanize(v ref.Val) ref.Val {
	var f float64
	switch n := unopt(v).(type) {
	case types.Int:
		if n > -1000 && n < 1000 {
			return types.String(strconv.FormatInt(int64(n), 10))
		}
		f = float64(n)
	case types.Uint:
		f = float64(n)
	case types.Double:
		f = float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return errorf("humanize: %g is no number", f)
		}
	default:
		return errorf("humanize: %s is no number", describe(v))
	}
	return types.String(scaled(f, 1000, countUnits, ""))
}
