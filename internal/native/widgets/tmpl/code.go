package tmpl

import (
	"strconv"
	"strings"

	"github.com/go-gui-org/go-glyph"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

func init() {
	Register("code", func(at Place, b *panelview.Block) gui.View { return at.codeBlock(b, b.V.(*model.BlockCode)) })
	Register("diff", func(at Place, b *panelview.Block) gui.View { return at.diff(b, b.V.(*model.BlockDiff)) })
}

func (at Place) codeBlock(b *panelview.Block, d *model.BlockCode) gui.View {
	id, language, text := at.ID(b.Key), panelview.Or(d.Language, ""), panelview.Or(d.Text, "")
	named := panelview.Plain(title(d.Title))
	label := named
	if label == "" {
		if label = "Code"; language != "" && language != "text" {
			label = "Code (" + panelview.Plain(language) + ")"
		}
	}
	most := max(panelview.Or(d.MaxLines, 30), 1)
	lines := strings.Count(strings.TrimSuffix(text, "\n"), "\n") + 1
	all := at.Memory().ShowAll(b.Key)
	if lines <= most {
		most = 0
	}
	show := most
	if all {
		show = 0
	}
	in := at
	if named != "" {
		in = at.In(at.Width - 2)
	}
	out := []gui.View{in.code(id, b, text, language, label, show, panelview.Or(d.Wrap, false), named != "")}
	var below []gui.View
	if most > 0 {
		says := "Show all " + strconv.Itoa(lines) + " lines"
		if all {
			says = "Show the first " + strconv.Itoa(most) + " lines"
		}
		below = append(below, at.showAll(id, b.Key, says, all))
	}
	below = append(below, at.truncated(d.Truncated)...)
	if named == "" {
		return at.column(4, append(out, below...)...)
	}
	if len(below) > 0 {
		out = append(out, gui.Column(bare(gui.ContainerCfg{Padding: gui.NewPadding(2, 12, 4, 12), Spacing: gui.SpacingPx(4), Content: below})))
	}
	if language == "text" {
		language = "plain"
	}
	h := at.Handlers()
	head := in.codeHead(id, named, func(w *gui.Window) { h.copy(w, text) }, language)
	return gui.Column(bare(gui.ContainerCfg{
		Sizing: gui.FixedFit, Width: at.Width, Color: at.Colors.Surface, ColorBorder: at.Colors.Border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(8), Clip: true,
		Content: append([]gui.View{head, in.line()}, out...),
	}))
}

// codeHead has the name of a text, what there is to know of it, and its copy
// button.
func (at Place) codeHead(id, name string, do func(*gui.Window), facts ...string) gui.View {
	muted, room := Ink{Color: at.Colors.Muted}, at.Width-16-copyWidth
	var after []gui.View
	for _, fact := range facts {
		if fact != "" {
			after, room = append(after, at.Line(fact, muted, "")), room-at.width(fact, at.style(muted))-9
		}
	}
	in := at.In(max(room, 40))
	content := append([]gui.View{in.sized(in.Width, in.Text(name, Ink{Mono: true, Bold: true}))}, after...)
	return gui.Row(bare(gui.ContainerCfg{
		Sizing: gui.FixedFit, Width: at.Width, Color: at.Colors.Hover, Padding: gui.NewPadding(4, 4, 4, 12), Spacing: gui.SpacingPx(8), VAlign: gui.VAlignMiddle,
		Content: append(content, at.sign(id+":copy", "copy", "Copy "+name, true, gui.AccessStateNone, do)),
	}))
}

func (at Place) showAll(id, k, says string, all bool) gui.View {
	return Press{ID: id + ":all", Role: gui.AccessRoleButton, Says: says, Padding: gui.NewPadding(3, 0, 3, 0), Do: func(w *gui.Window) {
		at.Memory().SetShowAll(k, !all)
		w.InvalidateLayout()
	}}.View(at, at.Silent(says, Ink{Color: at.Colors.Link}, false))
}

// inks are the colours of the YAML editor (widgets/editor), by panelview.Kind.
func inks(c *look.Colors) [5]gui.Color {
	if c.Dark {
		return [5]gui.Color{c.Fg, gui.Hex(0xe06c75), gui.Hex(0x98c379), gui.Hex(0xd19a66), gui.Hex(0x8b96a8)}
	}
	return [5]gui.Color{c.Fg, gui.Hex(0xb02a37), gui.Hex(0x2f7032), gui.Hex(0x8f5300), gui.Hex(0x5f6b7b)}
}

// maxCode bounds the lines on the page: laying out more would hold the window
// up, and the YAML editor is there for them.
const maxCode = 3000

// sheet is lines of code as one text, which can be selected and copied.
type sheet struct {
	runs []gui.RichTextRun
	text string
	// where the lines are, nil without fonts.
	layout *glyph.Layout
}

func (at Place) sheet(lines []panelview.Row, wrap bool) sheet {
	colors := inks(at.Colors)
	var styles [5]gui.TextStyle
	for i := range styles {
		styles[i] = leaded(at.style(Ink{Mono: true, Color: colors[i]}))
		styles[i].LineSpacing += 2
	}
	var s sheet
	var b strings.Builder
	put := func(text string, style gui.TextStyle) {
		b.WriteString(text)
		if n := len(s.runs); n > 0 && s.runs[n-1].Style == style {
			s.runs[n-1].Text += text
			return
		}
		s.runs = append(s.runs, gui.RichRun(text, style))
	}
	plain := styles[panelview.Plaintext]
	for i, row := range lines {
		if i > 0 {
			put("\n", plain)
		}
		for _, t := range row.Line {
			text := t.Text
			if wrap {
				text = at.breakable(text, styles[t.Kind])
			}
			put(text, styles[t.Kind])
		}
	}
	if s.text = b.String(); s.text == "" {
		put(" ", plain)
	}
	width := float32(-1)
	if wrap {
		width = at.Width
	}
	s.layout = at.layout(s.runs, width)
	return s
}

// code is lines of a text in a box that scrolls sideways, first of them or all.
func (at Place) code(id string, of any, text, language, label string, first int, wrap, framed bool) gui.View {
	in := at.In(at.Width - 26)
	what := "code"
	if first > 0 {
		what = "first"
	}
	left := 0
	s := memo(in, of, what, func() sheet {
		lines := panelview.Code(text, language)
		if first > 0 && len(lines) > first {
			lines = lines[:first]
		}
		rows := make([]panelview.Row, min(len(lines), maxCode))
		for i := range rows {
			rows[i].Line = lines[i]
		}
		return in.sheet(rows, wrap)
	})
	if n := strings.Count(text, "\n") + 1; first == 0 && n > maxCode+1 {
		left = n - maxCode
	}
	out := at.scrolled(id, label, in.lines(id, s, wrap), first == 0, framed)
	if left > 0 {
		return at.column(4, out, at.Text(list.Count(left)+" more lines not shown", Ink{Color: at.Colors.Muted}))
	}
	return out
}

func (at Place) lines(id string, s sheet, wrap bool) gui.View {
	mode := gui.TextModeMultiline
	if wrap {
		mode = gui.TextModeWrapKeepSpaces
	}
	return gui.RTF(gui.RTFCfg{ID: id + ":code", RichText: gui.RichText{Runs: s.runs}, Mode: mode, Focusable: true, A11YCfg: gui.A11YCfg{A11YLabel: s.text}})
}

// scrolled is a box for code. A tall one also scrolls up and down, a framed one
// has a border around it already.
func (at Place) scrolled(id, label string, content gui.View, tall, framed bool) gui.View {
	c := at.Colors
	line := c.Border
	if at.Window.IsFocus(id + ":code") {
		line = c.Accent
	}
	cfg := gui.ContainerCfg{
		ID: id + ":scroll", Sizing: gui.FixedFit, Width: at.Width, Color: c.Bg, ColorBorder: line, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(4), Padding: gui.NewPadding(8, 12, 8, 12),
		Scrollable: true, ScrollMode: gui.ScrollHorizontalOnly, Clip: true, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: label}, Content: []gui.View{content},
	}
	if framed {
		cfg.Radius = gui.RadiusPx(0)
		if cfg.Color = gui.ColorTransparent; line == c.Border {
			cfg.ColorBorder = gui.ColorTransparent
		}
	}
	if tall {
		_, height := at.Window.WindowSize()
		cfg.ScrollMode, cfg.MaxHeight = gui.ScrollBoth, max(float32(height)*0.7, 200)
	}
	return gui.Column(cfg)
}

