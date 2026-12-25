package tmpl

import (
	"slices"
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

func init() {
	Register("text", func(at Place, b *panelview.Block) gui.View {
		d := b.V.(*model.BlockText)
		return at.Text(panelview.Head(panelview.Or(d.Text, ""), maxText), Ink{Size: medium, Color: at.tint(string(panelview.Or(d.Tone, "")), at.Colors.Fg)})
	})
	Register("markdown", func(at Place, b *panelview.Block) gui.View {
		d := b.V.(*model.BlockMarkdown)
		var out []gui.View
		if d.Doc != nil {
			out = append(out, at.rich(at.ID(b.Key), d.Doc))
		}
		return at.column(8, append(out, at.truncated(d.Truncated)...)...)
	})
	Register("callout", func(at Place, b *panelview.Block) gui.View { return at.callout(b, b.V.(*model.BlockCallout)) })
	Register("emptyState", func(at Place, b *panelview.Block) gui.View { return at.emptyState(b, b.V.(*model.BlockEmptyState)) })
	Register("fields", func(at Place, b *panelview.Block) gui.View { return at.fields(at.ID(b.Key), b.V.(*model.BlockFields)) })
	Register("stats", func(at Place, b *panelview.Block) gui.View { return at.stats(at.ID(b.Key), b.V.(*model.BlockStats)) })
	Register("section", func(at Place, b *panelview.Block) gui.View { return at.section(b.Key, b.V.(*model.BlockSection)) })
	// Without a parent that takes them apart (Place.Blocks).
	Register("group", func(at Place, b *panelview.Block) gui.View {
		return at.column(16, at.Blocks(b.V.(*model.BlockGroup).Blocks)...)
	})
	Register("repeat", func(at Place, b *panelview.Block) gui.View {
		return at.column(16, at.repeat(b.Key, b.V.(*model.BlockRepeat))...)
	})
	Register("tabs", func(at Place, b *panelview.Block) gui.View { return at.tabs(b.Key, b.V.(*model.BlockTabs)) })
	Register("columns", func(at Place, b *panelview.Block) gui.View { return at.columns(b.V.(*model.BlockColumns)) })
	Register("grid", func(at Place, b *panelview.Block) gui.View { return at.grid(b.V.(*model.BlockGrid)) })
	Register("card", func(at Place, b *panelview.Block) gui.View { return at.card(b.Key, b.V.(*model.BlockCard)) })
}

func (at Place) truncated(yes *bool) []gui.View {
	if !panelview.Or(yes, false) {
		return nil
	}
	return []gui.View{at.Text("The text is longer than shown here.", Ink{Color: at.Colors.Muted})}
}

// heading is a title that the headings of a screen reader list. The toolkit has
// no levels for them.
func (at Place) heading(says string, content ...gui.View) gui.View {
	return at.group(gui.ContainerCfg{A11YRole: gui.AccessRoleHeading, A11YCfg: gui.A11YCfg{A11YLabel: panelview.Clean(says)}}, content...)
}

// maxTitle bounds a text that names something.
const maxTitle = 1000

func title(s *string) string { return panelview.Head(panelview.Or(s, ""), maxTitle) }

// signs are the tones of a callout in a shape and a word, so that the colour is
// not all there is to tell them by.
var signs = map[list.Tone][2]string{
	list.OK: {"circle-check", "Success"}, list.Warn: {"triangle-alert", "Warning"}, list.Bad: {"circle-x", "Error"}, list.Info: {"info", "Information"},
}

func (at Place) callout(b *panelview.Block, d *model.BlockCallout) gui.View {
	tone := toneOf(string(panelview.Or(d.Tone, "")))
	color := at.tint(string(panelview.Or(d.Tone, "")), at.Colors.Fg)
	if tone == list.Neutral {
		color = at.Colors.Muted
	}
	sign := signs[tone]
	icon := panelview.Or(d.Icon, sign[0])
	in := at.In(at.Width - 26)
	var parts []gui.View
	if icon != "" {
		parts = append(parts, gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.NewPadding(2, 0, 0, 0), Content: []gui.View{at.Icon(icon, sign[1], 16, color)}})))
		in = in.In(in.Width - 24)
	}
	var body []gui.View
	if t := title(d.Title); t != "" {
		body = append(body, in.Text(t, Ink{Size: medium, Color: color, Bold: true}))
	}
	if d.BodyRich != nil {
		body = append(body, in.rich(at.ID(b.Key), d.BodyRich))
	} else if text := panelview.Or(d.Body, ""); text != "" {
		body = append(body, in.Text(panelview.Head(text, maxText), Ink{Size: medium}))
	}
	if actions := actionsBlock(b.Key, d.Actions...); actions != nil {
		body = append(body, in.Block(actions))
	}
	info := gui.ContainerCfg{A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: panelview.Clean(title(d.Title))}}
	if panelview.Or(d.Live, false) {
		info.A11YState = gui.AccessStateLive
	}
	return at.box(tone, info, append(parts, in.column(4, body...))...)
}

