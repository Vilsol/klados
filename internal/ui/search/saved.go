package search

import (
	"maps"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/config"
)

// Saved is the query of a saved filter, as serialize.ts of the web app writes
// it: its labels, its annotations, and what else it looks for.
func Saved(f config.SavedFilter) string {
	var parts []string
	add := func(qualifier string, of map[string]string) {
		for _, key := range slices.Sorted(maps.Keys(of)) {
			value := key + "=" + of[key]
			if quoted, ok := inQuotes(value); ok {
				value = quoted
			}
			parts = append(parts, qualifier+value)
		}
	}
	add("l:", f.Labels)
	add("ann:", f.Annotations)
	if f.Search != "" {
		parts = append(parts, f.Search)
	}
	return strings.Join(parts, " ")
}
