package panelview

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
)

// Names gives n siblings a name each that is unique among them and can be a
// part of an ID: that of the model, cut, with a number when one before has it.
func Names(n int, name func(int) string) []string {
	out, seen, next := make([]string, n), make(map[string]bool, n), map[string]int{}
	for i := range out {
		base := strings.ReplaceAll(Head(Plain(name(i)), 80), ":", ".")
		id := base
		for k := max(next[base], 2); seen[id]; k++ {
			id = base + "~" + strconv.Itoa(k)
			next[base] = k + 1
		}
		out[i], seen[id] = id, true
	}
	return out
}

// Rows are those of a table whose rows are in the model: their order, search
// and names, decided as the web app does (rows.ts).
type Rows struct {
	Table *model.BlockTable
	// Names of the rows, and of the columns, each unique.
	Names, Columns []string
	// Sortable says of each column whether any row has something to sort by.
	Sortable []bool
	// Asks: the host can be asked for the blocks of a row that has none yet.
	Asks      bool
	at        map[string]int
	positions bool
}

// NewRows reads a table.
func NewRows(t *model.BlockTable) *Rows {
	r := &Rows{
		Table:   t,
		Names:   Names(len(t.Rows), func(i int) string { return string(t.Rows[i].K) }),
		Columns: Names(len(t.Columns), func(i int) string { return t.Columns[i].Id }),
		at:      make(map[string]int, len(t.Rows)), Sortable: make([]bool, len(t.Columns)), positions: true,
	}
	for i, name := range r.Names {
		r.at[name] = i
		r.positions = r.positions && string(t.Rows[i].K) == strconv.Itoa(i)
		for c := range r.Sortable {
			r.Sortable[c] = r.Sortable[c] || r.sortOf(i, c) != nil
		}
	}
	if r.Paged() {
		r.positions = !slices.ContainsFunc(t.Rows, func(row model.TableRow) bool { return strings.Trim(string(row.K), "0123456789") != "" })
		for c := range r.Sortable {
			r.Sortable[c] = Or(t.Columns[c].Sortable, false)
		}
	}
	return r
}

// PageSize is how many rows of a paged table are shown at a time.
const PageSize = 100

// Paged: the rows are a page of those that the host sorted and searched for.
func (r *Rows) Paged() bool {
	return Or(r.Table.Source, "") == model.BlockTableSourcePaged && r.Table.Window != nil
}

// Page is what a paged table shows.
type Page struct {
	// Offset is the first of the rows that Search leaves.
	Offset int
	// Sort is a column's id, "-" before it for descending; "" for the template's
	// order.
	Sort, Search string
	// Again is another number when the same rows are asked for anew: the page has
	// moved on with those it began with.
	Again uint32
}

// PageOf is the page of table k that the user wants. Another order or search
// starts at the first row.
func (s *TableState) PageOf(m Memory, k string) Page {
	p := Page{Search: s.Search}
	if chosen, ok := m.s.chosen[m.of("sort", k)].(TableSort); ok {
		if p.Sort = chosen.Column; chosen.Desc {
			p.Sort = "-" + p.Sort
		}
	}
	if p.Again = s.page.Again; s.page.Sort != p.Sort || s.page.Search != p.Search {
		s.page = p
	}
	return s.page
}

// TurnTo shows the rows from offset on.
func (s *TableState) TurnTo(r *Rows, offset int) {
	if offset = max(offset, 0); offset == s.page.Offset && offset != r.Table.Window.Offset {
		s.page.Again++
	}
	s.page.Offset = offset
}

// Find is the row of that name, -1 for none.
func (r *Rows) Find(name string) int {
	if i, ok := r.at[name]; ok {
		return i
	}
	return -1
}

// Cell is a value of a row, nil where it has none.
func (r *Rows) Cell(row, column int) *Value {
	if cells := r.Table.Rows[row].Cells; column < len(cells) {
		v, _ := cells[column].(*Value)
		return v
	}
	return nil
}

func (r *Rows) sortOf(row, column int) any {
	if v := r.Cell(row, column); v != nil {
		return v.Sort
	}
	return nil
}

// Width is what a column of a table asks for: Natural by itself, and Least to
// be read at all.
type Width struct{ Least, Natural float32 }

// Beside says which columns stand beside each other in a room, by their numbers
// in order, and which have to go below each row: the widest first, never the
// first one (columns-below.ts).
func Beside(columns []Width, room float32) (beside, below []int) {
	need := float32(0)
	for i, c := range columns {
		beside, need = append(beside, i), need+c.Least
	}
	for need > room && len(beside) > 1 {
		at := 1
		for i := range beside {
			if i > at && columns[beside[i]].Natural > columns[beside[at]].Natural {
				at = i
			}
		}
		need -= columns[beside[at]].Least
		below = append(below, beside[at])
		beside = slices.Delete(beside, at, at+1)
	}
	slices.Sort(below)
	return beside, below
}

