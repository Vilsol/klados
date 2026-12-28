package tmpl

import (
	"strconv"
	"strings"
	"time"

	"github.com/go-gui-org/go-glyph"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/editor"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/ui/backend"
	core "github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

func init() {
	Register("code", func(at Place, b *panelview.Block) gui.View { return at.codeBlock(b, b.V.(*model.BlockCode)) })
	Register("diff", func(at Place, b *panelview.Block) gui.View { return at.diff(b, b.V.(*model.BlockDiff)) })
}

func (at Place) codeBlock(b *panelview.Block, d *model.BlockCode) gui.View {
	k, t := b.Key, at.listed(b, d)
	t.text, t.version, t.size, t.lines = panelview.Or(d.Text, ""), panelview.Version(d), panelview.Or(d.Size, 0), panelview.Or(d.Lines, 0)
	if ask := at.Handlers().Text; ask != nil {
		t.read = func(done func(string, error)) { ask(k, done) }
	}
	if t.version == "" {
		t.cut = panelview.Or(d.Truncated, false)
	}
	return at.listing(at.ID(k), t)
}

func (at Place) listed(b *panelview.Block, d *model.BlockCode) listing {
	return listing{of: b, k: b.Key, kept: b.Key, title: panelview.Plain(title(d.Title)), language: panelview.Or(d.Language, ""), most: max(panelview.Or(d.MaxLines, 30), 1), wrap: panelview.Or(d.Wrap, false)}
}

// listing is a text as a code block shows it.
type listing struct {
	of              any    // what of the model it is
	k, kept         string // the block, and what its long is kept as
	title, language string
	most            int // lines at first
	wrap            bool
	// text is all of it, or, with a version, the beginning, if that; read gives
	// the whole then, which has so many bytes and lines, 0 if not known.
	text, version string
	read          panelview.ReadText
	size, lines   int
	cut           bool // not even the whole is all there was
}

// long is a text that was read.
type long struct {
	panelview.LongText
	frame uint64
	// The editor that shows all of it, and the version it has.
	editor *editor.Editor
	shows  string
	lines  int // of the version counted
	counts string
	part   backend.Part // what else there is to say of one from a source
}

func (p *Panel) long(k string) *long {
	l := p.longs[k]
	if l == nil {
		l = &long{}
		p.longs[k] = l
	}
	l.frame = p.frame
	return l
}

// source is an object, or the part of it at a path, as text that follows the
// cluster. It is read by itself: a watch lacks binaryData.
func (at Place) source(id string, h *hosted, b *panelview.Block, d *model.BlockCode) []gui.View {
	p, muted := at.Panel, Ink{Color: at.Colors.Muted}
	path := panelview.Or(d.SourcePath, "")
	t := at.listed(b, d)
	t.kept = b.Key + " " + panelview.Or(d.Source.Gvr, "") + " " + panelview.Or(d.Source.Namespace, "") + " " + d.Source.Name + " " + path // another part is another text
	l := p.long(t.kept)
	if h.Down() {
		h.fell = true
	} else if h.fell {
		h.fell = false
		l.Again()
	}
	t.version = h.Object.Record.UID + " " + h.Object.Record.ResourceVersion
	t.read = func(done func(string, error)) {
		h.ReadPart(p.ctx, path, func(part backend.Part, err error) {
			if err == nil {
				l.part = part
			}
			done(part.Text, err)
		})
	}
	if l.Of != "" && !l.part.Found {
		l.Want(t.version, t.read, func() { p.w.InvalidateLayout() })
		return []gui.View{at.Text(panelview.Plain(h.Name()+" has nothing at "+path)+".", muted)}
	}
	t.cut = l.part.Truncated
	if t.language == "" || l.part.Language == "base64" {
		t.language = l.part.Language
	}
	out := []gui.View{at.listing(id, t)}
	if l.part.Hidden {
		out = append(out, at.Text("The values of a Secret are not shown here.", muted))
	}
	return out
}

// maxSheet is the length up to which a text is laid out whole. A longer one is
// shown by the editor, which looks only at the lines on the screen.
const maxSheet = 16 << 10

func (at Place) listing(id string, t listing) gui.View {
	p, h, c := at.Panel, at.Handlers(), at.Colors
	redraw := func() { p.w.InvalidateLayout() }
	open, of, known := at.Memory().ShowAll(t.k), t.of, t.size
	text, whole := t.text, t.version == ""
	var l *long
	if !whole {
		l = p.long(t.kept)
		if wanted := open || t.text == ""; wanted {
			// Of one with nothing in the model, when its room comes into view.
			if t.text != "" || l.Of != "" || p.spot(id+":awaited").near {
				l.Want(t.version, t.read, redraw)
			}
			whole = l.Of != "" // the last one until the new one is there
		} else {
			whole = l.Of == t.version
		}
		if whole {
			text, of = l.Text, [2]any{t.of, l.Of}
		}
		if whole && t.lines == 0 {
			if l.counts != l.Of {
				l.lines, l.counts = panelview.Lines(l.Text), l.Of
			}
			t.lines = l.lines
		}
		if whole && t.size == 0 {
			t.size = len(l.Text)
		}
	} else {
		t.lines, t.size = panelview.Lines(text), len(text)
	}
	head, complete := panelview.Beginning(text, t.most)
	more := !whole || !complete
	all := more && open && (whole || l.Failure == "")

	label := t.title
	if label == "" {
		if label = "Code"; t.language != "" && t.language != "text" {
			label = "Code (" + panelview.Plain(t.language) + ")"
		}
	}
	in, framed := at, t.title != ""
	if framed {
		in = at.In(at.Width - 2)
	}
	var body gui.View
	switch {
	case !whole && t.text == "":
		body = in.awaited(id, t, l.Failure == "")
	case all && whole && (len(text) > maxSheet || t.lines > maxCode):
		if l == nil {
			if l = p.long(t.kept); l.Text != text {
				l.Text, l.Of, l.shows = text, "model", ""
			}
		}
		body = in.edited(id, l, t, label, framed)
	case all && whole:
		body = in.code(id, of, text, t.language, label, true, t.wrap, framed)
	default:
		body = in.code(id, of, head, t.language, label, false, t.wrap, framed)
	}

	copies := func(w *gui.Window) {
		do := func(text string) {
			h.copy(p.w, text)
			p.copied, p.copiedAt = id, p.opt.Now()
			redraw()
		}
		if t.version == "" {
			do(text)
			return
		}
		l.Take(t.version, t.read, redraw, do)
	}
	var below []gui.View
	if more {
		extent := panelview.Unit(float64(t.size), "bytes")
		first := "part"
		if t.lines > t.most {
			extent, first = strconv.Itoa(t.lines)+" lines", strconv.Itoa(t.most)+" lines"
		}
		says := "Show all " + extent
		if all {
			says = "Show the first " + first
		}
		state := gui.AccessStateNone
		if l != nil && l.Busy() {
			state = gui.AccessStateBusy
		}
		below = append(below, at.asLink(id+":all", says, state, func(w *gui.Window) {
			if at.Memory().SetShowAll(t.k, !all); l != nil && !all {
				l.Again()
			}
			w.InvalidateLayout()
		}))
		if !framed && t.version != "" && t.text != "" {
			below[0] = at.fit(look.SpaceXS, below[0], at.copySign(id, "the whole text", copies))
		}
	}
	if l != nil && l.Failure != "" {
		says := "It could not be read: " + l.Failure
		if l.Late {
			says = "It changed meanwhile and is read again with what is new."
		}
		below = append(below, at.group(gui.ContainerCfg{ID: id + ":failure", A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, Spacing: look.SpaceXS.Gap()},
			at.In(at.Width-2*look.ListingPadX.Px()).Text(says, Ink{Color: c.Tones[list.Warn].Text}), at.asLink(id+":again", "Try again", gui.AccessStateNone, func(w *gui.Window) {
				l.Again()
				l.Want(t.version, t.read, redraw)
				w.InvalidateLayout()
			})))
	}
	below = append(below, at.truncated(&t.cut)...)
	if !framed {
		return at.column(look.SpaceXS, append([]gui.View{body}, below...)...)
	}
	size, language := "", t.language
	if known > 0 {
		size = panelview.Unit(float64(known), "bytes")
	}
	if language == "text" {
		language = "plain"
	}
	content := []gui.View{in.codeHead(id, t.title, copies, size, language), in.line(), body}
	if len(below) > 0 {
		content = append(content, gui.Column(bare(gui.ContainerCfg{Padding: gui.NewPadding(look.SpaceXXS.Px(), look.ListingPadX.Px(), look.SpaceS.Px(), look.ListingPadX.Px()), Spacing: look.SpaceXS.Gap(), Content: below})))
	}
	return gui.Column(bare(gui.ContainerCfg{
		Sizing: gui.FixedFit, Width: at.Width, Color: c.Surface, ColorBorder: c.Border, SizeBorder: look.ListingBorder.Border(), Radius: look.ListingRadius.Radius(), Clip: true, Content: content,
	}))
}

// awaited is as high as the beginning of the text will be, so that nothing moves
// when it comes.
func (at Place) awaited(id string, t listing, comes bool) gui.View {
	in := at.In(at.Width - inset(look.ListingPadX, look.ListingBorder))
	lines := max(min(t.lines, t.most), 1)
	s := memo(in, t.of, "awaited", func() sheet { return in.sheet(make([]panelview.Row, lines), false) })
	cfg := gui.ContainerCfg{ID: id + ":awaited", AmendLayout: at.Panel.placed(at.Panel.spot(id + ":awaited")), Sizing: gui.FixedFit, Width: at.Width, Padding: gui.PadVH(look.ListingPadY.Px()+1, look.ListingPadX.Px()+1)}
	blank := gui.RTF(gui.RTFCfg{RichText: gui.RichText{Runs: s.runs}, Mode: gui.TextModeMultiline})
	if !comes {
		return at.group(cfg, blank)
	}
	cfg.A11YRole, cfg.A11YState, cfg.A11YLabel = gui.AccessRoleImage, gui.AccessStateBusy, "Loading"
	if at.overdue(id) {
		blank = gui.Canvas(bare(gui.ContainerCfg{Sizing: gui.FitFit, Content: []gui.View{blank, at.Silent("Loading…", Ink{Color: at.Colors.Muted}, false)}}))
	}
	return at.group(cfg, blank)
}

// edited is all of a long text, as high as it is or most of the window.
func (at Place) edited(id string, l *long, t listing, label string, framed bool) gui.View {
	w, c := at.Window, at.Colors
	text := func() string { return strings.TrimSuffix(panelview.Clean(l.Text), "\n") }
	switch {
	case l.editor == nil:
		coloured := t.language == "yaml" || t.language == "json"
		l.editor = editor.New(core.NewSession(text()), editor.Options{ID: id + ":code", Label: label, Plain: !coloured})
		if t.wrap {
			l.editor.SetWrap(w, true)
		}
	case l.shows != l.Of:
		l.editor.S.Reload(text())
		l.editor.Changed(w)
	}
	l.shows = l.Of
	border := c.Border
	switch {
	case w.IsFocus(id + ":code"):
		border = c.Accent
	case framed:
		border = gui.ColorTransparent
	}
	return gui.Column(bare(gui.ContainerCfg{
		ID: id + ":scroll", Sizing: gui.FixedFixed, Width: at.Width, Height: min(at.tall(), l.editor.Height()+2), ColorBorder: border, SizeBorder: gui.BorderPx(1), Clip: true,
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: label}, Content: []gui.View{l.editor.View(w)},
	}))
}

