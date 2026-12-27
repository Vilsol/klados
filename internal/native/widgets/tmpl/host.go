package tmpl

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/timeline"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/events"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// Host blocks: what klados itself knows of an object (PLUGIN_UI.md 4.15). They
// read through Options.Site; what they decide is in internal/ui/detail.
func init() {
	Register("metadata", func(at Place, b *panelview.Block) gui.View {
		return at.host(b.Key, "metadata", "Metadata of ", "", b.V.(*model.BlockMetadata).For, Place.metadata)
	})
	Register("overview", func(at Place, b *panelview.Block) gui.View { return at.overview(b.Key, b.V.(*model.BlockOverview)) })
	Register("related", func(at Place, b *panelview.Block) gui.View {
		return at.host(b.Key, detail.Related, "Related to ", "", b.V.(*model.BlockRelated).For, Place.related)
	})
	Register("events", func(at Place, b *panelview.Block) gui.View {
		d := b.V.(*model.BlockEvents)
		if d.Query != nil {
			return at.eventsOfMany(b.Key, d)
		}
		return at.host(b.Key, detail.Events, "Events of ", "", d.For, func(at Place, id string, h *hosted) []gui.View { return at.events(id, h, d) })
	})
	Register("codeSource", func(at Place, b *panelview.Block) gui.View {
		d := b.V.(*model.BlockCode)
		path := ""
		if d.SourcePath != nil {
			path = ": " + panelview.Plain(*d.SourcePath)
		}
		return at.host(b.Key, detail.Code, "", path, d.Source, func(at Place, id string, h *hosted) []gui.View { return at.source(id, h, b, d) })
	})
}

type hostKey struct {
	k, block string
	to       realtime.ObjectRef
}

// hosted is a host block of the panel.
type hosted struct {
	// Host is nil for a block that is about no one object.
	*detail.Host
	id    string
	frame uint64
	// What the user chose: only warnings, and the annotations shown in full.
	warnings bool
	open     map[string]bool
	// fell: the cluster went away, and what could not be read is to be read when
	// it is back.
	fell bool

	tool   Tool // of a block that has one, once it was opened
	start  string
	close  context.CancelFunc
	locked string           // why its object cannot be edited
	text   *model.BlockCode // of an object that is only read

	// Of the events of many objects: when they were, and the range that is chosen.
	time   *timeline.View
	when   *events.Timeline
	chosen events.Range
}

// eventsOfMany are those that the host's query finds.
func (at Place) eventsOfMany(k string, d *model.BlockEvents) gui.View {
	p, muted := at.Panel, Ink{Size: small(), Color: at.Colors.Muted}
	if refused := p.opt.Site.View(events.GVR); refused != "" {
		return at.Text(because("Not available", refused), muted)
	}
	_, q, err := panelview.ReadQuery(d.Query)
	if err != nil {
		return at.Text(because("Not available", err.Error()), muted)
	}
	key := hostKey{k: k, block: detail.Events}
	h, id := p.hosts[key], at.ID(k)
	if h == nil {
		h = &hosted{open: map[string]bool{}, Host: p.opt.Site.OpenEvents(p.ctx, q, func() { p.w.InvalidateLayout() })}
		h.time = timeline.New(timeline.Options{ID: id + ":time", Now: at.Now, OnEnter: func(*gui.Window) {}, OnRange: func(w *gui.Window, r events.Range) {
			h.chosen = r
			w.InvalidateLayout()
		}})
		p.hosts[key] = h
	}
	h.Ask(q)
	h.Start(p.ctx)
	h.frame, h.id = p.frame, id
	label := "Events of " + panelview.Plain(panelview.Or(d.About, ""))
	return at.group(gui.ContainerCfg{ID: id, Spacing: look.SpaceL.Gap(), A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: label}},
		append([]gui.View{at.Text(label, muted)}, at.events(id, h, d)...)...)
}

