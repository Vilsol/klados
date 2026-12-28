package keys

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestFind(t *testing.T) {
	groups := []Group{
		{"Basics", []Line{{Keys: Chords("/ or Ctrl+F"), What: "Filter the list"}, {Keys: Chords("Alt+Left"), Mouse: "the back button", What: "Back"}, {Keys: Chords("?"), What: "This page"}}},
		{"Lists", []Line{{Keys: Chords("Delete"), What: "Delete what is selected"}, {Keys: Chords("Shift+Delete"), What: "Delete the filter"}, {Keys: Chords("Ctrl+A"), What: "Select all", Words: "everything"}}},
		{"Logs", []Line{{Keys: Chords("W"), What: "Wrap the lines"}, {Keys: Chords("Ctrl+Shift+F"), What: "Search it", Note: "Your key"}, {Keys: Chords("Ctrl++"), What: "Larger"}}},
	}
	for query, want := range map[string][]string{
		"":            {"Filter the list", "Back", "This page", "Delete what is selected", "Delete the filter", "Select all", "Wrap the lines", "Search it", "Larger"},
		"filter":      {"Filter the list", "Delete the filter"},
		"FILTER list": {"Filter the list", "Delete the filter"},
		"logs":        {"Wrap the lines", "Search it", "Larger"},
		"w":           {"Wrap the lines"},
		"f":           {"Filter the list", "Search it"},
		"?":           {"This page"},
		"+":           {"Larger"},
		"alt":         {"Back"},
		"ctrl+f":      {"Filter the list"},
		"ctrl+s":      {"Search it"},
		"shift+f":     {"Search it"},
		"left":        {"Back"},
		"button":      {"Back"},
		"delete":      {"Delete what is selected", "Delete the filter"},
		"everything":  {"Select all"},
		"your":        {"Search it"},
		"nothing":     nil,
	} {
		var got []string
		for _, g := range Find(groups, query) {
			for _, l := range g.Lines {
				got = append(got, l.What)
			}
		}
		testza.AssertEqual(t, want, got, query)
	}
}

func TestSplit(t *testing.T) {
	for _, c := range []struct {
		heights []float32
		first   int
	}{{nil, 0}, {[]float32{5}, 1}, {[]float32{5, 5}, 1}, {[]float32{1, 1, 1, 3}, 3}, {[]float32{9, 1, 1}, 1}, {[]float32{2, 2, 2, 2, 2}, 2}} {
		testza.AssertEqual(t, c.first, Split(c.heights), c.heights)
	}
}
