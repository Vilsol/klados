package logview

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestShown_AreTheLinesInViewWhole(t *testing.T) {
	v := NewView(NewStore(DefaultLimits), func(fn func()) { fn() }, func() {})
	long := "日本 " + strings.Repeat("x", 30) + " end"
	for _, text := range []string{"gone", "short", long, `{"level":"warn","msg":"slow"}`} {
		v.S.Append(Line{Text: []byte(text)})
	}
	v.SetSize(20, 3)
	v.ToEnd()
	v.Sync()
	s := v.Shown()
	testza.AssertEqual(t, "short\n"+long+"\n"+`{"level":"warn","msg":"slow"}`+"\n", s.Text)

	all := []rune(s.Text)
	for i := range all {
		p, ok := s.Pos(i)
		testza.AssertTrue(t, ok)
		at, ok := s.Char(p)
		testza.AssertTrue(t, ok)
		if at != i {
			t.Fatalf("character %d is at %v, which is character %d", i, p, at)
		}
	}
	from, to := s.Row(8)
	testza.AssertEqual(t, long+"\n", string(all[from:to]))

	v.SetWrap(true)
	v.SetSize(20, 9)
	v.Sync()
	s = v.Shown()
	first := strings.Index(s.Text, "日")
	from, to = s.Row(len([]rune(s.Text[:first])))
	testza.AssertEqual(t, "日本 "+strings.Repeat("x", 15), string([]rune(s.Text)[from:to]), "a row of a wrapped line")
	next, _ := s.Row(to)
	testza.AssertEqual(t, to, next)

	v.Open(3, true)
	v.Sync()
	s = v.Shown()
	testza.AssertContains(t, s.Text, `"slow"}`+"\n")
	all = []rune(s.Text)
	for at := 0; at < len(all); {
		from, to := s.Row(at)
		testza.AssertEqual(t, at, from)
		testza.AssertTrue(t, to > at)
		at = to
	}
}
