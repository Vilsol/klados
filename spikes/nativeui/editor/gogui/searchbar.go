package gogui

import (
	"github.com/go-gui-org/go-gui/gui"
)

// The search bar (Ctrl+F): go-gui Inputs for the query and the
// replacement, toggles for case, whole word and regexp, the match count,
// and buttons. Enter finds the next match, Shift+Enter the previous one,
// Escape closes and returns to the text.

func (e *Editor) searchID(part string) string { return gui.ScopeID(e.opt.ID+"-search", part) }

func (e *Editor) openSearch(w *gui.Window) {
	s := &e.S.Search
	s.Open = true
	if t := e.S.Doc.SelectedText(); t != "" && len(t) < 200 && !containsNewline(t) {
		s.Query.Text = t
	}
	s.Start(e.S.Doc, e.Wake)
	e.ver++
	w.QueueCommand(func(w *gui.Window) { w.SetFocus(e.searchID("find")) })
}

func containsNewline(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			return true
		}
	}
	return false
}

func (e *Editor) closeSearch(w *gui.Window) {
	e.S.Search.Open = false
	e.ver++
	w.QueueCommand(func(w *gui.Window) { w.SetFocus(e.opt.ID) })
}

func (e *Editor) findNext(backward bool) {
	if e.S.Search.Query.Text == "" {
		return
	}
	e.S.Doc.FindNext(&e.S.Search, backward)
	e.S.RevealPrimary()
	e.ver++
}

func (e *Editor) rerunSearch() {
	e.S.Search.Start(e.S.Doc, e.Wake)
	e.ver++
}

func (e *Editor) toggle(label string, on bool, flip func()) gui.View {
	v := gui.ButtonGhost
	if on {
		v = gui.ButtonPrimary
	}
	return gui.Button(gui.ButtonCfg{
		ID:      e.searchID(label),
		Label:   label,
		Variant: v,
		OnClick: func(ctx gui.EventCtx) {
			flip()
			e.rerunSearch()
			ctx.Consume()
		},
	})
}

func (e *Editor) button(label string, fn func()) gui.View {
	return gui.Button(gui.ButtonCfg{
		ID:      e.searchID(label),
		Label:   label,
		Variant: gui.ButtonGhost,
		OnClick: func(ctx gui.EventCtx) {
			textVer := e.S.Doc.TextVersion()
			fn()
			e.changed(textVer, true)
			ctx.Consume()
		},
	})
}

func (e *Editor) searchKeys(ctx gui.EventCtx) {
	ev := ctx.Event
	switch {
	case ev.KeyCode == gui.KeyEscape:
		e.closeSearch(ctx.Window)
	case ev.KeyCode == gui.KeyEnter || ev.KeyCode == gui.KeyKPEnter:
		e.findNext(ev.Modifiers.Has(gui.ModShift))
	case ev.KeyCode == gui.KeyF3:
		e.findNext(ev.Modifiers.Has(gui.ModShift))
	default:
		return
	}
	ctx.Consume()
}

// searchEnter: Enter finds the next match, Shift+Enter the previous one.
func (e *Editor) searchEnter(ctx gui.EventCtx) {
	back := ctx.Event != nil && ctx.Event.Modifiers.Has(gui.ModShift)
	e.findNext(back)
	ctx.Consume()
}

func (e *Editor) searchBar(w *gui.Window) gui.View {
	s := &e.S.Search
	d := e.S.Doc
	label := s.CountLabel(d.Primary(), d.TextVersion())
	muted := gui.CurrentTheme().TextStyleBody
	muted.Color = e.c.Muted
	row := []gui.View{
		gui.Input(gui.InputCfg{
			ID:          e.searchID("find"),
			Text:        s.Query.Text,
			Placeholder: "Find",
			Width:       260,
			OnTextChanged: func(t string, ctx gui.EventCtx) {
				s.Query.Text = t
				e.rerunSearch()
			},
			OnKeyDown: e.searchKeys,
			OnEnter:   e.searchEnter,
		}),
		e.toggle("Aa", s.Query.CaseSensitive, func() { s.Query.CaseSensitive = !s.Query.CaseSensitive }),
		e.toggle("W", s.Query.WholeWord, func() { s.Query.WholeWord = !s.Query.WholeWord }),
		e.toggle(".*", s.Query.Regexp, func() { s.Query.Regexp = !s.Query.Regexp }),
		gui.Text(gui.TextCfg{Text: label, TextStyle: muted, MinWidth: 110}),
		e.button("Prev", func() { e.findNext(true) }),
		e.button("Next", func() { e.findNext(false) }),
	}
	if !e.opt.ReadOnly {
		row = append(row,
			gui.Input(gui.InputCfg{
				ID:            e.searchID("replace"),
				Text:          s.Replace,
				Placeholder:   "Replace",
				Width:         200,
				OnTextChanged: func(t string, _ gui.EventCtx) { s.Replace = t },
				OnKeyDown:     e.searchKeys,
				OnEnter:       e.searchEnter,
			}),
			e.button("Replace", func() { d.ReplaceCurrent(s) }),
			e.button("All", func() { d.ReplaceAll(s) }),
		)
	}
	row = append(row, e.button("✕", func() { e.closeSearch(w) }))
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFit,
		Color:   e.c.Surface,
		Padding: gui.PadAll(4),
		Spacing: gui.SpacingSmall,
		VAlign:  gui.VAlignMiddle,
		Content: row,
	})
}
