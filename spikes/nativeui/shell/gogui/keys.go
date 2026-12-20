package gogui

import (
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/shell"
)

var namedKeys = map[string]gui.KeyCode{
	"Escape": gui.KeyEscape, "Enter": gui.KeyEnter, "Tab": gui.KeyTab, "Backspace": gui.KeyBackspace,
	"Delete": gui.KeyDelete, "Right": gui.KeyRight, "Left": gui.KeyLeft, "Down": gui.KeyDown, "Up": gui.KeyUp,
	"PageUp": gui.KeyPageUp, "PageDown": gui.KeyPageDown, "Home": gui.KeyHome, "End": gui.KeyEnd, "Space": gui.KeySpace,
}

// keyCode maps a chord's key to go-gui's key code (printable keys are
// their ASCII code, F1 is 290).
func keyCode(k string) (gui.KeyCode, bool) {
	if c, ok := namedKeys[k]; ok {
		return c, true
	}
	if len(k) == 1 && k[0] >= 32 && k[0] < 127 {
		return gui.KeyCode(strings.ToUpper(k)[0]), true
	}
	if len(k) >= 2 && k[0] == 'F' {
		n := 0
		for _, d := range k[1:] {
			if d < '0' || d > '9' {
				return 0, false
			}
			n = n*10 + int(d-'0')
		}
		if n >= 1 && n <= 25 {
			return gui.KeyF1 + gui.KeyCode(n-1), true
		}
	}
	return 0, false
}

func keyName(c gui.KeyCode) string {
	for n, k := range namedKeys {
		if k == c {
			return n
		}
	}
	if c >= gui.KeyF1 && c <= gui.KeyF1+24 {
		return "F" + itoa(int(c-gui.KeyF1)+1)
	}
	if c >= 32 && c < 127 {
		return strings.ToUpper(string(rune(c)))
	}
	return ""
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

func mods(c shell.Chord) gui.Modifier {
	var m gui.Modifier
	if c.Ctrl {
		m |= gui.ModCtrl
	}
	if c.Alt {
		m |= gui.ModAlt
	}
	if c.Shift {
		m |= gui.ModShift
	}
	if c.Super {
		m |= gui.ModSuper
	}
	return m
}

// chordsOf are the chords a key event can mean: the physical key with
// its modifiers, and the typed key with the modifiers the layout left
// ("?" is Shift+/ on a US layout and arrives as typed "?").
func chordsOf(e *gui.Event) []shell.Chord {
	mk := func(k gui.KeyCode, m gui.Modifier) shell.Chord {
		return shell.Chord{Key: keyName(k), Ctrl: m.Has(gui.ModCtrl), Alt: m.Has(gui.ModAlt), Shift: m.Has(gui.ModShift), Super: m.Has(gui.ModSuper)}
	}
	out := []shell.Chord{mk(e.KeyCode, e.Modifiers)}
	if e.TypedKey != gui.KeyInvalid && (e.TypedKey != e.KeyCode || e.TypedModifiers != e.Modifiers) {
		out = append(out, mk(e.TypedKey, e.TypedModifiers))
	}
	return out
}

// syncCommands registers the core's global commands (palette, tabs,
// panel, settings) as go-gui global commands, which fire before the
// focused widget sees the key: an editor or terminal with focus would
// otherwise keep Ctrl+K. The rest go through onEvent, after the widget.
func (s *Shell) syncCommands() {
	w := s.w
	for _, id := range s.registered {
		w.UnregisterCommand(id)
	}
	s.registered = s.registered[:0]
	for _, m := range s.App.Cmds.Query("", 0) {
		s.registerGlobal(m.ID)
	}
	for _, id := range []string{"commandPalette"} { // hidden, so not in Query
		s.registerGlobal(id)
	}
}

func (s *Shell) registerGlobal(id string) {
	c, ok := s.App.Cmds.Get(id)
	if !ok || !c.Global {
		return
	}
	for i, ch := range s.App.Cmds.KeysOf(id) {
		k, ok := keyCode(ch.Key)
		if !ok {
			continue
		}
		run := c.Run
		enabled := c.Enabled
		gid := "shell:" + id + ":" + itoa(i)
		s.registered = append(s.registered, gid)
		_ = s.w.RegisterCommand(gui.Command{
			ID:       gid,
			Label:    c.Title,
			Shortcut: gui.Shortcut{Key: k, Modifiers: mods(ch)},
			Global:   true,
			CanExecute: func(w *gui.Window) bool {
				return !w.DialogIsVisible() && (enabled == nil || enabled())
			},
			Execute: func(*gui.Event, *gui.Window) { run() },
		})
	}
}

// onEvent sees what no widget consumed: Escape for the overlays and the
// non-global shortcuts.
func (s *Shell) onEvent(e *gui.Event, w *gui.Window) {
	a := s.App
	if e.Type != gui.EventKeyDown || w.DialogIsVisible() {
		return
	}
	if e.KeyCode == gui.KeyEscape && e.Modifiers == 0 {
		switch {
		case a.Palette.Open:
			a.ClosePalette()
		case a.Help:
			a.Help = false
		default:
			if r := a.Route(); r.Kind == shell.RouteDetail {
				a.Navigate(shell.Route{Kind: shell.RouteList, Context: r.Context, GVR: r.GVR})
			}
		}
		e.IsHandled = true
		w.UpdateWindow()
		return
	}
	inText := s.textIDs[w.FocusID()]
	for _, ch := range chordsOf(e) {
		if inText && !ch.Ctrl && !ch.Alt && !ch.Super {
			continue
		}
		if c, ok := a.Cmds.Lookup(ch, false); ok {
			c.Run()
			e.IsHandled = true
			w.UpdateWindow()
			return
		}
	}
}
