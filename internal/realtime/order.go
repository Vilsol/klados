package realtime

import (
	"bytes"
	"cmp"
	"slices"
	"strings"
	"unicode"
)

// CompareRecords is the total order of klados.v1.Sort: the sort cell
// (SortCellID) with nulls and state cells last in both directions, then UID
// ascending. An empty ColumnID orders by namespace, name (natural), UID.
// Views may implement it faster (precomputed keys) but not differently.
func CompareRecords(a, b *Record, s Sort) int {
	if s.ColumnID == "" {
		if c := CompareNatural(a.Namespace, b.Namespace); c != 0 {
			return c
		}
		if c := CompareNatural(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.UID, b.UID)
	}
	id := SortCellID(s.ColumnID)
	ca, _ := a.OwnCell(id)
	cb, _ := b.OwnCell(id)
	aEmpty, bEmpty := ca.IsNull() || ca.IsState(), cb.IsNull() || cb.IsState()
	switch {
	case aEmpty && !bEmpty:
		return 1
	case !aEmpty && bEmpty:
		return -1
	case !aEmpty:
		c := CompareCells(ca, cb)
		if s.Descending {
			c = -c
		}
		if c != 0 {
			return c
		}
	}
	return strings.Compare(a.UID, b.UID)
}

func kindRank(k CellKind) int {
	switch k {
	case CellInt, CellDouble:
		return 0
	case CellTime:
		return 1
	case CellString:
		return 2
	case CellBool:
		return 3
	case CellJSON:
		return 4
	default:
		return 5
	}
}

// CompareCells orders two value cells: numbers numerically (ints and doubles
// together), timestamps by time, strings naturally and case-insensitively,
// bools false first, JSON bytewise; across kinds number < timestamp < string
// < bool < JSON. Null and state cells rank after all values.
func CompareCells(a, b Cell) int {
	if ra, rb := kindRank(a.kind), kindRank(b.kind); ra != rb {
		return cmp.Compare(ra, rb)
	}
	switch a.kind {
	case CellInt:
		if b.kind == CellInt {
			return cmp.Compare(a.Int(), b.Int())
		}
		return cmp.Compare(float64(a.Int()), b.Double())
	case CellDouble:
		if b.kind == CellInt {
			return cmp.Compare(a.Double(), float64(b.Int()))
		}
		return cmp.Compare(a.Double(), b.Double())
	case CellTime:
		return cmp.Compare(int64(a.n), int64(b.n))
	case CellString:
		return CompareNatural(a.s, b.s)
	case CellBool:
		return cmp.Compare(a.n, b.n)
	case CellJSON:
		return bytes.Compare([]byte(a.s), []byte(b.s))
	default:
		return 0
	}
}

// CompareNatural compares case-insensitively with digit runs as numbers, so
// "web-2" < "web-10". Equal-looking strings fall back to bytewise order.
func CompareNatural(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	i, j := 0, 0
	for i < len(ra) && j < len(rb) {
		if unicode.IsDigit(ra[i]) && unicode.IsDigit(rb[j]) {
			si, sj := i, j
			for i < len(ra) && unicode.IsDigit(ra[i]) {
				i++
			}
			for j < len(rb) && unicode.IsDigit(rb[j]) {
				j++
			}
			da := strings.TrimLeft(string(ra[si:i]), "0")
			db := strings.TrimLeft(string(rb[sj:j]), "0")
			if c := cmp.Compare(len(da), len(db)); c != 0 {
				return c
			}
			if c := strings.Compare(da, db); c != 0 {
				return c
			}
			continue
		}
		if c := cmp.Compare(unicode.ToLower(ra[i]), unicode.ToLower(rb[j])); c != 0 {
			return c
		}
		i++
		j++
	}
	if c := cmp.Compare(len(ra)-i, len(rb)-j); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// Matches reports whether r passes term (klados.v1.FilterTerm semantics,
// equal to frontend/src/lib/search/filter.ts).
func (t FilterTerm) Matches(r *Record) bool {
	var ok bool
	switch t.Field {
	case FilterName:
		ok = strings.Contains(strings.ToLower(r.Name), strings.ToLower(t.Value))
	case FilterNamespace:
		ok = r.Namespace == t.Value
	case FilterLabel:
		if ok = matchKeyValue(r.Labels, t.Value); len(t.Values) > 0 {
			v, has := r.Labels[t.Key]
			ok = has && slices.Contains(t.Values, v)
		}
	case FilterAnnotation:
		ok = matchKeyValue(r.Annotations, t.Value)
	case FilterOwnerUID:
		ok = slices.Contains(r.OwnerUIDs, t.Value)
	case FilterCell:
		c, has := r.OwnCell(t.Key)
		if !has || c.Kind() == CellPending {
			return false
		}
		ok = t.Holds(c)
	default:
		ok = true
	}
	return ok != t.Negated
}

// Holds reports whether c is one of a FilterCell term's values, whatever
// Negated says.
func (t FilterTerm) Holds(c Cell) bool {
	v, ok := c.FacetValue()
	return ok && slices.Contains(t.Values, v)
}

func matchKeyValue(m map[string]string, term string) bool {
	key, value, hasValue := strings.Cut(term, "=")
	v, ok := m[key]
	if !hasValue {
		return ok
	}
	return ok && v == value
}