func (at Place) emptyState(b *panelview.Block, d *model.BlockEmptyState) gui.View {
	in := at.In(min(at.Width-32, 560))
	var body []gui.View
	if icon := panelview.Or(d.Icon, ""); icon != "" {
		body = append(body, at.Icon(icon, "", 24, at.Colors.Muted))
	}
	body = append(body, in.sized(in.Width, in.wrapped(title(d.Title), Ink{Size: medium, Bold: true}, gui.TextAlignCenter, "")))
	if text := panelview.Or(d.Body, ""); text != "" {
		body = append(body, in.sized(in.Width, in.wrapped(panelview.Head(text, maxText), Ink{Color: at.Colors.Muted}, gui.TextAlignCenter, "")))
	}
	if d.Action != nil {
		body = append(body, gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.NewPadding(8, 0, 0, 0), Content: []gui.View{in.Block(actionsBlock(b.Key, *d.Action))}})))
	}
	return at.group(gui.ContainerCfg{Padding: gui.NewPadding(24, 16, 24, 16), Spacing: gui.SpacingPx(4), HAlign: gui.HAlignCenter}, body...)
}

// empty is what a collection or a repeat without items shows.
func (at Place) empty(e model.Empty) []gui.View {
	switch e := e.(type) {
	case string:
		if e != "" {
			return []gui.View{at.Text(e, Ink{Color: at.Colors.Muted})}
		}
	case *panelview.Block:
		return []gui.View{at.Block(e)}
	}
	return nil
}

func (at Place) repeat(k string, d *model.BlockRepeat) []gui.View {
	id, n := at.ID(k), len(d.Items)
	seam := at.seam(k, id, n)
	entry := func(i int) []gui.View {
		blocks := at.Blocks(d.Items[i].Blocks)
		if i == seam && len(blocks) > 0 {
			blocks[0] = at.began(k, id, n, gui.FillFit, blocks[0])
		}
		return blocks
	}
	var out []gui.View
	if at.notes == nil {
		out = at.parts(id, n, -1, 16, entry)
	} else { // each block is a cell
		for i := range n {
			out = append(out, entry(i)...)
		}
	}
	if n == 0 {
		out = at.empty(d.Empty)
	}
	more := at.more(k, id, n, d.More, d.Next, "")
	if at.notes != nil {
		*at.notes = append(*at.notes, more...)
		return out
	}
	return append(out, more...)
}

func (at Place) fields(id string, d *model.BlockFields) gui.View {
	return at.markedFields(id, d, func(int) string { return "" })
}

