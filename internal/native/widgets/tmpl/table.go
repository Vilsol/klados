package tmpl

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

func init() {
	Register("table", func(at Place, b *panelview.Block) gui.View { return at.table(b.Key, b.V.(*model.BlockTable), "") })
	Register("conditions", func(at Place, b *panelview.Block) gui.View {
		d := b.V.(*model.BlockConditions)
		return at.table(b.Key, memo(at, d, "table", func() *model.BlockTable { return panelview.Conditions(d) }), "Conditions")
	})
}

const (
	// maxColumns is more than the host lets a table have.
	maxColumns = 32
	// nothingHere is the name of a cell that has nothing in it.
	nothingHere = "Nothing here"
	// maxBulk is how many rows an action takes at a time.
	maxBulk = 100
)

// The columns that are not the template's.
const (
	toSelect = "select"
	toOpen   = "open"
	toDo     = "do"
)

// grid is one frame of a table.
type grid struct {
	at    Place
	id    string
	k     string
	r     *panelview.Rows
	s     *panelview.TableState
	order []int
	label string
	// columns are the stops in a row: those of the template by their number.
	columns []string
	index   []int // of a column of the template, -1
	width   []float32
	// beside is how many of them stand beside each other; the others have a line
	// each below the row.
	beside int
	room   float32
}

func (at Place) table(k string, d *model.BlockTable, name string) gui.View {
	p, c, id := at.Panel, at.Colors, at.ID(k)
	r := memo(at, d, "rows", func() *panelview.Rows { return panelview.NewRows(d) })
	r.Asks = at.Handlers().OpenRows != nil
	s := p.tables[k]
	if s == nil {
		s = panelview.NewTableState()
		p.tables[k] = s
	}
	sort := r.SortOf(at.Memory(), k)
	g := &grid{at: at, id: id, k: k, r: r, s: s, label: or(panelview.Clean(title(d.Title)), or(name, "Table"))}
	g.order = memo(at, d, fmt.Sprintf("order %v %s", sort, s.Search), func() []int { return r.Order(s.Search, sort) })
	g.layout()
	g.follow()
	g.wants()
	g.wantsPage()

	out := g.head()
	if bulk := g.bulk(); bulk != nil {
		out = append(out, bulk)
	}
	if g.total() == 0 || len(g.columns) == 0 {
		empty := d.Empty
		if empty == nil {
			empty = "Nothing to show"
		}
		out = append(out, at.empty(empty)...)
	} else {
		out = append(out, g.body(sort))
	}
	muted := Ink{Color: c.Muted}
	if r.Paged() {
		out = append(out, g.pager()...)
	} else {
		missing := r.Missing()
		out = append(out, at.more(k, id, len(d.Rows), &missing, d.Next, ". Sorting and search see only the "+list.Count(len(d.Rows))+" rows here.")...)
	}
	if n := len(d.Columns) - maxColumns; n > 0 {
		out = append(out, at.Text(fmt.Sprintf("%s more columns not shown", list.Count(n)), muted))
	}
	if d.Footer != nil {
		out = append(out, at.Text(title(d.Footer), muted))
	}
	return at.column(look.SpaceM, out...)
}

// total is how many rows there are to search in.
func (g *grid) total() int {
	if g.r.Paged() {
		return panelview.Or(g.r.Table.Total, 0)
	}
	return len(g.r.Table.Rows)
}

// wantsPage asks the host for the page that the user wants.
func (g *grid) wantsPage() {
	turn := g.at.Handlers().Page
	if !g.r.Paged() || turn == nil {
		return
	}
	asked, key := g.at.Panel.asked, "page:"+g.k
	page := g.s.PageOf(g.at.Memory(), g.k)
	text := fmt.Sprintf("%+v", page)
	if last, ok := asked[key]; last != text && (ok || page != panelview.Page{}) {
		asked[key] = text
		g.at.Window.QueueCommand(func(*gui.Window) { turn(g.k, page) })
	}
}

// pager says which rows these are, and leads to the others.
func (g *grid) pager() []gui.View {
	at, w := g.at, g.r.Table.Window
	if w.Found <= w.Count {
		return nil
	}
	muted := Ink{Color: at.Colors.Muted}
	says := fmt.Sprintf("Rows %s to %s of %s", list.Count(w.Offset+1), list.Count(w.Offset+w.Count), list.Count(w.Found))
	line := []gui.View{gui.Row(bare(gui.ContainerCfg{ID: g.id + ":page", Sizing: gui.FitFit, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, Content: []gui.View{at.Line(says, muted, "")}}))}
	if at.Handlers().Page != nil {
		size := panelview.PageSize
		step := func(name, says, icon string, to int, off bool) {
			color := at.Colors.Fg
			if off {
				color = at.Colors.Thumb
			}
			line = append(line, Press{ID: g.id + ":" + name, Role: gui.AccessRoleButton, Says: says, Off: off, Hot: at.Colors.Hover, Radius: look.RowButtonRadius.Px(), Sizing: gui.FixedFixed, Width: look.Px(24), Height: look.Px(24), Do: func(w *gui.Window) {
				g.s.TurnTo(g.r, to)
				w.ScrollIndexIntoView(g.list(), 0)
				w.InvalidateLayout()
			}}.View(at, at.svg(icon, "", look.IconMedium, color)))
		}
		start, end := w.Offset <= 0, w.Offset+w.Count >= w.Found
		step("first", "First rows", firstIcon, 0, start)
		step("previous", "Previous rows", previousIcon, w.Offset-size, start)
		step("next", "Next rows", nextIcon, w.Offset+w.Count, end)
		step("last", "Last rows", lastIcon, (w.Found-1)/size*size, end)
	}
	return []gui.View{gui.Wrap(bare(gui.ContainerCfg{
		ID: g.id + ":pages", Sizing: gui.FixedFit, Width: at.Width, Spacing: look.SpaceXS.Gap(), VAlign: gui.VAlignMiddle, Content: line,
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Pages of " + g.label},
	}))}
}

