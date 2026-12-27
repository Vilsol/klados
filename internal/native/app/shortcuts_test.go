package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/ui/keys"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// Every key does one thing: no two commands have the same, each can be read,
// and those that a part of the window has a use for too are known.
func TestKeys_NoTwoCommandsHaveTheSame(t *testing.T) {
	r := open(t, uitest.New(t, two()), 0, 0)
	of, ids := map[keys.Chord]string{}, map[string]bool{}
	var groups []string
	for _, c := range r.commandList() {
		if len(groups) == 0 || groups[len(groups)-1] != c.group {
			testza.AssertNotContains(t, groups, c.group, "a group is in one place, for the help: "+c.id)
			groups = append(groups, c.group)
		}
		testza.AssertFalse(t, ids[c.id], c.id)
		ids[c.id] = true
		if c.keys != "" {
			testza.AssertEqual(t, c.keys, keys.Resolved{Chords: keys.Chords(c.keys)}.String())
		}
		for _, chord := range keys.Chords(c.keys) {
			testza.AssertEqual(t, "", of[chord], chord.String()+" of "+c.id)
			of[chord] = c.id
		}
	}
	shared, helped := map[string]bool{}, map[string]bool{}
	for _, g := range helpGroups() {
		for _, k := range g.lines {
			for _, id := range strings.Fields(k.ids) {
				testza.AssertTrue(t, ids[id], id+" is no command")
				testza.AssertFalse(t, helped[id], id+" is in the help twice")
				helped[id] = true
			}
			if k.chords != "" {
				testza.AssertEqual(t, k.chords, keys.Resolved{Chords: keys.Chords(k.chords)}.String())
			}
			for _, chord := range keys.Chords(k.chords) {
				if id := of[chord]; id != "" {
					shared[chord.String()+" "+id] = true
				}
			}
		}
	}
	testza.AssertEqual(t, map[string]bool{
		"/ focus-search": true, "Ctrl+F focus-search-ctrl": true, "Delete delete-selected": true, "Ctrl+A select-all": true, "Ctrl+Shift+C copy-resource-names": true,
	}, shared, "a part of the window has the key first")
	for _, s := range r.shortcuts {
		testza.AssertEqual(t, "", s.Problem, s.id)
		testza.AssertTrue(t, helped[s.id] || s.keys == "", s.id+" has a key and is not in the help (helpGroups)")
	}
}

// The keys of the settings of the desktop app hold here, and the help, the
// palette and the hints say them.
func TestKeys_ThoseOfTheUser(t *testing.T) {
	m := uitest.New(t, two())
	settings(t, `{"schemaVersion":1,"keybindings":{"command-palette":"Control+Shift+P","toggle-sidebar":"Control+j","shortcut-help":"Alt+h","focus-search":"x","create-resource":"Enter"}}`)
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")

	u.press("Ctrl+K")
	u.misses("dialog", "Find a kind, an object, a cluster or a command")
	u.press("Ctrl+Shift+P")
	u.types("sidebar")
	u.reads("item", "Show or hide the sidebar, …", "")
	u.sees("text", "Ctrl+J")
	u.press("Escape", "Ctrl+J")
	u.misses("tree", "Kinds")
	u.press("Ctrl+B")
	u.misses("tree", "Kinds")
	u.press("Ctrl+J")
	u.sees("tree", "Kinds")
	u.sees("text", "Find…   Ctrl+Shift+P")
	u.sees("text", "Read-only: nothing here changes a cluster  ·  Alt+H: the keys")

	// A letter is a key only where nothing is typed.
	u.types("x")
	u.client.focused(listID + ":filter")
	u.types("xx")
	u.press("Escape", "Escape")

	u.press("Alt+H")
	u.sees("item", "Ctrl+Shift+P: Find a kind, an object, a cluster or a command Your key")
	u.sees("item", "X: Filter what is listed Your key")
	u.sees("item", "Ctrl+F: Filter what is listed, or search the text")
	u.sees("button", "Change the keys…")
	for _, item := range []string{"Ctrl+N or Ctrl+Shift+N: Create an object Enter is what lists and buttons need", "None: Open or close the bottom panel Ctrl+J is that of “Show or hide the sidebar” now"} {
		u.until(item, func() bool {
			u.press("Down")
			return slices.ContainsFunc(u.look(), func(h thing) bool { return !h.hidden && h.called("item", item) })
		})
	}
}

