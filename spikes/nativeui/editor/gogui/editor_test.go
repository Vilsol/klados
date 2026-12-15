package gogui

import (
	"strings"
	"testing"
	"time"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/spikes/nativeui/editor"
	"github.com/Vilsol/klados/spikes/nativeui/editor/internal/sample"
)

type app struct{ ed *Editor }

func newTestEditor(t *testing.T, src string) (*gui.Window, *Editor) {
	t.Helper()
	ed := New(editor.NewSession(src), Options{ID: "ed"})
	a := &app{ed: ed}
	w := gui.NewTestWindow(t, gui.WindowCfg{State: a, Width: 900, Height: 600})
	w.TestRender(func(w *gui.Window) gui.View { return gui.State[app](w).ed.View(w) })
	w.TestRender(nil) // a second pass: sizes are known after the first
	if err := w.TestFocus("ed"); err != nil {
		t.Fatal(err)
	}
	return w, ed
}

func key(t *testing.T, w *gui.Window, k gui.KeyCode, m gui.Modifier) {
	t.Helper()
	if err := w.TestKey("ed", k, m); err != nil {
		t.Fatalf("key %v: %v", k, err)
	}
	w.TestRender(nil)
}

func TestTypingThroughGoGui(t *testing.T) {
	w, ed := newTestEditor(t, "spec:\n  replicas: 3\n")
	d := ed.S.Doc
	key(t, w, gui.KeyEnd, 0)
	if err := w.TestType("ed", "x"); err != nil {
		t.Fatal(err)
	}
	if d.Text().String() != "spec:x\n  replicas: 3\n" {
		t.Fatalf("typed: %q", d.Text().String())
	}
	key(t, w, gui.KeyEnter, 0)
	if d.Text().String() != "spec:x\n\n  replicas: 3\n" {
		t.Fatalf("enter: %q", d.Text().String())
	}
	key(t, w, gui.KeyZ, gui.ModCtrl)
	key(t, w, gui.KeyZ, gui.ModCtrl)
	if d.Text().String() != "spec:\n  replicas: 3\n" {
		t.Fatalf("undo: %q", d.Text().String())
	}
	key(t, w, gui.KeyZ, gui.ModCtrl|gui.ModShift)
	if d.Text().String() != "spec:x\n  replicas: 3\n" {
		t.Fatalf("redo: %q", d.Text().String())
	}
	key(t, w, gui.KeyDown, gui.ModShift)
	key(t, w, gui.KeyTab, 0)
	if d.Text().String() != "  spec:x\n    replicas: 3\n" {
		t.Fatalf("tab indents the selected lines: %q", d.Text().String())
	}
	key(t, w, gui.KeySlash, gui.ModCtrl)
	if !strings.HasPrefix(d.Text().String(), "  # spec:x") {
		t.Fatalf("toggle comment: %q", d.Text().String())
	}
	key(t, w, gui.KeyA, gui.ModCtrl)
	if d.SelectedText() != d.Text().String() {
		t.Fatal("select all")
	}
	// Clipboard through the window.
	var clip string
	w.SetClipboardFn(func(s string) { clip = s })
	w.SetClipboardGetFn(func() string { return "pasted: yes\n" })
	key(t, w, gui.KeyC, gui.ModCtrl)
	if clip != d.Text().String() {
		t.Fatal("copy")
	}
	key(t, w, gui.KeyV, gui.ModCtrl)
	if d.Text().String() != "pasted: yes\n" {
		t.Fatalf("paste: %q", d.Text().String())
	}
}

func TestReadOnlyIgnoresEdits(t *testing.T) {
	w, ed := newTestEditor(t, "a: 1\n")
	ed.SetReadOnly(true)
	w.TestRender(nil)
	_ = w.TestType("ed", "zz")
	key(t, w, gui.KeyBackspace, 0)
	if ed.S.Doc.Text().String() != "a: 1\n" {
		t.Fatal("read-only edited")
	}
	key(t, w, gui.KeyRight, gui.ModShift)
	if ed.S.Doc.SelectedText() != "a" {
		t.Fatal("read-only still selects")
	}
}

