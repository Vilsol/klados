//go:build linux

package editor

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/readertest"
	core "github.com/Vilsol/klados/internal/ui/editor"
)

// read is the rig, and its text as a screen reader has it.
func read(t *testing.T, src string) (*rig, *readertest.Reader, readertest.Thing) {
	r := newRig(t, src, 600, 400)
	x := readertest.Open(t, r.w, nil)
	text := x.Find("text", "YAML")
	x.Heard()
	return r, x, text
}

func TestSpoken_TheTextWithItsFolds(t *testing.T) {
	r, x, text := read(t, object)
	testza.AssertEqual(t, len([]rune(object)), text.Len())
	testza.AssertEqual(t, object, text.Text(0, -1))
	testza.AssertTrue(t, text.Is(readertest.ReadOnly))
	testza.AssertFalse(t, text.Is(readertest.Editable))
	testza.AssertEqual(t, "24 lines", text.Description())

	r.e.S.Doc.SetCursor(r.at("metadata"), false)
	r.key(gui.KeyLeftBracket, gui.ModCtrl|gui.ModShift)
	folded := "kind: Pod\nmetadata:\nspec:\n"
	testza.AssertContains(t, text.Text(0, -1), folded)
	gone := x.Hear("object:text-changed:delete")
	testza.AssertContains(t, gone.Any, "  annotations:\n    note: 'héllo wörld'")

	testza.AssertEqual(t, "9 lines folded", x.Hear("object:announcement").Any)
	testza.AssertEqual(t, "9 lines folded. 24 lines", text.Description())

	line, from, to := text.Around(strings.Index(object, "metadata"), readertest.Line)
	testza.AssertEqual(t, "metadata:\n", line)
	testza.AssertEqual(t, "metadata:\n", text.Text(from, to))
	line, _, _ = text.Around(to, readertest.Line)
	testza.AssertEqual(t, "spec:\n", line, "the next line is the next that shows")

	x.Heard()
	r.key(gui.KeyDown, gui.ModNone)
	testza.AssertEqual(t, int32(to), x.Hear("object:text-caret-moved").A)
}

func TestSpoken_CaretSelectionAndPlaces(t *testing.T) {
	r, x, text := read(t, "a: 日本 b\nwide: \U0001F469\u200D\U0001F680!\n")
	testza.AssertTrue(t, text.Call("Text.SetCaretOffset", int32(4))[0].(bool))
	testza.AssertEqual(t, int32(4), x.Hear("object:text-caret-moved").A)
	testza.AssertEqual(t, len("a: 日"), r.e.S.Doc.Primary().Head)
	word, _, _ := text.Around(4, readertest.Word)
	testza.AssertEqual(t, "日本 ", word)

	r.key(gui.KeyRight, gui.ModShift)
	r.key(gui.KeyRight, gui.ModShift)
	x.Hear("object:text-selection-changed")
	from, to, _ := text.Selection()
	testza.AssertEqual(t, "本 ", text.Text(from, to))

	r.key(gui.KeyEnd, gui.ModCtrl)
	r.key(gui.KeyLeft, gui.ModNone)
	r.key(gui.KeyLeft, gui.ModNone)
	r.key(gui.KeyLeft, gui.ModNone)
	at := text.Caret()
	emoji, start, end := text.Around(at, readertest.Char)
	testza.AssertEqual(t, "\U0001F469\u200D\U0001F680", emoji, "the caret goes over it in one step")
	testza.AssertEqual(t, []int{at, at + 3}, []int{start, end})

	one, two := text.Box(3), text.Box(8)
	testza.AssertEqual(t, one[0]+one[2], text.Box(4)[0], "a character begins where the one before it ends")
	testza.AssertEqual(t, one[1]+one[3], two[1], "a line is under the one before it")
	testza.AssertEqual(t, 3, text.AtPoint(one[0]+1, one[1]+one[3]/2))
	testza.AssertEqual(t, 9, text.AtPoint(two[0]+two[2]+1, two[1]+two[3]/2))
}

func TestSpoken_EditingAndErrors(t *testing.T) {
	r, x, text := read(t, "a: 1\nb: 2\n")
	edits := 0
	r.e.opt.OnEdit = func() { edits++ }
	r.e.S.SetLinter(func(text string) ([]core.Diagnostic, error) {
		if at := strings.Index(text, "bad"); at >= 0 {
			return []core.Diagnostic{{From: at, To: at + 3, Message: "bad is not a number"}}, nil
		}
		return nil, nil
	})
	r.e.SetEditable(r.w, true)
	x.Heard()
	testza.AssertTrue(t, text.Is(readertest.Editable))
	testza.AssertEqual(t, "3 lines. Escape, then Tab, leaves the text", text.Description())

	r.key(gui.KeyEnd, gui.ModNone)
	x.Heard()
	r.typeIn("ed:it", "é")
	testza.AssertEqual(t, readertest.Event{Kind: "object:text-changed:insert", Path: text.Path, A: 4, B: 1, Any: "é"}, x.Hear("object:text-changed:insert"))
	testza.AssertEqual(t, int32(5), x.Hear("object:text-caret-moved").A)

	testza.AssertTrue(t, text.Call("EditableText.InsertText", int32(8), "bad", int32(3))[0].(bool))
	testza.AssertEqual(t, "a: 1é\nb:bad 2\n", r.e.S.Doc.Text().String())
	testza.AssertEqual(t, 2, edits, "the owner hears of it as of typing")
	testza.AssertEqual(t, int32(0), x.Hear("object:property-change:accessible-description").Any, "it is not said twice")
	testza.AssertEqual(t, "Error: bad is not a number", x.Hear("object:announcement").Any)
	testza.AssertEqual(t, "Error: bad is not a number. 3 lines. Escape, then Tab, leaves the text", text.Description())
	r.key(gui.KeyUp, gui.ModNone)
	testza.AssertEqual(t, "3 lines. Escape, then Tab, leaves the text", text.Description())

	r.key(gui.KeyZ, gui.ModCtrl)
	testza.AssertEqual(t, "a: 1é\nb: 2\n", text.Text(0, -1))
	r.e.SetEditable(r.w, false)
	x.Heard()
	testza.AssertFalse(t, text.Is(readertest.Editable))
	testza.AssertEqual(t, "a: 1é\nb: 2\n", r.e.S.Doc.Text().String())
}
