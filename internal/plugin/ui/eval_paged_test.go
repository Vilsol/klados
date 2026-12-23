package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

const pagedTemplate = `blocks:
  - table:
      rows: "lists.range(%d).map(i, {'n': i, 'name': 'Row ' + string(i), 'zone': i %% 3 == 0 ? '' : 'z' + string(i %% 3)})"
      paged: true
      rowKey: row.name
      title: "${total} rows"
      columns:
        - {label: Name, value: {text: row.name}}
        - {label: Back, value: {number: "-row.n"}}
        - {label: Zone, value: {badge: row.zone}}
        - {label: Icon, value: {icon: check, label: Fine}}
      rowActions:
        - {label: Copy, copy: row.name}
`

// pagedNames draws the paged table 0 as st asks for it.
func pagedNames(t testing.TB, tm *Template, b *Bindings, st TableState) (*Block, string) {
	t.Helper()
	b.Tables = map[string]TableState{"0": st}
	r := Evaluate(context.Background(), tm, b)
	testza.AssertEqual(t, StatusOK, r.Status, r.Message)
	assertValidModel(t, r.JSON)
	tb := r.Model.Blocks[0]
	var names []string
	for _, row := range tb.Rows.([]TableRow) {
		names = append(names, strings.TrimPrefix(row.Cells[0].Text, "Row "))
	}
	return tb, strings.Join(names, " ")
}

// The host sorts and searches every row, and sends the window asked for.
func TestPagedTable(t *testing.T) {
	tm := tmpl(t, "page", "", fmt.Sprintf(pagedTemplate, 5000))
	b := globalBindings()
	b.Kept = &Kept{}
	for _, c := range []struct {
		name          string
		st            TableState
		from, n, find int
		names         string
	}{
		{"first", TableState{Count: 3}, 0, 3, 5000, "0 1 2"},
		{"next", TableState{Offset: 3, Count: 3}, 3, 3, 5000, "3 4 5"},
		{"past the end is the last page", TableState{Offset: 9999, Count: 3}, 4998, 2, 5000, "4998 4999"},
		{"numbers in words count", TableState{Count: 4, Sort: "-name"}, 0, 4, 5000, "4999 4998 4997 4996"},
		{"by number", TableState{Count: 2, Sort: "back"}, 0, 2, 5000, "4999 4998"},
		{"equal ones as they were, in both directions", TableState{Count: 3, Sort: "-zone"}, 0, 3, 5000, "2 5 8"},
		{"nothing comes last", TableState{Offset: 4999, Count: 100, Sort: "-zone"}, 4999, 1, 5000, "4998"},
		{"every word, in any cell, in any case", TableState{Count: 9, Search: "ROW 499 z1 -4"}, 0, 5, 5, "499 4990 4993 4996 4999"},
		{"sorted and searched", TableState{Offset: 1, Count: 2, Sort: "back", Search: "499"}, 1, 2, 15, "4998 4997"},
		{"nothing found", TableState{Search: "nowhere"}, 0, 0, 0, ""},
		{"no such column", TableState{Count: 1, Sort: "gone"}, 0, 1, 5000, "0"},
	} {
		tb, names := pagedNames(t, tm, b, c.st)
		testza.AssertEqual(t, Window{c.from, c.n, c.find}, *tb.Window, c.name)
		testza.AssertEqual(t, "5,000 rows", tb.Title, c.name)
		if c.names != "" {
			testza.AssertEqual(t, c.names, names, c.name)
		}
	}
	tb, _ := pagedNames(t, tm, b, TableState{})
	can := []bool{}
	for _, col := range tb.Columns.([]TableColumn) {
		can = append(can, *col.Sortable)
	}
	testza.AssertEqual(t, []bool{true, true, true, false}, can)
}

// A list that changes does not move the rows under the reader.
func TestPagedWindowGoesWithItsRows(t *testing.T) {
	tm := tmpl(t, "page", "", `blocks:
  - table:
      rows: "host.settings.rows"
      paged: true
      rowKey: row
      columns: [{label: Name, value: {text: row}}]
`)
	list := func(names string) *Bindings {
		b := globalBindings()
		var rows []any
		for _, n := range strings.Fields(names) {
			rows = append(rows, n)
		}
		b.Host.Settings = map[string]any{"rows": rows}
		return b
	}
	at := TableState{Offset: 3, Count: 3, Keys: []string{"d", "e", "f"}}
	for _, c := range [][3]string{
		{"nothing new", "a b c d e f g h", "3: d e f"},
		{"two before them", "x y a b c d e f g h", "5: d e f"},
		{"two of those before went", "c d e f g h", "1: d e f"},
		{"one of them went elsewhere", "d a b c e z f g", "3: c e z"},
		{"none is left", "n o p q r s t", "3: q r s"},
	} {
		tb, names := pagedNames(t, tm, list(c[1]), at)
		testza.AssertEqual(t, c[2], fmt.Sprintf("%d: %s", tb.Window.Offset, names), c[0])
	}
}

