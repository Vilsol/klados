package tmpl

import (
	"slices"
	"strconv"
	"strings"

	"github.com/go-gui-org/go-glyph"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// prose is how wide a text to read gets, however much room there is.
const prose = 580

// richLayout is what the toolkit's measurer can do with a text of several
// styles; it has no name for it.
type richLayout interface {
	LayoutRichText(glyph.RichText, glyph.TextConfig) (glyph.Layout, error)
}

// layout is where the runs of a text stand, as the toolkit will put them; nil
// without fonts.
func (at Place) layout(runs []gui.RichTextRun, wrap float32) *glyph.Layout {
	tm, ok := at.Window.TextMeasurer().(richLayout)
	if !ok || len(runs) == 0 {
		return nil
	}
	rich := glyph.RichText{}
	for _, r := range runs {
		rich.Runs = append(rich.Runs, glyph.StyleRun{Text: r.Text, Style: r.Style.ToGlyphStyle()})
	}
	l, err := tm.LayoutRichText(rich, glyph.TextConfig{
		Style: rich.Runs[0].Style, Block: glyph.BlockStyle{Wrap: glyph.WrapWord, Width: wrap, LineSpacing: runs[0].Style.LineSpacing},
	})
	if err != nil {
		return nil
	}
	return &l
}

// rich is a text of the host's parsing: paragraphs, lists, code, tables.
func (at Place) rich(id string, doc *model.RichText) gui.View {
	at = at.In(min(at.Width, look.Px(prose)))
	at.Ink = Ink{Size: medium()}
	levels := panelview.Levels(doc)
	n := 0
	next := func() string { n++; return id + ":p" + strconv.Itoa(n) }
	return at.sized(at.Width, at.column(look.SpaceM, at.richBlocks(next, doc.Blocks, levels, 0)...))
}

// maxRich is how deep quotes and lists go.
const maxRich = 12

func (at Place) richBlocks(next func() string, blocks []model.RichBlock, levels []int, depth int) []gui.View {
	c := at.Colors
	if depth > maxRich {
		return []gui.View{at.Text("…", at.Ink)}
	}
	var out []gui.View
	for i := range blocks {
		b := &blocks[i]
		switch b.Kind {
		case model.RichBlockKindHeading:
			bold := at
			bold.Ink.Bold = true
			if slices.Index(levels, panelview.Or(b.Level, 4)) == 0 {
				bold.Ink.Size = medium() + 1
			}
			out = append(out, at.heading(panelview.TextOf(panelview.Pieces(b.Inlines)), bold.paragraph(next(), &b.Inlines)))
		case model.RichBlockKindParagraph:
			parts := memo(at, b, "parts", func() []*model.RichBlock { return aroundImages(b) })
			for _, part := range parts {
				if in := part.Inlines; len(in) == 1 && in[0].Kind == model.RichInlineKindImage {
					out = append(out, at.image(memo(at, part, "image", func() *model.ValueImage {
						return &model.ValueImage{Src: in[0].Src, Alt: in[0].Text, Size: new(model.ValueImageSizeL)}
					}), ""))
				} else {
					out = append(out, at.paragraph(next(), &part.Inlines))
				}
			}
		case model.RichBlockKindList:
			indent, gap := look.Px(22), look.SpaceS.Px()
			in := at.In(at.Width - indent)
			items := make([]gui.View, len(b.Items))
			for i, item := range b.Items {
				mark := "•"
				if panelview.Or(b.Ordered, false) {
					mark = strconv.Itoa(i+panelview.Or(b.Start, 1)) + "."
				}
				items[i] = gui.Row(bare(gui.ContainerCfg{A11YRole: gui.AccessRoleListItem, Content: []gui.View{
					gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: indent - gap, HAlign: gui.HAlignEnd, Content: []gui.View{
						at.Silent(mark, Ink{Size: medium(), Color: c.Muted}, false),
					}})),
					gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: gap, Height: 1})),
					in.sized(in.Width, in.column(look.SpaceXS, in.richBlocks(next, item, levels, depth+1)...)),
				}}))
			}
			out = append(out, at.group(gui.ContainerCfg{Spacing: look.SpaceXS.Gap(), A11YRole: gui.AccessRoleList}, items...))
		case model.RichBlockKindCode:
			out = append(out, at.code(next(), b, panelview.Or(b.Text, ""), panelview.Or(b.Language, ""), "Code", true, false, false))
		case model.RichBlockKindQuote:
			in := at.In(at.Width - look.SpaceL.Px() - look.Px(2))
			in.Ink.Color = c.Muted
			out = append(out, gui.Row(bare(gui.ContainerCfg{Spacing: look.SpaceL.Gap(), A11YRole: gui.AccessRoleGroup, Content: []gui.View{
				gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFill, Width: look.Px(2), Color: c.Border})), in.column(look.SpaceM, in.richBlocks(next, b.Blocks, levels, depth+1)...),
			}})))
		case model.RichBlockKindRule:
			out = append(out, gui.Row(bare(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 1, Color: c.Border})))
		case model.RichBlockKindTable:
			out = append(out, at.richTable(next, b))
		}
	}
	return out
}

