//go:build linux

package readertest

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/godbus/dbus/v5"

	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// form is a window with a button, a list of rows and an input.
type form struct {
	rows    []string
	pressed int
	text    string
}

func (f *form) view(w *gui.Window) gui.View {
	rows := make([]gui.View, 0, len(f.rows))
	for _, row := range f.rows {
		rows = append(rows, gui.Row(gui.ContainerCfg{
			ID: "row:" + row, Width: 100, Height: 20, Sizing: gui.FixedFixed, A11YRole: gui.AccessRoleListItem, A11YCfg: gui.A11YCfg{A11YLabel: row, A11YDescription: "about " + row},
		}))
	}
	return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Content: []gui.View{
		gui.Button(gui.ButtonCfg{ID: "f:go", Label: "Go", OnClick: func(gui.EventCtx) { f.pressed++ }}),
		gui.Column(gui.ContainerCfg{ID: "f:list", A11YRole: gui.AccessRoleList, A11YCfg: gui.A11YCfg{A11YLabel: "Rows"}, Content: rows}),
		gui.Text(gui.TextCfg{Text: "\uf00d"}),
		gui.Input(gui.InputCfg{ID: "f:in", Text: f.text, Width: 300, A11YCfg: gui.A11YCfg{A11YLabel: "Field"}, OnTextChanged: func(text string, _ gui.EventCtx) { f.text = text }}),
	}})
}

func open(t *testing.T, f *form) (*Reader, *gui.Window) {
	w := gui.NewTestWindow(t, gui.WindowCfg{Title: "Rows of a test", Width: 400, Height: 300, OnInit: func(w *gui.Window) { w.SetView(f.view) }})
	return Open(t, w, nil), w
}

func TestTree_IsWhatClientsWalk(t *testing.T) {
	f := &form{rows: []string{"one", "two"}}
	r, _ := open(t, f)
	testza.AssertEqual(t, "application", r.App().Role())
	testza.AssertEqual(t, int32(1), r.App().Get("Accessible.ChildCount"))
	testza.AssertEqual(t, "go-gui", r.App().Get("Application.ToolkitName"))

	window := r.Window()
	testza.AssertEqual(t, "Rows of a test", window.Name())
	testza.AssertEqual(t, "frame", window.Role())
	testza.AssertTrue(t, window.Is(Active))

	list := r.Find("list", "Rows")
	testza.AssertEqual(t, int32(2), list.Get("Accessible.ChildCount"))
	two := list.Kids()[1]
	testza.AssertEqual(t, "two", two.Name())
	testza.AssertEqual(t, "about two", two.Description())
	testza.AssertEqual(t, "row:two", two.Get("Accessible.AccessibleId"))
	testza.AssertEqual(t, int32(1), two.Call("Accessible.GetIndexInParent")[0])
	testza.AssertEqual(t, []any{r.app.Name, list.Path}, two.Get("Accessible.Parent"))
	testza.AssertEqual(t, two.Path, list.Call("Accessible.GetChildAtIndex", int32(1))[0].([]any)[1])
	testza.AssertEqual(t, dbus.ObjectPath("/org/a11y/atspi/null"), list.Call("Accessible.GetChildAtIndex", int32(2))[0].([]any)[1])

	x, y := two.Call("Component.GetExtents", uint32(1))[0].([]any), r.Window().Call("Component.GetExtents", uint32(0))[0].([]any)
	testza.AssertEqual(t, []any{int32(100), int32(20)}, x[2:])
	testza.AssertEqual(t, []any{int32(0), int32(0), int32(400), int32(300)}, y)
	under := r.Window().Call("Component.GetAccessibleAtPoint", x[0].(int32)+5, x[1].(int32)+5, uint32(1))[0].([]any)
	testza.AssertEqual(t, two.Path, under[1])

	for _, kid := range window.Kids() {
		testza.AssertNotEqual(t, "\uf00d", kid.Name(), "an icon is nothing to read")
	}
}

