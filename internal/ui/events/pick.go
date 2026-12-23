package events

import (
	"slices"
	"strings"
)

// Picker chooses some of the values that there are to filter by.
type Picker struct {
	// Filter is a part of the values to show.
	Filter string
	// first were chosen when it was opened, and stay on top: no row moves when
	// it is chosen.
	first []string
}

// Pick is a row of a Picker.
type Pick struct {
	// Value is "" for all of them.
	Value  string
	Count  int
	Chosen bool
}

func OpenPicker(chosen []string) *Picker { return &Picker{first: slices.Clone(chosen)} }

// Rows are the values that match, also those chosen that no event has any more.
func (p *Picker) Rows(known []Choice, chosen []string) (out []Pick) {
	if p.Filter == "" {
		out = append(out, Pick{Chosen: len(chosen) == 0})
	}
	add := func(c Choice) {
		if strings.Contains(strings.ToLower(c.Value), strings.ToLower(p.Filter)) {
			out = append(out, Pick{Value: c.Value, Count: c.Count, Chosen: slices.Contains(chosen, c.Value)})
		}
	}
	for _, v := range p.first {
		c := Choice{Value: v}
		if i := slices.IndexFunc(known, func(k Choice) bool { return k.Value == v }); i >= 0 {
			c = known[i]
		}
		add(c)
	}
	for _, c := range known {
		if !slices.Contains(p.first, c.Value) {
			add(c)
		}
	}
	return out
}

// Toggle is chosen with a value more, or one less; "" is none, which is all.
func Toggle(chosen []string, value string) []string {
	switch {
	case value == "":
		return nil
	case slices.Contains(chosen, value):
		return slices.DeleteFunc(slices.Clone(chosen), func(v string) bool { return v == value })
	}
	return append(slices.Clone(chosen), value)
}