// Going through the rows costs what they do once, however often the window
// moves, and an evaluation without the time for all of them leaves what it did.
func TestPagedRowsAreGoneThroughOnce(t *testing.T) {
	tm := tmpl(t, "page", "", fmt.Sprintf(pagedTemplate, 10_000))
	b := globalBindings()
	b.Kept = &Kept{}
	b.Tables = map[string]TableState{"0": {Sort: "name", Search: "9"}}
	for room := time.Millisecond; ; {
		done := b.Kept.Progress()
		ctx, cancel := context.WithTimeout(context.Background(), room)
		r := Evaluate(ctx, tm, b)
		cancel()
		if !r.Late {
			testza.AssertEqual(t, StatusOK, r.Status, r.Message)
			break
		}
		if testza.AssertTrue(t, b.Kept.Progress() >= done); b.Kept.Progress() == done {
			room *= 2
		}
	}
	testza.AssertEqual(t, 20_000, b.Kept.Progress(), "the texts and the keys")
	_, names := pagedNames(t, tm, b, TableState{Sort: "-name", Search: "9", Offset: 100, Count: 1})
	testza.AssertEqual(t, "9899", names)
	testza.AssertEqual(t, 20_000, b.Kept.Progress())
	testza.AssertTrue(t, b.Kept.Size() > 10_000*20)
}

func TestPagedTableHostile(t *testing.T) {
	// More rows than a table keeps, long texts in every cell, a search of
	// thousands of words that almost match.
	tm := tmpl(t, "page", "", `let: {long: "host.settings.long"}
blocks:
  - table:
      rows: "lists.range(50000)"
      paged: true
      columns:
        - {label: A, value: {text: "let.long + string(row)"}}
        - {label: B, value: {text: "let.long + string(row)"}}
`)
	b := globalBindings()
	b.Host.Settings = map[string]any{"long": strings.Repeat("ab ", 3000)}
	b.Kept = &Kept{}
	b.Tables = map[string]TableState{"0": {Sort: "-a", Search: strings.Repeat("ab a b ", 70)}}
	run := runHostile(t, tm, b)
	testza.AssertEqual(t, StatusOK, run.r.Status, run.r.Message)
	testza.AssertTrue(t, b.Kept.Size() < 3*maxPagedBytes, fmt.Sprint(b.Kept.Size()))
	tb := run.r.Model.Blocks[0]
	testza.AssertEqual(t, MaxPagedRows, *tb.Total)
	testza.AssertTrue(t, tb.Window.Found > 100 && tb.Window.Found < MaxPagedRows, fmt.Sprint(tb.Window))
	notices := strings.Join(run.r.Model.Notices, "\n")
	testza.AssertContains(t, notices, "Rows past 10000 are not shown.")
	testza.AssertContains(t, notices, "are sorted and searched")

	// A column that costs too much to find out for every row.
	tm = tmpl(t, "page", "", `blocks:
  - table:
      rows: "lists.range(10000)"
      paged: true
      columns: [{label: A, value: {number: "lists.range(500).filter(i, i > row).size()"}}]
`)
	b = globalBindings()
	b.Kept = &Kept{}
	b.Tables = map[string]TableState{"0": {Sort: "-a", Count: 5}}
	run = runHostile(t, tm, b)
	testza.AssertEqual(t, StatusOK, run.r.Status, run.r.Message)
	testza.AssertContains(t, strings.Join(run.r.Model.Notices, "\n"), "are sorted and searched")
	testza.AssertFalse(t, run.r.TooExpensive)
}

// The action of a row on any page is found where its window showed it.
func TestPagedRowAction(t *testing.T) {
	tm := tmpl(t, "page", "", fmt.Sprintf(pagedTemplate, 5000))
	b := globalBindings()
	b.Kept = &Kept{}
	tb, _ := pagedNames(t, tm, b, TableState{Offset: 200, Count: 100, Sort: "back"})
	key := tb.Rows.([]TableRow)[7].Actions[0].K
	r, err := ResolveAction(context.Background(), tm, "", b, key, nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "Row 4792", r.Effect.Text)
	b.Tables = nil
	_, err = ResolveAction(context.Background(), tm, "", b, key, nil)
	testza.AssertErrorIs(t, err, ErrNoAction)
}
