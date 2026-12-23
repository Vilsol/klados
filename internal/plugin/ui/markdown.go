package ui

import (
	"bufio"
	"bytes"
	"html"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	mdhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Markdown (docs/PLUGIN_UI.md 4.4.2): CommonMark and the tables of GitHub, read into
// the rich text that both renderers draw. HTML is text here.

var markdown = goldmark.New(goldmark.WithExtensions(extension.Table), goldmark.WithParserOptions(parser.WithInlineParsers(util.Prioritized(codeSpans{parser.NewCodeSpanParser()}, 50)))).Parser()

// codeSpans is goldmark's parser of `code`. That one looks through the rest of the
// block for each run of backticks that nothing closes: minutes for 256 KiB. This one
// does it once for each length of a run.
type codeSpans struct{ parser.InlineParser }

// openSpans are the lengths that nothing closes in the rest of the block.
type openSpans struct {
	block   ast.Node
	lengths map[int]bool
}

var openSpansKey = parser.NewContextKey()

func (p codeSpans) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	open, _ := pc.Get(openSpansKey).(*openSpans)
	if open == nil || open.block != parent {
		open = &openSpans{parent, map[int]bool{}}
		pc.Set(openSpansKey, open)
	}
	line, segment := block.PeekLine()
	n := len(line) - len(bytes.TrimLeft(line, "`"))
	if open.lengths[n] {
		block.Advance(n)
		return ast.NewTextSegment(segment.WithStop(segment.Start + n))
	}
	node := p.InlineParser.Parse(parent, block, pc)
	open.lengths[n] = node.Kind() == ast.KindText
	return node
}

const (
	// markdownWork is the work of reading Markdown, for each byte.
	markdownWork = 100
	// maxRichDepth is how deep lists and quotes go, and emphasis in emphasis.
	maxRichDepth = 12
	// maxMarkdownWork bounds what goldmark does again and again for the same
	// characters: it takes seconds for 32 KiB that are made for it, and cannot be
	// stopped.
	maxMarkdownWork = 2_000_000
)

// markdownDoc reads src. What it would take too long to read stays as it is
// written.
func (ev *ev) markdownDoc(src string) *RichText {
	if !ev.spendOn(src, markdownWork) || hardMarkdown(src) {
		ev.notice("A text is too intricate to lay out, and shown as it is written.")
		return ev.plainDoc(src)
	}
	r := &richReader{ev: ev, src: []byte(src)}
	return &RichText{Blocks: r.blocks(markdown.Parse(text.NewReader(r.src)), 0)}
}

// hardMarkdown tells whether goldmark would take long. It compares each bracket and
// each star of a paragraph with those before it, each marker of a line with all lines
// of the block that it opens, and gives a table a cell for each column in each row.
func hardMarkdown(src string) bool {
	work, marks, rows, columns := 0, 0, 0, 0
	paragraph := func() {
		work += marks*marks/4 + rows*columns*50
		marks, rows, columns = 0, 0, 0
	}
	for line := range strings.Lines(src) {
		body := strings.TrimSpace(line)
		if body == "" {
			paragraph()
			continue
		}
		markers := 0
		for i := 0; i < len(body); i++ {
			switch c := body[i]; {
			case c == '>', c == '-', c == '+', c == '*', c == '.', c == ')':
				markers++
				continue
			case c == ' ' || c == '\t' || c >= '0' && c <= '9':
				continue
			}
			break
		}
		work += markers * markers * 20
		if strings.Contains(body, "|") && strings.Contains(body, "-") && strings.Trim(body, "|:- \t") == "" {
			columns = max(columns, strings.Count(body, "|")+1)
		}
		rows++
		marks += strings.Count(body, "*") + strings.Count(body, "_") + strings.Count(body, "[") + strings.Count(body, "<")
		if work > maxMarkdownWork {
			return true
		}
	}
	paragraph()
	return work > maxMarkdownWork
}

type richReader struct {
	ev  *ev
	src []byte
}

func (r *richReader) blocks(parent ast.Node, depth int) []RichBlock {
	out := []RichBlock{}
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		if _, ok := n.(*ast.LinkReferenceDefinition); ok {
			continue
		}
		if !r.ev.node() {
			break
		}
		if depth > maxRichDepth {
			return append(out, RichBlock{Kind: "paragraph", Inlines: []RichInline{{Kind: "text", Text: "…"}}})
		}
		switch b := n.(type) {
		case *ast.Heading:
			out = append(out, RichBlock{Kind: "heading", Level: min(b.Level+3, 6), Inlines: r.inlines(b)})
		case *ast.List:
			list := RichBlock{Kind: "list", Items: [][]RichBlock{}, Ordered: b.IsOrdered()}
			if list.Ordered && b.Start != 1 {
				list.Start = &b.Start
			}
			for item := b.FirstChild(); item != nil && !r.ev.cut; item = item.NextSibling() {
				list.Items = append(list.Items, r.blocks(item, depth+1))
			}
			out = append(out, list)
		case *ast.Blockquote:
			out = append(out, RichBlock{Kind: "quote", Blocks: r.blocks(b, depth+1)})
		case *ast.FencedCodeBlock:
			out = append(out, RichBlock{Kind: "code", Text: r.lines(b), Language: r.ev.out(string(b.Language(r.src)))})
		case *ast.CodeBlock:
			out = append(out, RichBlock{Kind: "code", Text: r.lines(b)})
		case *ast.HTMLBlock:
			written := r.lines(b)
			if b.HasClosure() {
				written += r.ev.out(string(b.ClosureLine.Value(r.src)))
			}
			out = append(out, RichBlock{Kind: "paragraph", Inlines: []RichInline{{Kind: "text", Text: strings.TrimSpace(written)}}})
		case *ast.ThematicBreak:
			out = append(out, RichBlock{Kind: "rule"})
		case *extast.Table:
			out = append(out, r.table(b))
		default:
			out = append(out, RichBlock{Kind: "paragraph", Inlines: r.inlines(n)})
		}
	}
	return out
}

