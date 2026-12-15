package gogui

import (
	"fmt"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/terminal"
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

func (w *Terminal) searchID(part string) string { return gui.ScopeID(w.opt.ID+"-search", part) }

func (w *Terminal) openSearch(win *gui.Window) {
	w.search.open = true
	if s := w.T.SelectedText(); s != "" && len(s) < 200 && !strings.Contains(s, "\n") {
		w.search.query = s
		w.runSearch()
	}
	win.QueueCommand(func(win *gui.Window) { win.SetFocus(w.searchID("find")) })
	win.UpdateWindow()
}

func (w *Terminal) closeSearch(win *gui.Window) {
	w.search.open = false
	w.T.Search("", terminal.SearchOptions{})
	win.QueueCommand(func(win *gui.Window) { win.SetFocus(w.opt.ID) })
	w.Wake()
}

func (w *Terminal) runSearch() {
	s := &w.search
	ms, err := w.T.Search(s.query, terminal.SearchOptions{CaseSensitive: s.caseSensitive, Regex: s.regex})
	s.count, s.err = len(ms), ""
	if err != nil {
		s.err = "bad regexp"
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

func (w *Terminal) searchBarView(win *gui.Window) gui.View {
	s := &w.search
	if s.query != "" && w.T.Version() != s.ranVer && time.Since(s.ranAt) > 250*time.Millisecond {
		w.runSearch()
	}
	status := ""
	switch {
	case s.err != "":
		status = s.err
	case s.query != "":
		status = fmt.Sprintf("%d matches", s.count)
		if s.count >= terminal.MaxMatches {
			status = fmt.Sprintf("%d+ matches", s.count)
		}
	}
	toggle := func(label string, on *bool) gui.View {
		v := gui.ButtonGhost
		if *on {
			v = gui.ButtonPrimary
		}
		return gui.Button(gui.ButtonCfg{ID: w.searchID(label), Label: label, Variant: v, OnClick: func(ctx gui.EventCtx) {
			*on = !*on
			w.runSearch()
			ctx.Consume()
		}})
	}
	st := gui.CurrentTheme().TextStyleBody
	st.Color = rgb(w.c.Muted)
	st.Size = 12
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFit,
		Padding: gui.PadAll(4),
		Spacing: gui.SpacingSmall,
		Color:   rgb(w.c.Surface),
		VAlign:  gui.VAlignMiddle,
		Content: []gui.View{
			gui.Input(gui.InputCfg{
				ID:          w.searchID("find"),
				Text:        s.query,
				Placeholder: "Find in terminal",
				Width:       320,
				OnTextChanged: func(text string, _ gui.EventCtx) {
					s.query = text
					w.runSearch()
				},
				OnEnter: func(ctx gui.EventCtx) {
					dir := -1
					if ctx.Event != nil && ctx.Event.Modifiers.Has(gui.ModShift) {
						dir = 1
					}
					w.step(dir)
					ctx.Consume()
				},
				OnKeyDown: func(ctx gui.EventCtx) {
					if ctx.Event.KeyCode == gui.KeyEscape {
						w.closeSearch(ctx.Window)
						ctx.Consume()
					}
				},
			}),
			toggle("Aa", &s.caseSensitive),
			toggle(".*", &s.regex),
			gui.Button(gui.ButtonCfg{ID: w.searchID("prev"), Label: "↑", Variant: gui.ButtonGhost, OnClick: func(ctx gui.EventCtx) { w.step(-1); ctx.Consume() }}),
			gui.Button(gui.ButtonCfg{ID: w.searchID("next"), Label: "↓", Variant: gui.ButtonGhost, OnClick: func(ctx gui.EventCtx) { w.step(1); ctx.Consume() }}),
			gui.Text(gui.TextCfg{Text: status, TextStyle: st}),
		},
	})
}
