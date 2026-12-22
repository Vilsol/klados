package vtparse

import (
	"fmt"
	"strings"
	"testing"
)

// rec records what the parser dispatches as text.
type rec struct{ out []string }

func (r *rec) PrintASCII(b []byte) { r.out = append(r.out, "P:"+string(b)) }
func (r *rec) Print(c rune)        { r.out = append(r.out, fmt.Sprintf("R:%c", c)) }
func (r *rec) Execute(b byte)      { r.out = append(r.out, fmt.Sprintf("X:%02x", b)) }
func (r *rec) CSI(p *Params, inter []byte, final byte) {
	var ps []string
	for i := 0; i < p.Len(); i++ {
		s := fmt.Sprint(p.Raw(i))
		if p.Sub(i) {
			s = ":" + s
		}
		ps = append(ps, s)
	}
	m := ""
	if p.Marker != 0 {
		m = string(p.Marker)
	}
	r.out = append(r.out, fmt.Sprintf("CSI:%s%s%s%c", m, strings.Join(ps, ","), inter, final))
}
func (r *rec) ESC(inter []byte, final byte) {
	r.out = append(r.out, fmt.Sprintf("ESC:%s%c", inter, final))
}
func (r *rec) OSC(data []byte) { r.out = append(r.out, "OSC:"+string(data)) }
func (r *rec) DCS(p *Params, inter []byte, final byte, data []byte) {
	r.out = append(r.out, fmt.Sprintf("DCS:%s%c:%s", inter, final, data))
}

func parse(chunks ...string) []string {
	r := &rec{}
	p := &Parser{H: r}
	for _, c := range chunks {
		p.Feed([]byte(c))
	}
	return r.out
}

func TestParser(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"abc"}, "P:abc"},
		{[]string{"a\r\nb"}, "P:a X:0d X:0a P:b"},
		{[]string{"\x1b[31;1m"}, "CSI:31,1m"},
		{[]string{"\x1b[m"}, "CSI:m"},
		{[]string{"\x1b[;5H"}, "CSI:-1,5H"},
		{[]string{"\x1b[?1049h"}, "CSI:?1049h"},
		{[]string{"\x1b[38:2::10:20:30m"}, "CSI:38,:2,:-1,:10,:20,:30m"},
		{[]string{"\x1b[4:3m"}, "CSI:4,:3m"},
		{[]string{"\x1b[2 q"}, "CSI:2 q"},
		{[]string{"\x1b[!p"}, "CSI:!p"},
		{[]string{"\x1b(0"}, "ESC:(0"},
		{[]string{"\x1b#8"}, "ESC:#8"},
		{[]string{"\x1b]0;title\x07"}, "OSC:0;title"},
		{[]string{"\x1b]8;;http://x\x1b\\"}, "OSC:8;;http://x"},
		{[]string{"\x1bP$qm\x1b\\"}, "DCS:$q:m"},
		{[]string{"\x1b_kitty\x1b\\x"}, "P:x"},
		// Split everywhere.
		{[]string{"\x1b", "[", "3", "1", "m", "\xe2", "\x82", "\xac"}, "CSI:31m R:€"},
		{[]string{"\x1b]0;ti", "tle\x1b", "\\"}, "OSC:0;title"},
		// C0 inside CSI executes; CAN aborts; ESC restarts.
		{[]string{"\x1b[2\r;3H"}, "X:0d CSI:2,3H"},
		{[]string{"\x1b[2\x18A"}, "P:A"},
		{[]string{"\x1b[2\x1b[3m"}, "CSI:3m"},
		// Invalid UTF-8 becomes U+FFFD and the next byte is kept.
		{[]string{"\xffa"}, "R:\ufffd P:a"},
		{[]string{"\xe2\x82a"}, "R:\ufffd P:a"},
		// Too many parameters are dropped, not overflowed.
		{[]string{"\x1b[" + strings.Repeat("1;", 40) + "1m"}, "CSI:" + strings.TrimSuffix(strings.Repeat("1,", MaxParams), ",") + "m"},
		// Large values saturate.
		{[]string{"\x1b[99999999A"}, "CSI:65535A"},
		// A private marker after a parameter makes the sequence ignored.
		{[]string{"\x1b[1?hX"}, "P:X"},
	}
	for _, c := range cases {
		got := strings.Join(parse(c.in...), " ")
		if got != c.want {
			t.Errorf("%q: got %q want %q", c.in, got, c.want)
		}
	}
}

