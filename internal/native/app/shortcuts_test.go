package app

import (
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"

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
	shared := map[string]bool{}
	for _, g := range widgetGroups {
		for _, k := range g.keys {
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
	u.sees("button", "Change the keys…")
	for _, item := range []string{"Ctrl+N or Ctrl+Shift+N: Create an object Enter is what lists and buttons need", "None: Open or close the bottom panel Ctrl+J is that of “Show or hide the sidebar” now"} {
		u.until(item, func() bool {
			u.press("Down")
			return slices.ContainsFunc(u.look(), func(h thing) bool { return !h.hidden && h.called("item", item) })
		})
	}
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
		u.press("Alt+N", "Ctrl+B", "Alt+Left")
		u.sees("dialog", "Choose namespaces")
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
