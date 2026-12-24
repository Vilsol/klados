package ui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"

	"github.com/Vilsol/klados/internal/testenv"
)

func richOf(t testing.TB, src string) (*RichText, []string) {
	t.Helper()
	ev := newEv(context.Background(), &Template{}, &Bindings{Host: Host{Plugin: "p"}})
	doc := ev.markdownDoc(src)
	return doc, ev.notices
}

func TestMarkdown(t *testing.T) {
	const words = `{"kind":"paragraph","inlines":[%]}`
	in := func(inlines string) string { return strings.Replace(words, "%", inlines, 1) }
	for src, want := range map[string]string{
		"":                                     ``,
		"a\nb":                                 in(`{"kind":"text","text":"a b"}`),
		"a  \nb":                               in(`{"kind":"text","text":"a"},{"kind":"break"},{"kind":"text","text":"b"}`),
		`\*a\* &lt;b&gt; &amp;lt; my_pod_name`: in(`{"kind":"text","text":"*a* <b> &lt; my_pod_name"}`),
		"a *b **c*** `d *e*`":                  in(`{"kind":"text","text":"a "},{"kind":"text","text":"b ","em":true},{"kind":"text","text":"c","em":true,"strong":true},{"kind":"text","text":" "},{"kind":"code","text":"d *e*"}`),
		"# One\n\n### *Three*":                 `{"kind":"heading","level":4,"inlines":[{"kind":"text","text":"One"}]},{"kind":"heading","level":6,"inlines":[{"kind":"text","text":"Three","em":true}]}`,
		"- a\n- b\n  1. c":                     `{"kind":"list","items":[[` + in(`{"kind":"text","text":"a"}`) + `],[` + in(`{"kind":"text","text":"b"}`) + `,{"kind":"list","ordered":true,"items":[[` + in(`{"kind":"text","text":"c"}`) + `]]}]]}`,
		"3. a":                                 `{"kind":"list","ordered":true,"start":3,"items":[[` + in(`{"kind":"text","text":"a"}`) + `]]}`,
		"```yaml\na: 1\n```":                   `{"kind":"code","text":"a: 1\n","language":"yaml"}`,
		"    x\n":                              `{"kind":"code","text":"x\n"}`,
		"> a\n\n---":                           `{"kind":"quote","blocks":[` + in(`{"kind":"text","text":"a"}`) + `]},{"kind":"rule"}`,
		"| A | B |\n|---|:-:|\n| 1 |":          `{"kind":"table","header":[[{"kind":"text","text":"A"}],[{"kind":"text","text":"B"}]],"rows":[[[{"kind":"text","text":"1"}],[]]]}`,

		// HTML is what is written.
		"<script>alert(1)</script>": in(`{"kind":"text","text":"<script>alert(1)</script>"}`),
		"a <b onclick=x>b</b>":      in(`{"kind":"text","text":"a <b onclick=x>b</b>"}`),

		"[a](https://b.c/d)":               in(`{"kind":"link","href":"https://b.c/d","safe":true,"inlines":[{"kind":"text","text":"a"}]}`),
		"[a](javascript:alert%281%29)":     in(`{"kind":"link","href":"javascript:alert%281%29","safe":false,"inlines":[{"kind":"text","text":"a"}]}`),
		"[a](&#106;avascript:x)":           in(`{"kind":"link","href":"javascript:x","safe":false,"inlines":[{"kind":"text","text":"a"}]}`),
		"[a](/c/other)":                    in(`{"kind":"link","href":"/c/other","safe":false,"inlines":[{"kind":"text","text":"a"}]}`),
		"<http://b.c> <me@b.c>":            in(`{"kind":"link","href":"http://b.c","safe":true,"inlines":[{"kind":"text","text":"http://b.c"}]},{"kind":"text","text":" me@b.c"}`),
		"[a][r]\n\n[r]: https://b.c 'why'": in(`{"kind":"link","href":"https://b.c","safe":true,"inlines":[{"kind":"text","text":"a"}]}`),

		"![The *logo*](assets/img/logo.png)": in(`{"kind":"image","text":"The logo","src":"/plugins/p/assets/img/logo.png"}`),
		"![x](assets/../../q)":               in(`{"kind":"link","href":"assets/../../q","safe":false,"inlines":[{"kind":"text","text":"x"}]}`),
		"![x](https://track.er/i.png)":       in(`{"kind":"link","href":"https://track.er/i.png","safe":false,"inlines":[{"kind":"text","text":"x"}]}`),
	} {
		doc, notices := richOf(t, src)
		b, err := json.Marshal(doc)
		testza.AssertNoError(t, err)
		var got, exp any
		testza.AssertNoError(t, json.Unmarshal(b, &got))
		testza.AssertNoError(t, json.Unmarshal([]byte(`{"blocks":[`+want+`]}`), &exp), src)
		testza.AssertEqual(t, exp, got, src)
		testza.AssertEqual(t, 0, len(notices), src)
	}
}

func repeated(s string, n int) string { return strings.Repeat(s, n/len(s)) }