// tall is how high a text may be before it scrolls.
func (at Place) tall() float32 {
	_, height := at.Window.WindowSize()
	return max(float32(height)*0.7, look.Px(200))
}

// copySign copies a text, and says for a moment that it did.
func (at Place) copySign(id, what string, do func(*gui.Window)) gui.View {
	p, icon, says := at.Panel, "copy", "Copy "+what
	if until := p.copiedAt.Add(copiedFor); p.copied == id && at.Now().Before(until) {
		icon, says = "check", "Copied"
		at.Until(until)
	}
	return at.sign(id+":copy", icon, says, true, gui.AccessStateNone, do)
}

const copiedFor = 1500 * time.Millisecond

// codeHead has the name of a text, what there is to know of it, and its copy
// button.
func (at Place) codeHead(id, name string, do func(*gui.Window), facts ...string) gui.View {
	muted, room := Ink{Color: at.Colors.Muted}, at.Width-look.ListingPadX.Px()-look.SpaceXS.Px()-look.SpaceM.Px()-copyWidth()
	var after []gui.View
	for _, fact := range facts {
		if fact != "" {
			after, room = append(after, at.Line(fact, muted, "")), room-at.width(fact, at.style(muted))-look.SpaceM.Px()-1
		}
	}
	in := at.In(max(room, 40))
	content := append([]gui.View{in.sized(in.Width, in.Text(name, Ink{Mono: true, Bold: true}))}, after...)
	return gui.Row(bare(gui.ContainerCfg{
		Sizing: gui.FixedFit, Width: at.Width, Color: at.Colors.Hover, Padding: gui.NewPadding(look.SpaceS.Px(), look.SpaceXS.Px(), look.SpaceS.Px(), look.ListingPadX.Px()), Spacing: look.SpaceM.Gap(), VAlign: gui.VAlignMiddle,
		Content: append(content, at.copySign(id, name, do)),
	}))
}