func (u *user) headings() (out []string) {
	for _, h := range u.look() {
		if h.role == "heading" && !h.hidden {
			out = append(out, h.Label)
		}
	}
	return out
}

func TestHelp(t *testing.T) {
	m := uitest.New(t, two())
	settings(t, `{"schemaVersion":1,"keybindings":{"theme-dark":"Alt+k"}}`)
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")
	off := func(name string, off bool) {
		u.Helper()
		u.wait("item", name, "dimmed or not", func(h thing) bool { return h.State.Has(gui.AccessStateDisabled) == off })
	}
	u.check("in two columns, and whole", func(u *user) {
		u.client.resize(1280, 2000)
		u.types("?")
		u.isAt("textbox", "Find a key by what it does, or by its name")
		var left, right float32
		for _, h := range u.look() {
			if h.role == "item" && strings.HasPrefix(h.Label, "Ctrl+K: ") {
				left = h.X
			}
			if h.role == "item" && strings.HasPrefix(h.Label, "Ctrl+Q: ") {
				right = h.X
			}
		}
		testza.AssertGreater(t, right, left+400)
		testza.AssertEqual(t, "Basics", u.headings()[0])
		testza.AssertEqual(t, []string{"The window", "Other commands"}, u.headings()[len(u.headings())-2:])
		u.sees("item", "Alt+K: Use dark colours Your key")
		u.sees("item", "Alt+Left or Alt+Right or the mouse’s back and forward: Back, forward")
	})
	u.check("what is not on this screen is dimmed", func(u *user) {
		off("Delete: Delete what is selected", false)
		off("Space or Ctrl and a click, or its box: Select the row, or no longer", false)
		off("End: Go to the end, and follow it", true)
		off("Ctrl+E: Edit it, or stop", true)
	})
	u.check("filtered", func(u *user) {
		u.types("logs")
		u.sees("heading", "Logs")
		u.misses("heading", "Basics")
		u.press("Escape")
		u.isAt("grid", "Pods")
		u.press("Ctrl+K")
		u.types("show the keys")
		u.press("Enter")
		off("Delete: Delete what is selected", false) // the rows have the keyboard behind it
		u.types("ctrl+j")
		testza.AssertEqual(u, []string{"Ctrl+J: Open or close the bottom panel"}, u.items())
		u.types("nothing")
		u.sees("text", "No key does that")
		u.press("Escape")
	})
	u.check("in one column", func(u *user) {
		u.client.resize(700, 900)
		u.types("?")
		u.sees("heading", "Basics")
		u.whole("over:keys", 13)
		u.press("Escape")
		u.isAt("grid", "Pods")
	})
	u.check("over the log of a pod", func(u *user) {
		u.client.resize(1280, 2000)
		u.press("Down", "Enter")
		u.click("tab", "Logs")
		u.until("the log", func() bool { return u.client.logHere() != nil })
		u.press("Ctrl+K")
		u.types("show the keys")
		u.press("Enter")
		off("End: Go to the end, and follow it", false)
		off("Alt+Enter: Full size, or back", false)
		off("Ctrl+S: Save", true)
	})
}

// What a text, a shell, a picker and a dialog leave to the window.
func TestKeys_WhereTheyWork(t *testing.T) {
	m := uitest.New(t, two())
	m.AllowWrites = true
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")

	u.check("in a text", func(u *user) {
		u.types("/pod?")
		u.press("Ctrl+A", "Delete")
		u.misses("dialog", "Keys")
		u.press("Ctrl+B")
		u.misses("tree", "Kinds")
		u.press("Ctrl+B")
		u.sees("tree", "Kinds")
		u.press("Escape", "Escape")
	})
	u.check("over a picker", func(u *user) {
		u.press("Alt+O", "Ctrl+B", "Alt+Left")
		u.sees("dialog", "Choose columns")
		u.press("Ctrl+K")
		u.sees("dialog", "Find a kind, an object, a cluster or a command")
		u.press("Escape")
		u.sees("tree", "Kinds")
	})
	u.check("over a dialog", func(u *user) {
		u.isAt("grid", "Pods")
		u.press("Home", "Delete", "Ctrl+K", "Ctrl+B", "?")
		u.misses("dialog", "Find a kind, an object, a cluster or a command")
		u.sees("button", "Cancel")
		u.press("Escape")
		u.sees("tree", "Kinds")
	})
}
