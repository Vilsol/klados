package panelview

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
)

// ViewTable is a table over a view, as its template has it: which objects, and
// how its columns show them. The realtime engine has the rows.
type ViewTable struct {
	Table *model.BlockTable
	GVR   string
	// Query selects the rows, without what the user searches for and without an
	// order.
	Query backend.Query
	// Cells are those of the columns, by the names that these have in a Table.
	Cells map[string]*ViewCell

	columns []string
	sorts   map[string]string
}

var viewFields = map[string]realtime.FilterField{
	"FIELD_NAME": realtime.FilterName, "FIELD_NAMESPACE": realtime.FilterNamespace, "FIELD_LABEL": realtime.FilterLabel,
	"FIELD_ANNOTATION": realtime.FilterAnnotation, "FIELD_OWNER_UID": realtime.FilterOwnerUID, "FIELD_CELL": realtime.FilterCell,
}

// NewViewTable reads a table. One that selects by what this client does not
// know is an error: it would show other objects than the template means.
func NewViewTable(t *model.BlockTable) (*ViewTable, error) {
	v := &ViewTable{Table: t, Cells: map[string]*ViewCell{}, sorts: map[string]string{}}
	var q struct {
		GVR, FieldSelector string
		Namespaces         []string
		Filter             struct {
			CEL   string
			Terms []struct {
				Field, Value, Key string
				Values            []string
				Negated           bool
			}
		}
	}
	if t.View == nil {
		return nil, fmt.Errorf("it does not say what to list")
	}
	data, err := json.Marshal(t.View.Query)
	if err == nil {
		err = json.Unmarshal(data, &q)
	}
	if err != nil {
		return nil, err
	}
	v.GVR = q.GVR
	v.Query = backend.Query{Namespaces: q.Namespaces, FieldSelector: q.FieldSelector, Filter: realtime.Filter{CEL: q.Filter.CEL}}
	for _, t := range q.Filter.Terms {
		field, ok := viewFields[t.Field]
		if !ok {
			return nil, fmt.Errorf("it selects by %s, which needs a newer version of this klados window", Plain(Head(t.Field, 40)))
		}
		v.Query.Filter.Terms = append(v.Query.Filter.Terms, realtime.FilterTerm{Field: field, Value: t.Value, Key: t.Key, Values: t.Values, Negated: t.Negated})
	}
	v.columns = Names(len(t.Columns), func(i int) string { return t.Columns[i].Id })
	for i := range t.Columns {
		c, name := &t.Columns[i], v.columns[i]
		v.Cells[name] = newViewCell(c.Cell)
		if sort := Or(c.Sort, ""); sort != "" {
			v.sorts[name] = sort
		}
	}
	return v, nil
}

// Columns are the names of the columns in a Table, in the template's order.
func (v *ViewTable) Columns() []string { return v.columns }

// ColumnWidths are those of 4.6.1.
var ColumnWidths = map[model.TableColumnWidth]float32{
	model.TableColumnWidthXs: 64, model.TableColumnWidthS: 96, model.TableColumnWidthM: 160, model.TableColumnWidthL: 256, model.TableColumnWidthXl: 384,
}

var (
	// leastWidths are of the columns without one, by their values.
	leastWidths = map[string]float32{
		"text": 120, "badge": 110, "ref": 120, "link": 120, "chips": 140, "labels": 160, "progress": 190, "meter": 220,
	}
	viewAligns = map[model.TableColumnAlign]resource.AlignType{model.TableColumnAlignEnd: resource.AlignRight, model.TableColumnAlignCenter: resource.AlignCenter}
)

// Layout is the columns for a Table, in the order the user chose or else the
// template's. The first one stays in sight.
func (v *ViewTable) Layout(sort TableSort) list.Layout {
	kind := &resource.Descriptor{}
	for i, name := range v.columns {
		c := &v.Table.Columns[i]
		kind.Columns = append(kind.Columns, resource.Column{ID: name, Name: Clean(c.Label), Align: viewAligns[Or(c.Align, "")], Hidden: Or(c.Hidden, false)})
	}
	l := list.Columns(kind, nil)
	dress := func(columns []list.Column) {
		for i := range columns {
			c := &columns[i]
			of := &v.Table.Columns[slices.Index(v.columns, c.ID)]
			c.From, c.Unsorted = v.Cells[c.ID], v.sorts[c.ID] == ""
			if c.Width = ColumnWidths[Or(of.Width, "")]; c.Width > 0 {
				c.Fixed = true
				continue
			}
			c.Width = max(leastWidths[v.Cells[c.ID].T], 72, 40+9*float32(len([]rune(c.Title))))
		}
	}
	dress(l.Shown)
	dress(l.Hidden)
	if len(l.Shown) > 1 {
		l.Shown[0].Pinned = true
	}
	if v.sorts[sort.Column] != "" {
		l.Sort = realtime.Sort{ColumnID: sort.Column, Descending: sort.Desc}
	}
	return l
}

// SortOf is the order the user chose, else the template's; SetSort keeps the one
// they choose.
func (v *ViewTable) SortOf(m Memory, k string) TableSort { return sortOf(m, k, v.Table) }
func (v *ViewTable) SetSort(m Memory, k string, s realtime.Sort) {
	m.s.chosen[m.of("sort", k)] = TableSort{s.ColumnID, s.Descending}
}

// Ask is the query for what the user searches for and sorts by.
func (v *ViewTable) Ask(sort realtime.Sort, search realtime.Filter) backend.Query {
	q := v.Query
	q.Filter.Terms = slices.Concat(q.Filter.Terms, search.Terms)
	if id := v.sorts[sort.ColumnID]; id != "" {
		q.Sort = realtime.Sort{ColumnID: id, Descending: sort.Descending}
	}
	return q
}

// PluginColumn is the column that a template adds to the lists of a kind, for
// list.Columns: what the settings know it as, and what list.Column has besides
// (Dress).
type PluginColumn struct {
	resource.Column
	Plugin string
	Cell   *ViewCell
	// Sort is the cell that it is sorted by, "" for none.
	Sort string
	// Click says that a click on a cell does something.
	Click bool
}

// NewPluginColumn reads what is known of it, as ID of the lists and the settings.
func NewPluginColumn(plugin, id string, c *ui.TableColumn) PluginColumn {
	out := PluginColumn{Plugin: plugin, Cell: newViewCell(c.Cell), Sort: c.Sort, Click: c.OnClick != nil}
	out.Column = resource.Column{ID: id, Name: Head(Plain(c.Label), 60), Align: viewAligns[model.TableColumnAlign(c.Align)], Hidden: c.Hidden}
	if out.Width = int(ColumnWidths[model.TableColumnWidth(c.Width)]); out.Width == 0 {
		out.Width = int(max(leastWidths[out.Cell.T], 72, 40+9*float32(len([]rune(out.Name)))))
	}
	return out
}

// Dress completes the columns of a Layout that are of a template.
func (p PluginColumn) Dress(l *list.Layout) {
	for _, columns := range [][]list.Column{l.Shown, l.Hidden} {
		for i := range columns {
			if c := &columns[i]; c.ID == p.ID {
				c.From, c.Unsorted, c.Plugin = p.Cell, p.Sort == "", p.Plugin
			}
		}
	}
}

func sorted(m map[string]any) []string { return slices.Sorted(maps.Keys(m)) }
