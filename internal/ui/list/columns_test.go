package list

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/resource"
)

var pods = &resource.Descriptor{Columns: []resource.Column{
	{Name: "Name", RenderType: resource.RenderText},
	{Name: "Namespace", RenderType: resource.RenderText, Width: 150},
	{Name: "Restarts", RenderType: resource.RenderText, Width: 80},
	{Name: "Age", RenderType: resource.RenderAge, Width: 80},
	{Name: "Node", RenderType: resource.RenderText, Hidden: true},
}}

func ids(cols []Column) (out []string) {
	for _, c := range cols {
		out = append(out, c.ID)
	}
	return out
}

func TestColumns(t *testing.T) {
	cols := Columns(pods, nil).Shown
	testza.AssertEqual(t, resource.AlignRight, cols[3].Align)
	testza.AssertFalse(t, cols[1].Fixed, "the kind's width is not the user's")

	cols = Columns(pods, &config.GVRColumnPrefs{Columns: map[string]config.ColumnSettings{"Namespace": {Width: 333}, "Age": {Width: 3}}}).Shown
	testza.AssertEqual(t, float32(333), cols[1].Width)
	testza.AssertTrue(t, cols[1].Fixed)
	testza.AssertEqual(t, float32(MinColumnWidth), cols[3].Width)
}

// The rules that the web list has too; it runs the same cases.
func TestColumnCases(t *testing.T) {
	type column struct {
		ID, Type, Label string
		Width           int
		Hidden          bool
	}
	type outcome struct {
		Shown, Pinned, Hidden []string
		Widths                map[string]int
		Sort                  []string
	}
	var file struct {
		Pods  []column
		Cases []struct {
			Name             string
			Columns, Plugins []column
			Prefs            *config.GVRColumnPrefs
			Do               [][]any
			Want             struct {
				outcome
				Saved any
			}
		}
	}
	data, err := os.ReadFile("../../../testdata/list-columns/cases.json")
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, json.Unmarshal(data, &file))
	testza.AssertGreater(t, len(file.Cases), 20)

	for _, c := range file.Cases {
		t.Run(c.Name, func(t *testing.T) {
			if c.Columns == nil {
				c.Columns = file.Pods
			}
			kind := &resource.Descriptor{}
			for _, col := range c.Columns {
				kind.Columns = append(kind.Columns, resource.Column{Name: col.ID, RenderType: resource.RenderType(col.Type), Hidden: col.Hidden})
			}
			for _, p := range c.Plugins {
				kind.Columns = append(kind.Columns, resource.Column{ID: p.ID, Name: p.Label, RenderType: "plugin", Width: p.Width})
			}
			state := func(l *Layout) outcome {
				o := outcome{Shown: ids(l.Shown), Hidden: ids(l.Hidden), Widths: map[string]int{}}
				for _, col := range l.Shown {
					if col.Pinned {
						o.Pinned = append(o.Pinned, col.ID)
					}
					if _, ok := c.Want.Widths[col.ID]; ok {
						o.Widths[col.ID] = int(col.Width)
					}
				}
				if l.Sort.ColumnID != "" {
					o.Sort = []string{l.Sort.ColumnID, map[bool]string{true: "desc", false: "asc"}[l.Sort.Descending]}
				}
				return o
			}
			want := outcome{Shown: c.Want.Shown, Hidden: some(c.Want.Hidden), Pinned: some(c.Want.Pinned), Widths: c.Want.Widths, Sort: c.Want.Sort}
			if want.Widths == nil {
				want.Widths = map[string]int{}
			}

			var saved any = false
			var last *config.GVRColumnPrefs
			table := New(Options{Layout: Columns(kind, c.Prefs), RowHeight: 10, Save: func(p *config.GVRColumnPrefs) {
				if last, saved = p, true; p == nil {
					saved = "reset"
				}
			}})
			for _, step := range c.Do {
				do(t, table, step)
			}
			testza.AssertEqual(t, want, state(table.Layout()))
			testza.AssertEqual(t, c.Want.Saved, saved)
			if last != nil {
				again := Columns(kind, last)
				testza.AssertEqual(t, want, state(&again))
			}
		})
	}
}

func some(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	return ids
}

func do(t *testing.T, table *Table, step []any) {
	what, id, arg := step[0].(string), "", any(nil)
	if len(step) > 1 {
		id = step[1].(string)
	}
	if len(step) > 2 {
		arg = step[2]
	}
	switch what {
	case "show", "hide":
		table.ShowColumn(id, what == "show")
	case "pin", "unpin":
		table.PinColumn(id, what == "pin")
	case "move":
		table.MoveColumn(id, int(arg.(float64)))
	case "width":
		table.Resize(id, float32(arg.(float64)))
	case "sort":
		table.SortBy(id, arg == "desc")
	case "reset":
		table.ResetColumns()
	default:
		t.Fatalf("no step is called %q", what)
	}
}

