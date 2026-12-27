package tmpl

import (
	"context"
	"reflect"
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	rows "github.com/Vilsol/klados/internal/native/widgets/list"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

func init() {
	Register("viewTable", func(at Place, b *panelview.Block) gui.View { return at.viewTable(b.Key, b.V.(*model.BlockTable)) })
}

const (
	// A table over a view is as high as its rows, from viewLeast to viewMost of
	// them, and viewWaits without any.
	viewLeast, viewMost = 3, 12
	viewWaits           = 200
)

// viewed is a table over a view, for as long as its panel is open: the list of
// the app in a panel. It holds a View only while it is drawn.
type viewed struct {
	at    Place // of the last frame
	id, k string
	t     *panelview.ViewTable
	l     *rows.List
	side  *rows.Side
	src   backend.List // nil while nobody looks
	stop  context.CancelFunc
	asked backend.Query
	// search is as typed, sent what of it the list knows.
	search, sent string
	frame        uint64
}

func (at Place) viewTable(k string, d *model.BlockTable) gui.View {
	p, id := at.Panel, at.ID(k)
	type read struct {
		t   *panelview.ViewTable
		err error
	}
	r := memo(at, d, "view", func() read {
		t, err := panelview.NewViewTable(d)
		return read{t, err}
	})
	if r.err != nil {
		return at.failure(r.err)
	}
	if refused := p.opt.Site.View(r.t.GVR); refused != "" {
		return at.Text(because("Not available", refused), Ink{Size: small(), Color: at.Colors.Muted})
	}
	v := p.views[k]
	if v == nil || v.t.GVR != r.t.GVR || v.id != id {
		if v != nil {
			v.rest()
			v.l.Close()
		}
		v = at.newView(id, k, r.t)
		p.views[k] = v
	}
	v.at, v.frame = at, p.frame
	v.take(r.t)
	return v.view()
}

func (at Place) newView(id, k string, t *panelview.ViewTable) *viewed {
	v := &viewed{at: at, id: id, k: k, t: t, side: &rows.Side{Title: "Actions"}}
	o := list.Options{RowHeight: look.ListRow.Px(), Now: at.Panel.opt.Now, Layout: t.Layout(t.SortOf(at.Memory(), k)), Picking: list.PickNone, Query: func(s realtime.Sort, _ realtime.Filter) {
		v.t.SetSort(v.at.Memory(), k, s)
		v.ask()
	}}
	switch panelview.Or(t.Table.Select, "") {
	case model.BlockTableSelectMulti:
		o.Picking, o.Gutter = list.PickMany, look.ListCheckRoom.Px()
	case model.BlockTableSelectSingle:
		o.Picking = list.PickOne
	}
	l := rows.Options{ID: id, Label: v.label(), OnOpen: v.click, OnCell: v.onCell, Menu: v.menu, OnMenu: v.onMenu, Side: v.side}
	if panelview.Or(t.Table.Search, false) {
		l.Box = id + ":search"
	}
	v.l = rows.New(list.New(o), l)
	return v
}

func (v *viewed) label() string { return or(panelview.Clean(title(v.t.Table.Title)), "Table") }

// take goes on with what the template says now.
func (v *viewed) take(t *panelview.ViewTable) {
	if was := v.t; was != t {
		if v.t = t; !reflect.DeepEqual(was.Table.Columns, t.Table.Columns) {
			v.l.T.SetLayout(t.Layout(panelview.TableSort{}))
		}
	}
	v.l.SetLabel(v.label())
	if v.src != nil {
		v.ask()
		return
	}
	var ctx context.Context
	p := v.at.Panel
	ctx, v.stop = context.WithCancel(p.ctx)
	v.asked = v.query()
	v.src = p.opt.Site.Reads.OpenList(ctx, cluster.ContextID(p.opt.Site.Object.Context), t.GVR, v.asked, func() {
		if ctx.Err() == nil {
			v.l.Changed(p.w)
		}
	})
	v.src.LoadDetails() // its columns may be computed of them
	v.l.T.Resume(v.src)
}

func (v *viewed) query() backend.Query { return v.t.Ask(v.l.T.Sort(), v.l.T.Searched()) }

// ask has the view follow the template, the search and the order.
func (v *viewed) ask() {
	if q := v.query(); v.src != nil && !reflect.DeepEqual(q, v.asked) {
		v.asked = q
		v.src.SetQuery(q)
	}
}

// rest lets go of the View. What it showed stays for whoever comes back.
func (v *viewed) rest() {
	if v.src != nil {
		v.stop()
		v.src = nil
		v.l.Rest()
	}
}

func (v *viewed) view() gui.View {
	at, t, d := v.at, v.l.T, v.t.Table
	if v.search != v.sent {
		t.SetFilter(v.search)
	} else {
		v.search = t.Filter() // which the list can clear
	}
	v.sent = v.search
	v.actions()
	grid := v.l.Rows(at.Window)

	c, ground := at.Colors, at.Colors.Bg
	if at.Raised {
		ground = c.Surface
	}
	border := c.Border
	if at.Window.IsFocus(v.id + ":rows") {
		border = c.Accent
	}
	height, body := look.Px(viewWaits), t.Body()
	content := []gui.View{nil}
	switch {
	case body == list.BodyRows:
		height = v.l.Height(min(max(t.Total(), viewLeast), viewMost))
	case body == list.BodyEmpty && !t.Filtered():
		height = v.l.Height(0)
		empty := d.Empty
		if empty == nil {
			empty = "Nothing to show"
		}
		content = append(content, at.group(gui.ContainerCfg{Padding: look.PadAll(look.SpaceL)}, at.In(at.Width-inset(look.SpaceL, look.TableBorder)).empty(empty)...))
	}
	content[0] = gui.Column(bare(gui.ContainerCfg{Sizing: gui.FillFixed, Height: height, Content: []gui.View{grid}}))

	var search *string
	if panelview.Or(d.Search, false) {
		search = &v.search
	}
	out := at.tableHead(v.id, title(d.Title), v.label(), "", search, func(ctx gui.EventCtx) {
		v.l.Focus(ctx.Window)
		ctx.Consume()
		ctx.Window.InvalidateLayout()
	}, v.chooser())
	if why := t.Refused(); why != "" {
		out = append(out, at.Text(why, Ink{Color: c.Tones[toneError].Text}))
	}
	if bulk := at.bulk(v.id, d.BulkActions, t.PickedCount(), v.picked, t.Unpick); bulk != nil {
		out = append(out, bulk)
	}
	out = append(out, gui.Column(bare(gui.ContainerCfg{
		ID: v.id + ":grid", Sizing: gui.FillFit, Color: ground, ColorBorder: border, SizeBorder: look.TableBorder.Border(), Radius: look.TableRadius.Radius(), Clip: true, Content: content,
	})))
	if says := v.says(); says != nil {
		out = append(out, says)
	}
	if d.Footer != nil {
		out = append(out, at.Text(title(d.Footer), Ink{Color: c.Muted}))
	}
	return at.column(look.SpaceM, out...)
}

// says is how many rows there are, and what is not right with them, once that
// is known. A table without rows says the rest in their place.
func (v *viewed) says() gui.View {
	t, st := v.l.T, v.l.T.Status()
	if t.Body() != list.BodyRows && t.Body() != list.BodyEmpty {
		return nil
	}
	says, one := list.Count(t.Total())+" items", "1 item"
	if t.Filtered() {
		says, one = list.Count(t.Total())+" found", "1 found"
	}
	if t.Total() == 1 {
		says = one
	}
	ink := Ink{Color: v.at.Colors.Muted}
	if st.Label != "Live" {
		if says += " · " + st.Label; st.Message != "" {
			says += ": " + panelview.Plain(st.Message)
		}
		if st.Tone >= list.Warn {
			ink.Color = v.at.Colors.Tones[st.Tone].Text
		}
	}
	if t.Provisional() {
		says += " · in load order"
	}
	return v.at.group(gui.ContainerCfg{ID: v.id + ":count", A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive}, v.at.Text(says, ink))
}

func (v *viewed) chooser() gui.View {
	all := v.l.T.Layout()
	hides := len(all.Hidden) > 0
	for i := range v.t.Table.Columns {
		hides = hides || panelview.Or(v.t.Table.Columns[i].Hidden, false)
	}
	if !hides {
		return nil
	}
	columns := v.t.Columns()
	return v.at.chooser(v.id, len(columns), func(i int) string { return title(&v.t.Table.Columns[i].Label) }, func(i int) string { return columns[i] },
		func(i int) bool { return all.Shows(columns[i]) }, func(i int, on bool) { v.l.T.ShowColumn(columns[i], on) })
}

// actions makes room for the buttons of the rows: as many as leave most of it to
// the columns, and the menu of the row for the rest.
func (v *viewed) actions() {
	at, d := v.at, v.t.Table
	bar := actionBar{actions: d.RowActions, small: true, end: true, home: v.id + ":rows", menu: func(*gui.Window) {}}
	v.side.Width = 0
	if len(at.shown(d.RowActions)) == 0 {
		return
	}
	for bar.inline = 2; bar.inline > 0 && bar.room(at) > at.Width/3; bar.inline-- {
	}
	v.side.Width = bar.room(at) + 2*cellPad()
	if at.Panel.actions.Busy() {
		v.side.Width += look.Px(20) // the sign of what runs
	}
	in := at.In(v.side.Width - 2*cellPad())
	v.side.Row = func(key realtime.ObjectKey) gui.View {
		bar := bar
		bar.id, bar.more, bar.row = v.id+":do:"+key.UID, "More actions for "+panelview.Plain(key.Name), v.row(key)
		bar.menu = func(w *gui.Window) { v.l.OpenMenuOf(w, key) }
		return gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: v.side.Width, Padding: gui.NewPadding(0, cellPad(), 0, cellPad()), HAlign: gui.HAlignRight, Content: []gui.View{in.actions(bar)}}))
	}
}