// markedFields says of a field that a plugin added it, if plugin names one.
func (at Place) markedFields(id string, d *model.BlockFields, plugin func(i int) string) gui.View {
	item := func(i int, at Place, beside float32) gui.View {
		f := d.Items[i]
		part := id + ":f-" + partID(f.Label, i, func(j int) string { return d.Items[j].Label })
		label := title(&f.Label)
		in := at
		if beside > 0 {
			in = at.In(beside)
		}
		names := []gui.View{}
		if f.Help != nil {
			in = in.In(in.Width - 20)
			help := panelview.Clean(*f.Help)
			names = append(names, Press{
				ID: part + ":help", Role: gui.AccessRoleButton, Says: "Help", More: help, Width: 20, Height: 14, Sizing: gui.FixedFixed, Do: func(w *gui.Window) { w.SetFocus(part + ":help") },
			}.View(at, at.Icon("info", "", 12, at.Colors.Muted)))
		}
		about := panelview.Clean(panelview.Or(f.Help, ""))
		if from := panelview.Plain(plugin(i)); from != "" {
			about = "From the plugin " + from
			in = in.In(in.Width / 2)
			names = append(names, at.fit(6, in.Silent("Plugin "+from, Ink{Size: small, Color: at.Colors.Muted}, false)))
		}
		names = append([]gui.View{in.Silent(label, Ink{Color: at.Colors.Muted}, beside > 0)}, names...)
		cfg := bare(gui.ContainerCfg{ID: part, Sizing: gui.FillFit, Spacing: gui.SpacingPx(2), A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: panelview.Clean(label), A11YDescription: about}})
		value := valueOf(f.Value)
		if beside > 0 {
			cfg.Spacing = gui.SpacingPx(24)
			cfg.Content = []gui.View{at.sized(beside, at.row(0, append([]gui.View{in.sized(in.Width, names[0])}, names[1:]...)...)), at.sized(at.Width-beside-24, at.In(at.Width-beside-24).Value(part, value, label))}
			return gui.Row(cfg)
		}
		cfg.Content = []gui.View{at.fit(0, names...), at.Value(part, value, label)}
		return gui.Column(cfg)
	}
	switch panelview.Or(d.Layout, model.BlockFieldsLayoutGrid) {
	case model.BlockFieldsLayoutStack:
		if at.Width < 288 { // no room for both: as a grid of one column
			break
		}
		// The labels are as wide as the widest of them, up to a share.
		beside := memo(at, d, "labels", func() float32 {
			widest := float32(0)
			for _, f := range d.Items {
				w := at.width(title(&f.Label), at.style(Ink{}))
				if f.Help != nil {
					w += 20
				}
				widest = max(widest, w)
			}
			return min(widest+1, at.Width*0.45)
		})
		rows := make([]gui.View, len(d.Items))
		for i := range d.Items {
			rows[i] = item(i, at, beside)
		}
		return at.column(4, rows...)
	case model.BlockFieldsLayoutInline:
		at.Ink = Ink{Size: medium}
		parts := make([]gui.View, len(d.Items))
		for i := range d.Items {
			parts[i] = gui.Column(bare(gui.ContainerCfg{Sizing: gui.FitFit, MaxWidth: at.Width, Content: []gui.View{item(i, at, 0)}}))
		}
		return gui.Wrap(bare(gui.ContainerCfg{Spacing: gui.SpacingPx(32), Content: parts}))
	}
	columns := 1
	if at.Width >= 384 {
		columns = 2
	}
	if at.Width >= 672 {
		columns = 3
	}
	return at.cells(columns, 24, 12, func(i int, at Place) []gui.View { return []gui.View{item(i, at, 0)} }, len(d.Items))
}

// partID names a part that has no k: by its label, with its number when a
// sibling before it has the same.
func partID(label string, i int, labels func(int) string) string {
	n := 1
	for j := range i {
		if labels(j) == label {
			n++
		}
	}
	id := strings.ReplaceAll(panelview.Head(panelview.Plain(label), maxID), ":", ".")
	if n > 1 {
		id += "~" + strconv.Itoa(n)
	}
	return id
}

// surface is the background of a box here, and the place in it.
func (at Place) surface() (gui.Color, Place) {
	in := at
	in.Top, in.Raised = false, !at.Raised
	if at.Raised {
		return at.Colors.Bg, in
	}
	return at.Colors.Surface, in
}