// host draws a block about an object once there is one, and keeps it when the
// cluster or the object goes away.
func (at Place) host(k, block, before, after string, ref *model.Ref, draw func(at Place, id string, h *hosted) []gui.View) gui.View {
	p, muted := at.Panel, Ink{Size: small(), Color: at.Colors.Muted}
	to, own, refused := p.opt.Site.Allowed(block, ref)
	if refused != "" {
		return at.Text(because("Not available", refused), muted)
	}
	h := p.host(hostKey{k, block, to})
	phase, message := h.State()
	switch {
	case h.Object.Record != nil:
	case phase == detail.Loading:
		return at.skeleton(block, k)
	default:
		return at.Text(because("Not available", detail.Absent(phase, message, to.Name)), muted)
	}
	id := at.ID(k)
	h.id = id
	label := before + panelview.Plain(to.Name) + after
	body := draw(at, id, h)
	var content []gui.View
	if !own || block == detail.Terminal || h.tool != nil {
		// klados' own word on what is shown: a title of the template may name
		// another object, or another pod than the one that a shell opens in.
		caption := []gui.View{at.Text(label, muted)}
		if block == detail.YAML && h.tool != nil {
			caption = []gui.View{at.wrap(look.SpaceL, at.Line(label, muted, ""), at.Line(leavesYAML, muted, ""))}
		}
		content = append(content, caption...)
	}
	if notice := detail.Notice(phase, message, to.Name); notice != "" && !(own && p.opt.Said) {
		content = append(content, at.group(gui.ContainerCfg{ID: id + ":notice", A11YRole: gui.AccessRoleGroup}, at.Text(notice, Ink{Size: small(), Color: at.Colors.Tones[list.Warn].Text})))
	}
	return at.group(gui.ContainerCfg{ID: id, Spacing: look.SpaceL.Gap(), A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: label}}, append(content, body...)...)
}

// host is what follows the object of a host block, from now on.
func (p *Panel) host(key hostKey) *hosted {
	h := p.hosts[key]
	if h == nil {
		h = &hosted{Host: p.opt.Site.Open(p.ctx, key.block, key.to, func() { p.w.InvalidateLayout() }), open: map[string]bool{}}
		p.hosts[key] = h
	}
	h.Start(p.ctx)
	h.frame = p.frame
	return h
}

// overview is what the model says of the object, with the owners of its owner
// once they are read.
func (at Place) overview(k string, d *model.BlockOverview) gui.View {
	var parts []gui.View
	if d.Owner != nil {
		owners := []detail.Owner{{Kind: panelview.Or(d.Owner.Kind, ""), Ref: realtime.ObjectRef{Name: d.Owner.Name, Namespace: panelview.Or(d.Owner.Namespace, "")}}}
		if panelview.Or(d.Owner.Served, true) {
			owners[0].Ref.GVR = panelview.Or(d.Owner.Gvr, "")
		}
		if to, _, refused := at.Panel.opt.Site.Allowed("overview", d.For); refused == "" {
			owners[0].Ref.Context = to.Context
			if h := at.Panel.host(hostKey{k, "overview", to}); len(h.Owners) > 0 {
				owners = h.Owners
			}
		}
		parts = at.owners(at.ID(k), owners)
	}
	fields := memo(at, d, "fields", func() *model.BlockFields {
		f := &model.BlockFields{K: d.K, T: "fields"}
		for _, i := range d.Items {
			f.Items = append(f.Items, model.BlockFieldsItemsElem{Label: i.Label, Value: i.Value})
		}
		return f
	})
	return at.column(look.SpaceL, append(parts, at.markedFields(at.ID(k), fields, func(i int) string { return panelview.Or(d.Items[i].Plugin, "") }))...)
}

// Rest stops what the panel reads by itself, for as long as nobody looks at it:
// View goes on with it. What it showed stays.
func (p *Panel) Rest() {
	clear(p.secrets)
	for _, h := range p.hosts {
		h.Stop()
		if h.tool != nil {
			h.tool.Rest(true)
		}
	}
	for _, v := range p.views {
		v.rest()
	}
}

// Stop shadows that of a Host that may not be there.
func (h *hosted) Stop() {
	if h.Host != nil {
		h.Host.Stop()
	}
}

func (h *hosted) end() {
	if h.Stop(); h.tool != nil {
		h.close()
	}
}

// Settled says whether everything that the last View began to read is there,
// or known not to come.
func (p *Panel) Settled() bool {
	if p.model == nil {
		return false
	}
	for _, h := range p.hosts {
		if !h.settled() {
			return false
		}
	}
	for _, v := range p.views {
		if v.frame == p.frame && v.l.T.Body() <= list.BodyLoading {
			return false
		}
	}
	for _, l := range p.longs {
		if l.Busy() {
			return false
		}
	}
	return true
}

