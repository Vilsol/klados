package list

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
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
	cols, sort := Columns(pods, nil)
	testza.AssertEqual(t, []string{"Name", "Namespace", "Restarts", "Age"}, ids(cols))
	testza.AssertEqual(t, realtime.Sort{ColumnID: "Age", Descending: true}, sort)
	testza.AssertTrue(t, cols[0].Pinned)
	testza.AssertFalse(t, cols[1].Pinned)
	testza.AssertEqual(t, resource.AlignRight, cols[3].Align)

	// The user's: Restarts first and pinned, Namespace hidden, Age never seen.
	cols, sort = Columns(pods, &config.GVRColumnPrefs{
		Order:        []string{"Node", "Name", "Restarts", "Gone"},
		Pinned:       []string{"Restarts"},
		KnownColumns: []string{"Name", "Namespace", "Restarts", "Node"},
		Columns:      map[string]config.ColumnSettings{"Node": {Width: 333}},
		Sort:         &config.SortPrefs{Column: "Restarts", Direction: "desc"},
	})
	testza.AssertEqual(t, []string{"Restarts", "Node", "Name", "Age"}, ids(cols))
	testza.AssertEqual(t, realtime.Sort{ColumnID: "Restarts", Descending: true}, sort)
	testza.AssertEqual(t, float32(333), cols[1].Width)
	testza.AssertTrue(t, cols[1].Fixed)
	testza.AssertTrue(t, cols[0].Pinned)
	testza.AssertFalse(t, cols[2].Pinned)
}

func TestSpans(t *testing.T) {
	cols, _ := Columns(pods, nil)
	table := New(Options{Columns: cols, RowHeight: 10})

	// Wide: the columns share the window in proportion.
	table.Frame(1300, 100)
	testza.AssertEqual(t, []Span{{0, 680}, {0, 300}, {300, 160}, {460, 160}}, table.Spans())
	testza.AssertEqual(t, float32(680), table.PinnedWidth())
	table.ScrollLeft(100)
	testza.AssertEqual(t, float32(0), table.Left())

	// Narrow: the pinned one stays, the others scroll.
	table.Frame(540, 100)
	testza.AssertEqual(t, []Span{{0, 340}, {0, 150}, {150, 80}, {230, 80}}, table.Spans())
	table.ScrollLeft(1000)
	testza.AssertEqual(t, float32(110), table.Left())
	table.Frame(1300, 100)
	testza.AssertEqual(t, float32(0), table.Left())
	table.Frame(300, 100)
	testza.AssertEqual(t, float32(200), table.PinnedWidth())

	// One is dragged: the others stay as wide as they were, also in a wider
	// window later.
	table.Frame(1300, 100)
	table.Resize(1, 210)
	want := []Span{{0, 680}, {0, 210}, {210, 160}, {370, 160}}
	testza.AssertEqual(t, want, table.Spans())
	table.Frame(2000, 100)
	testza.AssertEqual(t, want, table.Spans())
	table.Resize(1, 3)
	testza.AssertEqual(t, float32(MinColumnWidth), table.Spans()[1].W)
}

func TestParseFilter(t *testing.T) {
	term := func(f realtime.FilterField, v string, not bool) realtime.FilterTerm {
		return realtime.FilterTerm{Field: f, Value: v, Negated: not}
	}
	for s, want := range map[string][]realtime.FilterTerm{
		"":               nil,
		"   ":            nil,
		"web 77":         {term(realtime.FilterName, "web", false), term(realtime.FilterName, "77", false)},
		"-web":           {term(realtime.FilterName, "web", true)},
		"-":              {term(realtime.FilterName, "-", false)},
		`"a b" c`:        {term(realtime.FilterName, "a b", false), term(realtime.FilterName, "c", false)},
		"ns:kube-system": {term(realtime.FilterNamespace, "kube-system", false)},
		"-label:app=web": {term(realtime.FilterLabel, "app=web", true)},
		`ann:"k=a b"`:    {term(realtime.FilterAnnotation, "k=a b", false)},
		"ns:":            nil,
		"a:b":            {term(realtime.FilterName, "a:b", false)},
	} {
		testza.AssertEqual(t, want, ParseFilter(s).Terms, s)
	}
}