// asLink is a button that looks like a link and begins where a text would.
func (at Place) asLink(id, says string, state gui.AccessState, do func(*gui.Window)) gui.View {
	return Press{ID: id, Role: gui.AccessRoleButton, Says: says, State: state, Padding: gui.PadVH(look.SpaceXS.Px(), 0), Do: do}.
		View(at, at.Silent(says, Ink{Color: at.Colors.Link}, false))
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

// code is a text in a box that scrolls sideways, and a tall one up and down.
func (at Place) code(id string, of any, text, language, label string, tall, wrap, framed bool) gui.View {
	in := at.In(at.Width - inset(look.ListingPadX, look.ListingBorder))
	what := "code"
	if tall {
		what = "all of the code"
	}
	s := memo(in, of, what, func() sheet {
		lines := panelview.Code(text, language)
		rows := make([]panelview.Row, min(len(lines), maxCode))
		for i := range rows {
			rows[i].Line = lines[i]
		}
		return in.sheet(rows, wrap)
	})
	out := at.scrolled(id, label, in.lines(id, s, wrap), tall, framed)
	if left := panelview.Lines(text) - maxCode; left > 0 {
		return at.column(look.SpaceXS, out, at.Text(list.Count(left)+" more lines not shown", Ink{Color: at.Colors.Muted}))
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
		ID: id + ":scroll", Sizing: gui.FixedFit, Width: at.Width, Color: c.Bg, ColorBorder: line, SizeBorder: look.ListingBorder.Border(), Radius: look.ListingRadius.Radius(), Padding: look.Pad(look.ListingPadY, look.ListingPadX),
		Scrollable: true, ScrollMode: gui.ScrollHorizontalOnly, Clip: true, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: label}, Content: []gui.View{content},
	}
	if framed {
		cfg.Radius = gui.NoRadius
		if cfg.Color = gui.ColorTransparent; line == c.Border {
			cfg.ColorBorder = gui.ColorTransparent
		}
	}
	if tall {
		cfg.ScrollMode, cfg.MaxHeight = gui.ScrollBoth, at.tall()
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
		return at.column(look.SpaceXS, append([]gui.View{at.Text("No differences between “"+before+"” and “"+after+"”.", Ink{Color: c.Muted})}, cut...)...)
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
		return at.fit(look.SpaceS, at.Silent(sign, Ink{Color: c.Muted, Mono: true}, false), at.In(at.Width-look.SpaceXL.Px()).Line(label, Ink{Color: c.Muted}, ""))
	}
	var out []gui.View
	if split {
		in := at.In((at.Width - look.SpaceL.Px()) / 2)
		out = append(out, gui.Row(bare(gui.ContainerCfg{Spacing: look.SpaceL.Gap(), Content: []gui.View{
			in.sized(in.Width, in.column(look.SpaceXS, head(in, "−", before), in.scrolled(id+":left", before, in.painted(id+":left", s.left), all, false))),
			in.sized(in.Width, in.column(look.SpaceXS, head(in, "+", after), in.scrolled(id+":right", after, in.painted(id+":right", s.right), all, false))),
		}})))
	} else {
		half := at.In(at.Width/2 - look.SpaceM.Px())
		out = append(out, at.fit(look.SpaceXL, head(half, "−", before), head(half, "+", after)), at.scrolled(id+":both", before+" "+after, at.painted(id+":both", s.both), all, false))
	}
	if s.more > 0 {
		out = append(out, at.Text(list.Count(s.more)+" more lines not shown", Ink{Color: c.Muted}))
	}
	if s.gaps || all {
		says := "Show unchanged lines"
		if all {
			says = "Show only changes"
		}
		out = append(out, at.asLink(id+":all", says, gui.AccessStateNone, func(w *gui.Window) {
			at.Memory().SetShowAll(b.Key, !all)
			w.InvalidateLayout()
		}))
	}
	return at.column(look.SpaceXS, append(out, cut...)...)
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
	width := max(at.Width-inset(look.ListingPadX, look.ListingBorder), s.layout.Width)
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
