//go:build linux

package readertest

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
)

// field is a window with one input.
type field struct {
	gui.InputCfg
	edits int
}

func openField(t *testing.T, cfg gui.InputCfg) (*Reader, *gui.Window, *field, Thing) {
	f := &field{InputCfg: cfg}
	f.ID, f.Width, f.A11YLabel = "f:in", 300, "Field"
	if f.Mode == gui.InputMultiline {
		f.Height = 200
	}
	f.OnTextChanged = func(text string, _ gui.EventCtx) { f.Text = text; f.edits++ }
	w := gui.NewTestWindow(t, gui.WindowCfg{Width: 400, Height: 300, OnInit: func(w *gui.Window) {
		w.SetView(func(*gui.Window) gui.View {
			return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Content: []gui.View{gui.Input(f.InputCfg)}})
		})
	}})
	w.TestRender(nil)
	testza.AssertNoError(t, w.TestFocus("f:in"))
	r := Open(t, w, nil)
	role := "entry"
	if f.IsPassword {
		role = "password text"
	} else if f.Mode == gui.InputMultiline {
		role = "text"
	}
	x := r.Find(role, "Field")
	r.Heard()
	return r, w, f, x
}

// mixed has characters of one to four bytes, one of two code points, an emoji of
// several, and a line that ends as in a file of Windows.
const mixed = "aé日本 e\u0301 👩‍🚀 z\r\nend"

func TestText_CountsCharacters(t *testing.T) {
	r, _, _, x := openField(t, gui.InputCfg{Text: mixed, Mode: gui.InputMultiline})
	_ = r
	testza.AssertEqual(t, len([]rune(mixed)), x.Len())
	testza.AssertEqual(t, mixed, x.Text(0, -1))
	testza.AssertEqual(t, "日本", x.Text(2, 4))
	testza.AssertEqual(t, int32('本'), x.Call("Text.GetCharacterAtOffset", int32(3))[0])
	testza.AssertEqual(t, "", x.Text(90, 100))

	around := func(at int, unit uint32, text string, from, to int) {
		t.Helper()
		got, start, end := x.Around(at, unit)
		testza.AssertEqual(t, []any{text, from, to}, []any{got, start, end})
	}
	around(6, Char, "e\u0301", 5, 7) // its accent alone is no character to a user
	around(9, Char, "👩‍🚀", 8, 11)
	around(13, Char, "\r\n", 13, 15)
	around(0, Word, "aé日本 ", 0, 5)
	around(3, Line, "aé日本 e\u0301 👩‍🚀 z\r\n", 0, 15)
	around(18, Line, "end", 15, 18)
	around(18, Char, "", 18, 18)

	testza.AssertTrue(t, x.Is(Editable))
	testza.AssertTrue(t, x.Is(MultiLine))
	testza.AssertEqual(t, int32(0), x.Get("Accessible.ChildCount"), "the drawn text is no second one")
}

func TestText_CaretAndSelection(t *testing.T) {
	r, w, _, x := openField(t, gui.InputCfg{Text: "日本 abc def"})
	testza.AssertTrue(t, x.Is(SingleLine))
	testza.AssertTrue(t, x.Call("Text.SetCaretOffset", int32(3))[0].(bool))
	testza.AssertEqual(t, int32(3), r.Hear("object:text-caret-moved").A)
	testza.AssertEqual(t, 3, x.Caret())
	_, _, selected := x.Selection()
	testza.AssertFalse(t, selected)

	testza.AssertNoError(t, w.TestKey("f:in", gui.KeyRight, gui.ModShift))
	testza.AssertNoError(t, w.TestKey("f:in", gui.KeyRight, gui.ModShift))
	r.Hear("object:text-selection-changed")
	from, to, _ := x.Selection()
	testza.AssertEqual(t, []int{3, 5, 5}, []int{from, to, x.Caret()})
	testza.AssertTrue(t, x.Call("Text.RemoveSelection", int32(0))[0].(bool))
	_, _, selected = x.Selection()
	testza.AssertFalse(t, selected)

	testza.AssertTrue(t, x.Call("Text.SetSelection", int32(0), int32(7), int32(10))[0].(bool))
	testza.AssertEqual(t, 10, x.Caret())
	testza.AssertNoError(t, w.TestType("f:in", "x"))
	testza.AssertEqual(t, "日本 abc x", x.Text(0, -1))
}

func TestText_TellsOfWhatIsTyped(t *testing.T) {
	r, w, _, x := openField(t, gui.InputCfg{Text: "日本"})
	testza.AssertNoError(t, w.TestKey("f:in", gui.KeyEnd, gui.ModNone))
	r.Heard()
	testza.AssertNoError(t, w.TestType("f:in", "é"))
	testza.AssertEqual(t, Event{Kind: "object:text-changed:insert", Path: x.Path, A: 2, B: 1, Any: "é"}, r.Hear("object:text-changed:insert"))
	testza.AssertEqual(t, int32(3), r.Hear("object:text-caret-moved").A)

	testza.AssertNoError(t, w.TestKey("f:in", gui.KeyBackspace, gui.ModNone))
	testza.AssertEqual(t, Event{Kind: "object:text-changed:delete", Path: x.Path, A: 2, B: 1, Any: "é"}, r.Hear("object:text-changed:delete"))
	testza.AssertEqual(t, "日本", x.Text(0, -1))
}

func TestText_APasswordStaysOne(t *testing.T) {
	r, w, f, x := openField(t, gui.InputCfg{Text: "secret", IsPassword: true})
	testza.AssertEqual(t, "••••••", x.Text(0, -1))
	testza.AssertNoError(t, w.TestType("f:in", "é"))
	testza.AssertEqual(t, "•", r.Hear("object:text-changed:insert").Any)
	testza.AssertEqual(t, 7, x.Len())
	testza.AssertEqual(t, "ésecret", f.Text)
}

func TestText_IsTypedInto(t *testing.T) {
	r, w, f, x := openField(t, gui.InputCfg{Text: "日本"})
	testza.AssertTrue(t, x.Call("EditableText.InsertText", int32(1), "ab!", int32(2))[0].(bool))
	testza.AssertEqual(t, "日ab本", f.Text)
	testza.AssertTrue(t, x.Call("EditableText.DeleteText", int32(0), int32(2))[0].(bool))
	testza.AssertEqual(t, "b本", f.Text)
	testza.AssertEqual(t, 2, f.edits)
	testza.AssertNoError(t, w.TestKey("f:in", gui.KeyZ, gui.ModCtrl))
	testza.AssertEqual(t, "日ab本", f.Text)

	f.ReadOnly = true
	w.InvalidateLayout()
	r.Heard()
	testza.AssertFalse(t, x.Is(Editable))
	testza.AssertFalse(t, x.Call("EditableText.SetTextContents", "gone")[0].(bool))
	testza.AssertEqual(t, "日ab本", f.Text)
}
