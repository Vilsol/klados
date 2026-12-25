package term

import (
	"strconv"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/term"
)

// searchBar is the terminal's find bar (Ctrl+Shift+F): a go-gui Input,
// case and regexp toggles, the match count. Enter finds the next match
// (older output first, as a terminal's search goes up), Shift+Enter the
// previous; Escape closes. The search covers scrollback and screen and
// runs again when output changed, at most every 250 ms.
type searchBar struct {
	open          bool
	query         string
	caseSensitive bool
	regex         bool
	count         int
	err           string
	ranAt         time.Time
	ranVer        uint64
}

func (w *Terminal) openSearch(win *gui.Window) {
	w.search.open = true
	if s := w.T.SelectedText(); s != "" && len(s) < 200 && !strings.Contains(s, "\n") {
		w.search.query = s
		w.runSearch()
	}
	win.QueueCommand(func(win *gui.Window) { win.SetFocus(w.id("find")) })
	w.Wake()
}

func (w *Terminal) closeSearch(win *gui.Window) {
	w.search.open = false
	_, _ = w.T.Search("", core.SearchOptions{})
	win.QueueCommand(func(win *gui.Window) { win.SetFocus(w.opt.ID) })
	w.Wake()
}

func (w *Terminal) runSearch() {
	s := &w.search
	ms, err := w.T.Search(s.query, core.SearchOptions{CaseSensitive: s.caseSensitive, Regex: s.regex})
	s.count, s.err = len(ms), ""
	if err != nil {
		s.err = "Not a regular expression"
	}
	s.ranAt = time.Now()
	s.ranVer = w.T.Version()
	w.Wake()
}

// step moves to the next match and scrolls it into view.
func (w *Terminal) step(dir int) {
	if w.search.query == "" {
		return
	}
	if w.T.Version() != w.search.ranVer {
		w.runSearch()
	}
	m, ok := w.T.SearchStep(dir, w.viewTop+int64(len(w.snap)))
	if !ok {
		return
	}
	rows := int64(len(w.snap))
	if m.Start.Row < w.viewTop || m.Start.Row >= w.viewTop+rows {
		w.ScrollTo(m.Start.Row - rows/2)
	}
	w.Wake()
}

func (w *Terminal) searchBarView() gui.View {
	s, c := &w.search, w.p.c
	if s.query != "" && w.T.Version() != s.ranVer && time.Since(s.ranAt) > 250*time.Millisecond {
		w.runSearch()
	}
	status := ""
	switch {
	case s.err != "":
		status = s.err
	case s.query != "":
		status = strconv.Itoa(s.count)
		if s.count >= core.MaxMatches {
			status += "+"
		}
		status += " found"
	}
	toggle := func(id, label, says string, on *bool) gui.View {
		return look.Button{ID: w.id(id), Label: label, Says: says, On: *on, Do: func(*gui.Window) {
			*on = !*on
			w.runSearch()
		}}.View(c)
	}
	button := func(id, label string, do func(*gui.Window)) gui.View {
		return look.Button{ID: w.id(id), Label: label, Do: do}.View(c)
	}
	return look.Strip(w.id("search"), c,
		gui.Input(gui.InputCfg{
			ID: w.id("find"), Text: s.query, Placeholder: "Find", Width: 280, A11YCfg: gui.A11YCfg{A11YLabel: "Find in the terminal"},
			Colors: gui.ColorSet{Base: c.Bg, Border: c.Border, BorderFocus: c.Accent}, Padding: gui.NewPadding(3, 8, 3, 8),
			OnTextChanged: func(text string, _ gui.EventCtx) {
				s.query = text
				w.runSearch()
			},
			OnEnter: func(ctx gui.EventCtx) {
				if ctx.Event.Modifiers.Has(gui.ModShift) {
					w.step(1)
				} else {
					w.step(-1)
				}
				ctx.Consume()
			},
			OnKeyDown: func(ctx gui.EventCtx) {
				if ctx.Event.KeyCode == gui.KeyEscape {
					w.closeSearch(ctx.Window)
					ctx.Consume()
				}
			},
		}),
		toggle("case", "Aa", "Match case", &s.caseSensitive),
		toggle("regexp", ".*", "Regular expression", &s.regex),
		button("previous", "Previous", func(*gui.Window) { w.step(-1) }),
		button("next", "Next", func(*gui.Window) { w.step(1) }),
		button("close", "Close", w.closeSearch),
		look.Small(status, c.Muted),
	)
}
