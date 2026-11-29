package view

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
)

const alphabet = "aAbB09-_.0١٢\xfféÉZz"

func randString(rng *rand.Rand) string {
	runes := []rune(alphabet)
	var b strings.Builder
	for range rng.IntN(8) {
		switch rng.IntN(10) {
		case 0:
			b.WriteString(strings.Repeat("0", rng.IntN(3)) + "12")
		case 1:
			b.WriteByte(0xff)
		default:
			b.WriteRune(runes[rng.IntN(len(runes))])
		}
	}
	return b.String()
}

func FuzzCompareNatural(f *testing.F) {
	for _, s := range [][2]string{
		{"web-2", "web-10"}, {"a01", "a1"}, {"A", "a"}, {"x\xff", "x\xfe"}, {"١٢", "12"}, {"", "0"}, {"é", "É"},
		{"\xe2\x82", "\xe2\x82\xac"}, {"web-12", "web-123"}, {"a01", "a001"}, {"x١", "x١٢"}, {"same", "same"},
	} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, a, b string) {
		if got, want := compareNatural(a, b), realtime.CompareNatural(a, b); got != want {
			t.Fatalf("compareNatural(%q, %q) = %d, want %d", a, b, got, want)
		}
	})
}

func TestCompareNaturalMatchesContract(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 9))
	for range 200_000 {
		a, b := randString(rng), randString(rng)
		if got, want := compareNatural(a, b), realtime.CompareNatural(a, b); got != want {
			t.Fatalf("compareNatural(%q, %q) = %d, want %d", a, b, got, want)
		}
	}
}

func randCell(rng *rand.Rand) realtime.Cell {
	switch rng.IntN(10) {
	case 0:
		return realtime.Cell{}
	case 1:
		return realtime.IntCell(int64(rng.IntN(5) - 2))
	case 2:
		return realtime.DoubleCell(float64(rng.IntN(9)-4) / 2)
	case 3:
		return realtime.TimeCell(time.Unix(int64(rng.IntN(5)), 0))
	case 4:
		return realtime.StringCell(randString(rng))
	case 5:
		return realtime.BoolCell(rng.IntN(2) == 0)
	case 6:
		return realtime.JSONCell([]byte(randString(rng)))
	case 7:
		return realtime.StateCell(realtime.CellPending + realtime.CellKind(rng.IntN(3)))
	case 8:
		return realtime.IntCell(int64(rng.Uint64()))
	default:
		return realtime.DoubleCell(rng.NormFloat64() * 1e18)
	}
}

func TestSorterMatchesCompareRecords(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	cols := realtime.NewAliasedColumnSet(1, []string{"c"}, map[string]string{"sort:c": "c"})
	rec := func() *realtime.Record {
		r := &realtime.Record{UID: randString(rng), Namespace: randString(rng), Name: randString(rng), Columns: cols, Cells: []realtime.Cell{randCell(rng)}}
		if rng.IntN(8) == 0 {
			r.Columns, r.Cells = realtime.NewColumnSet(1, nil), nil
		}
		return r
	}
	for _, s := range []realtime.Sort{{}, {ColumnID: "c"}, {ColumnID: "c", Descending: true}, {ColumnID: "missing"}} {
		so := newSorter(s)
		for range 100_000 {
			a, b := rec(), rec()
			if rng.IntN(4) == 0 {
				b.UID = a.UID
			}
			ea, eb := so.entry(a), so.entry(b)
			got, want := so.cmp(&ea, &eb), realtime.CompareRecords(a, b, s)
			if got != want {
				t.Fatalf("sort %+v: cmp(%+v, %+v) = %d, want %d", s, a, b, got, want)
			}
		}
	}
}