func (at Place) stats(id string, d *model.BlockStats) gui.View {
	color, inside := at.surface()
	return at.group(gui.ContainerCfg{A11YRole: gui.AccessRoleGroup}, at.cells(columnsFor(at.Width, look.Room(112), 12, 1<<10), 12, 12, func(i int, cell Place) []gui.View {
		s := d.Items[i]
		part := id + ":s-" + partID(s.Label, i, func(j int) string { return d.Items[j].Label })
		in := inside.In(cell.Width - 26)
		in.Ink = Ink{Size: 22, Bold: true, Color: at.tint(string(panelview.Or(s.Tone, "")), gui.Color{})}
		label, value := title(&s.Label), valueOf(s.Value)
		if in.width(in.spoken(value), in.style(in.Ink)) > in.Width {
			in.Ink.Size = medium
		}
		content := []gui.View{in.Value(part, value, label)}
		says := label + " " + in.spoken(value)
		if s.Sub != nil {
			sub, ink := panelview.Head(*s.Sub, maxTitle), Ink{Color: at.Colors.Muted}
			text := in.spoken(value)
			if used := in.width(text, in.style(in.Ink)) + 6; used+in.width(sub, in.style(ink)) <= in.Width && value != nil && value.State == "" {
				content[0] = gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit, Spacing: gui.SpacingPx(6), VAlign: gui.VAlignBottom, Content: []gui.View{
					content[0], gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.NewPadding(0, 0, 4, 0), Content: []gui.View{in.In(in.Width-used).Line(sub, ink, "")}})),
				}}))
			} else {
				content = append(content, in.sized(in.Width, in.wrapped(sub, ink, gui.TextAlignCenter, "")))
			}
			says += " " + sub
		}
		name := in.wrapped(label, Ink{Color: at.Colors.Muted}, gui.TextAlignCenter, "")
		if s.OnClick != nil && at.Panel.actions.Can(s.OnClick) {
			ink := Ink{Color: at.Colors.Link}
			if at.Panel.actions.Off(s.OnClick) != "" {
				ink.Color = at.Colors.Muted
			}
			content = append(content, at.action(part+":label", s.OnClick, panelview.Clean(label), "", in.sized(min(in.Width, at.width(label, at.style(ink))+1), in.wrapped(label, ink, gui.TextAlignCenter, ""))))
		} else {
			content = append(content, in.sized(in.Width, name))
		}
		if s.Sparkline != nil {
			line := s.Sparkline
			content = append(content, in.Value(part+":line", &panelview.Value{
				Type: "sparkline", V: line, State: string(panelview.Or(line.State, "")), Error: string(panelview.Or(line.Error, "")), Tone: string(panelview.Or(line.Tone, "")), Tooltip: panelview.Or(line.Tooltip, ""),
			}, label))
		}
		return []gui.View{gui.Column(gui.ContainerCfg{
			ID: part, Sizing: gui.FillFill, Color: color, ColorBorder: at.Colors.Border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(8), Padding: gui.PadAll(12),
			Spacing: gui.SpacingPx(2), HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: panelview.Clean(says)}, Content: content,
		})}
	}, len(d.Items)))
}

// spoken is a value in the name of the tile around it.
func (at Place) spoken(v *panelview.Value) string {
	if v == nil {
		return "—"
	}
	switch v.State {
	case panelview.Pending:
		return "Loading"
	case panelview.Failed:
		return "Error"
	case panelview.Unavailable:
		return because("Not available", v.Error)
	case panelview.Empty:
		return or(v.Empty, "—")
	}
	text, _ := at.says(v)
	return text
}

