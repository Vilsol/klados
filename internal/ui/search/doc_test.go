package search

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/testenv"
)

const doc = "../../../docs/SEARCH.md"

var code = regexp.MustCompile("`([^`]+)`")

func pairs(cell string) map[string]string {
	out := map[string]string{}
	for _, m := range code.FindAllStringSubmatch(cell, -1) {
		key, value, _ := strings.Cut(m[1], "=")
		out[key] = value
	}
	return out
}

// docs/SEARCH.md: each search finds the rows that it says. The web app is tested with
// the same tables (search/__tests__/doc.test.ts).
func TestDoc_Examples(t *testing.T) {
	tables := testenv.DocTables(t, doc, "## Examples")
	head, pods, examples := tables[0][0], tables[0][1:], tables[1][1:]
	var columns []resource.Column
	for _, name := range head[4:] {
		columns = append(columns, resource.Column{Name: name, RenderType: resource.RenderText})
	}
	set := realtime.NewColumnSet(1, head[4:])
	testza.AssertGreater(t, len(examples), 10)
	for _, e := range examples {
		query := code.FindStringSubmatch(e[0])[1]
		f, refused := Filter(Read(query, Columns(columns)))
		testza.AssertEqual(t, "", refused, query)
		var found []string
		for _, p := range pods {
			r := &realtime.Record{Columns: set}
			r.Name, r.Namespace, r.Labels, r.Annotations = p[0], p[1], pairs(p[2]), pairs(p[3])
			for _, value := range p[4:] {
				r.Cells = append(r.Cells, realtime.StringCell(value))
			}
			all := true
			for _, term := range f.Terms {
				all = all && term.Matches(r)
			}
			if all {
				found = append(found, p[0])
			}
		}
		testza.AssertEqual(t, e[1], strings.Join(found, ", "), query)
	}
}

func TestDoc_Words(t *testing.T) {
	columns := func(kind string) []Column {
		all := resource.BuiltinDescriptors()
		return Columns(all[slices.IndexFunc(all, func(d *resource.Descriptor) bool { return d.Resource == kind })].Columns)
	}
	read := func(query, kind string) realtime.Filter {
		f, refused := Filter(Read(query, columns(kind)))
		testza.AssertEqual(t, "", refused, query)
		testza.AssertLen(t, f.Terms, 1, query)
		return f
	}
	for _, row := range testenv.DocTables(t, doc, "## Words")[0][1:] {
		long := code.FindStringSubmatch(row[0])[1]
		if short := code.FindStringSubmatch(row[1]); short != nil {
			testza.AssertEqual(t, read(long, "pods"), read(short[1], "pods"))
		} else {
			read(long, "pods")
		}
	}
	read("column:internal-ip=10.0.0.5", "nodes")
	for _, row := range testenv.DocTables(t, doc, "## What it cannot do")[0][1:] {
		query := code.FindStringSubmatch(row[0])[1]
		_, refused := Filter(Read(query, nil))
		testza.AssertNotEqual(t, "", refused, query)
	}
}