func TestSearchBarThroughGoGui(t *testing.T) {
	w, ed := newTestEditor(t, "name: web\nimage: web:1\nother: x\n")
	key(t, w, gui.KeyF, gui.ModCtrl)
	if !ed.S.Search.Open {
		t.Fatal("ctrl+f opens the bar")
	}
	w.TestRender(nil) // the queued focus moves to the find field
	if err := w.TestType(ed.searchID("find"), "web"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !ed.S.Search.Current(ed.S.Doc.TextVersion()) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		ed.S.Search.Poll()
	}
	if len(ed.S.Search.Matches) != 2 {
		t.Fatalf("matches: %d", len(ed.S.Search.Matches))
	}
	if err := w.TestKey(ed.searchID("find"), gui.KeyEnter, 0); err != nil {
		t.Fatal(err)
	}
	if ed.S.Doc.SelectedText() != "web" {
		t.Fatalf("enter finds: %q", ed.S.Doc.SelectedText())
	}
	if err := w.TestKey(ed.searchID("find"), gui.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	if ed.S.Search.Open {
		t.Fatal("escape closes")
	}
}

// Drawing a 20 MB document at a scroll position touches only the visible
// lines; the CPU renderer proves the draw path end to end (pixels come out
// of it) without a display.
func TestDrawLargeDocument(t *testing.T) {
	w, ed := newTestEditor(t, sample.Pods(20<<20))
	ed.ScrollBy(0, float32(ed.S.Doc.Text().Lines()/2)*ed.S.View.LineHeight)
	w.TestRender(nil)
	img, err := soft.RenderToImage(w, 1)
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() < 100 {
		t.Fatal("no image")
	}
	if ed.LastDraw > 200*time.Millisecond {
		t.Fatalf("a frame took %v", ed.LastDraw)
	}
}

type fakeCompleter struct{}

func (fakeCompleter) Complete(s *editor.Session, off int) editor.CompletionList {
	p := s.HL.At(off)
	return editor.CompletionList{From: p.PrefixStart, To: off, Items: []editor.Completion{
		{Label: "replicas", Insert: "replicas: ", Detail: "integer", Doc: "Number of desired pods."},
		{Label: "revisionHistoryLimit", Insert: "revisionHistoryLimit: ", Detail: "integer"},
		{Label: "selector", Insert: "selector: ", Required: true},
	}}
}

func (fakeCompleter) Hover(*editor.Session, int) string { return "" }

func TestCompletionPopupThroughGoGui(t *testing.T) {
	w, ed := newTestEditor(t, "spec:\n  \n")
	ed.SetCompleter(fakeCompleter{})
	key(t, w, gui.KeyDown, 0)
	key(t, w, gui.KeyEnd, 0)
	if err := w.TestType("ed", "re"); err != nil {
		t.Fatal(err)
	}
	if ed.popup == nil || len(ed.popup.p.Filtered) != 2 {
		t.Fatalf("typing a key opens the filtered popup: %+v", ed.popup)
	}
	key(t, w, gui.KeyDown, 0)
	key(t, w, gui.KeyEnter, 0)
	if got := ed.S.Doc.Text().String(); got != "spec:\n  revisionHistoryLimit: \n" {
		t.Fatalf("accepted: %q", got)
	}
	key(t, w, gui.KeyEnter, 0)
	key(t, w, gui.KeySpace, gui.ModCtrl)
	if ed.popup == nil || ed.popup.p.Filtered[0].Label != "selector" {
		t.Fatal("ctrl+space on an empty line lists everything, required first")
	}
	key(t, w, gui.KeyEscape, 0)
	if ed.popup != nil {
		t.Fatal("escape closes the popup")
	}
}

func TestDiagnosticsAndHoverState(t *testing.T) {
	w, ed := newTestEditor(t, "a: 1\nb: x\n")
	ed.S.Diags = []editor.Diagnostic{{From: 8, To: 9, Severity: editor.SevError, Message: "expected integer"}}
	ed.Invalidate()
	w.TestRender(nil)
	if ds := ed.S.DiagsOnLine(1); len(ds) != 1 {
		t.Fatal("diagnostic on line 2")
	}
	ed.hoverAt(ed.textLeft()+ed.S.View.CharWidth*3.5, ed.S.View.LineHeight*1.5)
	if ed.hover == nil || !strings.Contains(ed.hover.text, "expected integer") {
		t.Fatalf("hover: %+v", ed.hover)
	}
	// Typing shifts it with the text until validation replaces it.
	key(t, w, gui.KeyHome, gui.ModCtrl)
	_ = w.TestType("ed", "#")
	if ed.S.Diags[0].From != 9 {
		t.Fatalf("shifted: %+v", ed.S.Diags[0])
	}
}
