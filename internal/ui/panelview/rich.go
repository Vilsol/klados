package panelview

import (
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
)

// Piece is a stretch of a paragraph in one style.
type Piece struct {
	Text             string
	Strong, Em, Code bool
	// URL of a link that may be opened.
	URL string
	// Note is klados' own: where a link leads.
	Note bool
}

// Pieces of a paragraph. The host a link leads to follows it unless its text
// says so already; one that may not be opened is text, with its target.
func Pieces(inlines []model.RichInline) []Piece {
	return pieces(nil, inlines, Piece{}, 0)
}

func pieces(out []Piece, inlines []model.RichInline, in Piece, depth int) []Piece {
	if depth > maxDepth {
		return out
	}
	for _, inline := range inlines {
		p := in
		p.Text = spaced(Or(inline.Text, ""))
		p.Strong = p.Strong || Or(inline.Strong, false)
		p.Em = p.Em || Or(inline.Em, false)
		switch inline.Kind {
		case model.RichInlineKindBreak:
			p = Piece{Text: "\n"}
		case model.RichInlineKindCode:
			p.Code = true
		case model.RichInlineKindLink:
			href := Or(inline.Href, "")
			if in.URL == "" && Or(inline.Safe, true) && WebURL(href) {
				p.URL = href
			}
			from := len(out)
			if p.Text != "" {
				out = append(out, p)
			}
			p.Text = ""
			out = pieces(out, inline.Inlines, p, depth+1)
			if note := target(href, p.URL != "", TextOf(out[from:])); note != "" {
				out = append(out, Piece{Text: note, Note: true})
			}
			continue
		}
		if p.Text != "" {
			out = append(out, p)
		}
	}
	return out
}

// spaced is Plain, with the spaces at the ends that part it from its
// neighbours.
func spaced(s string) string {
	text := Plain(s)
	if text == "" && s != "" || !strings.ContainsAny(s, "\n\t") {
		return text
	}
	if strings.ContainsAny(s[:1], " \n\t") {
		text = " " + text
	}
	if strings.ContainsAny(s[len(s)-1:], " \n\t") {
		text += " "
	}
	return text
}

func target(href string, opens bool, text string) string {
	if href == "" {
		return ""
	}
	place := Plain(href)
	if opens {
		place = Host(href)
		if text == href || text == HostPath(href) || text == place {
			return ""
		}
	}
	return " (" + place + ")"
}

// TextOf is what pieces say.
func TextOf(pieces []Piece) string {
	var b strings.Builder
	for _, p := range pieces {
		b.WriteString(p.Text)
	}
	return b.String()
}

// Levels are those of the headings in a text, the highest first. The levels
// that a panel draws are their places in it: closed up, below the heading that
// the text stands under.
func Levels(doc *model.RichText) []int {
	var out []int
	var walk func(blocks []model.RichBlock, depth int)
	walk = func(blocks []model.RichBlock, depth int) {
		if depth > maxDepth {
			return
		}
		for _, b := range blocks {
			if l := Or(b.Level, 4); b.Kind == model.RichBlockKindHeading && !slices.Contains(out, l) {
				out = append(out, l)
			}
			walk(b.Blocks, depth+1)
			for _, item := range b.Items {
				walk(item, depth+1)
			}
		}
	}
	walk(doc.Blocks, 0)
	slices.Sort(out)
	return out
}
