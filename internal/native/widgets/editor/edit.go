package editor

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/caught"
	core "github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

const (
	// lintAfter is how long nothing is typed before the text is checked.
	lintAfter = 300 * time.Millisecond
	// The caret blinks as those of go-gui's inputs do, and stays on after a
	// while, so that a window nobody uses draws nothing.
	blinkEvery = 600 * time.Millisecond
	blinks     = 34
)

// Editable reports whether the text can be changed, which it cannot at first.
func (e *Editor) Editable() bool { return e.editable }

// SetEditable lets the user change the text or not. While they can, the
// session's linter checks what they type.
func (e *Editor) SetEditable(w *gui.Window, on bool) {
	e.editable, e.leaves = on, false
	if e.solid(w); on {
		e.check(w)
	}
	e.again(w)
}

// editKey does what a key means only to a text that can be changed.
func (e *Editor) editKey(ev *gui.Event, w *gui.Window) bool {
	ctrl, shift, alt := pressed(ev)
	d := e.S.Doc
	switch k := ev.KeyCode; {
	case k == gui.KeyEscape && !e.leaves: // once more, it is for what the text is in
		e.leaves = true
	case k == gui.KeyTab && !ctrl && !alt:
		if e.leaves {
			return false
		}
		if shift {
			d.Dedent()
		} else {
			d.Indent()
		}
	case (k == gui.KeyEnter || k == gui.KeyKPEnter) && !ctrl && !alt:
		d.Newline()
	case k == gui.KeyBackspace && ctrl:
		d.DeleteWordBackward()
	case k == gui.KeyBackspace:
		d.Backspace()
	case k == gui.KeyDelete && ctrl:
		d.DeleteWordForward()
	case k == gui.KeyDelete:
		d.DeleteForward()
	case k == gui.KeyUp && alt && !ctrl && !shift:
		d.MoveLines(-1)
	case k == gui.KeyDown && alt && !ctrl && !shift:
		d.MoveLines(1)
	case !ctrl || alt:
		return false
	case k == gui.KeyZ && shift, k == gui.KeyY && !shift:
		d.Redo()
	case k == gui.KeyZ:
		d.Undo()
	case k == gui.KeyK && shift:
		d.DeleteLine()
	case shift:
		return false
	case k == gui.KeyX:
		w.SetClipboard(d.Cut())
	case k == gui.KeyV:
		e.paste(w)
	case k == gui.KeySlash:
		d.ToggleComment()
	case k == gui.KeyLeftBracket:
		d.Dedent()
	case k == gui.KeyRightBracket:
		d.Indent()
	default:
		return false
	}
	return true
}

func (e *Editor) paste(w *gui.Window) {
	if t := w.GetClipboard(); t != "" {
		e.S.Doc.Paste(strings.ReplaceAll(t, "\r\n", "\n"))
	}
}

func (e *Editor) onChar(ctx gui.EventCtx) {
	ev, w := ctx.Event, ctx.Window
	ctrl, _, alt := pressed(ev)
	if !e.editable || ctrl && !alt { // AltGr is both
		return
	}
	t := ev.IMEText // what an input method gives at once
	if utf8.RuneCountInString(t) < 2 {
		r := rune(ev.CharCode)
		if r < ' ' || r == 0x7f || !utf8.ValidRune(r) {
			return
		}
		t = string(r)
	}
	ctx.Consume()
	if w.IMEComposing() {
		return // the preedit shows it
	}
	e.leaves = false
	e.change(w, func() bool {
		e.S.Doc.Type(t)
		return true
	})
	if r, _ := utf8.DecodeRuneInString(t); e.popup == nil && (r == '_' || unicode.IsLetter(r)) {
		e.offer(false)
	}
}

// change runs fn, which may change the text, and has the rest follow: the view,
// the search, the check, the owner. It passes on whether fn did anything.
func (e *Editor) change(w *gui.Window, fn func() bool) bool {
	was := e.S.Doc.TextVersion()
	if !fn() {
		return false
	}
	e.solid(w)
	e.noHint(w)
	e.follow()
	if e.S.Doc.TextVersion() != was {
		e.S.RevealPrimary()
		e.S.View.Clamp(e.S.Rows.Count())
		if e.bar == barFind {
			e.search(w)
		}
		e.check(w)
		if e.opt.OnEdit != nil {
			e.opt.OnEdit()
		}
	}
	e.again(w)
	return true
}

// Format gives the text the spaces of yamledit.Format, as one step, unless it is
// another one by then. Options.Say says why it cannot.
func (e *Editor) Format(w *gui.Window) {
	version, all := e.S.Doc.TextVersion(), e.S.Doc.Text()
	go func() {
		now, err := caught.Do(context.Background(), "formatting a text", func() (string, error) { return yamledit.Format(all.String()) })
		w.QueueCommand(func(w *gui.Window) {
			switch {
			case !e.editable || e.S.Doc.TextVersion() != version:
			case err != nil:
				e.opt.Say("Not formatted: " + core.Brief(err.Error()))
			default:
				e.change(w, func() bool { e.S.Reformat(now); return true })
			}
		})
	}()
}

// Recheck has the text checked again after what it is checked against changed.
func (e *Editor) Recheck(w *gui.Window) {
	if e.editable {
		e.check(w)
	}
}

// check has the text looked through once nothing is typed for a moment.
func (e *Editor) check(w *gui.Window) {
	w.AnimationAdd(&gui.Animate{AnimID: e.id("check"), Delay: lintAfter, Callback: func(_ *gui.Animate, w *gui.Window) {
		e.S.Lint(func() {
			w.QueueCommand(func(w *gui.Window) {
				if e.S.PollLint() {
					e.again(w)
				}
			})
		})
	}})
}

// solid shows the caret, and lets it blink from there.
func (e *Editor) solid(w *gui.Window) {
	e.blink = 0
	if !e.editable || !e.focused {
		return
	}
	w.AnimationAdd(&gui.Animate{AnimID: e.id("caret"), Delay: blinkEvery, Repeat: true, Callback: func(a *gui.Animate, w *gui.Window) {
		if e.blink++; e.blink >= blinks || !e.editable || !e.focused {
			e.blink = 0
			w.AnimationRemove(a.AnimID)
		}
		w.InvalidateLayout()
	}})
}

// caretShows is false while it is off.
func (e *Editor) caretShows() bool { return e.blink%2 == 0 }
