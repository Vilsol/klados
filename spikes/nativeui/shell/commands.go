package shell

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Chord is one key with modifiers, toolkit-agnostic. Key is upper case for
// letters ("K"), a name for others ("Enter", "Escape", "Tab", "F1",
// "Up"), or the character itself ("/", "?", ",").
type Chord struct {
	Ctrl, Alt, Shift, Super bool
	Key                     string
}

var keyNames = map[string]string{
	"esc": "Escape", "escape": "Escape", "enter": "Enter", "return": "Enter", "tab": "Tab",
	"space": "Space", "up": "Up", "down": "Down", "left": "Left", "right": "Right",
	"pageup": "PageUp", "pagedown": "PageDown", "home": "Home", "end": "End",
	"backspace": "Backspace", "delete": "Delete", "del": "Delete",
}

// ParseChord reads "Control+Shift+N", "Ctrl+k", "Meta+,", "?" (the app's
// keybinding format, frontend/src/lib/stores/shortcuts.svelte.ts, plus
// the common short names). Empty is no chord.
func ParseChord(s string) (Chord, error) {
	var c Chord
	if s == "" {
		return c, fmt.Errorf("empty chord")
	}
	parts := strings.Split(s, "+")
	// "Control++" is Control and "+".
	if strings.HasSuffix(s, "++") {
		parts = append(parts[:len(parts)-2], "+")
	}
	for i, p := range parts {
		last := i == len(parts)-1
		switch strings.ToLower(p) {
		case "control", "ctrl":
			c.Ctrl = true
		case "alt", "option":
			c.Alt = true
		case "shift":
			c.Shift = true
		case "meta", "super", "cmd":
			c.Super = true
		default:
			if !last || p == "" {
				return Chord{}, fmt.Errorf("bad chord %q", s)
			}
			c.Key = normKey(p)
		}
	}
	if c.Key == "" {
		return Chord{}, fmt.Errorf("chord %q has no key", s)
	}
	return c, nil
}

func normKey(k string) string {
	if n, ok := keyNames[strings.ToLower(k)]; ok {
		return n
	}
	if len(k) == 1 {
		return strings.ToUpper(k)
	}
	if (k[0] == 'f' || k[0] == 'F') && len(k) <= 3 {
		return "F" + k[1:]
	}
	return k
}

// String formats the chord for display ("Ctrl+Shift+N").
func (c Chord) String() string {
	var b strings.Builder
	for _, m := range []struct {
		on   bool
		name string
	}{{c.Ctrl, "Ctrl"}, {c.Alt, "Alt"}, {c.Shift, "Shift"}, {c.Super, "Super"}} {
		if m.on {
			b.WriteString(m.name + "+")
		}
	}
	b.WriteString(c.Key)
	return b.String()
}

// Command is an action of the app: in the palette, and bound to keys.
type Command struct {
	ID       string
	Title    string
	Category string
	// Keys are the default bindings; config.Keybindings[ID] replaces them.
	Keys []Chord
	// Hidden commands are bound to keys but not listed in the palette.
	Hidden bool
	// Global commands fire even while a text field or terminal has focus.
	Global  bool
	Enabled func() bool
	Run     func()
}

// Commands is the registry. Dynamic sources (resource kinds, contexts,
// open tabs) are added with AddSource and asked on every palette query.
type Commands struct {
	byID      map[string]*Command
	order     []string
	overrides map[string][]Chord
	sources   []func() []Command
}

// NewCommands makes an empty registry.
func NewCommands() *Commands {
	return &Commands{byID: map[string]*Command{}, overrides: map[string][]Chord{}}
}

// Add registers c, replacing a command with the same ID.
func (r *Commands) Add(c Command) {
	if _, ok := r.byID[c.ID]; !ok {
		r.order = append(r.order, c.ID)
	}
	r.byID[c.ID] = &c
}

// AddSource adds a provider of palette entries computed per query.
func (r *Commands) AddSource(fn func() []Command) { r.sources = append(r.sources, fn) }

// Get returns a registered command.
func (r *Commands) Get(id string) (*Command, bool) {
	c, ok := r.byID[id]
	return c, ok
}

// SetOverrides applies the user's keybindings (config.Keybindings: id to
// chord string; "" unbinds). Bad chords are returned and skipped.
func (r *Commands) SetOverrides(m map[string]string) []error {
	r.overrides = map[string][]Chord{}
	var errs []error
	for id, s := range m {
		if s == "" {
			r.overrides[id] = []Chord{}
			continue
		}
		c, err := ParseChord(s)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
			continue
		}
		r.overrides[id] = []Chord{c}
	}
	return errs
}

// KeysOf are the command's effective bindings.
func (r *Commands) KeysOf(id string) []Chord {
	if k, ok := r.overrides[id]; ok {
		return k
	}
	if c, ok := r.byID[id]; ok {
		return c.Keys
	}
	return nil
}

// Lookup finds the enabled command bound to ch. inText restricts it to
// Global commands (a text field, editor or terminal has the keys).
func (r *Commands) Lookup(ch Chord, inText bool) (*Command, bool) {
	for _, id := range r.order {
		c := r.byID[id]
		if inText && !c.Global {
			continue
		}
		if !slices.Contains(r.KeysOf(id), ch) {
			continue
		}
		if c.Enabled != nil && !c.Enabled() {
			continue
		}
		return c, true
	}
	return nil, false
}

// Conflicts lists the chords bound to more than one command.
func (r *Commands) Conflicts() map[Chord][]string {
	seen := map[Chord][]string{}
	for _, id := range r.order {
		for _, k := range r.KeysOf(id) {
			seen[k] = append(seen[k], id)
		}
	}
	for k, ids := range seen {
		if len(ids) < 2 {
			delete(seen, k)
		}
	}
	return seen
}

// Match is one palette result.
type Match struct {
	Command
	Score int
	// Pos are byte offsets in Title that matched, for highlighting.
	Pos []int
}

// CategoryOrder is the palette's group order (CommandPalette.svelte).
var CategoryOrder = []string{"Navigate", "Tabs", "Custom Resources", "Actions", "View", "Clusters", "Plugins"}

func catRank(c string) int {
	if i := slices.Index(CategoryOrder, c); i >= 0 {
		return i
	}
	return len(CategoryOrder)
}

// Query returns the palette's entries for q, best first, at most limit.
// An empty q lists everything in category order. The app today matches a
// substring; this is a fuzzy subsequence match on the title, with the
// category as a fallback.
func (r *Commands) Query(q string, limit int) []Match {
	var all []Command
	for _, id := range r.order {
		c := r.byID[id]
		if c.Hidden || (c.Enabled != nil && !c.Enabled()) {
			continue
		}
		all = append(all, *c)
	}
	for _, src := range r.sources {
		all = append(all, src()...)
	}
	q = strings.TrimSpace(q)
	var out []Match
	for _, c := range all {
		s, pos, ok := Fuzzy(q, c.Title)
		if !ok {
			cs, _, cok := Fuzzy(q, c.Category+" "+c.Title)
			if !cok {
				continue
			}
			s, pos = cs-10, nil
		}
		out = append(out, Match{Command: c, Score: s, Pos: pos})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if q == "" {
			return catRank(out[i].Category) < catRank(out[j].Category)
		}
		return out[i].Score > out[j].Score
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}