func TestNameStaysPinned(t *testing.T) {
	table := New(Options{Layout: Columns(pods, nil), RowHeight: 10})
	table.PinColumn(NameID, false)
	testza.AssertTrue(t, table.Columns()[0].Pinned)
}

// What changes the columns changes the rows, and what is kept is all of it.
func TestTheRowsFollowTheColumns(t *testing.T) {
	r := newRig(t, 3)
	kind := &resource.Descriptor{Columns: []resource.Column{{Name: "name"}, {Name: "n"}}}
	r.table.SetLayout(Columns(kind, nil))
	r.table.Frame(300, 100)
	texts := func() (out []string) {
		for _, c := range r.table.rows[0].Cells {
			out = append(out, c.Text)
		}
		return out
	}
	testza.AssertEqual(t, []string{"p000", "0"}, texts())
	was := r.table.Version()
	r.table.MoveColumn("n", 0)
	testza.AssertEqual(t, []string{"0", "p000"}, texts())
	testza.AssertContains(t, r.table.rows[0].Label, "n 0, name p000")
	testza.AssertNotEqual(t, was, r.table.Version())
	r.table.ShowColumn("n", false)
	testza.AssertEqual(t, []string{"p000"}, texts())

	r.asked = nil
	r.table.SortBy("name", true)
	r.table.ResetColumns()
	testza.AssertEqual(t, []string{"name", "n"}, ids(r.table.Columns()))
	testza.AssertLen(t, r.asked, 2) // the sort, and that it is gone
	r.table.ResetColumns()
	testza.AssertLen(t, r.asked, 2)
}

// No pinned column is ever out of reach.
func TestPinnedColumnsThatDoNotFitScroll(t *testing.T) {
	table := New(Options{Layout: Columns(pods, nil), RowHeight: 10})
	table.PinColumn("Age", true)
	table.PinColumn("Restarts", true)
	held := func() (n int) {
		for _, s := range table.Spans() {
			if s.Held {
				n++
			}
		}
		return n
	}
	table.Frame(480, 100) // two thirds are 320: Name and Age, 280
	testza.AssertEqual(t, 2, held())
	testza.AssertEqual(t, Span{0, 80, false}, table.Spans()[2])
	testza.AssertEqual(t, float32(280), table.PinnedWidth())
	table.Frame(1000, 100)
	testza.AssertEqual(t, 3, held(), "there is room for all")
	testza.AssertEqual(t, float32(769), table.PinnedWidth())
	table.Frame(300, 100)
	testza.AssertEqual(t, 1, held(), "cut, but there")

	// Nothing else shows: they have all the room.
	table.PinColumn("Namespace", true)
	table.Frame(650, 100)
	testza.AssertEqual(t, 4, held())
	table.Frame(500, 100)
	testza.AssertEqual(t, 3, held())
}

func TestReveal(t *testing.T) {
	table := New(Options{Layout: Columns(pods, nil), RowHeight: 10})
	table.Frame(400, 100) // room for 200 of 310
	table.RevealColumn(3)
	testza.AssertEqual(t, float32(110), table.Left())
	table.RevealColumn(2)
	testza.AssertEqual(t, float32(80), table.Left())
	table.RevealColumn(0) // pinned
	testza.AssertEqual(t, float32(80), table.Left())
	table.RevealColumn(1)
	testza.AssertEqual(t, float32(0), table.Left())
}

func TestSpans(t *testing.T) {
	table := New(Options{Layout: Columns(pods, nil), RowHeight: 10})

	// Wide: the columns share the window in proportion.
	table.Frame(1300, 100)
	testza.AssertEqual(t, []Span{{0, 680, true}, {0, 300, false}, {300, 160, false}, {460, 160, false}}, table.Spans())
	testza.AssertEqual(t, float32(680), table.PinnedWidth())
	table.ScrollLeft(100)
	testza.AssertEqual(t, float32(0), table.Left())

	// Less: the name gives way.
	table.Frame(540, 100)
	testza.AssertEqual(t, []Span{{0, 230, true}, {0, 150, false}, {150, 80, false}, {230, 80, false}}, table.Spans())

	// Narrow: the pinned one stays, the others scroll.
	table.Frame(400, 100)
	testza.AssertEqual(t, []Span{{0, 200, true}, {0, 80, false}, {80, 80, false}, {160, 150, false}}, table.Spans())
	table.ScrollLeft(1000)
	testza.AssertEqual(t, float32(110), table.Left())
	table.Frame(1300, 100)
	testza.AssertEqual(t, float32(0), table.Left())
	table.Frame(300, 100)
	testza.AssertEqual(t, float32(200), table.PinnedWidth())

	// One is dragged: the others stay as wide as they were, also in a wider
	// window later.
	table.Frame(1300, 100)
	table.Resize("Namespace", 210)
	want := []Span{{0, 680, true}, {0, 210, false}, {210, 160, false}, {370, 160, false}}
	testza.AssertEqual(t, want, table.Spans())
	table.Frame(2000, 100)
	testza.AssertEqual(t, want, table.Spans())
	table.Resize("Namespace", 3)
	testza.AssertEqual(t, float32(MinColumnWidth), table.Spans()[1].W)
}

