//go:build linux

package app

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/godbus/dbus/v5"

	"github.com/Vilsol/klados/internal/native/readertest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// hears waits for the keyboard to come to something, and gives it.
func hears(x *readertest.Reader) readertest.Thing {
	x.Helper()
	for {
		if e := x.Hear("object:state-changed:focused"); e.A == 1 {
			return x.At(e.Path)
		}
	}
}

// Somebody who hears the window goes through a list, chooses a command, and edits a
// Deployment, with the keyboard and the bus alone.
func TestAScreenReader(t *testing.T) {
	u, sent := at(t, deployments, true, nil)
	name := u.name()
	x := readertest.Open(t, u.w, u.desk)

	u.click("tab", "YAML")
	u.click("button", "Edit")
	yaml := x.Find("text", "YAML of Deployment "+name)
	testza.AssertTrue(t, yaml.Is(readertest.Editable))
	all := yaml.Text(0, -1)
	testza.AssertContains(t, all, "\nkind: Deployment\n")
	x.Heard()

	// The replicas are found, selected and typed over.
	before, _, _ := strings.Cut(all, "replicas: ")
	from := len([]rune(before)) + len("replicas: ")
	line, _, end := yaml.Around(from, readertest.Line)
	testza.AssertTrue(t, yaml.Call("Text.SetSelection", int32(0), int32(from), int32(end-1))[0].(bool))
	x.Hear("object:text-selection-changed")
	u.types("7")
	testza.AssertEqual(t, "7", x.Hear("object:text-changed:insert").Any)
	now, _, _ := yaml.Around(from, readertest.Line)
	testza.AssertEqual(t, line[:strings.Index(line, ":")]+": 7\n", now)
	testza.AssertTrue(t, yaml.Call("EditableText.InsertText", int32(from+1), ": 8", int32(3))[0].(bool))
	testza.AssertContains(t, x.Hear("object:announcement").Any, "Error: ")
	testza.AssertContains(t, yaml.Description(), "Error: ")
	u.press("Ctrl+Z")
	testza.AssertEqual(t, 0, len(sent.list()))

	// What was typed is not thrown away without a question, which gets the keyboard.
	u.press("Escape", "Alt+Left")
	u.sees("dialog", "Discard your changes?")
	testza.AssertContains(t, x.Everything(), "dialog \"Discard your changes?\"")
	u.click("button", "Discard")
}

// The list says the row that the keyboard is on, with its cells, and the palette the
// match that Enter would take.
func TestAScreenReader_ListsAndPickers(t *testing.T) {
	r := openOn(t, pods, 0)
	u := sit(t, r.w)
	u.client = r
	r.sh.CloseObject()
	u.sees("grid", "Pods")
	x := readertest.Open(t, u.w, u.desk)
	r.w.SetFocus(listRows)
	u.press("Home")
	x.Heard()
	u.press("Down")
	row := hears(x)
	testza.AssertEqual(t, "list item", row.Role())
	x.Heard()
	u.press("Down")
	next := hears(x)
	testza.AssertNotEqual(t, row.Name(), next.Name())
	testza.AssertContains(t, next.Description(), "Status Running, Restarts 0")
	testza.AssertTrue(t, next.Is(readertest.Focused))
	testza.AssertTrue(t, next.Is(readertest.Selected))

	x.Heard()
	u.press("Ctrl+K")
	testza.AssertEqual(t, "entry", hears(x).Role())
	x.Heard()
	u.types("nodes")
	match := x.At(x.Hear("object:active-descendant-changed").Any.([]any)[1].(dbus.ObjectPath))
	testza.AssertEqual(t, "list item", match.Role())
	u.press("Escape")
}

// Nothing on the bus holds a value of a Secret before the user asks for it.
func TestAScreenReader_Secrets(t *testing.T) {
	r := openOn(t, synthetic.GVRSecrets, 0)
	r.patch(synthetic.GVRSecrets, map[string]any{"data": map[string]any{"password": base64.StdEncoding.EncodeToString([]byte("pl4nted"))}})
	u := sit(t, r.w)
	u.client = r
	u.click("tab", "Data")
	u.sees("button", "Reveal value of password")
	x := readertest.Open(t, u.w, u.desk)
	testza.AssertContains(t, x.Everything(), "Reveal value of password")
	testza.AssertNotContains(t, x.Everything(), "pl4nted")
	u.click("button", "Reveal value of password")
	u.sees("text", "pl4nted")
	testza.AssertContains(t, x.Everything(), "pl4nted")
}