func (h *hosted) settled() bool {
	if h.Host == nil {
		return true
	}
	if phase, _ := h.State(); h.Object.Record == nil {
		return phase != detail.Loading
	}
	is := func(r detail.Rest) bool { return r.Known || r.Now(h.Down()).Label != "" }
	for _, g := range h.Related {
		if !is(g.Rest) {
			return false
		}
	}
	return h.Total > 0 || h.Block() != detail.Events || is(h.EventsRest)
}

// pressed is a button that looks like a link, on one line.
func (at Place) pressed(id, label, more string, off string, do func(*gui.Window)) gui.View {
	ink := Ink{Size: small(), Color: at.Colors.Link}
	if off != "" {
		ink.Color, more = at.Colors.Fg, off
	}
	return Press{ID: id, Role: gui.AccessRoleButton, Says: label, More: more, Off: off != "", Hot: at.Colors.Hover, Radius: look.BadgeRadius.Px(), Padding: look.Pad(look.SpaceXXS, look.SpaceXS), Do: do}.
		View(at, at.In(at.Width-2*look.SpaceXS.Px()).Silent(label, ink, false))
}

func (at Place) opens(id, label, more string, to realtime.ObjectRef) gui.View {
	open := at.Handlers().Open
	if open == nil {
		return at.Line(label, Ink{Size: small()}, more)
	}
	return at.pressed(id, label, more, "", func(w *gui.Window) { open(w, refTo(to)) })
}

func refTo(to realtime.ObjectRef) *model.Ref {
	return &model.Ref{Gvr: &to.GVR, Namespace: &to.Namespace, Name: to.Name}
}

func (at Place) wrap(gap *look.Length, content ...gui.View) gui.View {
	return gui.Wrap(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: at.Width, Spacing: gap.Gap(), VAlign: gui.VAlignMiddle, Content: content}))
}

// owners is the line of those that own the object, one after the other.
func (at Place) owners(id string, owners []detail.Owner) []gui.View {
	if len(owners) == 0 {
		return nil
	}
	c := at.Colors
	line := []gui.View{at.fit(none, at.Line("Owners", Ink{Size: small(), Color: c.Muted}, ""))}
	for i, o := range owners {
		if i > 0 {
			line = append(line, at.Icon("chevron-right", "", look.IconSmall, c.Muted))
		}
		name, part := panelview.Plain(o.Kind+" "+o.Ref.Name), id+":owner"+strconv.Itoa(i)
		if o.Ref.GVR == "" {
			line = append(line, at.pressed(part, name, "", "This cluster does not serve "+panelview.Plain(o.Kind), nil))
			continue
		}
		where := o.Kind + "/"
		if o.Ref.Namespace != "" {
			where += o.Ref.Namespace + "/"
		}
		line = append(line, at.opens(part, name, panelview.Plain(where+o.Ref.Name), o.Ref))
	}
	return []gui.View{at.wrap(look.SpaceXS, line...)}
}

func (at Place) headed(title string) gui.View {
	return at.heading(title, at.Silent(title, Ink{Size: medium(), Bold: true}, true))
}

// longValue is how much of an annotation is shown at first.
const longValue = 120

