package ui

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// The model has the beginning of a long text, its size and lines; the whole is
// beside it.
func TestLongTexts(t *testing.T) {
	long := strings.Repeat("a line of text\n", 60_000)
	r := evalBody(t, "blocks:\n  - code: spec.long\n    title: \"${metadata.name}.log\"\n    language: auto\n    maxLines: 5\n  - code: spec.short\n", map[string]any{"long": long, "short": "x"})
	b := r.Model.Blocks[0]
	testza.AssertEqual(t, long[:5*15], b.Text)
	testza.AssertEqual(t, []any{len(long), 60_000, true, "log"}, []any{b.Size, b.Lines, b.Truncated, b.Language})
	testza.AssertEqual(t, map[string]string{"0": long}, r.Texts)
	testza.AssertEqual(t, []any{"x", 0, false}, []any{r.Model.Blocks[1].Text, r.Model.Blocks[1].Size, r.Model.Blocks[1].Truncated})
	testza.AssertLessOrEqual(t, len(r.JSON), 1000)

	other := evalBody(t, "blocks:\n  - code: spec.long\n    maxLines: 5\n", map[string]any{"long": long[:len(long)-2] + "T\n"}).Model.Blocks[0]
	testza.AssertEqual(t, []any{b.Text, b.Size}, []any{other.Text, other.Size})
	testza.AssertNotEqual(t, b.Sum, other.Sum)

	// One line is cut where a character ends.
	b = evalBody(t, "blocks:\n  - code: spec.long\n", map[string]any{"long": strings.Repeat("ü", MaxInline)}).Model.Blocks[0]
	testza.AssertEqual(t, strings.Repeat("ü", MaxInline/2), b.Text)
	testza.AssertEqual(t, 1, b.Lines)
}

// Many texts, each short enough, are not in the model either once they take too
// much of it, and not all of them are kept.
func TestManyTexts(t *testing.T) {
	body := "blocks:\n  - repeat: lists.range(200)\n    max: 200\n    blocks: [{code: \"spec.text + string(item)\"}]\n"
	r := evalBody(t, body, map[string]any{"text": strings.Repeat("a", 10_000)})
	items := r.Model.Blocks[0].Items.([]RepeatItem)
	testza.AssertLen(t, items, 200)
	in, out := 0, 0
	for _, it := range items {
		if b := it.Blocks[0]; b.Size == 0 {
			in += len(b.Text)
		} else {
			out++
			testza.AssertEqual(t, "", b.Text)
			testza.AssertTrue(t, strings.HasPrefix(r.Texts[b.K], "aaa"))
		}
	}
	testza.AssertTrue(t, in > maxInlineAll/2 && in <= maxInlineAll, in)
	testza.AssertEqual(t, 200, out+in/10_000)
	testza.AssertLen(t, r.Model.Notices, 0)

	r = evalBody(t, strings.Replace(body, " + string(item)", "", 1), map[string]any{"text": strings.Repeat("a", 100_000)})
	kept := 0
	for _, text := range r.Texts {
		kept += len(text)
	}
	testza.AssertTrue(t, kept <= MaxTexts, kept)
	testza.AssertEqual(t, []string{"Texts of more than 4096 KiB in all are not shown whole."}, r.Model.Notices)
}

func TestLanguageOf(t *testing.T) {
	for _, c := range [][3]string{
		{"config.yaml", "{}", "yaml"}, {"A.JSON", "", "json"}, {"run.sh", "a: b", "shell"}, {"x.toml", "", "toml"},
		{"app.properties", "a=b", "ini"}, {"notes.txt", "a: b", "text"},
		{"config", " \n{\"a\": 1}", "json"}, {"config", "[1, 2]", "json"}, {"config", "[\"a\"]", "json"},
		{"config", "[server]\nport = 1", "toml"}, {"config", "a = 1\n[server]\n", "toml"},
		{"config", "#!/bin/sh\necho", "shell"}, {"config", "set -e\necho", "shell"},
		{"nginx.conf", "a_b: 1", "yaml"}, {"config", "just text", ""}, {"config", "", ""},
	} {
		testza.AssertEqual(t, c[2], languageOf(c[0], c[1]), c)
	}
}