func TestTree_AThingKeepsItsPath(t *testing.T) {
	f := &form{rows: []string{"one", "two"}}
	r, w := open(t, f)
	two := r.Find("list item", "two")

	f.rows = []string{"none", "one", "two"}
	w.InvalidateLayout()
	r.Heard()
	testza.AssertEqual(t, "two", two.Name())
	testza.AssertEqual(t, int32(2), two.Call("Accessible.GetIndexInParent")[0])
	testza.AssertEqual(t, two.Path, r.Find("list item", "two").Path)
}

func TestEvents_FocusAndNames(t *testing.T) {
	f := &form{rows: []string{"one"}}
	r, w := open(t, f)
	button := r.Find("button", "Go")
	testza.AssertTrue(t, button.Call("Component.GrabFocus")[0].(bool))
	e := r.Hear("object:state-changed:focused")
	testza.AssertEqual(t, Event{Kind: "object:state-changed:focused", Path: button.Path, A: 1, Any: int32(0)}, e)
	testza.AssertTrue(t, button.Is(Focused))

	testza.AssertEqual(t, "press", button.Call("Action.GetName", int32(0))[0])
	testza.AssertTrue(t, button.Call("Action.DoAction", int32(0))[0].(bool))
	r.Heard()
	testza.AssertEqual(t, 1, f.pressed)

	w.Config.Title = "Another title"
	w.InvalidateLayout()
	testza.AssertEqual(t, "Another title", r.Hear("object:property-change:accessible-name").Any)

	w.EventFn(&gui.Event{Type: gui.EventUnfocused})
	r.Hear("window:deactivate")
	testza.AssertFalse(t, r.Window().Is(Active))
	testza.AssertFalse(t, button.Is(Focused))
}

// menu is a line to type into over a list whose rows the arrow keys choose, and
// a list that has the keyboard itself.
func TestEvents_WhatTheKeysAreAt(t *testing.T) {
	field, grid := "row:a", "row:c"
	row := func(id string) gui.View {
		return gui.Row(gui.ContainerCfg{ID: id, Width: 50, Height: 20, Sizing: gui.FixedFixed, A11YRole: gui.AccessRoleListItem, A11YCfg: gui.A11YCfg{A11YLabel: id}})
	}
	w := gui.NewTestWindow(t, gui.WindowCfg{Width: 400, Height: 300, OnInit: func(w *gui.Window) {
		w.SetView(func(*gui.Window) gui.View {
			return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Content: []gui.View{
				gui.Input(gui.InputCfg{ID: "f:in", Width: 100, A11YCfg: gui.A11YCfg{A11YLabel: "Find"}, A11YActive: field}), row("row:a"), row("row:b"),
				gui.Column(gui.ContainerCfg{ID: "f:grid", Focusable: true, A11YRole: gui.AccessRoleGrid, A11YCfg: gui.A11YCfg{A11YLabel: "Grid"}, A11YActive: grid, Content: []gui.View{row("row:c"), row("row:d")}}),
			}})
		})
	}})
	w.TestRender(nil)
	testza.AssertNoError(t, w.TestFocus("f:in"))
	r := Open(t, w, nil)
	at := func(e Event) string { return r.At(e.Any.([]any)[1].(dbus.ObjectPath)).Name() }
	testza.AssertEqual(t, "row:a", at(r.Hear("object:active-descendant-changed")))
	field = "row:b"
	w.InvalidateLayout()
	testza.AssertEqual(t, "row:b", at(r.Hear("object:active-descendant-changed")))
	testza.AssertTrue(t, r.Find("entry", "Find").Is(Focused), "the keys still go to the field")

	testza.AssertNoError(t, w.TestFocus("f:grid"))
	e := r.Hear("object:state-changed:focused")
	for e.A == 0 {
		e = r.Hear("object:state-changed:focused")
	}
	testza.AssertEqual(t, "row:c", r.At(e.Path).Name())
	grid = "row:d"
	w.InvalidateLayout()
	testza.AssertEqual(t, int32(0), r.Hear("object:state-changed:focused").A)
	e = r.Hear("object:state-changed:focused")
	testza.AssertEqual(t, "row:d", r.At(e.Path).Name())
	testza.AssertTrue(t, r.At(e.Path).Is(Focused))
	testza.AssertFalse(t, r.Find("panel", "Grid").Is(Focused))
}