func (g *grid) selects() bool {
	return g.multi() || panelview.Or(g.r.Table.Select, "") == model.BlockTableSelectSingle
}

func (g *grid) multi() bool {
	return panelview.Or(g.r.Table.Select, "") == model.BlockTableSelectMulti
}

func rowHeight() float32 { return look.TableRow.Px() }
func cellPad() float32   { return look.TablePadX.Px() }
func markWidth() float32 { return look.CheckSize.Px() + look.Px(20) }
func maxCell() float32   { return look.Px(384) }

// tableHeight is that past which a table scrolls inside itself.
func tableHeight() float32 { return look.Px(576) }

// lineOfText is the least width of texts that wrap: some words in every line.
func lineOfText() float32 { return look.Px(240) }

// layout is which columns there are, where, and how wide they are.
func (g *grid) layout() {
	at, d := g.at, g.r.Table
	g.room = at.Width - 2
	add := func(name string, index int, width float32) {
		g.columns, g.index, g.width = append(g.columns, name), append(g.index, index), append(g.width, width)
	}
	if g.multi() {
		add(toSelect, -1, markWidth())
	}
	if memo(at, d, fmt.Sprint("opens ", g.r.Asks), func() bool {
		for i := range d.Rows {
			if g.r.CanOpen(i) {
				return true
			}
		}
		return false
	}) {
		add(toOpen, -1, markWidth())
	}
	leads := len(g.columns)
	room := g.room - float32(leads)*markWidth()
	most := memo(at, d, "widths", func() []panelview.Width { return at.widths(g.r) })
	var names []string
	var index []int
	var widths []panelview.Width
	for i := range d.Columns[:min(len(d.Columns), maxColumns)] {
		if g.s.Shown(g.r, i) {
			names, index, widths = append(names, "c-"+g.r.Columns[i]), append(index, i), append(widths, most[i])
		}
	}
	// What runs takes room for its sign.
	if actions := memo(at, d, fmt.Sprint("actions ", at.Panel.actions.Busy()), func() (widest float32) {
		for i := range d.Rows {
			if len(d.Rows[i].Actions) > 0 {
				widest = max(widest, min(g.bar(i).room(at), maxCell()))
			}
		}
		return widest
	}); actions > 0 {
		names, index, widths = append(names, toDo), append(index, -1), append(widths, panelview.Width{Least: actions + 2*cellPad(), Natural: actions + 2*cellPad()})
	}

	beside, below := panelview.Beside(widths, room)
	least, natural := float32(0), float32(0)
	for _, i := range beside {
		least, natural = least+widths[i].Least, natural+widths[i].Natural
	}
	for _, i := range beside {
		width := widths[i].Natural
		if natural > room { // each gives what it can
			width = widths[i].Least
			if natural > least {
				width += (widths[i].Natural - width) * max(room-least, 0) / (natural - least)
			}
			width = min(width, room)
		}
		add(names[i], index[i], float32(math.Floor(float64(width))))
	}
	if g.beside = len(g.columns); natural < room {
		g.widen(leads, room-natural)
	}
	for _, i := range below {
		add(names[i], index[i], g.room)
	}
}

// widen gives what is left to the columns without a width of their own.
func (g *grid) widen(from int, left float32) {
	takes, share := g.auto, float32(0)
	if !slices.ContainsFunc(g.index[from:], func(i int) bool { return i >= 0 && g.auto(i) }) {
		takes = func(i int) bool { return i >= 0 }
	}
	for i := from; i < g.beside; i++ {
		if takes(g.index[i]) {
			share += g.width[i]
		}
	}
	for i := from; i < g.beside; i++ {
		if w := g.width[i]; takes(g.index[i]) {
			g.width[i] = float32(math.Floor(float64(w + left*w/share)))
		}
	}
}

func (g *grid) auto(column int) bool {
	return column >= 0 && panelview.ColumnWidths[panelview.Or(g.r.Table.Columns[column].Width, "")] == 0
}

// widths are what the columns of a table ask for, by the longest texts in them.
func (at Place) widths(r *panelview.Rows) []panelview.Width {
	const measured = 4
	at.Ink, at.Short = Ink{Size: look.TableText.Set()}, true
	in := at.In(maxCell())
	out := make([]panelview.Width, len(r.Table.Columns))
	for c := range out[:min(len(out), maxColumns)] {
		column := &r.Table.Columns[c]
		type cell struct{ row, long int }
		var longest []cell
		for row := range r.Names {
			long := utf8.RuneCountInString(panelview.ValueText(r.Cell(row, c)))
			if len(longest) < measured || long > longest[measured-1].long {
				longest = append(longest, cell{row, long})
				slices.SortStableFunc(longest, func(a, b cell) int { return b.long - a.long })
				longest = longest[:min(len(longest), measured)]
			}
		}
		head := at.width(title(&column.Label), at.style(Ink{Size: look.TableHeadText.Set(), Bold: true})) + look.Px(20)
		w := panelview.Width{Least: head, Natural: head}
		for _, l := range longest {
			v := r.Cell(l.row, c)
			natural := in.natural(v)
			w.Least, w.Natural = max(w.Least, in.least(v, natural)), max(w.Natural, natural)
		}
		w.Natural += 2*cellPad() + 1
		if own := panelview.ColumnWidths[panelview.Or(column.Width, "")]; own > 0 {
			w.Natural = look.Px(own)
		}
		w.Natural = min(w.Natural, maxCell())
		w.Least = min(w.Least+2*cellPad()+1, w.Natural)
		out[c] = w
	}
	return out
}