func (at Place) metadata(id string, h *hosted) []gui.View {
	c, m := at.Colors, &h.Meta
	mono, muted := Ink{Size: small(), Mono: true}, Ink{Size: small(), Color: c.Muted}
	chips := func(texts []string) gui.View {
		items := make([]gui.View, len(texts))
		in := at.In(at.Width - inset(look.BadgePadX, look.BadgeBorder))
		for i, s := range texts {
			items[i] = gui.Row(bare(gui.ContainerCfg{
				Sizing: gui.FitFit, Color: at.boxFill(list.Neutral), ColorBorder: c.Border, SizeBorder: look.BadgeBorder.Border(), Radius: look.BadgeRadius.Radius(), Padding: look.Pad(look.BadgePadY, look.BadgePadX), A11YRole: gui.AccessRoleListItem,
				Content: []gui.View{in.fitted(panelview.Clean(s), mono)},
			}))
		}
		return at.items(id+":chips", "", look.SpaceS, items, rest{})
	}
	part := func(title string, content gui.View) gui.View {
		return at.column(look.SpaceS, at.headed(title), content)
	}

	out := at.owners(id, h.Owners)
	if len(m.Labels) == 0 {
		out = append(out, part("Labels", at.Text("No labels.", muted)))
	} else {
		texts := make([]string, len(m.Labels))
		for i, l := range m.Labels {
			texts[i] = l.Key + "=" + l.Value
		}
		out = append(out, part("Labels", chips(texts)))
	}
	if len(m.Annotations) == 0 {
		out = append(out, part("Annotations", at.Text("No annotations.", muted)))
	} else {
		keys := min(at.Width/3, look.Px(256))
		rows := make([]gui.View, len(m.Annotations))
		cell := func(width float32, content ...gui.View) gui.View {
			return gui.Column(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: width, Padding: look.Pad(look.TablePadY, look.TablePadX), Spacing: look.SpaceXS.Gap(), A11YRole: gui.AccessRoleGridCell, Content: content}))
		}
		for i, a := range m.Annotations {
			in := at.In(at.Width - keys - 2*cellPad())
			text, more := panelview.Head(a.Value, maxText), []gui.View(nil)
			if len([]rune(a.Value)) > longValue {
				open, does, state := h.open[a.Key], "expand", gui.AccessStateNone
				if open {
					does, state = "collapse", gui.AccessStateExpanded
				} else {
					text = strings.TrimRight(string([]rune(a.Value)[:longValue]), " ") + " …"
				}
				more = append(more, at.fit(none, Press{ID: id + ":more-" + strconv.Itoa(i), Role: gui.AccessRoleButton, Says: does, State: state, Hot: c.Hover, Radius: look.BadgeRadius.Px(), Padding: look.Pad(look.SpaceXXS, look.SpaceXS), Do: func(w *gui.Window) {
					h.open[a.Key] = !open
					w.InvalidateLayout()
				}}.View(at, at.Silent(does, Ink{Size: small(), Color: c.Link}, false))))
			}
			rows[i] = at.column(none, gui.Row(bare(gui.ContainerCfg{A11YRole: gui.AccessRoleGroup, Content: []gui.View{
				cell(keys, at.In(keys-2*cellPad()).Text(a.Key, Ink{Size: small(), Mono: true, Color: c.Muted})), cell(at.Width-keys, append([]gui.View{in.Text(text, mono)}, more...)...),
			}})), at.line())
		}
		out = append(out, part("Annotations", at.group(gui.ContainerCfg{A11YRole: gui.AccessRoleGrid}, rows...)))
	}
	if len(m.Finalizers) > 0 {
		out = append(out, part("Finalizers", chips(m.Finalizers)))
	}
	return out
}

// fitted is a text as wide as it is, and wrapped if there is no room for that.
func (at Place) fitted(text string, k Ink) gui.View {
	if at.width(text, at.style(k)) <= at.Width {
		return at.fit(none, at.Line(text, k, ""))
	}
	return at.sized(at.Width, at.Text(text, k))
}

// ill is what is wrong with a list, for beside its title.
func (at Place) ill(id string, r detail.Rest) []gui.View {
	if r.Label == "" {
		return nil
	}
	return []gui.View{at.Tip(id, r.Message, at.stop(id, true, gui.ContainerCfg{}, at.labelled(r.Label, r.Label, Ink{Size: small(), Color: at.Colors.Tones[list.Warn].Text}, r.Message)))}
}

// high is the most a list of a host block takes before it scrolls inside
// itself.
func (at Place) high() float32 {
	if at.Panel.High > 0 {
		return at.Panel.High
	}
	return tableHeight()
}

