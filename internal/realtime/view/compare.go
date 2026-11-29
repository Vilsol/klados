package view

import (
	"cmp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Vilsol/klados/internal/realtime"
)

// compareNatural is realtime.CompareNatural without allocating: that one
// converts both strings to []rune on every call, which dominates a sort of a
// million rows. The fuzz test in compare_test.go holds the two equal.
func compareNatural(a, b string) int {
	if a == b {
		return 0
	}
	i := commonStart(a, b)
	j := i
	for i < len(a) && j < len(b) {
		ra, sa := decode(a, i)
		rb, sb := decode(b, j)
		if isDigit(ra) && isDigit(rb) {
			si, sj := i, j
			i = digitsEnd(a, i)
			j = digitsEnd(b, j)
			da := strings.TrimLeft(a[si:i], "0")
			db := strings.TrimLeft(b[sj:j], "0")
			if c := cmp.Compare(len(da), len(db)); c != 0 {
				return c
			}
			if c := strings.Compare(da, db); c != 0 {
				return c
			}
			continue
		}
		if c := cmp.Compare(lower(ra), lower(rb)); c != 0 {
			return c
		}
		i += sa
		j += sb
	}
	if c := cmp.Compare(utf8.RuneCountInString(a[i:]), utf8.RuneCountInString(b[j:])); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// commonStart is where the comparison may start: after the bytes a and b
// share, backed up to a rune boundary and to the start of a digit run the
// shared part ends in, so digit runs are still compared whole.
func commonStart(a, b string) int {
	n := min(len(a), len(b))
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	for i > 0 && ((i < len(a) && !utf8.RuneStart(a[i])) || (i < len(b) && !utf8.RuneStart(b[i]))) {
		i--
	}
	for i > 0 {
		r, size := utf8.DecodeLastRuneInString(a[:i])
		if !isDigit(r) {
			break
		}
		i -= size
	}
	return i
}

func decode(s string, i int) (rune, int) {
	if c := s[i]; c < utf8.RuneSelf {
		return rune(c), 1
	}
	return utf8.DecodeRuneInString(s[i:])
}

func isDigit(r rune) bool {
	if r < utf8.RuneSelf {
		return '0' <= r && r <= '9'
	}
	return unicode.IsDigit(r)
}

func lower(r rune) rune {
	if r < utf8.RuneSelf {
		if 'A' <= r && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}
	return unicode.ToLower(r)
}

func digitsEnd(s string, i int) int {
	for i < len(s) {
		r, n := decode(s, i)
		if !isDigit(r) {
			break
		}
		i += n
	}
	return i
}

func kindRank(k realtime.CellKind) int {
	switch k {
	case realtime.CellInt, realtime.CellDouble:
		return 0
	case realtime.CellTime:
		return 1
	case realtime.CellString:
		return 2
	case realtime.CellBool:
		return 3
	case realtime.CellJSON:
		return 4
	default:
		return 5
	}
}

// compareCells is realtime.CompareCells with compareNatural for strings.
func compareCells(a, b realtime.Cell) int {
	ka, kb := a.Kind(), b.Kind()
	if ra, rb := kindRank(ka), kindRank(kb); ra != rb {
		return cmp.Compare(ra, rb)
	}
	switch ka {
	case realtime.CellInt:
		if kb == realtime.CellInt {
			return cmp.Compare(a.Int(), b.Int())
		}
		return cmp.Compare(float64(a.Int()), b.Double())
	case realtime.CellDouble:
		if kb == realtime.CellInt {
			return cmp.Compare(a.Double(), float64(b.Int()))
		}
		return cmp.Compare(a.Double(), b.Double())
	case realtime.CellTime, realtime.CellBool:
		return cmp.Compare(a.Int(), b.Int())
	case realtime.CellString:
		return compareNatural(a.Str(), b.Str())
	case realtime.CellJSON:
		return strings.Compare(a.Str(), b.Str())
	default:
		return 0
	}
}
