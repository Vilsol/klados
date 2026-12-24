package main

import (
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// What an application's own tests can do with FluidUI: no window, no display, no
// GPU and nothing drawn; widgets are found by role and name as a screen reader does.
type rig struct {
	t  *testing.T
	ui *fluidui.UI
}

func newRig(t *testing.T, e fluidui.Element) rig {
	t.Helper()
	ui := fluidui.NewUI()
	if err := ui.AddTree(e); err != nil {
		t.Fatal(err)
	}
	r := rig{t, ui}
	r.settle()
	return r
}

func (r rig) settle() {
	r.t.Helper()
	r.ui.Flush()
	if err := r.ui.Layout(fluidui.Rect{W: 800, H: 600}); err != nil {
		r.t.Fatal(err)
	}
	r.ui.Update(time.Second)
}

func (r rig) find(role fluidui.AccessibilityRole, name string) fluidui.AccessibilityNode {
	r.t.Helper()
	for _, n := range r.ui.AccessibilityTree() {
		if n.Role == role && n.Name == name {
			return n
		}
	}
	r.t.Fatalf("no %s %q in %+v", role, name, r.ui.AccessibilityTree())
	return fluidui.AccessibilityNode{}
}

func TestHeadless_InputByRoleAndName(t *testing.T) {
	value := fluidui.NewProperty("")
	r := newRig(t, fluidui.FlexColumn(
		fluidui.Input().ID(filterID).AccessibleName("Filter").BindValue(value).Width(fluidui.Px(300)).Height(fluidui.Px(32)),
	))
	n := r.find(fluidui.AccessibilityTextField, "Filter")
	r.ui.PointerDown(n.Bounds.X+4, n.Bounds.Y+4)
	r.ui.PointerUp(n.Bounds.X+4, n.Bounds.Y+4)
	if r.ui.Focused() != filterID {
		t.Fatalf("the click gave the keyboard to %q", r.ui.Focused())
	}
	r.ui.TextInput("pod ")
	r.ui.TextInput("שלום 名前 👩‍💻")
	r.settle()
	if got := value.Get(); got != "pod שלום 名前 👩‍💻" {
		t.Fatalf("typed %q", got)
	}
	// One step takes the emoji of three code points and two joiners as a whole.
	r.ui.KeyDown(fluidui.KeyBackspace, false)
	r.settle()
	if got := value.Get(); got != "pod שלום 名前 " {
		t.Fatalf("after backspace %q", got)
	}
	if !r.ui.Undo(filterID) || value.Get() != "pod שלום 名前 👩‍💻" {
		t.Fatalf("after undo %q", value.Get())
	}
	if text := r.find(fluidui.AccessibilityTextField, "Filter").Text; text == nil || text.Value != value.Get() {
		t.Fatalf("a screen reader gets %+v", text)
	}
}

func TestHeadless_InputMethod(t *testing.T) {
	value := fluidui.NewProperty("ab")
	r := newRig(t, fluidui.Input().ID(filterID).AccessibleName("Filter").BindValue(value).Width(fluidui.Px(300)))
	if err := r.ui.Focus(filterID); err != nil {
		t.Fatal(err)
	}
	if err := r.ui.SetSelection(filterID, 1, 1); err != nil {
		t.Fatal(err)
	}
	ime := r.ui.BeginTextInput()
	if ime == nil || !ime.Update(fluidui.TextComposition{Text: "なま", SelectionStart: 2, SelectionEnd: 2}) {
		t.Fatal("no preedit")
	}
	if value.Get() != "ab" {
		t.Fatalf("the preedit is in the value: %q", value.Get())
	}
	around, ok := ime.Context()
	if !ok || !ime.Commit(fluidui.TextInputCommit{Before: around.Before, Text: "名前", After: around.After}) {
		t.Fatal("not committed")
	}
	r.settle()
	if value.Get() != "a名前b" {
		t.Fatalf("committed %q", value.Get())
	}
}

func TestHeadless_ListRows(t *testing.T) {
	var picked int
	var list *fluidui.VirtualList
	r := newRig(t, fluidui.NewVirtualList(fluidui.VirtualListOptions{
		Count: 100_000, RowHeight: rowH, FixedRowHeight: true,
		Flex:            &fluidui.FlexStyle{Height: fluidui.Px(520)},
		Paint:           func(*fluidui.Renderer, int, fluidui.Rect, fluidui.VirtualRowState) {},
		AccessibleLabel: func(i int) string { return "ns/pod-" + string(rune('a'+i%26)) },
		OnSelect:        func(i int) { picked = i },
	}).ID(listID).Into(&list))
	n := r.find(fluidui.AccessibilityListItem, "ns/pod-d")
	t.Logf("nodes %d, row %+v of %d", len(r.ui.AccessibilityTree()), n.PositionInSet, n.SetSize)
	r.ui.PointerDown(n.Bounds.X+4, n.Bounds.Y+4)
	r.ui.PointerUp(n.Bounds.X+4, n.Bounds.Y+4)
	if picked != 3 || list.Selected() != 3 {
		t.Fatalf("picked %d, selected %d", picked, list.Selected())
	}
}