// least is how narrow a value can be that would like to be natural wide: a text
// of several lines has some words in each, and no more than three lines if it
// is a short one.
func (at Place) least(v *panelview.Value, natural float32) float32 {
	if v == nil || v.State != "" && v.State != panelview.Stale {
		return natural
	}
	flowing := func(n int, text func(int) string) (widest float32) {
		for i := range min(n, 20) {
			widest = max(widest, at.width(panelview.Head(text(i), maxTitle), at.style(Ink{Size: small(), Mono: true}))+look.Px(18))
		}
		return min(widest, natural)
	}
	switch d := v.V.(type) {
	case *model.ValueText:
		if panelview.Or(d.MaxLines, 1) == 1 {
			return natural
		}
		word := float32(0)
		style := at.style(Ink{Size: at.Ink.Size, Mono: panelview.Or(d.Mono, false)})
		for _, w := range strings.Fields(panelview.Head(panelview.Or(d.Text, ""), maxTitle)) {
			word = max(word, at.width(w, style))
		}
		return min(max(word, min(lineOfText(), natural/3)), natural)
	case *model.ValueProgress, *model.ValueMeter:
		return natural - look.GaugeWidth.Px() + leastGauge()
	case *model.ValueChips:
		if panelview.Or(d.Variant, "") == model.ValueChipsVariantSquare {
			return min(natural, 5*(look.SquareSize.Px()+look.SpaceXS.Px()))
		}
		return flowing(len(d.Items), func(i int) string { return d.Items[i].Text })
	case *model.ValueLabels:
		return flowing(len(d.Items), func(i int) string { return d.Items[i].Key + "=" + d.Items[i].Value })
	}
	return natural
}

// natural is about how wide a value is on one line.
func (at Place) natural(v *panelview.Value) float32 {
	if v == nil {
		return 0
	}
	measure := func(text string, mono bool) float32 {
		return at.width(panelview.Head(panelview.Clean(text), maxTitle), at.style(Ink{Size: at.Ink.Size, Mono: mono}))
	}
	switch v.State {
	case panelview.Pending, panelview.Failed, panelview.Unavailable:
		return look.Px(48)
	case panelview.Empty:
		return measure(v.Empty, false)
	}
	width, more := float32(0), float32(0)
	if v.Copy != nil {
		more = copyWidth() + look.SpaceXS.Px()
	}
	switch d := v.V.(type) {
	case *model.ValueText:
		width = measure(panelview.Or(d.Text, ""), panelview.Or(d.Mono, false))
	case *model.ValueBadge:
		width = measure(panelview.Or(d.Text, ""), false) + inset(look.BadgePadX, look.BadgeBorder) + 2
	case *model.ValueBool:
		text, _ := at.short(v)
		width = measure(text, false) + look.IconMedium.Px() + look.SpaceXS.Px()
	case *model.ValueProgress:
		width = look.GaugeWidth.Px() + look.SpaceM.Px() + measure(panelview.Or(d.Label, "In progress"), false)
	case *model.ValueMeter:
		width = look.GaugeWidth.Px() + look.SpaceM.Px() + measure(meterLabel(d), false)
	case *model.ValueSparkline:
		width = look.Px(160)
	case *model.ValueChips:
		for _, item := range d.Items[:min(len(d.Items), 20)] {
			if item.Ref != nil && item.Ref.Health != nil {
				width += look.DotSize.Px() + look.DotGap.Px()
			}
			if width += measure(item.Text, false) + inset(look.BadgePadX, look.BadgeBorder) + look.SpaceXS.Px(); panelview.Or(d.Variant, "") == model.ValueChipsVariantSquare {
				width = float32(len(d.Items)) * (look.SquareSize.Px() + look.SpaceXS.Px())
			}
		}
	case *model.ValueLabels:
		for _, item := range d.Items[:min(len(d.Items), 20)] {
			width += measure(item.Key+"="+item.Value, false) + inset(look.LabelPadX, look.LabelBorder) + look.LabelGap.Px()
		}
	case *model.ValueSecret:
		width = look.Px(160)
	case *model.ValueRef:
		if width = measure(at.words(v), false) + look.SpaceXS.Px(); d.Ref != nil && d.Ref.Health != nil {
			width += look.DotSize.Px() + look.DotGap.Px()
		}
	case *model.ValueTime:
		text := at.words(v)
		if at.Short && d.At != nil && panelview.Or(d.Format, model.ValueTimeFormatRelative) == model.ValueTimeFormatRelative {
			text, _ = panelview.Relative(*d.At, at.Now(), true)
		}
		width = measure(text, false) + 4
	default:
		width = measure(at.words(v), false) + look.SpaceXS.Px()
	}
	return width + more
}

// words is a value of any type as a text.
func (at Place) words(v *panelview.Value) string {
	if v.State == "" && slices.Contains(controls, v.Type) {
		return panelview.ValueText(v)
	}
	return at.spoken(v)
}

func (g *grid) bar(row int) actionBar {
	return actionBar{
		id: g.cell(row, toDo), actions: g.r.Table.Rows[row].Actions, inline: 2, small: true, end: true, more: "More actions for " + g.name(row),
	}
}

func (g *grid) cell(row int, column string) string {
	return g.id + ":r:" + g.r.Names[row] + ":" + column
}

// name is what a row is called: what its first column shows.
func (g *grid) name(row int) string {
	for _, i := range g.index {
		if i >= 0 {
			if text := panelview.ValueText(g.r.Cell(row, i)); text != "" {
				return panelview.Plain(panelview.Head(text, maxTitle))
			}
			break
		}
	}
	return fmt.Sprintf("row %d", row+1)
}

