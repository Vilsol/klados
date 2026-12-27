package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/keys"
	"github.com/Vilsol/klados/internal/ui/search"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// columnLines are the kinds whose columns are not klados' own.
func (a *App) columnLines(_ *gui.Window, _ *look.Colors) []setLine {
	const below = "columnPrefs"
	var out []setLine
	of := a.prefs.Of
	for _, path := range a.b.SettingPaths(of, below) {
		gvr := strings.TrimPrefix(path, below+"/")
		if strings.HasPrefix(gvr, "_") {
			continue // no kind: a table of the desktop app
		}
		v := a.b.Setting(of, path)
		l := setLine{id: path, title: a.sh.KindOf(gvr), words: gvr, from: "From config.json"}
		var p config.GVRColumnPrefs
		if v.Now == nil || json.Unmarshal(v.Now, &p) != nil {
			l.help = apiOf(gvr) + ": klados’ own columns"
		} else {
			parts := []string{apiOf(gvr)}
			if len(p.Order) > 0 {
				parts = append(parts, "Columns: "+strings.Join(p.Order, ", "))
			}
			if p.Sort != nil {
				parts = append(parts, "Sorted by "+p.Sort.Column+", "+map[bool]string{false: "ascending", true: "descending"}[p.Sort.Direction == "desc"])
			}
			if len(p.Pinned) > 0 {
				parts = append(parts, "Pinned: "+strings.Join(p.Pinned, ", "))
			}
			l.help = strings.Join(parts, "  ·  ")
			l.first = setID + "own-" + path
			l.actions = append(l.actions, look.Button{ID: l.first, Label: "Klados’ columns", Says: l.title + ": klados’ columns", Do: func(w *gui.Window) {
				_ = a.b.SaveSetting(of, path, nil)
				a.sh.Reopen(gvr)
				a.settingGone(w)
			}})
		}
		if v.Own {
			l.from = "Changed here"
			if v.File != nil {
				l.first = setID + "back-" + path
				l.actions = append(l.actions, look.Button{ID: l.first, Label: "As in config.json", Says: l.title + ": as in config.json", Do: func(w *gui.Window) {
					a.b.ResetSetting(of, path)
					a.sh.Reopen(gvr)
					a.settingGone(w)
				}})
			}
		}
		out = append(out, l)
	}
	if len(out) == 0 && a.prefs.Query == "" {
		out = append(out, setLine{id: below, title: "No kind has columns of its own", help: "Change them in a list: drag their titles, or choose them with Alt+O."})
	}
	return out
}

// newFilter is a saved filter that is being made.
type newFilter struct {
	of         cluster.ContextID
	gvr        string
	name, text string
}

// filterLines are the saved filters, and the way to a new one.
func (a *App) filterLines(_ *gui.Window, c *look.Colors) []setLine {
	var out []setLine
	of := a.prefs.Of
	for _, gvr := range a.b.FilteredKinds(of) {
		var own []config.SavedFilter
		all := a.b.Filters(of, gvr)
		for _, f := range all {
			if f.Own && f.Everywhere == (of == "") {
				own = append(own, f.SavedFilter)
			}
		}
		n := 0
		for i, f := range all {
			if f.Everywhere != (of == "") || of == "" && slices.ContainsFunc(all[:i], func(o backend.Filter) bool { return o.Name == f.Name && o.Own == f.Own }) {
				continue
			}
			id := fmt.Sprintf("filter-%s-%d", gvr, i)
			l := setLine{id: id, title: a.sh.KindOf(gvr) + ": " + f.Name, words: gvr + " " + search.Saved(f.SavedFilter), help: search.Saved(f.SavedFilter), from: "From config.json. The desktop app changes it"}
			if f.Own {
				at := n
				n++
				l.from, l.help, l.first = "Saved here", "", setID+"field-name-"+id
				put := func(f config.SavedFilter) {
					next := slices.Clone(own)
					next[at] = f
					a.b.SaveFilters(of, gvr, next)
				}
				l.content = a.filterFields(id, a.sh.KindOf(gvr), f.Name, search.Saved(f.SavedFilter), func(name string) {
					changed := f.SavedFilter
					changed.Name = name
					put(changed)
				}, func(text string) { put(config.SavedFilter{Name: f.Name, Search: text}) })
				l.actions = []look.Button{{ID: setID + "delete-" + id, Label: "Delete", Says: "Delete the filter " + f.Name, Do: func(w *gui.Window) {
					a.b.SaveFilters(of, gvr, slices.Delete(slices.Clone(own), at, at+1))
					a.settingGone(w)
				}}}
			}
			out = append(out, l)
		}
	}
	if a.prefs.Query != "" {
		return out
	}
	if m := a.prefs.adding; m != nil && m.of == of {
		l := setLine{id: "new", title: "A new filter of " + a.sh.KindOf(m.gvr), first: setID + "field-name-new"}
		l.content = append(a.filterFields("new", a.sh.KindOf(m.gvr), m.name, m.text, func(t string) { m.name = t }, func(t string) { m.text = t }),
			look.Button{ID: setID + "save-new", Label: "Save", Says: "Save the filter", On: true, Disabled: m.name == "" || m.text == "", Do: func(w *gui.Window) {
				var own []config.SavedFilter
				for _, f := range a.b.Filters(of, m.gvr) {
					if f.Own && f.Everywhere == (of == "") && f.Name != m.name {
						own = append(own, f.SavedFilter)
					}
				}
				a.b.SaveFilters(of, m.gvr, append(own, config.SavedFilter{Name: m.name, Search: m.text}))
				a.prefs.adding = nil
				a.settingGone(w)
			}}.View(c),
			look.Button{ID: setID + "drop-new", Label: "Cancel", Do: func(w *gui.Window) {
				a.prefs.adding = nil
				a.settingGone(w)
			}}.View(c))
		return append([]setLine{l}, out...)
	}
	add := setLine{id: "add", title: "Another filter", help: "It is offered in the lists of its kind.", first: setID + "add"}
	if len(a.sh.Snapshot().Kinds) == 0 {
		add.help = "Open a cluster first, to choose a kind."
	} else {
		add.content = []gui.View{look.Button{ID: add.first, Icon: gui.IconPlus, Label: "Add a filter…", Do: a.addFilter}.View(c)}
	}
	return append([]setLine{add}, out...)
}