// The cases of testdata/list-columns/fit.json, which the web list has, too.
func TestFitCases(t *testing.T) {
	type column [2]any
	var file struct {
		Pods  []column
		Cases []struct {
			Name                       string
			Kind                       []column
			Shown, Pinned, Fixed, Want []string
			Room, Width                float32
			One                        bool
		}
	}
	data, err := os.ReadFile("../../../testdata/list-columns/fit.json")
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, json.Unmarshal(data, &file))
	testza.AssertGreater(t, len(file.Cases), 10)
	for _, c := range file.Cases {
		t.Run(c.Name, func(t *testing.T) {
			if c.Kind == nil {
				c.Kind = file.Pods
			}
			kind := &resource.Descriptor{}
			prefs := &config.GVRColumnPrefs{Order: c.Shown, Pinned: c.Pinned, Columns: map[string]config.ColumnSettings{}}
			for _, col := range c.Kind {
				id, width := col[0].(string), int(col[1].(float64))
				kind.Columns = append(kind.Columns, resource.Column{Name: id, Width: width})
				prefs.KnownColumns = append(prefs.KnownColumns, id)
				if slices.Contains(c.Fixed, id) {
					prefs.Columns[id] = config.ColumnSettings{Width: width}
				}
			}
			if c.Shown == nil {
				prefs.Order = prefs.KnownColumns
			}
			if c.Pinned == nil { // and not []
				prefs.Pinned = []string{NameID}
			}
			l := Columns(kind, prefs)
			fitted := l.fit(c.Room, c.One)
			testza.AssertEqual(t, c.Want, ids(fitted))
			testza.AssertEqual(t, c.Width, fitted[slices.IndexFunc(fitted, func(c Column) bool { return c.ID == NameID })].Width)
		})
	}
}

func TestTable_ColumnsFollowTheRoom(t *testing.T) {
	kind := &resource.Descriptor{}
	for _, id := range []string{"Name", "Namespace", "Ready", "Status", "Age"} {
		kind.Columns = append(kind.Columns, resource.Column{Name: id, Width: map[bool]int{false: 100}[id == "Name"]})
	}
	var saved *config.GVRColumnPrefs
	table := New(Options{Layout: Columns(kind, nil), RowHeight: 10, Save: func(p *config.GVRColumnPrefs) { saved = p }})
	table.Frame(800, 100)
	testza.AssertEqual(t, []string{"Name", "Namespace", "Ready", "Status", "Age"}, ids(table.Columns()))
	table.Frame(400, 100)
	testza.AssertEqual(t, []string{"Name", "Status", "Ready", "Age", "Namespace"}, ids(table.Columns()))
	table.OneNamespace(true)
	testza.AssertEqual(t, []string{"Name", "Ready", "Status", "Age"}, ids(table.Columns()))
	testza.AssertNil(t, saved, "that is no change of the user's")
	// What he moves, he moves among those that he sees.
	table.MoveColumn("Age", 0)
	testza.AssertEqual(t, []string{"Name", "Age", "Ready", "Status", "Namespace"}, saved.Order)
	testza.AssertEqual(t, saved.Order, ids(table.Columns()), "an order of the user's stays")
}

// What klados does to the columns for want of room is not the user's: the width of the
// name is no setting because another column got one.
func TestResizeWithoutRoom(t *testing.T) {
	var saved *config.GVRColumnPrefs
	table := New(Options{Layout: Columns(pods, nil), RowHeight: 10, Save: func(p *config.GVRColumnPrefs) { saved = p }})
	table.Frame(540, 100)
	testza.AssertEqual(t, float32(230), table.Spans()[0].W)
	table.Resize("Restarts", 100)
	testza.AssertEqual(t, 100, saved.Columns["Restarts"].Width)
	testza.AssertEqual(t, 0, saved.Columns[NameID].Width)
	table.Frame(1300, 100)
	testza.AssertGreaterOrEqual(t, table.Spans()[0].W, float32(340))
}