func (at Place) related(id string, h *hosted) []gui.View {
	c := at.Colors
	muted := Ink{Size: small(), Color: c.Muted}
	out := at.owners(id, h.Owners)
	if len(h.Related) == 0 {
		return append(out, at.Text("No known child kinds for this resource.", muted))
	}
	found, settled := false, true
	var kinds []string
	var blocked []gui.View
	for i, g := range h.Related {
		rest := g.Rest.Now(h.Down())
		settled = settled && (rest.Known || rest.Blocked)
		if !rest.Unserved {
			kinds = append(kinds, g.GVR[strings.LastIndexByte(g.GVR, '.')+1:])
		}
		if rest.Blocked && !rest.Unserved {
			blocked = append(blocked, at.Text(g.GVR+": "+rest.Message, Ink{Size: small(), Color: c.Tones[list.Bad].Text}))
		}
		if len(g.Rows) == 0 {
			continue
		}
		found = true
		part := id + ":" + strconv.Itoa(i)
		title := fmt.Sprintf("%s (%s)", g.GVR, list.Count(g.Total))
		content := append([]gui.View{at.fit(none, at.headed(title))}, at.ill(part+":ill", rest)...)
		rows := at.virtual(part+":rows", len(g.Rows), func(i int) string { return g.Rows[i].UID }, func(i int) gui.View {
			row := g.Rows[i]
			name := row.Name
			if row.Namespace != "" {
				name = row.Namespace + "/" + name
			}
			return gui.Row(bare(gui.ContainerCfg{A11YRole: gui.AccessRoleListItem, Content: []gui.View{
				at.opens(part+":"+row.UID, panelview.Plain(name), "", realtime.ObjectRef{Context: at.Panel.opt.Site.Object.Context, GVR: g.GVR, Namespace: row.Namespace, Name: row.Name}),
			}}))
		})
		parts := []gui.View{at.wrap(look.SpaceM, content...), at.listOf(rows)}
		if n := g.Total - len(g.Rows); n > 0 {
			parts = append(parts, at.Text(list.Count(n)+" more not shown", muted))
		}
		out = append(out, at.column(look.SpaceS, parts...))
	}
	if !found {
		says := "Looking for owned objects…"
		if settled {
			says = "No owned objects found."
		}
		about := []gui.View{at.Text(says, muted)}
		if len(kinds) > 0 {
			about = append(about, at.Text("Klados looks for "+strings.Join(kinds, ", ")+" owned by this resource.", muted))
		}
		out = append(out, at.column(look.SpaceXS, about...))
	}
	return append(out, blocked...)
}

// virtual are n parts below each other of which those on the screen are built.
func (at Place) virtual(id string, n int, key func(int) string, row func(int) gui.View) gui.View {
	return noList{gui.VirtualList(gui.VirtualListCfg{
		ID: id, Sizing: gui.FillFit, MaxHeight: at.high(), Color: gui.ColorTransparent, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Padding: gui.PaddingNone, FocusDisabled: true, OverscanPx: rowHeight(),
		ItemCount: n, ItemKey: key, ItemView: func(i int, _ float32) gui.View { return row(i) },
	})}
}

type eventColumn struct {
	name  string
	width float32
}

// eventColumns are the columns of the table of events; the message has what the
// others leave.
var eventColumns = []eventColumn{{"Type", 92}, {"Reason", 128}, {"Message", 0}, {"Count", 52}, {"First seen", 84}, {"Last seen", 84}, {"Source", 128}}

// manyColumns are those of events that are about many objects.
var manyColumns = []eventColumn{{"Type", 92}, {"Reason", 128}, {"Object", 192}, {"Message", 0}, {"Count", 52}, {"Last seen", 84}}

// eventTable is how wide a panel is that has room for the table.
const eventTable = 720