// follow keeps where the keyboard is in the rows, and gives it to the row that
// stands in the place of one that went.
func (g *grid) follow() {
	w := g.at.Window
	rest, in := strings.CutPrefix(w.FocusID(), g.id+":r:")
	if !in || len(g.order) == 0 {
		return
	}
	name, rest, _ := strings.Cut(rest, ":")
	column, _, _ := strings.Cut(rest, ":")
	if at := slices.Index(g.order, g.r.Find(name)); at >= 0 {
		g.s.Row, g.s.Index = name, at
		if slices.Contains(g.columns, column) {
			g.s.Column = column
		}
		return
	}
	row := g.order[min(g.s.Index, len(g.order)-1)]
	g.s.Row = g.r.Names[row]
	next := g.cell(row, g.stop(row))
	w.QueueCommand(func(w *gui.Window) {
		w.SetFocus(next)
		w.InvalidateLayout()
	})
}

// wants asks the host for the blocks of the open rows that lack them.
func (g *grid) wants() {
	asked, key := g.at.Panel.asked, "rows:"+g.k
	rows, lacks := g.s.Wanted(g.r)
	if !lacks {
		delete(asked, key)
		return
	}
	if all := strings.Join(rows, "\n"); asked[key] != all {
		asked[key] = all
		g.at.Window.QueueCommand(func(*gui.Window) { g.at.Handlers().OpenRows(g.k, rows) })
	}
}

// stop is the column where the keyboard is or comes to in a row.
func (g *grid) stop(row int) string {
	return g.columns[g.next(row, max(slices.Index(g.columns, g.s.Column), 0), -1)]
}

// has says whether a row has a cell in the n-th column: a line below it without
// a value is left out.
func (g *grid) has(row, n int) bool {
	if n < g.beside {
		return true
	}
	if g.index[n] < 0 {
		return g.bar(row).room(g.at) > 0
	}
	v := g.r.Cell(row, g.index[n])
	return v != nil && v.State != panelview.Empty
}

// next is the first column that way, from the n-th on, that a row has; there is
// always one to the left.
func (g *grid) next(row, n, step int) int {
	for ; n >= 0 && n < len(g.columns); n += step {
		if g.has(row, n) {
			return n
		}
	}
	return -1
}

func (g *grid) head() []gui.View {
	at, d, s := g.at, g.r.Table, g.s
	hides := slices.ContainsFunc(d.Columns, func(c model.TableColumn) bool { return panelview.Or(c.Hidden, false) })
	var search *string
	found := ""
	if panelview.Or(d.Search, false) && g.total() > 0 && (!g.r.Paged() || at.Handlers().Page != nil) {
		if search = &s.Search; s.Search != "" {
			n := len(g.order)
			if g.r.Paged() {
				n = d.Window.Found
			}
			found = fmt.Sprintf("%s of %s", list.Count(n), list.Count(g.total()))
		}
	}
	var chooser gui.View
	if hides {
		n := min(len(d.Columns), maxColumns)
		chooser = at.chooser(g.id, n, func(i int) string { return title(&d.Columns[i].Label) }, func(i int) string { return g.r.Columns[i] },
			func(i int) bool { return s.Shown(g.r, i) }, func(i int, on bool) { s.Show(g.r, i, on) })
	}
	return at.tableHead(g.id, title(d.Title), g.label, found, search, nil, chooser)
}

// tableHead is what stands above a table: its title, how many rows were found, the
// line to search in, if there is one, and the menu of its columns, if it hides
// any.
func (at Place) tableHead(id, name, label, found string, search *string, enter func(gui.EventCtx), chooser gui.View) []gui.View {
	if name == "" && search == nil && chooser == nil {
		return nil
	}
	const wide = 192
	var controls []gui.View
	room := float32(0)
	if search != nil {
		if found != "" {
			room += at.width(found, at.style(Ink{})) + look.SpaceM.Px()
			controls = append(controls, gui.Row(bare(gui.ContainerCfg{ID: id + ":found", Sizing: gui.FitFit, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, Content: []gui.View{at.Line(found, Ink{Color: at.Colors.Muted}, "")}})))
		}
		room += look.Px(wide)
		controls = append(controls, at.sized(min(look.Px(wide), at.Width-smallSide()-look.SpaceM.Px()), at.search(id+":search", "Search "+label, search, enter)))
	}
	if chooser != nil {
		room += smallSide() + look.SpaceM.Px()
		controls = append(controls, chooser)
	}
	in := at.In(at.Width - room - look.SpaceM.Px())
	if name != "" && in.Width < look.Px(128) {
		return []gui.View{at.Text(name, Ink{Size: medium()}), at.fit(look.SpaceM, controls...)}
	}
	return []gui.View{at.row(look.SpaceM, append([]gui.View{in.sized(in.Width, in.Text(name, Ink{Size: medium()}))}, controls...)...)}
}

// chooser is the menu of the n columns of a table.
func (at Place) chooser(id string, n int, label, name func(int) string, shown func(int) bool, show func(i int, on bool)) gui.View {
	c := at.Colors
	items := make([]choice, n)
	on := 0
	for i := range n {
		items[i] = choice{name: name(i), label: label(i), checks: true, on: shown(i)}
		items[i].do = func(*gui.Window) { show(i, !items[i].on) }
		if items[i].on {
			on++
		}
	}
	for i := range items {
		if items[i].on && on == 1 {
			items[i].off = "One column stays"
		}
	}
	return at.menu(Press{
		ID: id + ":columns", Role: gui.AccessRoleButton, Says: "Columns", Border: c.Border, Hot: c.Hover, Radius: look.SmallFieldRadius.Px(), Sizing: gui.FixedFixed, Width: smallSide(), Height: smallSide(),
	}, items, at.svg(columnsIcon, "", look.IconMedium, c.Fg))
}

