package ui

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

const messageTab = `schema: ui/1.1
slot: detailTab
id: t
gvr: core.v1.pods
label: $t:tab.title
blocks:
  - text: $t:hello
  - text: "${t('pods', {'n': spec.n, 'node': metadata.name})}!"
  - text: "${t('phase.' + status.phase, null)}"
  - text: "${t('none', 2)}"
  - fields: {items: [{label: "$t:hello", value: "t('hello')"}, {label: At, value: {time: "t(status.at)"}}]}
  - actions: [{label: "$t:hello", copy: "t('hello')"}]
`

func messagePlugin(t *testing.T, tab string, files map[string]string) *Set {
	t.Helper()
	all := map[string]string{"ui/t.yaml": tab}
	for name, src := range files {
		all["strings/"+name] = src
	}
	return loadPlugin(t, plugin(t, all), manifest(t, evalManifest))
}

func TestMessages(t *testing.T) {
	set := messagePlugin(t, messageTab, map[string]string{
		"en.json":    `{"tab.title": "View", "hello": "Hello", "pods": "{n} pods on {node}", "phase.Running": "It runs", "none": "none {0}"}`,
		"pt.json":    `{"tab.title": "Vista", "hello": "Olá", "pods": "{n} pods em {node}", "phase.Running": "Em execução"}`,
		"pt-BR.json": `{"hello": "Oi"}`,
	})
	testza.AssertEqual(t, "strings/pt-BR.json: 1 of the English messages is missing here, and read in English: none; translate them\nstrings/pt.json: 1 of the English messages is missing here, and read in English: none; translate them\n", strings.ReplaceAll(problemLines(set.Problems), "warning: ", ""))
	testza.AssertLen(t, set.Templates, 1)
	for locale, want := range map[string]string{
		"":        "View|Hello|3 pods on web!|It runs|none 2",
		"en-GB":   "View|Hello|3 pods on web!|It runs|none 2",
		"pt":      "Vista|Olá|3 pods em web!|Em execução|none 2",
		"pt-PT":   "Vista|Olá|3 pods em web!|Em execução|none 2",
		"pt-BR":   "Vista|Oi|3 pods em web!|Em execução|none 2",
		"lv":      "View|Hello|3 pods on web!|It runs|none 2",
		"no such": "View|Hello|3 pods on web!|It runs|none 2",
	} {
		in := podInputs(map[string]any{"n": int64(3)})
		in.Object["metadata"].(map[string]any)["name"] = "web"
		in.Object["status"] = map[string]any{"phase": "Running", "at": "2026-01-02T03:04:05Z"}
		in.Host.Locale = locale
		m := Evaluate(t.Context(), set.Templates[0], in).Model
		got := []string{m.Label}
		for _, b := range m.Blocks[:4] {
			testza.AssertEqual(t, "", b.Error, locale)
			got = append(got, b.Text)
		}
		testza.AssertEqual(t, want, strings.Join(got, "|"), locale)
		hello := got[1]
		testza.AssertEqual(t, []any{hello, hello, hello}, []any{m.Blocks[4].Items.([]FieldItem)[0].Label, m.Blocks[5].Actions[0].Label, m.Blocks[5].Actions[0].Text}, locale)
	}
	// Only a panel knows the language.
	testza.AssertTrue(t, set.Slots[0].Depends)
}

func TestMessages_Problems(t *testing.T) {
	const head = "schema: ui/1.1\nslot: detailTab\nid: t\ngvr: core.v1.pods\nblocks:\n"
	for name, c := range map[string]struct {
		tab   string
		files map[string]string
		want  []string
	}{
		"no such message": {head + "  - text: \"Now: ${t('helo')}\"\n  - text: $t:none\n", map[string]string{"en.json": `{"hello": "Hello"}`},
			[]string{"ui/t.yaml:6:22: /blocks/0/text: there is no message `helo` in strings/en.json, so users read the key; did you mean hello?", "ui/t.yaml:7:14: /blocks/1/text: there is no message `none` in strings/en.json, so users read the key; add \"none\": \"…\" to it"}},
		"no messages": {head + "  - text: $t:none\n", nil, []string{"there is no message `none` in strings/en.json"}},
		"no English":  {head + "  - text: $t:none\n", map[string]string{"lv.json": `{"none": "Nav"}`}, []string{"strings: there is no strings/en.json, so whoever has another language than those here reads the keys"}},
		"not a language, twice, no text": {head + "  - text: $t:a\n", map[string]string{"en.json": "{\n\"a\": \"A {x}\",\n\"b c\": \"B\",\n\"d\": {\"e\": \"E\"}}", "readme.md": "x", "EN.json": `{"a": "A"}`, "lv.json": `{"a": "A {y}", "z": "Z"}`},
			[]string{"strings/en.json: is ignored: it is of the same language as strings/EN.json", "strings/readme.md: is ignored: it is not named by a language",
				"strings/lv.json: 1 of the messages is not in strings/en.json: z", "strings/lv.json: /a: a has {y}, which it has not in English"}},
		"wrong files": {head + "  - text: $t:a\n", map[string]string{"en.json": "{\n\"a\": \"A\",\n\"b c\": \"B\",\n\"d\": {\"e\": \"E\"}}", "lv.json": "[]", "de.json": "{"},
			[]string{"strings/en.json:3:1: /b c: `b c` is no key of a message", "strings/en.json:4:1: /d: d is not a text", "strings/lv.json:1:1: the messages of a language are one map", "strings/de.json:1:"}},
		"a key that is none":  {head + "  - text: \"$t:a b\"\n", nil, []string{"/blocks/0/text: `a b` is no key of a message"}},
		"an older vocabulary": {strings.Replace(head, "1.1", "1.0", 1) + "  - text: $t:a\n", map[string]string{"en.json": `{"a": "A"}`}, []string{"ui/t.yaml needs klados vocabulary 1.1 (t()), but says ui/1.0"}},
		"cells of a list": {"schema: ui/1.1\nslot: listColumn\nid: t\ngvr: core.v1.pods\nlabel: $t:a\nvalue: {badge: \"t('a')\"}\n", map[string]string{"en.json": `{"a": "A"}`},
			[]string{"/label: the label of a listColumn is plain text", "/value/badge: a listColumn value has no t(): it is computed once for all windows"}},
		"cells of a view": {head + "  - table: {view: {gvr: core.v1.pods}, columns: [{label: $t:a, value: \"t('a')\"}]}\n", map[string]string{"en.json": `{"a": "A"}`}, []string{"/blocks/0/table/columns/0/value: a view table column has no t()"}},
	} {
		got := strings.ReplaceAll(problemLines(messagePlugin(t, c.tab, c.files).Problems), "warning: ", "")
		for _, want := range c.want {
			testza.AssertContains(t, got, want, name)
		}
		testza.AssertEqual(t, len(c.want), strings.Count(got, "\n"), name+"\n"+got)
	}
}
