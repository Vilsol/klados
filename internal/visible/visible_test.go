package visible

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestName(t *testing.T) {
	for in, want := range map[string]string{
		"prod": "prod", "web 2": "web 2", "produkcija-š": "produkcija-š", "本番": "本番", "🚀 prod": "🚀 prod",
		"pro\u200bd": `pro\u200bd`, "prod\u202egnigats": `prod\u202egnigats`, "\u2066x\u2069": `\u2066x\u2069`,
		"a\nb\tc\x1b[2J": `a\u000ab\u0009c\u001b[2J`, "a\u2028b\u00a0c": `a\u2028b\u00a0c`,
		"\ufeffprod\u00ad": `\ufeffprod\u00ad`, "x\u3164\U000e0041": `x\u3164\ue0041`,
	} {
		testza.AssertEqual(t, want, Name(in))
	}
}

func TestLine(t *testing.T) {
	for in, want := range map[string]string{
		"a  b": "a  b", "a\r\n\n b\tc": "a b c", "a\u2028b\u2029": "a b", "x\x1b[31m\u202ey": "x[31my", "\n": "",
	} {
		testza.AssertEqual(t, want, Line(in))
	}
}