func TestOSCBounded(t *testing.T) {
	out := parse("\x1b]52;c;" + strings.Repeat("A", MaxOSC+100) + "\x07X")
	if len(out) != 2 || len(out[0]) != len("OSC:")+MaxOSC || out[1] != "P:X" {
		t.Fatalf("osc not bounded: %d parts, first %d bytes", len(out), len(out[0]))
	}
}

// FuzzParser: any input, split anywhere, gives the same dispatches as in
// one piece, never panics, and leaves the parser able to parse text.
func FuzzParser(f *testing.F) {
	for _, s := range []string{"abc", "\x1b[31;1mx", "\x1b]0;t\x07", "\x1bP$qm\x1b\\", "\xe2\x82\xac", "\x1b[38:2::1:2:3m", "\x1b[?1049h\x1b[2J"} {
		f.Add([]byte(s), uint8(3))
	}
	f.Fuzz(func(t *testing.T, b []byte, split uint8) {
		whole := strings.Join(parse(string(b)), "\x00")
		var chunks []string
		step := int(split%16) + 1
		for i := 0; i < len(b); i += step {
			chunks = append(chunks, string(b[i:min(i+step, len(b))]))
		}
		parts := strings.Join(parse(chunks...), "\x00")
		if mergeText(whole) != mergeText(parts) {
			t.Fatalf("split changes result:\n%q\n%q", whole, parts)
		}
		// After a CAN and an ST the parser is back in the ground state.
		r := &rec{}
		p := &Parser{H: r}
		p.Feed(b)
		p.Feed([]byte("\x18\x1b\\ok"))
		if len(r.out) == 0 || r.out[len(r.out)-1] != "P:ok" {
			t.Fatalf("parser stuck after %q: %v", b, r.out[max(0, len(r.out)-3):])
		}
	})
}

// mergeText joins adjacent ASCII print runs, which split differently.
func mergeText(s string) string {
	parts := strings.Split(s, "\x00")
	var out []string
	for _, p := range parts {
		if strings.HasPrefix(p, "P:") && len(out) > 0 && strings.HasPrefix(out[len(out)-1], "P:") {
			out[len(out)-1] += p[2:]
			continue
		}
		out = append(out, p)
	}
	return strings.Join(out, "\x00")
}

func BenchmarkParserASCII(b *testing.B) {
	line := []byte(strings.Repeat("the quick brown fox jumps over the lazy dog ", 2) + "\r\n")
	data := []byte(strings.Repeat(string(line), 1<<14))
	p := &Parser{H: nopHandler{}}
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		p.Feed(data)
	}
}

func BenchmarkParserSGR(b *testing.B) {
	line := []byte("\x1b[32mINFO\x1b[0m \x1b[38;2;10;20;30mrequest\x1b[0m id=\x1b[1m42\x1b[0m path=/api/v1 \x1b[38;5;208mtook\x1b[0m=12ms\r\n")
	data := []byte(strings.Repeat(string(line), 1<<14))
	p := &Parser{H: nopHandler{}}
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		p.Feed(data)
	}
}

type nopHandler struct{}

func (nopHandler) PrintASCII([]byte)                 {}
func (nopHandler) Print(rune)                        {}
func (nopHandler) Execute(byte)                      {}
func (nopHandler) CSI(*Params, []byte, byte)         {}
func (nopHandler) ESC([]byte, byte)                  {}
func (nopHandler) OSC([]byte)                        {}
func (nopHandler) DCS(*Params, []byte, byte, []byte) {}