// picked names the selected rows: also those that are not on the screen, so without
// a version.
func (v *viewed) picked() []services.ActionRow {
	keys := v.l.T.Picks()
	out := make([]services.ActionRow, len(keys))
	for i, key := range keys {
		out[i] = services.ActionRow{Namespace: key.Namespace, Name: key.Name, UID: key.UID}
	}
	return out
}

// row names the object of a row, as the version on screen.
func (v *viewed) row(key realtime.ObjectKey) *services.ActionRow {
	row := &services.ActionRow{Namespace: key.Namespace, Name: key.Name, UID: key.UID}
	if r := v.l.T.Row(key.UID); r != nil {
		row.Version = r.Record().Version
	}
	return row
}

// onClick is what a click on a row does, nil for nothing. The template's "open"
// without a place is the object of the row.
func (v *viewed) onClick(key realtime.ObjectKey) (a *model.Action, row *services.ActionRow) {
	if a = v.t.Table.OnRowClick; a == nil {
		return nil, nil
	}
	if a.Kind == model.ActionKindOpen && a.Ref == nil && a.In == nil && a.Confirm == nil {
		to := *a
		to.Ref = refTo(realtime.ObjectRef{GVR: v.t.GVR, Namespace: key.Namespace, Name: key.Name})
		a = &to
	} else {
		row = v.row(key)
	}
	if run := v.at.Panel.actions; !run.Can(a) || run.Off(a) != "" {
		return nil, nil
	}
	return a, row
}