func (at Place) diff(b *panelview.Block, d *model.BlockDiff) gui.View {
	id := at.ID(b.Key)
	c := at.Colors
	before, after := panelview.Plain(title(d.LeftLabel)), panelview.Plain(title(d.RightLabel))
	before, after = or(before, "Before"), or(after, "After")
	left, right := strings.TrimSuffix(panelview.Or(d.Left, ""), "\n"), strings.TrimSuffix(panelview.Or(d.Right, ""), "\n")
	cut := at.truncated(d.Truncated)
	if left == right {
		return at.column(4, append([]gui.View{at.Text("No differences between “"+before+"” and “"+after+"”.", Ink{Color: c.Muted})}, cut...)...)
	}
	all := at.Memory().ShowAll(b.Key)
	split := panelview.Or(d.Mode, model.BlockDiffModeSplit) == model.BlockDiffModeSplit && at.Width >= beside
	what := "diff"
	if all {
		what = "all of the diff"
	}
	type sides struct {
		left, right, both side
		gaps              bool
		more              int
	}
	s := memo(at, b, what, func() (s sides) {
		language := string(panelview.Or(d.Language, "yaml"))
		l, r, both := panelview.Diff(panelview.Code(left, language), panelview.Code(right, language), all)
		for _, row := range both {
			s.gaps = s.gaps || row.Kind == panelview.Gap
		}
		s.more = max(len(both)-maxCode, 0)
		if split {
			s.left, s.right = at.side(l[:min(len(l), maxCode)]), at.side(r[:min(len(r), maxCode)])
		} else {
			s.both = at.side(both[:min(len(both), maxCode)])
		}
		return s
	})
	head := func(at Place, sign, label string) gui.View {
		return at.fit(6, at.Silent(sign, Ink{Color: c.Muted, Mono: true}, false), at.In(at.Width-16).Line(label, Ink{Color: c.Muted}, ""))
	}
	var out []gui.View
	if split {
		in := at.In((at.Width - 12) / 2)
		out = append(out, gui.Row(bare(gui.ContainerCfg{Spacing: gui.SpacingPx(12), Content: []gui.View{
			in.sized(in.Width, in.column(4, head(in, "−", before), in.scrolled(id+":left", before, in.painted(id+":left", s.left), all, false))),
			in.sized(in.Width, in.column(4, head(in, "+", after), in.scrolled(id+":right", after, in.painted(id+":right", s.right), all, false))),
		}})))
	} else {
		half := at.In(at.Width/2 - 8)
		out = append(out, at.fit(16, head(half, "−", before), head(half, "+", after)), at.scrolled(id+":both", before+" "+after, at.painted(id+":both", s.both), all, false))
	}
	if s.more > 0 {
		out = append(out, at.Text(list.Count(s.more)+" more lines not shown", Ink{Color: c.Muted}))
	}
	if s.gaps || all {
		says := "Show unchanged lines"
		if all {
			says = "Show only changes"
		}
		out = append(out, at.showAll(id, b.Key, says, all))
	}
	return at.column(4, append(out, cut...)...)
}

