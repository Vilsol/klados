package ui

import (
	"fmt"
	"slices"
	"strings"
)

// Data sources that read others (docs/PLUGIN_UI.md, 3.4.3): in what a source asks
// for, data.<name> is the result of another one. The order is known at load, so
// that a request only ever goes out with arguments that are there.

// MaxSourceChain is how many sources in a row may each read the one before.
const MaxSourceChain = 3

// SourceLevels is how often the requests of t's sources (Sources) have to be made
// until those that read others have what they need, when each time the results of
// the time before are there.
func (t *Template) SourceLevels() int { return max(t.levels, 1) }

// sourceOrder finds the order in which the sources of the template can be asked.
func (w *tw) sourceOrder() {
	needs := map[string][]string{}
	for ptr, e := range w.tmpl.Exprs {
		rest, ok := strings.CutPrefix(ptr, "/"+nData+"/")
		if !ok {
			continue
		}
		if w.slot != "page" && slices.Contains(e.Reads, nParams) {
			w.needs(nil, "params of a dialog in a data source", "ui/1.1")
		}
		name, _, _ := strings.Cut(rest, "/")
		for _, r := range slices.Concat(e.Data, e.Sources) {
			if r == "" {
				w.problem(w.data[name], -1, []string{nData, name}, 4, SeverityError, "a data source reads another one by its name, so that the host knows which to ask first", "write data.<name>")
				return
			}
			needs[name] = append(needs[name], r)
		}
	}
	if len(needs) > 0 {
		w.needs(nil, "data in a data source", "ui/1.1")
	}
	level := map[string]int{}
	var visit func(name string, from []string) bool
	visit = func(name string, from []string) bool {
		if i := slices.Index(from, name); i >= 0 {
			w.problem(w.data[name], -1, []string{nData, name}, 4, SeverityError, fmt.Sprintf("these data sources wait for each other: %s", strings.Join(append(from[i:], name), " reads ")), "take one of them out of what another one asks for")
			return false
		}
		if level[name] > 0 {
			return true
		}
		n := 1
		for _, r := range slices.Compact(slices.Sorted(slices.Values(needs[name]))) {
			if !visit(r, append(slices.Clone(from), name)) {
				return false
			}
			n = max(n, level[r]+1)
		}
		if level[name] = n; n == MaxSourceChain+1 {
			w.problem(w.data[name], -1, []string{nData, name}, 4, SeverityError, fmt.Sprintf("more than %d data sources in a row read each the one before", MaxSourceChain), "ask for more at once, or have a data function of the plugin follow the objects")
			return false
		}
		w.tmpl.sources = append(w.tmpl.sources, name)
		w.tmpl.levels = max(w.tmpl.levels, n)
		return true
	}
	for _, name := range sortedKeys(w.data) {
		if !visit(name, nil) {
			return
		}
	}
}
