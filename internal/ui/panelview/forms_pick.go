package panelview

import "strings"

// Choice is something a picker offers.
type Choice struct {
	// Key is what is chosen, unique in its list.
	Key, Label, More string
}

// Choices is a list to choose from, of any length.
type Choices interface {
	Len() int
	// At is the i-th, false for one that cannot be taken yet: it is on its way, or
	// of the search before.
	At(i int) (Choice, bool)
	Search(text string)
	// Status is why there are none: they load, or nothing matches.
	Status() string
	// See says which are on the screen, for a list that loads them.
	See(first, count int)
	Close()
}

// Here are choices that are here as a whole.
type Here struct {
	// None says why there are none at all.
	None string

	all, found []Choice
	query      string
}

// Set replaces them, under the search of the user.
func (h *Here) Set(all []Choice) {
	h.all = all
	h.Search(h.query)
}

// Search takes those that have text in them.
func (h *Here) Search(text string) {
	h.query = text
	q := strings.ToLower(strings.TrimSpace(text))
	if q == "" {
		h.found = h.all
		return
	}
	h.found = nil
	for _, c := range h.all {
		if strings.Contains(strings.ToLower(c.Label+"\n"+c.Key+"\n"+c.More), q) {
			h.found = append(h.found, c)
		}
	}
}

func (h *Here) Len() int { return len(h.found) }

// At is the i-th that was found.
func (h *Here) At(i int) (Choice, bool) {
	if i < 0 || i >= len(h.found) {
		return Choice{}, false
	}
	return h.found[i], true
}

// Status is "" while there are some.
func (h *Here) Status() string {
	switch {
	case len(h.found) > 0:
		return ""
	case len(h.all) > 0:
		return "No match."
	case h.None != "":
		return h.None
	}
	return "Nothing to choose from."
}

func (h *Here) See(int, int) {}
func (h *Here) Close()       {}