func (at Place) section(k string, d *model.BlockSection) gui.View {
	c, m := at.Colors, at.Memory()
	id := at.ID(k)
	in := at
	in.Top, in.Raised = false, at.Top || at.Raised
	cfg := bare(gui.ContainerCfg{ID: id, Spacing: gui.SpacingPx(12), A11YRole: gui.AccessRoleNone})
	if at.Top {
		in = in.In(at.Width - 2*17)
		cfg.Color, cfg.ColorBorder, cfg.SizeBorder, cfg.Radius, cfg.Padding = c.Surface, c.Border, gui.BorderPx(1), gui.RadiusPx(8), gui.PadAll(16)
	}
	folds := panelview.Or(d.Collapsible, false)
	name := title(d.Title)
	headed := name != "" || folds
	if name == "" {
		name = "Details"
	}
	open := !folds || m.Open(k, !panelview.Or(d.Collapsed, false))
	ink := Ink{Size: medium, Bold: true}
	if at.Top {
		ink = Ink{Color: c.Muted, Bold: true}
	}
	shown := name
	if at.Top {
		shown = strings.ToUpper(name)
	}
	var head []gui.View
	if headed {
		cfg.A11YRole, cfg.A11YLabel, cfg.A11YDescription = gui.AccessRoleGroup, panelview.Clean(name), panelview.Clean(panelview.Or(d.Description, ""))
		text := func(at Place) gui.View { return at.Silent(shown, ink, true) }
		if folds {
			room := in.In(in.Width - 24)
			head = append(head, in.heading(name, in.fold(id, name, open, func() { m.SetOpen(k, !open) }, room.sized(min(room.Width, at.width(shown, at.style(ink))+1), text(room)))))
		} else {
			head = append(head, in.heading(name, text(in)))
		}
		in.Level = min(at.Level+1, 6)
	}
	if actions := actionsBlock(k, d.Actions...); actions != nil {
		end := model.BlockActionsAlignEnd
		actions.V.(*model.BlockActions).Align = &end
		if headed && in.Width >= 400 {
			head[0] = gui.Row(bare(gui.ContainerCfg{Spacing: gui.SpacingPx(16), VAlign: gui.VAlignMiddle, Content: []gui.View{head[0], in.In(in.Width / 2).Block(actions)}}))
		} else {
			head = append(head, in.Block(actions))
		}
	}
	if text := panelview.Or(d.Description, ""); text != "" {
		head = append(head, in.Text(panelview.Head(text, maxText), Ink{Color: c.Muted}))
	}
	if len(head) > 0 {
		cfg.Content = append(cfg.Content, in.column(4, head...))
	}
	if open {
		cfg.Content = append(cfg.Content, in.column(16, in.Blocks(d.Blocks)...))
	}
	return gui.Column(cfg)
}

// fold is the button that opens and closes a section or a card.
func (at Place) fold(id, says string, open bool, do func(), content ...gui.View) gui.View {
	state, arrow := gui.AccessStateNone, "chevron-right"
	if open {
		state, arrow = gui.AccessStateExpanded, "chevron-down"
	}
	return Press{
		ID: id + ":fold", Role: gui.AccessRoleButton, Says: panelview.Clean(says), State: state, Padding: gui.NewPadding(2, 2, 2, 0),
		Do: func(w *gui.Window) {
			do()
			w.InvalidateLayout()
		},
	}.View(at, append([]gui.View{at.Icon(arrow, "", 14, at.Colors.Muted)}, content...)...)
}