// Missing is how many rows the host left out.
func (r *Rows) Missing() int { return max(Or(r.Table.Total, 0)-len(r.Table.Rows), 0) }

// identity is what a selected row is remembered by next to its name. Without a
// rowKey the names are positions, and after an update another row may stand at
// one: it must not be selected in the first one's place.
func (r *Rows) identity(row int) string {
	if !r.positions {
		return ""
	}
	return r.text(row)
}

func (r *Rows) text(row int) string {
	parts := make([]string, len(r.Table.Rows[row].Cells))
	for c := range parts {
		parts[c] = ValueText(r.Cell(row, c))
	}
	return strings.Join(parts, "\n")
}

// TableSort is by which column a table is sorted, "" for none.
type TableSort struct {
	Column string
	Desc   bool
}

// SortOf is the order the user chose, else the template's.
func (r *Rows) SortOf(m Memory, k string) TableSort { return sortOf(m, k, r.Table) }

func sortOf(m Memory, k string, t *model.BlockTable) TableSort {
	if chosen, ok := m.s.chosen[m.of("sort", k)].(TableSort); ok {
		return chosen
	}
	if d := t.DefaultSort; d != nil {
		return TableSort{d.Column, Or(d.Desc, false)}
	}
	return TableSort{}
}

// SetSort is a click on the title of a column of table k: up first, then down.
func (r *Rows) SetSort(m Memory, k, column string) {
	now := r.SortOf(m, k)
	m.s.chosen[m.of("sort", k)] = TableSort{column, now.Column == column && !now.Desc}
}

// Order has the rows that have every word of search in some cell, sorted.
// Those with nothing in the column come last, whichever way it goes, and equal
// ones as they were given.
func (r *Rows) Order(search string, sort TableSort) []int {
	if r.Paged() {
		search, sort = "", TableSort{}
	}
	wanted := ui.SearchWords(search)
	out := make([]int, 0, len(r.Names))
	for i := range r.Names {
		if len(wanted) == 0 || ui.HasWords(strings.ToLower(r.text(i)), wanted) {
			out = append(out, i)
		}
	}
	column := slices.IndexFunc(r.Table.Columns, func(c model.TableColumn) bool { return c.Id == sort.Column })
	if column < 0 {
		return out
	}
	sorter, keys := ui.NewSorter(), make([]ui.SortKey, len(r.Names))
	for _, i := range out {
		keys[i] = sorter.Key(r.sortOf(i, column))
	}
	ui.SortRows(out, keys, sort.Desc)
	return out
}

// ValueText is a value in words, as the search of a table reads it.
func ValueText(v *Value) string {
	if v == nil || v.State != "" && v.State != Stale {
		return ""
	}
	switch d := v.V.(type) {
	case *model.ValueText:
		return Or(d.Text, "")
	case *model.ValueBadge:
		return Or(d.Text, "")
	case *model.ValueNumber:
		return Or(d.Text, "")
	case *model.ValueQuantity:
		return Or(d.Text, "")
	case *model.ValueDuration:
		return Or(d.Text, "")
	case *model.ValueBool:
		return Or(d.Text, "")
	case *model.ValueRef:
		if d.Text == nil && d.Ref != nil {
			return d.Ref.Name
		}
		return Or(d.Text, "")
	case *model.ValueLink:
		return Or(d.Text, "") + " " + Or(d.Url, "")
	case *model.ValueChips:
		parts := make([]string, len(d.Items))
		for i := range d.Items {
			parts[i] = d.Items[i].Text
		}
		return strings.Join(parts, " ")
	case *model.ValueLabels:
		parts := make([]string, len(d.Items))
		for i := range d.Items {
			parts[i] = d.Items[i].Key + "=" + d.Items[i].Value
		}
		return strings.Join(parts, " ")
	case *model.ValueProgress:
		return Or(d.Label, "")
	case *model.ValueMeter:
		return Or(d.Label, "")
	case *model.ValueIcon:
		return Or(d.Label, "")
	case *model.ValueTime:
		if d.At != nil {
			return d.At.UTC().Format(time.RFC3339)
		}
	case *model.ValueImage:
		return Or(d.Alt, "")
	case *model.ValueSecret:
		return Or(d.Key, "")
	}
	return ""
}

// TableState is what the user did to a table, until its panel closes: by the
// names of its rows and columns, so it outlives an update.
type TableState struct {
	Search   string
	columns  map[string]bool
	selected map[string]string
	open     map[string]bool
	// Row and Column are where the keyboard is or was, Index the place of that
	// row on the screen.
	Row, Column string
	Index       int
	page        Page
}

// NewTableState is that of a table as the template has it.
func NewTableState() *TableState {
	return &TableState{columns: map[string]bool{}, selected: map[string]string{}, open: map[string]bool{}}
}

// Shown says whether a column is on.
func (s *TableState) Shown(r *Rows, column int) bool {
	if on, ok := s.columns[r.Columns[column]]; ok {
		return on
	}
	return !Or(r.Table.Columns[column].Hidden, false)
}