func (at Place) events(id string, h *hosted, d *model.BlockEvents) []gui.View {
	c, muted := at.Colors, Ink{Size: small(), Color: at.Colors.Muted}
	rest := h.EventsRest.Now(h.Down())
	types := make([]string, len(d.Types))
	for i, t := range d.Types {
		types[i] = string(t)
	}
	all, many := h.Chosen(types...), d.Query != nil
	switch {
	case rest.Blocked:
		return []gui.View{at.Text(rest.Message, Ink{Size: medium(), Color: c.Tones[list.Bad].Text})}
	case len(all) == 0 && !rest.Known:
		return []gui.View{at.Text("Loading events…", muted)}
	case len(all) == 0:
		return []gui.View{at.Text("No events found.", muted)}
	}
	total, chosen, limit := len(all), all, panelview.Or(d.Limit, 0)
	if len(types) == 0 || many {
		total = h.Total
	}
	warnings := h.Chosen("Warning")
	compact := panelview.Or(d.Compact, false)
	var out []gui.View
	if many {
		newest := all[:min(len(all), limit)]
		h.when = events.TimelineOf(len(newest), func(i int) (time.Time, bool) { return newest[i].Last, newest[i].Warning }, at.Now(), h.when)
		if !compact {
			h.time.Set(h.when, h.chosen, h.when.Back(at.Now()))
			out = append(out, h.time.View(at.Panel.w))
		}
		during := func(of []detail.Event) (in []detail.Event) {
			for _, e := range of {
				if h.chosen.Has(e.Last, h.when) {
					in = append(in, e)
				}
			}
			return in
		}
		if !h.chosen.IsZero() {
			chosen, warnings = during(newest), during(warnings)
		}
	}
	if len(types) > 0 && types[0] != "Warning" {
		warnings = nil
	}
	if h.warnings && !compact {
		chosen = warnings
	}
	shown := chosen
	if limit > 0 && limit < len(chosen) {
		shown = chosen[:limit]
	}
	// How many there are of what is shown: of many objects only the newest were read.
	there := len(chosen)
	if many && h.chosen.IsZero() && !h.warnings {
		there = total
	}
	key := func(i int) string { return shown[i].UID }
	short := func() []gui.View {
		out := []gui.View{at.listOf(at.virtual(id+":rows", len(shown), key, func(i int) gui.View { return at.eventLine(id, &shown[i], many) }))}
		if n := there - len(shown); n > 0 {
			out = append(out, at.Text(list.Count(n)+" older not shown", Ink{Size: small(), Color: c.Muted}))
		}
		return out
	}
	if compact {
		return short()
	}
	says := counted(total, "event")
	if len(shown) < there {
		says += ", the newest " + strconv.Itoa(len(shown)) + " shown"
	}
	head := []gui.View{at.fit(none, at.Line(says, muted, ""))}
	if n := len(warnings); n > 0 || h.warnings {
		t, label, state := c.Tones[list.Warn], "Warnings "+strconv.Itoa(n), gui.AccessStateNone
		press := Press{ID: id + ":warnings", Role: gui.AccessRoleButton, Says: label, Border: c.Border, Hot: c.Hover, Do: func(w *gui.Window) {
			h.warnings = !h.warnings
			w.InvalidateLayout()
		}}.InRow()
		ink := Ink{Size: small(), Color: c.Muted}
		if h.warnings {
			state, press.Border, press.Color, ink.Color = gui.AccessStateSelected, t.Line, look.Over(t.Fill, c.Bg), t.Text
		}
		press.State = state
		head = append(head, press.View(at, at.Silent(label, ink, false)))
	}
	out = append(out, at.wrap(look.SpaceM, append(head, at.ill(id+":ill", rest)...)...))
	if at.Width < look.Px(eventTable) {
		return append(out, short()...)
	}

	columns := eventColumns
	if many {
		columns = manyColumns
	}
	widths := make([]float32, len(columns))
	left := at.Width - 2
	for i, col := range columns {
		widths[i] = look.Px(col.width)
		left -= widths[i]
	}
	cell := func(i int, content ...gui.View) gui.View {
		if widths[i] == 0 {
			return gui.Column(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: left, Padding: look.Pad(look.TablePadY, look.TablePadX), A11YRole: gui.AccessRoleGridCell, Content: content}))
		}
		return gui.Column(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: widths[i], Clip: true, Padding: look.Pad(look.TablePadY, look.TablePadX), A11YRole: gui.AccessRoleGridCell, Content: content}))
	}
	in := func(i int) Place { return at.In(max(widths[i], left*float32(1-min(int(widths[i]), 1))) - 2*cellPad()) }
	titles := make([]gui.View, len(columns))
	for i, col := range columns {
		titles[i] = cell(i, in(i).Line(col.name, Ink{Size: small(), Color: c.Muted}, ""))
	}
	rows := id + ":rows"
	table := gui.Column(bare(gui.ContainerCfg{
		ID: id + ":table", Focusable: true, ColorBorder: c.Border, SizeBorder: look.TableBorder.Border(), Radius: look.TableRadius.Radius(), Clip: true, A11YRole: gui.AccessRoleGrid, A11YCfg: gui.A11YCfg{A11YLabel: eventsLabel},
		OnKeyDown: at.scrollKeys(rows), AmendLayout: at.outline(id + ":table"),
		Content: []gui.View{
			gui.Row(bare(gui.ContainerCfg{A11YRole: gui.AccessRoleGroup, Color: c.Surface, Content: titles})), at.line(),
			at.virtual(rows, len(shown), key, func(i int) gui.View {
				e := &shown[i]
				reason, fill := Ink{Size: small(), Mono: true, Color: c.Muted}, gui.ColorTransparent
				if e.Warning {
					reason.Color, fill = c.Tones[list.Warn].Text, c.Tones[list.Warn].Fill.WithOpacity(0.35)
				}
				first := []gui.View{cell(0, in(0).eventType(e)), cell(1, in(1).Text(e.Reason, reason))}
				count := func(i int) gui.View { return cell(i, in(i).Line(list.Count(e.Count), Ink{Size: small()}, "")) }
				var rest []gui.View
				if many {
					rest = []gui.View{cell(2, in(2).about(id, e)), cell(3, in(3).message(id, e)), count(4), cell(5, in(5).moment(e.Last))}
				} else {
					rest = []gui.View{cell(2, in(2).message(id, e)), count(3), cell(4, in(4).moment(e.First)), cell(5, in(5).moment(e.Last)),
						cell(6, in(6).Line(panelview.Plain(e.Source), Ink{Size: small(), Color: c.Muted}, ""))}
				}
				return at.column(none, gui.Row(bare(gui.ContainerCfg{A11YRole: gui.AccessRoleGroup, Color: fill, Content: append(first, rest...)})), at.line())
			}),
		},
	}))
	return append(out, table)
}