// Of Lucide, but not in the vocabulary: columns-3, arrow-up-down, those of a
// pager and ellipsis.
const (
	columnsIcon  = `<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M9 3v18"/><path d="M15 3v18"/>`
	arrowsIcon   = `<path d="m21 16-4 4-4-4"/><path d="M17 20V4"/><path d="m3 8 4-4 4 4"/><path d="M7 4v16"/>`
	firstIcon    = `<path d="m17 18-6-6 6-6"/><path d="M7 6v12"/>`
	previousIcon = `<path d="m15 18-6-6 6-6"/>`
	nextIcon     = `<path d="m9 18 6-6-6-6"/>`
	lastIcon     = `<path d="m7 18 6-6-6-6"/><path d="M17 6v12"/>`
	ellipsisIcon = `<circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/><circle cx="5" cy="12" r="1"/>`
)

// search is a line that filters what is below it, where enter leads, if set.
func (at Place) search(id, says string, text *string, enter func(gui.EventCtx)) gui.View {
	return gui.Input(look.Typed(at.Colors, true, gui.InputCfg{
		ID: id, Text: *text, Placeholder: "Search", Sizing: gui.FillFit, A11YCfg: gui.A11YCfg{A11YLabel: says}, MaxLength: maxTitle,
		OnTextChanged: func(typed string, ctx gui.EventCtx) {
			*text = typed
			ctx.Window.InvalidateLayout()
		},
		OnEnter: enter,
		OnKeyDown: func(ctx gui.EventCtx) {
			if ctx.Event.KeyCode == gui.KeyEscape && *text != "" {
				*text = ""
				ctx.Consume()
				ctx.Window.InvalidateLayout()
			}
		},
	}))
}

func (g *grid) bulk() gui.View {
	if !g.selects() {
		return nil
	}
	picked := g.s.SelectedOf(g.r, g.order)
	return g.at.bulk(g.id, g.r.Table.BulkActions, len(picked), func() []services.ActionRow {
		out := make([]services.ActionRow, len(picked))
		for i, row := range picked {
			out[i].Key = string(g.r.Table.Rows[row].K)
		}
		return out
	}, g.s.Unselect)
}

// bulk is what can be done with n selected rows, which rows gives.
func (at Place) bulk(id string, actions []model.Action, n int, rows func() []services.ActionRow, clear func()) gui.View {
	c := at.Colors
	if n == 0 || len(actions) == 0 {
		return nil
	}
	count, blocked := list.Count(n)+" selected", ""
	if n > maxBulk {
		blocked = fmt.Sprintf("At most %d rows at a time", maxBulk)
	}
	in := at.In(at.Width - inset(look.SpaceM, look.TableBorder) - at.width(count, at.style(Ink{})) - look.Px(80))
	return gui.Wrap(bare(gui.ContainerCfg{
		ID: id + ":picked", Color: c.Hover, ColorBorder: c.Border, SizeBorder: look.TableBorder.Border(), Radius: look.TableRadius.Radius(), Padding: look.Pad(look.SpaceS, look.SpaceM), Spacing: look.SpaceM.Gap(), VAlign: gui.VAlignMiddle,
		Content: []gui.View{
			gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, Content: []gui.View{at.Line(count, Ink{}, "")}})),
			Press{ID: id + ":clear", Role: gui.AccessRoleButton, Says: "Clear", Border: c.Border, Hot: c.Bg, Do: func(w *gui.Window) {
				clear()
				w.InvalidateLayout()
			}}.InRow().View(at, at.Icon("x", "", look.IconSmall, c.Fg), at.Silent("Clear", Ink{}, false)),
			in.actions(actionBar{id: id + ":bulk", actions: actions, inline: 3, small: in.Width > look.Px(300), more: "More actions", blocked: blocked, rows: rows}),
		},
	}))
}

// list is the ID of what scrolls.
func (g *grid) list() string { return g.id + ":rows" }

// body is the header and the rows. Only the rows on the screen are built.
func (g *grid) body(sort panelview.TableSort) gui.View {
	at, c, s := g.at, g.at.Colors, g.s
	ground, inside := at.Colors.Bg, at
	inside.Top, inside.Raised = false, !at.Raised
	if at.Raised {
		ground = c.Surface
	}
	s.Index = min(s.Index, max(len(g.order)-1, 0))
	stop := -1
	if len(g.order) > 0 {
		if stop = slices.Index(g.order, g.r.Find(s.Row)); stop < 0 {
			stop = 0
		}
	}
	var titles, below []gui.View
	for i, column := range g.columns {
		if i < g.beside {
			titles = append(titles, g.title(i, sort))
		} else if column != toDo { // which has no name to show
			below = append(below, g.title(i, sort))
		}
	}
	head := []gui.View{gui.Row(bare(gui.ContainerCfg{Sizing: gui.FillFixed, Height: look.TableHead.Px(), Content: titles}))}
	if len(below) > 0 {
		head = append(head, gui.Wrap(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: g.room, Padding: gui.NewPadding(0, 0, look.SpaceXS.Px(), 0), Content: below})))
	}
	parts := []gui.View{gui.Column(bare(gui.ContainerCfg{A11YRole: gui.AccessRoleGroup, Content: head})), at.line()}
	if len(g.order) > 0 {
		parts = append(parts, at.scrolls(g.list(), ground, tableHeight()-look.TableHead.Px(), len(g.order), stop,
			func(i int) string { return g.r.Names[g.order[i]] },
			func(i int) gui.View { return g.row(i, i == stop, inside) },
			bare(gui.ContainerCfg{
				ID: g.cell(g.order[stop], g.stop(g.order[stop])), OnKeyDown: g.keys(stop, g.stop(g.order[stop])),
				A11YRole: gui.AccessRoleGridCell, A11YCfg: gui.A11YCfg{A11YLabel: nothingHere, A11YDescription: g.name(g.order[stop]) + ", out of sight"},
			}))...)
	}
	grid := gui.Column(bare(gui.ContainerCfg{ID: g.id + ":grid", A11YRole: gui.AccessRoleGrid, A11YCfg: gui.A11YCfg{A11YLabel: g.label}, Content: parts}))
	box := []gui.View{grid}
	if len(g.order) == 0 {
		box = append(box, at.group(gui.ContainerCfg{Padding: look.PadAll(look.SpaceL)}, at.In(at.Width-inset(look.SpaceL, look.TableBorder)).Text("No row matches the search", Ink{Color: c.Muted})))
	}
	return gui.Column(bare(gui.ContainerCfg{
		Color: ground, ColorBorder: c.Border, SizeBorder: look.TableBorder.Border(), Radius: look.TableRadius.Radius(), Clip: true, Content: box,
	}))
}