func (a *App) addFilter(w *gui.Window) {
	var all []shell.Command
	for _, k := range a.sh.Snapshot().Kinds {
		all = append(all, shell.Command{Title: k.Kind, Detail: apiOf(k.GVR), Do: func() {
			a.prefs.adding = &newFilter{of: a.prefs.Of, gvr: k.GVR}
			a.prefs.to = setID + "field-name-new"
		}})
	}
	p := a.sh.OpenChoice(all)
	p.Says = "A filter of which kind?"
	a.openOverlay(w, overlay{kind: overPalette, palette: p})
}

func (a *App) filterFields(id, kind, name, text string, setName, setText func(string)) []gui.View {
	field := func(what, hint, value string, width float32, typed func(string)) gui.View {
		return gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: look.Px(width), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{
			a.named(setID+"field-"+what+"-"+id, map[string]string{"name": "Name of the filter of " + kind, "text": "Text of the filter of " + kind}[what], hint, value, "", typed, func(*gui.Window) {}, func(gui.KeyCode, *gui.Window) bool { return false }),
		}})
	}
	return []gui.View{field("name", "Name", name, 160, func(t string) {
		if t = strings.TrimSpace(t); t != "" || id == "new" {
			setName(t)
		}
	}), field("text", "As in the box over a list: ns:default app", text, 340, setText)}
}

// keyLines are the commands, each with the way to another key.
func (a *App) keyLines(_ *gui.Window, c *look.Colors) []setLine {
	m := &a.prefs
	var out []setLine
	changed := false
	for _, s := range a.shortcuts {
		path := "keybindings/" + s.id
		v := a.b.Setting("", path)
		changed = changed || v.Own
		now := s.Resolved.String()
		l := setLine{id: "key-" + s.id, title: s.title, words: s.group + " " + now + " " + s.keys + " shortcut keybinding", beside: true, first: setID + "key-" + s.id, from: "Klados’ own", wrong: s.Problem}
		switch {
		case v.Own:
			l.from = "Changed here"
		case v.Now != nil:
			l.from = "From config.json"
		}
		label, says := now, s.title+": "+now
		if now == "" {
			label, says = "None", s.title+": no key"
		}
		if m.key == s.id {
			label, says, l.wrong = "Press the keys…", "Press the keys for: "+s.title+". Escape leaves it as it is", m.why
		}
		l.content = append(l.content, a.keyButton(c, s, l.first, label, says))
		if m.key == s.id && m.pressed != "" {
			l.content = append(l.content, look.Button{ID: setID + "take-" + s.id, Label: "Take it", Says: "Take " + m.pressed + " for: " + s.title, On: true, Do: func(w *gui.Window) { a.takeKey(w, s.id, m.pressed) }}.View(c))
		}
		back := func(label string, do func()) {
			l.actions = append(l.actions, look.Button{ID: setID + "back-" + s.id + label, Label: label, Says: s.title + ": " + label, Do: func(w *gui.Window) {
				do()
				a.newKeys(w)
				a.settingGone(w)
			}})
		}
		if v.Now != nil {
			back("Klados’ own", func() { _ = a.b.SaveSetting("", path, nil) })
		}
		if v.Own && v.File != nil {
			back("As in config.json", func() { a.b.ResetSetting("", path) })
		}
		out = append(out, l)
	}
	if changed && m.Query == "" {
		all := setLine{id: "keys", title: "All keys", first: setID + "keys-back", help: "Those that were changed here go back to what they were."}
		all.content = []gui.View{look.Button{ID: all.first, Label: "Undo all changes", Do: func(w *gui.Window) {
			for _, s := range a.shortcuts {
				a.b.ResetSetting("", "keybindings/"+s.id)
			}
			a.newKeys(w)
			a.settingGone(w)
		}}.View(c)}
		out = append([]setLine{all}, out...)
	}
	return out
}