// aroundImages is a paragraph in parts: each image, and what stands between them.
// One in a link or a table is only its words.
func aroundImages(b *model.RichBlock) []*model.RichBlock {
	parts, from := []*model.RichBlock{}, 0
	for i, inline := range b.Inlines {
		if inline.Kind == model.RichInlineKindImage {
			if i > from {
				parts = append(parts, &model.RichBlock{Inlines: b.Inlines[from:i]})
			}
			parts, from = append(parts, &model.RichBlock{Inlines: b.Inlines[i : i+1]}), i+1
		}
	}
	if from == 0 {
		return []*model.RichBlock{b}
	}
	if from < len(b.Inlines) {
		parts = append(parts, &model.RichBlock{Inlines: b.Inlines[from:]})
	}
	return parts
}

// paragraph is a text with styles in it, as one text to a screen reader too;
// its links come after it, laid over the words so that a click and the keyboard
// get to them. inlines is a part of the model, which it is remembered by.
func (at Place) paragraph(id string, inlines *[]model.RichInline) gui.View {
	c := at.Colors
	type linkAt struct {
		x, y, w, h float32
		link       int
	}
	type set struct {
		text  string
		runs  []gui.RichTextRun
		links []panelview.Piece
		at    []linkAt
	}
	p := memo(at, inlines, "paragraph", func() set {
		var s set
		var spans [][3]int // from, to and the link
		size := 0
		for _, piece := range panelview.Pieces(*inlines) {
			k := at.Ink
			k.Bold, k.Italic = k.Bold || piece.Strong, k.Italic || piece.Em
			if k.Code(piece.Code); piece.Note {
				k.Color = c.Muted
			}
			link := piece.URL != "" && at.Handlers().External != nil
			if link {
				k.Color = c.Link
			}
			style := leaded(at.style(k))
			if style.Underline = link; piece.Code {
				style.BgColor = c.Hover
			}
			text := at.breakable(piece.Text, style)
			if link {
				if n := len(s.links); n > 0 && s.links[n-1].URL == piece.URL && spans[len(spans)-1][1] == size {
					s.links[n-1].Text += piece.Text
				} else {
					s.links = append(s.links, piece)
				}
				spans = append(spans, [3]int{size, size + len(text), len(s.links) - 1})
			}
			s.text += piece.Text
			s.runs = append(s.runs, gui.RichRun(text, style))
			size += len(text)
		}
		if len(spans) == 0 {
			return s
		}
		if l := at.layout(s.runs, at.Width); l != nil {
			for _, item := range l.Items {
				for _, span := range spans {
					if item.StartIndex >= span[0] && item.StartIndex < span[1] {
						s.at = append(s.at, linkAt{float32(item.X), float32(item.Y - item.Ascent), float32(item.Width), float32(item.Ascent + item.Descent), span[2]})
					}
				}
			}
		}
		return s
	})
	text := gui.RTF(gui.RTFCfg{RichText: gui.RichText{Runs: p.runs}, Mode: gui.TextModeWrap, A11YCfg: gui.A11YCfg{A11YLabel: p.text}})
	if len(p.links) == 0 {
		return text
	}
	content := []gui.View{at.sized(at.Width, text)}
	for i, link := range p.links {
		press := Press{
			ID: id + ":link" + strconv.Itoa(i), Role: gui.AccessRoleLink, Says: strings.TrimSpace(link.Text), More: link.URL, Sizing: gui.FixedFixed, Width: 1, Height: 1,
			Do: func(w *gui.Window) { at.Handlers().External(w, link.URL) },
		}
		first := true
		for _, r := range p.at {
			if r.link != i {
				continue
			}
			if first {
				press.Width, press.Height = r.w, r.h
				content = append(content, at.put(r.x, r.y, press.View(at)))
				first = false
				continue
			}
			content = append(content, at.put(r.x, r.y, gui.Row(bare(gui.ContainerCfg{
				Sizing: gui.FixedFixed, Width: r.w, Height: r.h, Hover: gui.HoverStyle{Cursor: gui.CursorPointingHand}, OnClick: func(ctx gui.EventCtx) {
					ctx.Consume()
					press.Do(ctx.Window)
				},
			}))))
		}
		if first {
			content = append(content, at.put(0, 0, press.View(at)))
		}
	}
	return gui.Canvas(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: at.Width, Content: content}))
}

