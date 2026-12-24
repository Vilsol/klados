package celenv

import (
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/google/cel-go/common/types"

	"github.com/Vilsol/klados/internal/testenv"
)

func TestMessages(t *testing.T) {
	vars := map[string]any{
		"n": int64(3), "x": map[string]any{"name": "web", "key": "title", "at": "2026-01-02T03:04:05Z"},
		StringsVariable: map[string]string{"title": "Virsraksts", "free": "Brīvi: {n} no {total}, {n}", "first": "{0} un {1}", "one": "Pods {0} {1}", "braces": "{a b} {} {0", "loop": "{0}"},
	}
	runCases(t, vars, []helperCase{
		{"t('title')", "Virsraksts", ""},
		{"t('no.such')", "no.such", ""},
		{"t(x.key, null)", "Virsraksts", ""},
		{"t('free', {'n': n, 'total': 8.5})", "Brīvi: 3 no 8.5, 3", ""},
		{"t('free', {'n': [1]})", "Brīvi: {n} no {total}, {n}", ""},
		{"t('first', ['a', true, 'c'])", "a un true", ""},
		{"t('one', x.name)", "Pods web {1}", ""},
		{"t('one', x.?name)", "Pods web {1}", ""},
		{"t('one', x.?none)", "Pods {0} {1}", ""},
		{"t('braces', 'x')", "{a b} {} {0", ""},
		{"t('loop', '{0}')", "{0}", ""},
		{"t('{0}', 'x')", "x", ""},
		{"t('title') + '!'", "Virsraksts!", ""},
		// The time of that name is as it was.
		{"string(t(x.at))", "2026-01-02T03:04:05Z", ""},
		{"string(t('2026-01-02T03:04:05.5Z'))", "2026-01-02T03:04:05.5Z", ""},
		{"t(x.key)", nil, "cannot read \"title\" as a timestamp"},
	})
}

func TestMessageKeys(t *testing.T) {
	p, err := Default().Parse("[t('a'), t('b', x), t(x, 1), t(x.at), t('2026-01-02T03:04:05Z')]")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"a", "b"}, MessageKeys(p.Ast))
	testza.AssertEqual(t, []string{StringsVariable, "x"}, p.Free)
	testza.AssertEqual(t, []string{"n", "0"}, Places("{n} {0} {} {a b} {"))
}

// A message that repeats a long argument is refused before it is made.
func TestMessage_Bounded(t *testing.T) {
	vars := map[string]any{"s": strings.Repeat("x", 100_000), StringsVariable: map[string]string{"many": strings.Repeat("{0}", 1000)}}
	_, err := eval(t, Default(), "t('many', s)", vars)
	testza.AssertNotNil(t, err)
}

// A text of open braces, which may come from anywhere, is gone through once.
func TestMessage_OpenBraces(t *testing.T) {
	text := strings.Repeat("{", 1<<20) + "}{0}"
	took := testenv.CPU(t, func() {
		testza.AssertEqual(t, []string{"0"}, Places(text))
		testza.AssertEqual(t, types.String(text[:1<<20]+"}3"), message(types.NullValue, types.String(text), types.Int(3)))
	})
	testza.AssertTrue(t, took < time.Second, took)
}
