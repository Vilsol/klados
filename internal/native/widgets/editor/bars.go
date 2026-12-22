package editor

import (
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
)

// bar is what lies above the text.
type bar int

const (
	noBar bar = iota
	barFind
	barLine
)

type findNext int

const (
	dontFind findNext = iota
	forward
	backward
)

func (e *Editor) open(w *gui.Window, b bar, input string) {
	e.bar = b
	e.again(w)
	// It can have the focus once it is there.
	w.QueueCommand(func(w *gui.Window) { w.SetFocus(e.id(input)) })
}

func (e *Editor) closeBar(w *gui.Window) {
	e.bar, e.find = noBar, dontFind
	e.S.Search.Open = false
	e.again(w)
	e.Focus(w)
}

func (e *Editor) openFind(w *gui.Window) {
	s := &e.S.Search
	s.Open = true
	if t := e.S.Doc.SelectedText(); t != "" && len(t) < 200 && !strings.Contains(t, "\n") {
		s.Query.Text = t
	}
	e.search(w)
	e.open(w, barFind, "find")
}

// search looks for all matches, on a goroutine.
func (e *Editor) search(w *gui.Window) {
	s := &e.S.Search
	if s.Query.Text == "" {
		s.Matches = nil
	}
	s.Start(e.S.Doc, func() { w.QueueCommand(e.searched) })
	e.again(w)
}

func (e *Editor) searched(w *gui.Window) {
	if !e.S.Search.Poll() {
		return
	}
	e.again(w)
	if find := e.find; find != dontFind {
		e.next(w, find == backward)
	}
}

// next goes to the next match or the one before. While the matches are being
// looked for it waits for them.
func (e *Editor) next(w *gui.Window, back bool) {
	s := &e.S.Search
	if e.bar != barFind {
		if s.Query.Text == "" {
			e.openFind(w)
			return
		}
		s.Open = true
		e.search(w)
		e.bar = barFind
	}
	if e.find = dontFind; s.Query.Text == "" || (s.Err != nil && s.Version == e.S.Doc.TextVersion()) {
		return
	}
	if !s.Ready(e.S.Doc.TextVersion()) {
		if e.find = forward; back {
			e.find = backward
		}
		return
	}
	if e.S.Doc.FindNext(s, back) {
		e.S.RevealPrimary()
		e.S.CenterPrimary()
	}
	e.again(w)
}

func (e *Editor) findBar() gui.View {
	s, d := &e.S.Search, e.S.Doc
	toggle := func(id, label, says string, on *bool) gui.View {
		return look.Button{ID: e.id(id), Label: label, Says: says, On: *on, Do: func(w *gui.Window) {
			*on = !*on
			e.search(w)
		}}.View(e.c)
	}
	return look.Strip(e.id("bar"), e.c,
		e.input("find", "Find", s.Query.Text, max(min(e.width-390, 320), 90), func(t string, w *gui.Window) {
			s.Query.Text = t
			e.search(w)
		}, func(ctx gui.EventCtx) { e.next(ctx.Window, ctx.Event.Modifiers.Has(gui.ModShift)) }),
		toggle("case", "Aa", "Match case", &s.Query.CaseSensitive),
		toggle("word", "W", "Whole words", &s.Query.WholeWord),
		toggle("regexp", ".*", "Regular expression", &s.Query.Regexp),
		e.button("previous", "Previous", func(w *gui.Window) { e.next(w, true) }),
		e.button("next", "Next", func(w *gui.Window) { e.next(w, false) }),
		e.button("close", "Close", e.closeBar),
		look.Small(s.CountLabel(d.Primary(), d.TextVersion()), e.c.Muted),
	)
}

func (e *Editor) openLine(w *gui.Window) {
	e.goTo = ""
	e.open(w, barLine, "line")
}

func (e *Editor) lineBar() gui.View {
	return look.Strip(e.id("bar"), e.c,
		e.input("line", "Line, or line:column", e.goTo, 200, func(t string, w *gui.Window) {
			e.goTo = t
			e.again(w)
		}, func(ctx gui.EventCtx) {
			if e.GoTo(ctx.Window, e.goTo) {
				e.closeBar(ctx.Window)
			}
		}),
		e.button("close", "Close", e.closeBar),
		look.Small("of "+strconv.Itoa(e.S.Doc.Text().Lines()), e.c.Muted),
	)
}

// GoTo puts the caret at "line" or "line:column", counted from 1, or as near
// as there is, and shows it. False if where says neither.
func (e *Editor) GoTo(w *gui.Window, where string) bool {
	l, c, _ := strings.Cut(strings.TrimSpace(where), ":")
	line, err := strconv.Atoi(l)
	if err != nil {
		return false
	}
	col, _ := strconv.Atoi(c)
	e.S.Doc.SetCursor(e.S.Doc.OffsetAt(line-1, col-1), false)
	e.S.RevealPrimary()
	e.S.CenterPrimary()
	e.again(w)
	return true
}

func (e *Editor) input(id, placeholder, value string, width float32, typed func(string, *gui.Window), enter func(gui.EventCtx)) gui.View {
	return gui.Input(gui.InputCfg{
		ID: e.id(id), Text: value, Placeholder: placeholder, Width: width, A11YCfg: gui.A11YCfg{A11YLabel: placeholder},
		Colors:        gui.ColorSet{Base: e.c.Bg, Border: e.c.Border},
		Padding:       gui.NewPadding(3, 8, 3, 8),
		OnTextChanged: func(t string, ctx gui.EventCtx) { typed(t, ctx.Window) },
		OnEnter: func(ctx gui.EventCtx) {
			enter(ctx)
			ctx.Consume()
		},
		OnKeyDown: func(ctx gui.EventCtx) {
			if ctx.Event.KeyCode == gui.KeyEscape {
				e.closeBar(ctx.Window)
				ctx.Consume()
			} else if e.Shortcut(ctx.Event, ctx.Window) {
				ctx.Consume()
			}
		},
	})
}

func (e *Editor) button(id, label string, do func(*gui.Window)) gui.View {
	return look.Button{ID: e.id(id), Label: label, Do: do}.View(e.c)
}
