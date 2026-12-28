// Package keys has what the shortcuts of the client are, without a toolkit: how
// config.json and the help write a chord, and which one each command has once
// those of the user are taken in.
package keys

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Chord is a key with what is held down.
type Chord struct {
	Ctrl, Alt, Shift, Super bool
	// Key is what KeyboardEvent.key calls it, a letter in lower case.
	Key string
}

var modifiers = []struct {
	name string
	of   func(*Chord) *bool
}{
	{"Control+", func(c *Chord) *bool { return &c.Ctrl }}, {"Ctrl+", func(c *Chord) *bool { return &c.Ctrl }}, {"Alt+", func(c *Chord) *bool { return &c.Alt }},
	{"Shift+", func(c *Chord) *bool { return &c.Shift }}, {"Meta+", func(c *Chord) *bool { return &c.Super }}, {"Super+", func(c *Chord) *bool { return &c.Super }},
}

// named are the keys with a name, and what the help calls them.
var named = map[string]string{
	" ": "Space", "Enter": "Enter", "Escape": "Escape", "Tab": "Tab", "Backspace": "Backspace", "Delete": "Delete", "Insert": "Insert", "Home": "Home", "End": "End",
	"PageUp": "PgUp", "PageDown": "PgDn", "ArrowUp": "Up", "ArrowDown": "Down", "ArrowLeft": "Left", "ArrowRight": "Right", "ContextMenu": "Menu",
	"F1": "F1", "F2": "F2", "F3": "F3", "F4": "F4", "F5": "F5", "F6": "F6", "F7": "F7", "F8": "F8", "F9": "F9", "F10": "F10", "F11": "F11", "F12": "F12",
}

// Parse reads a chord as the web app's settings write it ("Control+Shift+N"),
// or as String does.
func Parse(s string) (c Chord, ok bool) {
	for again := true; again; {
		again = false
		for _, m := range modifiers {
			if rest, found := strings.CutPrefix(s, m.name); found {
				*m.of(&c), s, again = true, rest, true
			}
		}
	}
	for key, name := range named {
		if s == name {
			s = key
		}
	}
	if _, ok := named[s]; !ok {
		r, size := utf8.DecodeRuneInString(s)
		if size == 0 || size != len(s) || !unicode.IsGraphic(r) {
			return Chord{}, false
		}
		s = strings.ToLower(s)
	}
	c.Key = s
	return c, !c.held() || len(s) == 1 || named[s] != ""
}

func (c Chord) String() string { return strings.Join(c.Parts(), "+") }

// Parts are the keys of the chord, as the help calls them.
func (c Chord) Parts() (out []string) {
	for _, m := range []struct {
		on   bool
		name string
	}{{c.Ctrl, "Ctrl"}, {c.Alt, "Alt"}, {c.Shift, "Shift"}, {c.Super, "Super"}} {
		if m.on {
			out = append(out, m.name)
		}
	}
	if name, ok := named[c.Key]; ok {
		return append(out, name)
	}
	return append(out, strings.ToUpper(c.Key))
}

// Written is the chord as config.json has it.
func (c Chord) Written() string {
	var out strings.Builder
	for _, m := range []struct {
		on   bool
		name string
	}{{c.Ctrl, "Control+"}, {c.Alt, "Alt+"}, {c.Shift, "Shift+"}, {c.Super, "Meta+"}} {
		if m.on {
			out.WriteString(m.name)
		}
	}
	return out.String() + c.Key
}

// Unusable is why no command can have it, "" if one can.
func (c Chord) Unusable() string {
	if c.needed() {
		return c.String() + " is what lists and buttons need"
	}
	return ""
}

// held says whether it is more than a key, or one with Shift.
func (c Chord) held() bool { return c.Ctrl || c.Alt || c.Super }

func (c Chord) function() bool { return len(c.Key) > 1 && c.Key[0] == 'F' }

// Types says whether a field that is typed into has a use for it.
func (c Chord) Types() bool {
	if c.Ctrl && !c.Alt && !c.Super {
		return slices.Contains([]string{"a", "c", "v", "x", "y", "z"}, c.Key)
	}
	return !c.held() && !c.function() && c.Key != "Escape"
}

// Char is the character it types, "" for none.
func (c Chord) Char() string {
	if c.held() || utf8.RuneCountInString(c.Key) != 1 {
		return ""
	}
	return c.Key
}

// needed: lists, buttons and menus have nothing else.
func (c Chord) needed() bool {
	return !c.held() && slices.Contains([]string{"Enter", " ", "Tab", "Escape", "ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Home", "End", "PageUp", "PageDown", "ContextMenu"}, c.Key)
}

// Binding is a command, what the help calls it, and the keys that klados gives
// it: chords with " or " in between, "" for none.
type Binding struct{ ID, Title, Keys string }

// Resolved is what the keys of a command are.
type Resolved struct {
	Chords []Chord
	// Own: they are the user's.
	Own bool
	// Problem is why they are not what the user or klados wanted, "" if they
	// are.
	Problem string
}

func (r Resolved) String() string {
	var out []string
	for _, c := range r.Chords {
		out = append(out, c.String())
	}
	return strings.Join(out, " or ")
}

// Chords are those of the Keys of a Binding.
func Chords(keys string) (out []Chord) {
	for text := range strings.SplitSeq(keys, " or ") {
		if c, ok := Parse(text); ok {
			out = append(out, c)
		}
	}
	return out
}

// Resolve gives each binding its keys: what own has for its ID, or its own. No
// two have the same: the user's choice comes before that of klados.
func Resolve(all []Binding, own map[string]string) []Resolved {
	out := make([]Resolved, len(all))
	taken := map[Chord]string{}
	for i, b := range all {
		text := own[b.ID]
		if text == "" {
			continue
		}
		c, ok := Parse(text)
		switch says := c.String(); {
		case !ok:
			out[i].Problem = "Klados does not know the key " + text
		case taken[c] != "":
			out[i].Problem = says + " is that of “" + taken[c] + "” already"
		case c.needed():
			out[i].Problem = c.Unusable()
		default:
			out[i].Chords, out[i].Own, taken[c] = []Chord{c}, true, b.Title
		}
	}
	for i, b := range all {
		if out[i].Own {
			continue
		}
		for _, c := range Chords(b.Keys) {
			if by := taken[c]; by == "" {
				out[i].Chords = append(out[i].Chords, c)
			} else if out[i].Problem == "" {
				out[i].Problem = c.String() + " is that of “" + by + "” now"
			}
		}
	}
	return out
}