// eventsLabel names the table, since the keyboard stops at it.
const eventsLabel = "Events"

func counted(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return list.Count(n) + " " + what
}

// scrollKeys scroll a list whose rows are no stops.
func (at Place) scrollKeys(id string) func(gui.EventCtx) {
	page := at.high() - 2*rowHeight()
	by := map[gui.KeyCode]float32{gui.KeyDown: rowHeight(), gui.KeyUp: -rowHeight(), gui.KeyPageDown: page, gui.KeyPageUp: -page, gui.KeyHome: -1e6, gui.KeyEnd: 1e6}
	return func(ctx gui.EventCtx) {
		if d, ok := by[ctx.Event.KeyCode]; ok && ctx.Event.Modifiers == 0 {
			ctx.Window.ScrollVerticalBy(id, -d)
			ctx.Consume()
		}
	}
}

func (at Place) eventType(e *detail.Event) gui.View {
	tone := "neutral"
	if e.Warning {
		tone = "warn"
	}
	return at.badge(e.Type(), tone, false, "", Ink{Size: small()})
}

func (at Place) moment(when time.Time) gui.View {
	if when.IsZero() {
		return at.Line("—", Ink{Size: small(), Color: at.Colors.Muted}, "")
	}
	return at.time(&model.ValueTime{At: &when}, "", Ink{Size: small(), Color: at.Colors.Muted})
}

// message is that of an event; the objects it names can be opened.
func (at Place) message(id string, e *detail.Event) gui.View {
	ink := Ink{Size: small()}
	if at.Handlers().Open == nil || len(e.Names) == 0 && e.Other == nil {
		return at.Text(panelview.Head(e.Message, maxText), ink)
	}
	var parts []gui.View
	from := 0
	say := func(to int) {
		if text := strings.TrimSpace(e.Message[from:to]); text != "" {
			parts = append(parts, at.fitted(text, ink))
		}
	}
	link := func(n *detail.Named) {
		parts = append(parts, at.opens(id+":"+e.UID+":"+strconv.Itoa(len(parts)), panelview.Plain(n.Text), "", n.Ref))
	}
	for i := range e.Names {
		n := &e.Names[i]
		say(n.From)
		link(n)
		from = n.To
	}
	say(len(e.Message))
	if e.Other != nil {
		link(e.Other)
	}
	return at.wrap(look.SpaceXXS, parts...)
}

// about is the object of an event.
func (at Place) about(id string, e *detail.Event) gui.View {
	if e.About.Ref.GVR == "" || at.Handlers().Open == nil {
		return at.Text(panelview.Plain(e.About.Text), Ink{Size: small()})
	}
	return at.opens(id+":"+e.UID+":about", panelview.Plain(e.About.Text), "", e.About.Ref)
}

// eventLine is an event where there is no room for the table.
func (at Place) eventLine(id string, e *detail.Event, many bool) gui.View {
	c := at.Colors
	reason := Ink{Size: small(), Mono: true}
	if e.Warning {
		reason.Color = c.Tones[list.Warn].Text
	}
	line := []gui.View{at.fit(none, at.eventType(e)), at.fit(none, at.Line(e.Reason, reason, ""))}
	if many {
		line = append(line, at.fit(none, at.about(id, e)))
	}
	return gui.Column(bare(gui.ContainerCfg{A11YRole: gui.AccessRoleListItem, Padding: gui.PadVH(look.SpaceS.Px(), 0), Spacing: look.SpaceXXS.Gap(), Content: []gui.View{
		at.wrap(look.SpaceM, line...), at.message(id, e), at.fit(none, at.moment(e.Last)),
	}}))
}