func (r *richReader) lines(n ast.Node) string { return r.ev.out(string(n.Lines().Value(r.src))) }

func (r *richReader) table(t *extast.Table) RichBlock {
	out := RichBlock{Kind: "table", Header: [][]RichInline{}, Rows: [][][]RichInline{}}
	for row := t.FirstChild(); row != nil && r.ev.node(); row = row.NextSibling() {
		cells := [][]RichInline{}
		for c := row.FirstChild(); c != nil; c = c.NextSibling() {
			cells = append(cells, r.inlines(c))
		}
		if row.Kind() == extast.KindTableHeader {
			out.Header = cells
		} else {
			out.Rows = append(out.Rows, cells)
		}
	}
	return out
}

func (r *richReader) inlines(parent ast.Node) []RichInline {
	return r.pieces([]RichInline{}, parent, RichInline{Kind: "text"}, 0)
}

// pieces adds what is in parent to out; as has the emphasis around it.
func (r *richReader) pieces(out []RichInline, parent ast.Node, as RichInline, depth int) []RichInline {
	write := func(s string) {
		if last := len(out) - 1; last >= 0 && out[last].Kind == "text" && out[last].Em == as.Em && out[last].Strong == as.Strong {
			out[last].Text += r.ev.out(s)
		} else if s != "" && r.ev.node() {
			one := as
			one.Text = r.ev.out(s)
			out = append(out, one)
		}
	}
	for n := parent.FirstChild(); n != nil && !r.ev.cut; n = n.NextSibling() {
		if depth > maxRichDepth {
			write("…")
			return out
		}
		switch x := n.(type) {
		case *ast.Text:
			if x.IsRaw() {
				write(string(x.Segment.Value(r.src)))
			} else {
				write(plainOf(x.Segment.Value(r.src)))
			}
			if x.HardLineBreak() {
				out = append(out, RichInline{Kind: "break"})
			} else if x.SoftLineBreak() {
				write(" ")
			}
		case *ast.String:
			write(string(x.Value))
		case *ast.CodeSpan:
			if r.ev.node() {
				out = append(out, RichInline{Kind: "code", Text: r.ev.out(r.code(x))})
			}
		case *ast.Emphasis:
			in := as
			if x.Level == 1 {
				in.Em = true
			} else {
				in.Strong = true
			}
			out = r.pieces(out, x, in, depth+1)
		case *ast.Link:
			to := string(util.URLEscape(x.Destination, true))
			if in := r.pieces([]RichInline{}, x, as, depth+1); r.ev.node() {
				out = append(out, r.link(to, in))
			}
		case *ast.AutoLink:
			if label := string(x.Label(r.src)); x.AutoLinkType == ast.AutoLinkEmail {
				write(label)
			} else if r.ev.node() {
				out = append(out, r.link(string(util.URLEscape(x.URL(r.src), false)), []RichInline{{Kind: "text", Text: r.ev.out(label), Em: as.Em, Strong: as.Strong}}))
			}
		case *ast.Image:
			if r.ev.node() {
				out = append(out, r.image(x))
			}
		case *ast.RawHTML:
			write(string(x.Segments.Value(r.src)))
		default:
			out = r.pieces(out, n, as, depth+1)
		}
	}
	return out
}

func (r *richReader) code(n *ast.CodeSpan) string {
	var b strings.Builder
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if t, ok := c.(*ast.Text); ok {
			b.Write(bytes.ReplaceAll(t.Segment.Value(r.src), []byte("\n"), []byte(" ")))
		}
	}
	return b.String()
}

func (r *richReader) link(to string, in []RichInline) RichInline {
	safe, _ := linkSafe(to)
	return RichInline{Kind: "link", Href: r.ev.out(to), Safe: &safe, Inlines: in}
}

var assetPath = regexp.MustCompile(`^assets(/[A-Za-z0-9_-][A-Za-z0-9._-]*)+$`)

// image is one of the plugin's assets. Of any other there is only what it is said to
// show, and where it is.
func (r *richReader) image(n *ast.Image) RichInline {
	var alt strings.Builder
	for _, p := range r.pieces(nil, n, RichInline{Kind: "text"}, maxRichDepth/2) {
		alt.WriteString(p.Text)
	}
	if to := string(n.Destination); assetPath.MatchString(to) && r.ev.in.Host.Plugin != "" {
		return RichInline{Kind: "image", Src: r.ev.out("/plugins/" + r.ev.in.Host.Plugin + "/" + to), Text: alt.String()}
	}
	no := false
	return RichInline{Kind: "link", Href: r.ev.out(string(n.Destination)), Safe: &no, Inlines: []RichInline{{Kind: "text", Text: alt.String()}}}
}

// plainOf is a text without its backslashes, and with the characters that its entities
// stand for.
func plainOf(b []byte) string {
	if bytes.IndexByte(b, '\\') < 0 && bytes.IndexByte(b, '&') < 0 {
		return string(b)
	}
	var out bytes.Buffer
	w := bufio.NewWriter(&out)
	mdhtml.DefaultWriter.Write(w, b)
	_ = w.Flush()
	return html.UnescapeString(out.String())
}
