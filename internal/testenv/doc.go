package testenv

import (
	"os"
	"strings"
	"testing"
)

// DocTables gives the tables of a document below a heading, up to the next one, or
// with "" all of them: the cells of each row, and the first row is the head.
func DocTables(t testing.TB, file, heading string) [][][]string {
	t.Helper()
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if heading != "" {
		_, rest, ok := strings.Cut("\n"+text, "\n"+heading+"\n")
		if !ok {
			t.Fatalf("%s has no %q", file, heading)
		}
		text, _, _ = strings.Cut(rest, "\n#")
	}
	var tables [][][]string
	in := false
	for line := range strings.Lines(text) {
		line, row := strings.CutPrefix(strings.TrimSpace(line), "|")
		if !row {
			in = false
			continue
		}
		if !in {
			tables = append(tables, nil)
		}
		in = true
		if strings.HasPrefix(line, "---") {
			continue
		}
		cells := strings.Split(strings.TrimSuffix(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		tables[len(tables)-1] = append(tables[len(tables)-1], cells)
	}
	return tables
}