// side is a drawn side of a diff: its text, with a sign before every line, and
// the bands behind it.
type side struct {
	sheet
	rows []panelview.Row
}

func (at Place) side(rows []panelview.Row) side {
	signed := make([]panelview.Row, len(rows))
	for i, r := range rows {
		sign, kind := "  ", panelview.Plaintext
		switch r.Kind {
		case panelview.Removed:
			sign = "− "
		case panelview.Added:
			sign = "+ "
		case panelview.Gap:
			kind, sign = panelview.Comment, strconv.Itoa(r.Count)+" unchanged lines"
			if r.Count == 1 {
				sign = "1 unchanged line"
			}
		case panelview.Blank:
			sign = ""
		}
		signed[i].Line = append(panelview.Line{{Text: sign, Kind: kind}}, r.Line...)
	}
	return side{at.sheet(signed, false), rows}
}

// band is behind lines of a kind.
func band(c *look.Colors, kind panelview.RowKind) gui.Color {
	switch kind {
	case panelview.Removed:
		return c.Tones[list.Bad].Fill.WithOpacity(0.7)
	case panelview.Added:
		return c.Tones[list.OK].Fill.WithOpacity(0.7)
	}
	return c.Surface
}

// painted is a side with the bands of its changes behind the text.
func (at Place) painted(id string, s side) gui.View {
	c := at.Colors
	text := at.lines(id, s.sheet, false)
	if s.layout == nil {
		return text
	}
	width := max(at.Width-26, s.layout.Width)
	var content []gui.View
	lines := s.layout.Lines
	for i := 0; i < min(len(s.rows), len(lines)); {
		from := i
		kind := s.rows[i].Kind
		for i++; i < min(len(s.rows), len(lines)) && s.rows[i].Kind == kind; i++ {
		}
		if kind == panelview.Same {
			continue
		}
		color := band(c, kind)
		top, last := lines[from].Rect, lines[i-1].Rect
		content = append(content, at.put(0, top.Y, gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: width, Height: last.Y + last.Height - top.Y, Color: color}))))
	}
	return gui.Canvas(bare(gui.ContainerCfg{Sizing: gui.FitFit, Content: append(content, text)}))
}