// scrolls are n rows under each other of which only those on the screen are
// built, no higher than high. While the one where the keyboard stops is out of
// sight, away stands in for it: its keys still work.
func (at Place) scrolls(id string, ground gui.Color, high float32, n, stop int, key func(int) string, row func(int) gui.View, away gui.ContainerCfg) []gui.View {
	built := false
	return []gui.View{noList{gui.VirtualList(gui.VirtualListCfg{
		ID: id, Sizing: gui.FillFit, MaxHeight: high, Color: ground, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Padding: gui.PaddingNone, FocusDisabled: true, OverscanPx: rowHeight(),
		ItemCount: n, ItemKey: key,
		ItemView: func(i int, _ float32) gui.View {
			built = built || i == stop
			return row(i)
		},
	})}, gui.ViewFunc(func(*gui.Window) gui.View {
		if built {
			return at.fit(none)
		}
		// Going there takes a few frames where the heights of the rows on the way
		// are not known.
		if p := at.Panel; p.reveal.list == id && p.now.Before(p.reveal.until) {
			at.Window.QueueCommand(func(w *gui.Window) { w.ScrollIndexIntoView(id, stop) })
		}
		away.Sizing, away.Focusable = gui.FixedFixed, true
		return gui.Row(away)
	})}
}

// goTo brings the i-th row of scrolls into sight, and gives it the keyboard.
func (at Place) goTo(w *gui.Window, id string, i int, focus string) {
	w.ScrollIndexIntoView(id, i)
	at.Panel.reveal = reveal{id, at.Now().Add(time.Second / 2)}
	w.SetFocus(focus)
	w.InvalidateLayout()
}

// noList is a VirtualList that is not one for a screen reader: its rows are
// those of a grid or a tree.
type noList struct{ gui.View }

func (l noList) GenerateLayout(w *gui.Window) gui.Layout {
	out := l.View.GenerateLayout(w)
	out.Shape.A11YRole = gui.AccessRoleNone
	return out
}

func (at Place) line() gui.View {
	return gui.Row(bare(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 1, Color: at.Colors.Border}))
}

func (g *grid) align(i int) gui.HorizontalAlign {
	if g.index[i] >= 0 {
		switch panelview.Or(g.r.Table.Columns[g.index[i]].Align, "") {
		case model.TableColumnAlignEnd:
			return gui.HAlignRight
		case model.TableColumnAlignCenter:
			return gui.HAlignCenter
		}
	}
	if g.columns[i] == toDo {
		return gui.HAlignRight
	}
	return gui.HAlignLeft
}

// title is the head of a column.
func (g *grid) title(i int, sort panelview.TableSort) gui.View {
	c := g.at.Colors
	in := g.at.In(g.width[i] - 2*cellPad())
	cfg := bare(gui.ContainerCfg{
		Sizing: gui.FixedFill, Width: g.width[i], Padding: gui.NewPadding(0, cellPad(), 0, cellPad()), HAlign: g.align(i), VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleGridCell,
	})
	if i >= g.beside {
		cfg.Sizing, cfg.Width, cfg.Height = gui.FitFixed, 0, look.Px(24)
	}
	ink := Ink{Color: c.Muted, Bold: true}
	switch g.columns[i] {
	case toSelect:
		n := len(g.s.SelectedOf(g.r, g.order))
		cfg.Content = []gui.View{in.box16(g.id+":all", "Select all rows", n > 0 && n == len(g.order), n > 0 && n < len(g.order), false, func(w *gui.Window) {
			g.s.SelectAll(g.r, g.order)
			w.InvalidateLayout()
		})}
	case toOpen:
		cfg.A11YLabel = "Details"
	case toDo:
		cfg.A11YLabel = "Actions"
	default:
		column := &g.r.Table.Columns[g.index[i]]
		name := title(&column.Label)
		if !g.r.Sortable[g.index[i]] || g.r.Paged() && g.at.Handlers().Page == nil {
			cfg.Content = []gui.View{in.Line(name, ink, "")}
			break
		}
		sign, tells := in.svg(arrowsIcon, "", look.IconSmall, c.Thumb), ""
		if sort.Column == column.Id {
			sign, tells = in.Icon("arrow-up", "", look.IconSmall, c.Muted), "sorted ascending"
			if sort.Desc {
				sign, tells = in.Icon("arrow-down", "", look.IconSmall, c.Muted), "sorted descending"
			}
		}
		text := in.In(in.Width - look.IconMedium.Px())
		cfg.Content = []gui.View{Press{ID: g.id + ":h-" + g.r.Columns[g.index[i]], Role: gui.AccessRoleButton, Says: panelview.Clean(name), Tells: tells, Height: look.Px(24), Sizing: gui.FitFixed, Do: func(w *gui.Window) {
			g.r.SetSort(g.at.Memory(), g.k, column.Id)
			w.InvalidateLayout()
		}}.View(in, text.Silent(name, ink, false), sign)}
	}
	return gui.Row(cfg)
}