// Code makes it that of a word of code in a text, if on.
func (k *Ink) Code(on bool) {
	if k.Mono = k.Mono || on; on {
		k.Size--
	}
}

// maxCells bounds a table in a text.
const maxCells = 2000

func (at Place) richTable(next func() string, b *model.RichBlock) gui.View {
	c := at.Colors
	columns := len(b.Header)
	for _, row := range b.Rows {
		columns = max(columns, len(row))
	}
	if columns = min(columns, 20); columns == 0 {
		return at.fit(none)
	}
	rows := b.Rows[:min(len(b.Rows), maxCells/columns)]
	at.Ink = Ink{}
	// As wide as the widest cell, and less than that in proportion if the row
	// has no room.
	widths := memo(at, b, "widths", func() []float32 {
		widths, all := make([]float32, columns), float32(0)
		for i := range widths {
			widest := func(row [][]model.RichInline, bold bool) {
				if i < len(row) {
					text := panelview.Head(panelview.TextOf(panelview.Pieces(row[i])), maxTitle)
					widths[i] = max(widths[i], at.width(text, at.style(Ink{Bold: bold}))+2*cellPad()+2)
				}
			}
			widest(b.Header, true)
			for _, row := range rows {
				widest(row, false)
			}
			widths[i] = min(max(widths[i], look.Px(40)), look.Px(400))
			all += widths[i]
		}
		if all > at.Width {
			for i := range widths {
				widths[i] *= at.Width / all
			}
		}
		return widths
	})
	line := func(cells [][]model.RichInline, k Ink) gui.View {
		out := make([]gui.View, 0, columns)
		for i := range columns {
			in := at.In(widths[i] - 2*cellPad())
			in.Ink = k
			cell := bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: widths[i], Padding: look.Pad(look.TablePadY, look.TablePadX), A11YRole: gui.AccessRoleGridCell})
			if i < len(cells) {
				cell.Content = []gui.View{in.paragraph(next(), &cells[i])}
			}
			out = append(out, gui.Row(cell))
		}
		return gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit, A11YRole: gui.AccessRoleGroup, Content: out}))
	}
	content := []gui.View{line(b.Header, Ink{Color: c.Muted, Bold: true})}
	for _, row := range rows {
		content = append(content, gui.Row(bare(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 1, Color: c.Border})), line(row, Ink{}))
	}
	return at.group(gui.ContainerCfg{Sizing: gui.FitFit, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Table"}},
		gui.Column(bare(gui.ContainerCfg{Sizing: gui.FitFit, A11YRole: gui.AccessRoleGrid, Content: content})))
}
