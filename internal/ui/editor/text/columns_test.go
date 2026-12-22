package text

import (
	"strings"
	"testing"
)

func TestGraphemes(t *testing.T) {
	cases := []struct {
		s     string
		stops []int // every cluster boundary after 0
	}{
		{"abc", []int{1, 2, 3}},
		{"é", []int{2}},        // precomposed, 2 bytes
		{"éx", []int{3, 4}},   // e + combining acute is one cluster
		{"👋🏽!", []int{8, 9}},   // emoji with skin tone modifier
		{"👨‍👩‍👧", []int{18}},   // ZWJ family is one cluster
		{"🇱🇻🇩🇪", []int{8, 16}}, // two flags
		{"日本", []int{3, 6}},
		{"a\tb", []int{1, 2, 3}},
	}
	for _, c := range cases {
		i := 0
		for _, want := range c.stops {
			n := NextGrapheme(c.s, i)
			if n != want {
				t.Fatalf("%q: NextGrapheme(%d) = %d, want %d", c.s, i, n, want)
			}
			if p := PrevGrapheme(c.s, n); p != i {
				t.Fatalf("%q: PrevGrapheme(%d) = %d, want %d", c.s, n, p, i)
			}
			i = n
		}
		if GraphemeCol(c.s, len(c.s)) != len(c.stops) {
			t.Fatalf("%q: GraphemeCol = %d", c.s, GraphemeCol(c.s, len(c.s)))
		}
	}
	if GraphemeStart("éx", 2) != 0 || GraphemeStart("éx", 3) != 3 {
		t.Fatal("GraphemeStart snaps into a cluster")
	}
}

func TestDisplayColumns(t *testing.T) {
	cases := []struct {
		s    string
		i    int
		want int
	}{
		{"abc", 2, 2},
		{"\tx", 1, 4},
		{"ab\tx", 3, 4},
		{"ab\tx", 4, 5},
		{"日本x", 6, 4}, // wide characters take two cells
		{"👋🏽x", 8, 2}, // emoji: two cells
		{"éx", 3, 1}, // combining mark adds no cell
		{"é", 2, 1},
	}
	for _, c := range cases {
		if got := DisplayCol(c.s, c.i, 4); got != c.want {
			t.Fatalf("DisplayCol(%q, %d) = %d, want %d", c.s, c.i, got, c.want)
		}
	}
	if OffsetOfCol("日本x", 3, 4) != 3 && OffsetOfCol("日本x", 3, 4) != 6 {
		t.Fatal("OffsetOfCol inside a wide char snaps to a boundary")
	}
	if OffsetOfCol("日本x", 4, 4) != 6 || OffsetOfCol("ab\tx", 4, 4) != 3 || OffsetOfCol("ab\tx", 99, 4) != 4 {
		t.Fatal("OffsetOfCol")
	}
	if ExpandTabs("a\tb", 4) != "a   b" || ExpandTabs("日\tb", 4) != "日  b" {
		t.Fatalf("ExpandTabs: %q", ExpandTabs("日\tb", 4))
	}
	if RuneCol("日本x", 6) != 2 || ByteOfRune("日本x", 2) != 6 || ByteOfRune("ab", 9) != 2 {
		t.Fatal("rune columns")
	}
}

func TestWords(t *testing.T) {
	s := "  name: web-1 # ünïcödé"
	if WordEnd(s, 0) != 6 || WordEnd(s, 6) != 7 || WordEnd(s, 7) != 11 {
		t.Fatalf("WordEnd: %d %d %d", WordEnd(s, 0), WordEnd(s, 6), WordEnd(s, 7))
	}
	if WordStart(s, 6) != 2 || WordStart(s, len(s)) != len("  name: web-1 # ") {
		t.Fatalf("WordStart: %d", WordStart(s, len(s)))
	}
	if a, b := WordAt(s, 3); a != 2 || b != 6 {
		t.Fatalf("WordAt = %d,%d", a, b)
	}
	if a, b := WordAt(s, len(s)); s[a:b] != "ünïcödé" {
		t.Fatalf("WordAt end = %q", s[a:b])
	}
	if Indent("    - x") != 4 || Indent("\t a") != 2 {
		t.Fatal("Indent")
	}
}

func TestRowEnd(t *testing.T) {
	rows := func(s string, cols int) string {
		var out []string
		for i := 0; i < len(s); {
			n := RowEnd(s, i, cols, 4)
			if n <= i {
				t.Fatalf("%q at %d: no progress", s, i)
			}
			out = append(out, s[i:n])
			i = n
		}
		return strings.Join(out, "|")
	}
	for _, c := range []struct {
		s    string
		cols int
		want string
	}{
		{"short", 10, "short"},
		{"", 10, ""},
		{"exactlyten", 10, "exactlyten"},
		{"one two three four", 10, "one two |three four"},
		{"key: aaaaaaaaaaaaaaaaaaaa", 10, "key: aaaaa|aaaaaaaaaa|aaaaa"}, // the word fits no row
		{"    indented words here", 12, "    |indented |words here"},
		{"aaaaa bbbb cccc", 10, "aaaaa |bbbb cccc"},
		{"日本語日本語", 4, "日本|語日|本語"},
		{"日本語", 1, "日|本|語"}, // too wide for any row, yet it goes on
		{"\t\tx", 6, "\t|\tx"},
		{"ab e\u0301e\u0301e\u0301 cd", 4, "ab |e\u0301e\u0301e\u0301 |cd"},
	} {
		if got := rows(c.s, c.cols); got != c.want {
			t.Errorf("%q in %d: %q, want %q", c.s, c.cols, got, c.want)
		}
	}
}

// The quick way for ASCII breaks where the other does: an A that is wide in
// bytes, but as wide on screen, makes the difference.
func TestRowEnd_ASCIIIsNoException(t *testing.T) {
	src := "some words, thenaverylongwordthatfitsnorow and  two  spaces, a b c d e f g h"
	wide := strings.ReplaceAll(src, "a", "å")
	for cols := 1; cols < 40; cols++ {
		for i, j := 0, 0; i < len(src); {
			i, j = RowEnd(src, i, cols, 4), RowEnd(wide, j, cols, 4)
			if got := len(strings.ReplaceAll(wide[:j], "å", "a")); got != i {
				t.Fatalf("%d columns: %q against %q", cols, src[:i], wide[:j])
			}
		}
	}
}