// box16 is a check box.
func (at Place) box16(id, says string, on, some, skip bool, do func(*gui.Window)) gui.View {
	c := at.Colors
	cfg := bare(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: look.CheckSize.Px(), Height: look.CheckSize.Px(), Radius: look.CheckRadius.Radius(), SizeBorder: look.CheckBorder.Border(), ColorBorder: c.Muted, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle})
	state, icon := gui.AccessStateNone, ""
	switch {
	case on:
		state, icon = gui.AccessStateChecked, "check"
	case some:
		icon = "minus"
	}
	tells := ""
	if some {
		tells = "Some are selected"
	}
	if icon != "" {
		cfg.Color, cfg.ColorBorder = c.Fill, c.Fill
		cfg.Content = []gui.View{at.Icon(icon, "", look.IconSmall, gui.Hex(0xffffff))}
	}
	return Press{ID: id, Role: gui.AccessRoleCheckbox, Says: says, Tells: tells, State: state, Skip: skip, Sizing: gui.FixedFixed, Width: look.CheckSize.Px() + 4, Height: look.CheckSize.Px() + 4, Do: do}.View(at, gui.Row(cfg))
}

// click is what a click on a row does, nil for nothing.
func (g *grid) click(row int) *model.Action {
	run := g.at.Panel.actions
	if a := g.r.Table.Rows[row].OnClick; a != nil && run.Can(a) && run.Off(a) == "" {
		return a
	}
	return nil
}

func (g *grid) toggle(row int) {
	open := !g.s.Open(g.r, row)
	g.s.SetOpen(g.r, row, open)
	if tell := g.at.Handlers().OpenRows; tell != nil && !open {
		rows, _ := g.s.Wanted(g.r)
		tell(g.k, rows)
	}
}

// named is the room for the names of the lines below a row.
func (g *grid) named() (widest float32) {
	for n := g.beside; n < len(g.columns); n++ {
		if i := g.index[n]; i >= 0 {
			widest = max(widest, g.at.width(title(&g.r.Table.Columns[i].Label), g.at.style(Ink{}))+1)
		}
	}
	return min(widest, look.Px(112), g.room*2/5)
}

// whole is a value of a line below the row, where a text has room for all its lines.
func whole(v *panelview.Value) *panelview.Value {
	d, ok := v.V.(*model.ValueText)
	if !ok || panelview.Or(d.MaxLines, 1) != 1 {
		return v
	}
	text, lines := *d, 0
	text.MaxLines = &lines
	out := *v
	out.V = &text
	return &out
}