func (at Place) tabs(k string, d *model.BlockTabs) gui.View {
	if len(d.Tabs) == 0 {
		return at.fit(0)
	}
	m, c := at.Memory(), at.Colors
	id := at.ID(k)
	if want := m.WantedTab(func(id string) bool {
		return slices.ContainsFunc(d.Tabs, func(t model.BlockTabsTabsElem) bool { return t.Id == id })
	}); want != "" {
		m.SetTab(k, want)
	}
	// The user's choice while there is that tab, else the first, as the host
	// does.
	active := max(slices.IndexFunc(d.Tabs, func(t model.BlockTabsTabsElem) bool { return t.Id == m.Tab(k) }), 0)
	tab := func(i int) string {
		return id + ":tab-" + partID(d.Tabs[i].Id, i, func(j int) string { return d.Tabs[j].Id })
	}
	choose := func(w *gui.Window, i int) {
		m.SetTab(k, d.Tabs[i].Id)
		w.SetFocus(tab(i))
		w.InvalidateLayout()
	}
	bar := make([]gui.View, len(d.Tabs))
	names := make([]string, len(d.Tabs))
	for i, t := range d.Tabs {
		in := at.In(min(at.Width, 320))
		label := title(&t.Label)
		names[i] = panelview.Clean(label)
		ink := Ink{Size: medium, Color: c.Muted}
		state, line := gui.AccessStateNone, gui.ColorTransparent
		if i == active {
			ink, state, line = Ink{Size: medium, Bold: true}, gui.AccessStateSelected, c.Accent
		}
		content := []gui.View{in.Silent(label, ink, false)}
		if badge := valueOf(t.Badge); badge != nil {
			names[i] += " " + in.spoken(badge)
			content = append(content, in.Value(tab(i)+":badge", badge, label))
		}
		n := len(d.Tabs)
		bar[i] = gui.Column(bare(gui.ContainerCfg{Sizing: gui.FitFit, Content: []gui.View{
			Press{
				ID: tab(i), Role: gui.AccessRoleTabItem, Says: names[i], State: state, Skip: i != active, Padding: gui.NewPadding(5, 11, 5, 11),
				Do: func(w *gui.Window) { choose(w, i) },
				Keys: func(ctx gui.EventCtx) {
					to, ok := map[gui.KeyCode]int{gui.KeyRight: (i + 1) % n, gui.KeyLeft: (i + n - 1) % n, gui.KeyHome: 0, gui.KeyEnd: n - 1}[ctx.Event.KeyCode]
					if ok && ctx.Event.Modifiers == gui.ModNone {
						choose(ctx.Window, to)
						ctx.Consume()
					}
				},
			}.View(in, content...),
			gui.Row(bare(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 2, Color: line})),
		}}))
	}
	body := []gui.View{at.skeleton("tabs", k+":"+d.Tabs[active].Id)}
	if chosen := d.Tabs[active]; chosen.Blocks != nil {
		body = at.Blocks(chosen.Blocks)
		delete(at.Panel.asked, k)
	} else if at.Panel.asked[k] != chosen.Id {
		at.Panel.asked[k] = chosen.Id
		if ask := at.Handlers().SelectTab; ask != nil {
			at.Window.QueueCommand(func(*gui.Window) { ask(k, chosen.Id) })
		}
	}
	return at.column(16,
		at.column(0,
			gui.Wrap(bare(gui.ContainerCfg{A11YRole: gui.AccessRoleTab, Content: bar})),
			gui.Row(bare(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 1, Color: c.Border}))),
		at.group(gui.ContainerCfg{ID: id + ":panel", Spacing: gui.SpacingPx(16), A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: names[active]}}, body...),
	)
}

// beside is the width from which columns, and the sides of a diff, stand beside
// each other.
const beside = 640

func (at Place) columns(d *model.BlockColumns) gui.View {
	// The width of the panel counts, as on the web, not that of the place.
	if at.panelWidth() < beside {
		var out []gui.View
		for _, col := range d.Columns {
			out = append(out, at.Blocks(col.Blocks)...)
		}
		return at.column(16, out...)
	}
	share := func(c model.BlockColumnsColumnsElem) float32 {
		return float32(min(max(c.Width, 1), 4))
	}
	all := float32(0)
	for _, col := range d.Columns {
		all += share(col)
	}
	out := make([]gui.View, len(d.Columns))
	for i, col := range d.Columns {
		in := at.In((at.Width - 16*float32(len(d.Columns)-1)) * share(col) / all)
		out[i] = in.sized(in.Width, in.column(16, in.Blocks(col.Blocks)...))
	}
	return gui.Row(bare(gui.ContainerCfg{Spacing: gui.SpacingPx(16), Content: out}))
}