// keyButton says the keys of a command. Once it was pressed, it takes those that
// are pressed next.
func (a *App) keyButton(c *look.Colors, s shortcut, id, label, says string) gui.View {
	m := &a.prefs
	ink, bg, state := c.Fg, c.Bg, gui.AccessStateNone
	if m.key == s.id {
		ink, bg, state = look.White, c.Fill, gui.AccessStateSelected
	}
	begin := func(ctx gui.EventCtx) {
		ctx.Window.SetFocus(id)
		m.key, m.pressed, m.why = s.id, "", ""
		ctx.Consume()
		ctx.Window.InvalidateLayout()
	}
	border := c.Border
	if a.w.IsFocus(id) {
		border = c.Accent
	}
	return gui.Row(gui.ContainerCfg{
		ID: id, Focusable: true, Sizing: gui.FitFit, MinWidth: look.Px(110), Color: bg, ColorBorder: border, SizeBorder: look.ButtonBorder.Border(), Radius: look.ButtonRadius.Radius(),
		Padding: look.Pad(look.ButtonPadY, look.ButtonPadX), HAlign: gui.HAlignCenter, Hover: gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorPointingHand},
		A11YRole: gui.AccessRoleButton, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{look.Text(label, ink, look.ButtonText.Set())},
		OnClick: begin,
		OnKeyDown: func(ctx gui.EventCtx) {
			if k := ctx.Event.KeyCode; m.key == s.id && m.pressed != "" && ctx.Event.Modifiers == 0 && (k == gui.KeyEnter || k == gui.KeyTab) {
				if k == gui.KeyEnter {
					a.takeKey(ctx.Window, s.id, m.pressed)
					ctx.Consume()
				}
			} else if m.key == s.id {
				a.pressedKey(ctx.Event, ctx.Window)
				ctx.Consume()
			} else if ctx.Event.Modifiers == 0 && (k == gui.KeyEnter || k == gui.KeySpace) {
				begin(ctx)
			}
		},
		OnChar: func(ctx gui.EventCtx) {
			if m.key == s.id {
				a.pressedKey(ctx.Event, ctx.Window)
				ctx.Consume()
			}
		},
	})
}

// takesKey says whether the next key is for a command, and not a command.
func (a *App) takesKey(w *gui.Window) bool {
	return a.prefs.key != "" && a.onSettings() && w.FocusID() == setID+"key-"+a.prefs.key
}

func (a *App) pressedKey(e *gui.Event, w *gui.Window) {
	m := &a.prefs
	c, ok := chordOf(e)
	if !ok {
		return // Ctrl on its own, before the key that goes with it
	}
	if c == (keys.Chord{Key: "Escape"}) {
		a.keyDone()
		return
	}
	m.pressed, m.why = "", c.Unusable()
	if m.why != "" {
		return
	}
	for _, s := range a.shortcuts {
		if s.id != m.key && slices.Contains(s.Chords, c) {
			m.pressed, m.why = c.Written(), c.String()+" is that of “"+s.title+"”, which has it no more then. Enter takes it"
			return
		}
	}
	a.takeKey(w, m.key, c.Written())
}

// takeKey gives a command a key, and takes it from the one that the user gave it
// to.
func (a *App) takeKey(w *gui.Window, id, chord string) {
	c, _ := keys.Parse(chord)
	for _, s := range a.shortcuts {
		if s.id != id && s.Own && slices.Contains(s.Chords, c) {
			a.b.ResetSetting("", "keybindings/"+s.id)
			if v := a.b.Setting("", "keybindings/"+s.id); v.Now != nil {
				_ = a.b.SaveSetting("", "keybindings/"+s.id, nil)
			}
		}
	}
	_ = a.b.SaveSetting("", "keybindings/"+id, chord)
	a.newKeys(w)
	w.SetFocus(setID + "key-" + id)
	a.keyDone()
}

// keyDone leaves the keyboard on the button of the command.
func (a *App) keyDone() {
	a.prefs.key, a.prefs.pressed, a.prefs.why = "", "", ""
	a.home, a.lastHome, a.wasHome = false, a.homeID(), false
}

// newKeys has the commands listen to the keys they have now.
func (a *App) newKeys(w *gui.Window) {
	for _, s := range a.shortcuts {
		for _, c := range s.Chords {
			w.UnregisterCommand(commandID(s, c))
			for _, p := range a.popped {
				if p.w != nil {
					p.w.UnregisterCommand(commandID(s, c))
				}
			}
		}
	}
	a.shortcuts = nil
	a.commands(w)
	for _, p := range a.popped {
		if p.w != nil {
			p.takeKeys(p.w)
		}
	}
	a.redraw()
}