// Texts that goldmark would take seconds for are not given to it.
func TestMarkdownMadeToBeSlow(t *testing.T) {
	const size = 32 << 10
	for name, src := range map[string]string{
		"quotes": repeated(">", size), "numbers": repeated("1. ", size), "links": repeated("[a](", size), "stars": repeated("*a_ ", size),
		"table": repeated("a|", 4000) + "\n" + repeated("-|", 4000) + "\n" + repeated("|\n", size), "rows": "a|b|c\n-|-|-\n" + repeated("a|b|c\n", 600<<10),
	} {
		testza.AssertTrue(t, hardMarkdown(src), name)
		doc, notices := richOf(t, src)
		testza.AssertEqual(t, "paragraph", doc.Blocks[0].Kind, name)
		testza.AssertEqual(t, "A text is too intricate to lay out, and shown as it is written.", notices[0], name)
	}
	for name, src := range map[string]string{
		"prose": repeated("Some *words* with `code` and a [link](https://example.com/a_b_c) in them.\n", 600) + "\n", "many": repeated("Some *words* and a [link](https://example.com).\n\n", size),
		"list": repeated("- one of **many**\n", size/4), "table": "a|b|c|d\n-|-|-|-\n" + repeated("a|b|c|d\n", 4000),
	} {
		testza.AssertFalse(t, hardMarkdown(src), name)
	}
}

// goldmark looks for the end of each of these runs of backticks to the end of the
// text: two minutes, which nothing can stop.
func TestMarkdownOfUnclosedCode(t *testing.T) {
	var doc ast.Node
	took := testenv.CPU(t, func() { doc = markdown.Parse(text.NewReader([]byte(repeated("\\```\n", 256<<10)))) })
	testza.AssertTrue(t, took < 10*time.Second, took)
	testza.AssertEqual(t, 1, doc.ChildCount())

	blocks, _ := richOf(t, "`a ``b` c``\n\n`d")
	testza.AssertEqual(t, []RichInline{{Kind: "code", Text: "a ``b"}, {Kind: "text", Text: " c``"}}, blocks.Blocks[0].Inlines)
	testza.AssertEqual(t, []RichInline{{Kind: "text", Text: "`d"}}, blocks.Blocks[1].Inlines)
}

func TestMarkdownIsBounded(t *testing.T) {
	var deepest func(blocks []RichBlock) int
	deepest = func(blocks []RichBlock) int {
		most := 0
		for _, b := range blocks {
			most = max(most, 1+deepest(b.Blocks))
			for _, item := range b.Items {
				most = max(most, 1+deepest(item))
			}
		}
		return most
	}
	var nested strings.Builder
	for i := range 100 {
		nested.WriteString(strings.Repeat("  ", i) + "- a\n")
	}
	doc, _ := richOf(t, nested.String())
	testza.AssertTrue(t, deepest(doc.Blocks) <= maxRichDepth+2)

	doc, notices := richOf(t, repeated("a\n\n", 3*(MaxModelNodes+10)))
	testza.AssertTrue(t, len(doc.Blocks) <= MaxModelNodes)
	testza.AssertEqual(t, 1, len(notices))
}

func FuzzMarkdown(f *testing.F) {
	for _, s := range []string{
		"# a\n\n* b\n  > c\n\n`d` [e](http://f.g) ![h](assets/i.png)", "|a|b|\n|-|-|\n|c|", "<b>&amp;\\*", "[a]: <b\n[a]", "1. a\n   ```x\n b", "***a** b*", "\x00\xff\r\n\t-", "<!-- a\n\n-->b",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 32<<10 {
			return
		}
		began := time.Now()
		doc, _ := richOf(t, src)
		if took := time.Since(began); took > 2*time.Second {
			t.Errorf("%d bytes took %s", len(src), took)
		}
		text := 0
		var inlines func([]RichInline)
		inlines = func(list []RichInline) {
			for _, i := range list {
				text += len(i.Text)
				if i.Kind == "link" {
					safe, _ := linkSafe(i.Href)
					testza.AssertEqual(t, safe && strings.HasPrefix(strings.ToLower(i.Href), "http"), *i.Safe)
				}
				testza.AssertEqual(t, i.Kind == "image", strings.HasPrefix(i.Src, "/plugins/p/assets/") && !strings.Contains(i.Src, ".."))
				inlines(i.Inlines)
			}
		}
		var walk func([]RichBlock)
		walk = func(blocks []RichBlock) {
			for _, b := range blocks {
				text += len(b.Text)
				inlines(b.Inlines)
				walk(b.Blocks)
				for _, item := range b.Items {
					walk(item)
				}
				for _, row := range append(b.Rows, b.Header) {
					for _, cell := range row {
						inlines(cell)
					}
				}
				testza.AssertEqual(t, b.Kind == "heading", b.Level >= 4 && b.Level <= 6)
			}
		}
		walk(doc.Blocks)
		testza.AssertTrue(t, text <= 3*len(src)+100, "no text comes from nowhere")
		_, err := json.Marshal(doc)
		testza.AssertNoError(t, err)
	})
}