func (v *viewed) click(_ *gui.Window, key realtime.ObjectKey) {
	v.l.T.SetOpened("") // nothing opens beside this list
	if a, row := v.onClick(key); a != nil {
		v.at.Panel.actions.RunRow(a, row)
	} else {
		v.l.T.PickSelected()
	}
}

// said is what a cell of a row says, and where it leads.
func (v *viewed) said(key realtime.ObjectKey, column string) panelview.Said {
	r, cell := v.l.T.Row(key.UID), v.t.Cells[column]
	if r == nil || cell == nil {
		return panelview.Said{}
	}
	return cell.Read(r.Record())
}

func (v *viewed) onCell(w *gui.Window, key realtime.ObjectKey, column string) bool {
	return v.follow(w, v.said(key, column))
}

func (v *viewed) follow(w *gui.Window, s panelview.Said) bool {
	h := v.at.Handlers()
	switch {
	case s.Ref != nil && h.Open != nil:
		h.Open(w, s.Ref)
	case s.URL != "" && h.External != nil:
		h.External(w, s.URL)
	default:
		return false
	}
	return true
}

// menu is that of a row: whatever can be done with it, also by a click. The ID of
// an item may not have a colon, or the toolkit does not find its action.
func (v *viewed) menu(key realtime.ObjectKey) []gui.MenuItemCfg {
	at, d := v.at, v.t.Table
	var items []gui.MenuItemCfg
	group := func(more ...gui.MenuItemCfg) {
		if len(items) > 0 && len(more) > 0 {
			items = append(items, gui.MenuSeparator())
		}
		items = append(items, more...)
	}
	var leads, copies, does []gui.MenuItemCfg
	named := false
	if a, _ := v.onClick(key); a != nil {
		leads = append(leads, gui.MenuItemText("click", panelview.Clean(title(&a.Label))))
	}
	for i, c := range v.t.Columns() {
		s := v.said(key, c)
		if s.Link {
			leads = append(leads, gui.MenuItemText("to-"+c, "Go to "+panelview.Head(s.Text, 60)))
		}
		if s.Copy != "" {
			named = named || s.Copy == key.Name
			copies = append(copies, gui.MenuItemText("copy-"+c, "Copy "+panelview.Clean(title(&d.Columns[i].Label))))
		}
	}
	if !named {
		copies = append(copies, gui.MenuItemText("name", "Copy name"))
	}
	run, row := at.Panel.actions, v.row(key)
	for i, a := range at.shown(d.RowActions) {
		label := panelview.Clean(title(&a.Label))
		switch why := run.Off(a); {
		case why != "":
			does = append(does, gui.MenuSubtitle(label+": "+why))
		case run.RunningRow(a, row):
			does = append(does, gui.MenuSubtitle(label+": running"))
		default:
			does = append(does, gui.MenuItemText("do-"+strconv.Itoa(i), label))
		}
	}
	group(leads...)
	group(does...)
	group(copies...)
	return items
}

func (v *viewed) onMenu(w *gui.Window, item string, key realtime.ObjectKey) {
	at := v.at
	what, which, _ := strings.Cut(item, "-")
	switch what {
	case "click":
		v.click(w, key)
	case "to":
		v.follow(w, v.said(key, which))
	case "name":
		at.Handlers().copy(w, key.Name)
	case "copy":
		at.Handlers().copy(w, v.said(key, which).Copy)
	case "do":
		if all, i := at.shown(v.t.Table.RowActions), atoi(which); i < len(all) {
			at.Panel.actions.RunRow(all[i], v.row(key))
		}
	}
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