// Show turns a column on or off.
func (s *TableState) Show(r *Rows, column int, on bool) { s.columns[r.Columns[column]] = on }

// Selected says whether a row is.
func (s *TableState) Selected(r *Rows, row int) bool {
	was, ok := s.selected[r.Names[row]]
	return ok && was == r.identity(row)
}

// Toggle selects a row, or no longer; a table for one has no other one then.
func (s *TableState) Toggle(r *Rows, row int) {
	on := s.Selected(r, row)
	if Or(r.Table.Select, "") == model.BlockTableSelectSingle {
		clear(s.selected)
	}
	if delete(s.selected, r.Names[row]); !on {
		s.selected[r.Names[row]] = r.identity(row)
	}
}

// SelectedOf are the rows of order that are selected: never one that the
// search hides.
func (s *TableState) SelectedOf(r *Rows, order []int) []int {
	if len(s.selected) == 0 {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(order), func(row int) bool { return !s.Selected(r, row) })
}

// SelectAll selects the rows of order, or none if all of them are.
func (s *TableState) SelectAll(r *Rows, order []int) {
	if len(s.SelectedOf(r, order)) == len(order) {
		s.Unselect()
		return
	}
	for _, row := range order {
		s.selected[r.Names[row]] = r.identity(row)
	}
}

// Unselect selects no row.
func (s *TableState) Unselect() { clear(s.selected) }

// CanOpen says whether a row has blocks to show under it.
func (r *Rows) CanOpen(row int) bool {
	d := &r.Table.Rows[row]
	return Or(d.Expandable, false) && (r.Asks || d.Expanded != nil)
}

// Open says whether they are shown: from the start if they are there, as the
// host makes only those of open rows.
func (s *TableState) Open(r *Rows, row int) bool {
	open, ok := s.open[r.Names[row]]
	return r.CanOpen(row) && (open || !ok && r.Table.Rows[row].Expanded != nil)
}

// Wanted are the keys of the open rows, and whether one of them lacks its
// blocks.
func (s *TableState) Wanted(r *Rows) (keys []string, lacks bool) {
	for i := range r.Names {
		if s.Open(r, i) {
			keys, lacks = append(keys, string(r.Table.Rows[i].K)), lacks || r.Table.Rows[i].Expanded == nil
		}
	}
	return keys, lacks
}

// SetOpen shows or hides them.
func (s *TableState) SetOpen(r *Rows, row int, open bool) { s.open[r.Names[row]] = open }

var conditionLabels = map[model.BlockConditionsColumnsElem]string{
	"type": "Type", "status": "Status", "reason": "Reason", "message": "Message", "lastTransitionTime": "Last transition",
	"lastUpdateTime": "Last update", "observedGeneration": "Generation",
}

// Conditions are a table, in the order the object has them.
func Conditions(b *model.BlockConditions) *model.BlockTable {
	columns := b.Columns
	if columns == nil {
		columns = []model.BlockConditionsColumnsElem{"type", "status", "reason", "message", "lastTransitionTime"}
	}
	t := &model.BlockTable{Empty: "No conditions"}
	for _, c := range columns {
		align := model.TableColumnAlignStart
		if c == "observedGeneration" {
			align = model.TableColumnAlignEnd
		}
		label := conditionLabels[c]
		if label == "" {
			label = string(c)
		}
		t.Columns = append(t.Columns, model.TableColumn{Id: string(c), Label: label, Align: &align})
	}
	for i := range b.Rows {
		c := &b.Rows[i]
		row := model.TableRow{K: model.Key(c.Type)}
		for _, column := range columns {
			row.Cells = append(row.Cells, conditionCell(c, column))
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

func conditionCell(c *model.BlockConditionsRowsElem, column model.BlockConditionsColumnsElem) *Value {
	text, isTime := "", false
	switch column {
	case "type":
		text = c.Type
	case "status":
		text = c.Status
	case "reason":
		text = Or(c.Reason, "")
	case "message":
		text = Or(c.Message, "")
	case "lastTransitionTime":
		text, isTime = Or(c.LastTransitionTime, ""), true
	case "lastUpdateTime":
		text, isTime = Or(c.LastUpdateTime, ""), true
	case "observedGeneration":
		if n := c.ObservedGeneration; n != nil {
			return &Value{Type: "text", Sort: float64(*n), V: &model.ValueText{Text: new(strconv.Itoa(*n))}}
		}
	}
	switch {
	case text == "":
		return &Value{Type: "text", State: Empty, Empty: "—"}
	case column == "status":
		return &Value{Type: "badge", Tone: string(Or(c.Tone, "")), Sort: text, V: &model.ValueBadge{Text: &text}}
	case isTime:
		if at, err := time.Parse(time.RFC3339, text); err == nil {
			return &Value{Type: "time", Sort: text, V: &model.ValueTime{At: &at}}
		}
	}
	v := &model.ValueText{Text: &text}
	if column == "message" {
		v.MaxLines = new(0)
	}
	return &Value{Type: "text", Sort: text, V: v}
}