// row is the i-th on the screen, with what is open under it.
func (g *grid) row(i int, stop bool, inside Place) gui.View {
	at, c, s, r := g.at, g.at.Colors, g.s, g.r
	row := g.order[i]
	id := g.id + ":r:" + r.Names[row]
	chosen := g.selects() && s.Selected(r, row)
	open := s.Open(r, row)
	stopAt := g.stop(row)
	cells := make([]gui.View, 0, len(g.columns))
	for n, column := range g.columns {
		if !g.has(row, n) {
			continue
		}
		below := n >= g.beside
		at.Ink, at.Short = Ink{Size: look.TableText.Set()}, true
		in := at.In(g.width[n] - 2*cellPad())
		cell := id + ":" + column
		says, tells := "", ""
		var content []gui.View
		switch column {
		case toSelect:
			says = "Select " + g.name(row)
			content = append(content, in.box16(cell+":box", says, chosen, false, false, func(w *gui.Window) {
				s.Toggle(r, row)
				w.InvalidateLayout()
			}))
		case toOpen:
			if r.CanOpen(row) {
				says = "Details of " + g.name(row)
				state, icon := gui.AccessStateNone, "chevron-right"
				if open {
					state, icon = gui.AccessStateExpanded, "chevron-down"
				}
				content = append(content, Press{ID: cell + ":fold", Role: gui.AccessRoleButton, Says: says, State: state, Sizing: gui.FixedFixed, Width: look.Px(20), Height: look.Px(20), Do: func(w *gui.Window) {
					g.toggle(row)
					w.InvalidateLayout()
				}}.View(in, in.Icon(icon, "", look.IconMedium, c.Muted)))
			}
		case toDo:
			if bar := g.bar(row); bar.room(in) > 0 {
				says = "Actions"
				content = append(content, in.actions(bar))
			}
		default:
			name := title(&r.Table.Columns[g.index[n]].Label)
			tells = panelview.Plain(name)
			if below {
				label := in.In(g.named())
				content = append(content, label.sized(label.Width, label.Silent(name, Ink{Color: c.Muted}, true)))
				in = in.In(in.Width - label.Width - cellPad() - look.SpaceXS.Px()) // clear of the scroll bar
			}
			if v := r.Cell(row, g.index[n]); v != nil {
				if below {
					v = whole(v)
				}
				says = panelview.Head(panelview.Clean(in.words(v)), maxTitle)
				content = append(content, in.Value(cell+":v", v, name))
			}
		}
		cfg := bare(gui.ContainerCfg{
			ID: cell, Sizing: gui.FixedFit, Width: g.width[n], MinHeight: rowHeight(), Padding: look.Pad(look.TablePadY, look.TablePadX), HAlign: g.align(n), VAlign: gui.VAlignMiddle,
			Focusable: true, FocusSkip: !stop || column != stopAt, OnKeyDown: g.keys(i, column), AmendLayout: at.inline(cell),
			A11YRole: gui.AccessRoleGridCell, A11YCfg: gui.A11YCfg{A11YLabel: or(says, nothingHere), A11YDescription: tells}, Content: content,
		})
		if below && column != toDo {
			cfg.MinHeight, cfg.Padding, cfg.Spacing, cfg.HAlign, cfg.VAlign = 0, gui.PadVH(look.SpaceXXS.Px(), cellPad()), look.TablePadX.Gap(), gui.HAlignLeft, gui.VAlignTop
		}
		cells = append(cells, gui.Row(cfg))
	}
	line := cells
	if len(g.columns) > g.beside {
		line = append([]gui.View{gui.Row(bare(gui.ContainerCfg{Content: cells[:g.beside]}))}, cells[g.beside:]...)
	}
	cfg := bare(gui.ContainerCfg{ID: id, Sizing: gui.FixedFit, Width: g.room, A11YRole: gui.AccessRoleGroup, Hover: gui.HoverStyle{Color: c.Hover}, Content: line})
	if chosen {
		cfg.Color, cfg.A11YState, cfg.Hover.Color = c.Selected, gui.AccessStateSelected, c.Selected
	}
	if a := g.click(row); a != nil || g.selects() {
		cfg.Hover.Cursor = gui.CursorPointingHand
		cfg.OnClick = func(ctx gui.EventCtx) {
			ctx.Consume()
			if a != nil {
				at.Panel.actions.Run(a)
			} else {
				s.Toggle(r, row)
			}
			ctx.Window.InvalidateLayout()
		}
	}
	parts := []gui.View{gui.Row(cfg)}
	if len(g.columns) > g.beside {
		cfg.Padding = gui.NewPadding(0, 0, look.SpaceXS.Px(), 0)
		parts[0] = gui.Column(cfg)
	}
	if open {
		in := inside.In(g.room - 2*look.SpaceL.Px())
		color := c.Surface
		if at.Raised {
			color = c.Bg
		}
		blocks := []gui.View{in.skeleton("fields", id)}
		if d := r.Table.Rows[row].Expanded; d != nil {
			blocks = in.Blocks(d)
		}
		parts = append(parts, gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: g.room, Color: color, A11YRole: gui.AccessRoleGroup, Content: []gui.View{
			gui.Column(bare(gui.ContainerCfg{ID: id + ":more", Sizing: gui.FixedFit, Width: in.Width + 2*look.SpaceL.Px(), Padding: look.PadAll(look.SpaceL), Spacing: look.SectionGap.Gap(), A11YRole: gui.AccessRoleGridCell, Content: blocks})),
		}})))
	}
	if i < len(g.order)-1 {
		parts = append(parts, gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: g.room, Height: 1, Color: c.Border.WithOpacity(0.6)})))
	}
	return gui.Column(bare(gui.ContainerCfg{Sizing: gui.FitFit, Content: parts}))
}

// inline draws the line around a cell that has the keyboard inside it: beside
// it are others.
func (at Place) inline(id string) func(gui.EventCtx) {
	accent := at.Colors.Accent
	return func(ctx gui.EventCtx) {
		if ctx.Window.IsFocus(id) {
			ctx.Layout.Shape.SizeBorder, ctx.Layout.Shape.ColorBorder = 2, accent
		}
	}
}

// keys are those of a cell of the i-th row.
func (g *grid) keys(i int, column string) func(gui.EventCtx) {
	return func(ctx gui.EventCtx) {
		w, row, n := ctx.Window, g.order[i], slices.Index(g.columns, column)
		if w.FocusID() != g.cell(row, column) {
			return // it is for what is in the cell
		}
		ctrl := ctx.Event.Modifiers.HasAny(gui.ModCtrl, gui.ModSuper)
		to, col := i, n
		switch ctx.Event.KeyCode {
		case gui.KeyDown:
			to++
		case gui.KeyUp:
			to--
		case gui.KeyPageDown:
			to += 10
		case gui.KeyPageUp:
			to -= 10
		case gui.KeyRight:
			if next := g.next(row, n+1, 1); next > 0 {
				col = next
			}
		case gui.KeyLeft:
			col--
		case gui.KeyHome:
			if col = 0; ctrl {
				to = 0
			}
		case gui.KeyEnd:
			if col = len(g.columns) - 1; ctrl {
				to = len(g.order) - 1
			}
		case gui.KeyEnter, gui.KeySpace:
			a := g.click(row)
			switch enter := ctx.Event.KeyCode == gui.KeyEnter; {
			case enter && a != nil:
				g.at.Panel.actions.Run(a)
			case !enter && g.selects():
				g.s.Toggle(g.r, row)
			case g.r.CanOpen(row):
				g.toggle(row)
			default:
				return
			}
			ctx.Consume()
			w.InvalidateLayout()
			return
		default:
			return
		}
		ctx.Consume()
		to = min(max(to, 0), len(g.order)-1)
		g.s.Row, g.s.Index, g.s.Column = g.r.Names[g.order[to]], to, g.columns[max(col, 0)]
		g.at.goTo(w, g.list(), to, g.cell(g.order[to], g.stop(g.order[to])))
	}
}

// reveal is what scrolls whose row with the keyboard has to come into sight.
type reveal struct {
	list  string
	until time.Time
}