func (at Place) panelWidth() float32 {
	if p := at.Panel; p.Width > 0 {
		return p.Width
	}
	return at.Panel.width
}

func (at Place) grid(d *model.BlockGrid) gui.View {
	wide := map[model.BlockGridMinWidth]float32{model.BlockGridMinWidthS: 192, model.BlockGridMinWidthL: 416}[panelview.Or(d.MinWidth, "")]
	if wide == 0 {
		wide = 288
	}
	columns := columnsFor(at.Width, wide, 12, 1<<10)
	cell := at.In((at.Width - float32(columns-1)*12) / float32(columns))
	var notes []gui.View
	cell.notes = &notes
	parts := cell.Blocks(d.Blocks)
	return at.column(12, append([]gui.View{at.cells(columns, 12, 12, func(i int, _ Place) []gui.View { return parts[i : i+1] }, len(parts))}, notes...)...)
}

func (at Place) card(k string, d *model.BlockCard) gui.View {
	c, m := at.Colors, at.Memory()
	id := at.ID(k)
	color, in := at.surface()
	in = in.In(at.Width - 26)
	in.Level = min(at.Level+1, 6)
	name := title(d.Title)
	folds, linked := panelview.Or(d.Collapsible, false), d.OnClick != nil && at.Panel.actions.Can(d.OnClick)
	open := !folds || m.CardOpen(k, !panelview.Or(d.Collapsed, false))
	turn := func() { m.SetCardOpen(k, !open) }
	room := in
	var head []gui.View
	if folds && linked { // the title keeps its click
		room = room.In(room.Width - 24)
		head = append(head, in.fold(id, "Details of "+name, open, turn))
	}
	if icon := panelview.Or(d.Icon, ""); icon != "" {
		room = room.In(room.Width - 24)
		head = append(head, at.Icon(icon, "", 16, c.Muted))
	}
	badge := valueOf(d.Badge)
	side, under := float32(0), false
	if badge != nil {
		in := room
		in.Ink.Size = small
		side = in.natural(badge) + 2
		if under = room.Width-side-8 < 128; under { // too little is left for the title
			side = min(side, room.Width)
		} else {
			room = room.In(room.Width - side - 8)
		}
	}
	ink := Ink{Size: medium, Bold: true}
	text := room.Silent(name, ink, true)
	switch {
	case linked:
		ink.Color = c.Link
		if at.Panel.actions.Off(d.OnClick) != "" {
			ink.Color = c.Muted
		}
		text = at.action(id+":title", d.OnClick, panelview.Clean(name), "", room.sized(min(room.Width, at.width(name, at.style(ink))+1), room.Silent(name, ink, true)))
	case folds:
		in := room.In(room.Width - 20)
		text = room.fold(id, name, open, turn, in.sized(min(in.Width, at.width(name, at.style(ink))+1), in.Silent(name, ink, true)))
	}
	titles := []gui.View{room.heading(name, text)}
	if d.Subtitle != nil {
		titles = append(titles, room.Text(title(d.Subtitle), Ink{Color: c.Muted}))
	}
	if under {
		titles = append(titles, room.In(side).Value(id+":badge", badge, name))
	}
	head = append(head, room.sized(room.Width, titles...))
	if badge != nil && !under {
		head = append(head, gui.Row(bare(gui.ContainerCfg{HAlign: gui.HAlignEnd, Content: []gui.View{room.In(side).Value(id+":badge", badge, name)}})))
	}
	content := []gui.View{gui.Row(bare(gui.ContainerCfg{Spacing: gui.SpacingPx(8), Content: head}))}
	if open {
		content = append(content, in.Blocks(d.Blocks)...)
		if actions := actionsBlock(k, d.Actions...); actions != nil {
			content = append(content, in.Block(actions))
		}
	}
	return gui.Column(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFill, Color: color, ColorBorder: c.Border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(8), Padding: gui.PadAll(12), Spacing: gui.SpacingPx(12),
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: panelview.Clean(name)}, Content: content,
	})
}
