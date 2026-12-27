package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/ui/uitest"
)

// user is somebody at a window. They find things as a screen reader does, by
// role and name in the accessibility tree, and act with the mouse and the
// keyboard. Every step waits until it can be taken, and fails the test if that
// never comes, or if something on the way can be used but has no name.
//
// A name is the whole name of a thing, or how it begins if it ends in "…".
// What a canvas draws has no name: a row of a list says its cells in its
// description, and the YAML is read by copying it.
type user struct {
	testing.TB
	w    *gui.Window
	desk *desk
	// client is nil at a window that is not the client's.
	client *rig
	// main is the client's main window for a user at another one of its.
	main *gui.Window
	// patience ends a wait that a bug made endless.
	patience time.Duration
}

// roles are the names of roles in a check, most of them ARIA's.
var roles = map[string]gui.AccessRole{
	"button": gui.AccessRoleButton, "radio": gui.AccessRoleRadioButton, "radiogroup": gui.AccessRoleRadioGroup, "switch": gui.AccessRoleSwitchToggle, "checkbox": gui.AccessRoleCheckbox, "combobox": gui.AccessRoleCombobox, "dialog": gui.AccessRoleDialog,
	"grid": gui.AccessRoleGrid, "gridcell": gui.AccessRoleGridCell, "group": gui.AccessRoleGroup, "heading": gui.AccessRoleHeading, "image": gui.AccessRoleImage, "item": gui.AccessRoleListItem,
	"link": gui.AccessRoleLink, "list": gui.AccessRoleList, "menu": gui.AccessRoleMenu, "menuitem": gui.AccessRoleMenuItem,
	"scrollbar": gui.AccessRoleScrollBar, "slider": gui.AccessRoleSlider, "splitter": gui.AccessRoleSplitter, "tab": gui.AccessRoleTabItem, "text": gui.AccessRoleStaticText, "terminal": gui.AccessRoleTerminal, "textarea": gui.AccessRoleTextArea,
	"textbox": gui.AccessRoleTextField, "toolbar": gui.AccessRoleToolbar, "tree": gui.AccessRoleTree, "treeitem": gui.AccessRoleTreeItem,
}

// desk is the desktop around a window: what listens to the accessibility tree,
// the clipboard, and the answers to its dialogs. What it lacks panics.
type desk struct {
	gui.NativePlatform
	nodes     []gui.A11yNode
	focus     int
	clipboard string
	// saveTo answers the next save dialog, which asked for saveName.
	saveTo, saveName string
	// openFrom answers the next open dialog.
	openFrom string
	// opened are the pages that were opened in the browser.
	opened chan string
	// pictured: the failure has its picture.
	pictured bool
}

func (d *desk) A11yInit(func(action, index int))                 {}
func (d *desk) A11yDestroy()                                     {}
func (d *desk) A11yAnnounce(string)                              {}
func (d *desk) TitlebarDark(bool)                                {}
func (d *desk) SetSystemAppearanceCallback(func(gui.Appearance)) {}
func (d *desk) SystemAppearance() (gui.Appearance, bool)         { return gui.AppearanceDark, true }
func (d *desk) IMEStart()                                        {}
func (d *desk) IMEStop()                                         {}
func (d *desk) IMESetRect(_, _, _, _ int32)                      {}
func (d *desk) ShowSoftKeyboard(gui.KeyboardKind, bool)          {}
func (d *desk) HideSoftKeyboard()                                {}

func (d *desk) A11ySync(nodes []gui.A11yNode, count, focused int) {
	d.nodes, d.focus = append(d.nodes[:0], nodes[:count]...), focused
}

func (d *desk) OpenURI(uri string) error {
	d.opened <- uri
	return nil
}

func (d *desk) ShowOpenDialog(_, _ string, _ []string, _ bool) gui.PlatformDialogResult {
	return gui.PlatformDialogResult{Status: gui.DialogOK, Paths: []gui.PlatformPath{{Path: d.openFrom}}}
}

func (d *desk) ShowSaveDialog(_, _, name, _ string, _ []string, _ bool) gui.PlatformDialogResult {
	d.saveName = name
	return gui.PlatformDialogResult{Status: gui.DialogOK, Paths: []gui.PlatformPath{{Path: d.saveTo}}}
}

// start is a user at the client, just started on m.
func start(t testing.TB, m *uitest.Machine) *user {
	t.Helper()
	r := open(t, m, 1280, 800)
	u := sit(t, r.w)
	u.client = r
	return u
}

// sit is a user at w.
func sit(t testing.TB, w *gui.Window) *user {
	u := &user{TB: t, w: w, desk: &desk{opened: make(chan string, 1)}, patience: patience}
	w.SetNativePlatform(u.desk)
	w.SetClipboardFn(func(s string) { u.desk.clipboard = s })
	w.SetClipboardGetFn(func() string { return u.desk.clipboard })
	u.keepPicture()
	return u
}

// check is a part of a test that begins where the one before it ended. The
// test ends with the first that fails.
func (u *user) check(name string, steps func(u *user)) {
	if !u.TB.(*testing.T).Run(name, func(t *testing.T) {
		part := *u
		part.TB = t
		part.keepPicture()
		steps(&part)
	}) {
		u.FailNow()
	}
}

// keepPicture leaves what was on screen when the test failed in
// bin/native-checks: a picture, and the accessibility tree.
func (u *user) keepPicture() {
	u.Cleanup(func() {
		if !u.Failed() || u.desk.pictured {
			return
		}
		u.desk.pictured = true
		path := filepath.Join("..", "..", "..", "bin", "native-checks", strings.NewReplacer("/", "-", " ", "_").Replace(u.Name()))
		tree := u.outline()
		if err := soft.RenderToPNG(u.w, 1, path+".png"); err != nil {
			u.Logf("no picture: %v", err)
		} else if err := os.WriteFile(path+".txt", []byte(tree), 0o600); err != nil {
			u.Logf("no accessibility tree: %v", err)
		} else {
			u.Logf("what was on screen: %s.png and .txt", filepath.Clean(path))
		}
	})
}

// thing is something on screen.
type thing struct {
	gui.A11yNode
	role    string
	focused bool
	// x and y are in the middle of what shows of it. It is hidden if nothing
	// does, or if the mouse meets something else there.
	x, y   float32
	hidden bool
}

func (h thing) called(role, name string) bool {
	begins, part := strings.CutSuffix(name, "…")
	return h.role == role && (h.Label == name || (part && strings.HasPrefix(h.Label, begins)))
}

type area struct{ x, y, right, bottom float32 }

func areaOf(s *gui.Shape) area { return area{s.X, s.Y, s.X + s.Width, s.Y + s.Height} }

func (a area) and(b area) area {
	return area{max(a.x, b.x), max(a.y, b.y), min(a.right, b.right), min(a.bottom, b.bottom)}
}

func (a area) has(x, y float32) bool { return x >= a.x && x < a.right && y >= a.y && y < a.bottom }

// pause is how long the clock of the window goes on between two frames: the
// accessibility tree is handed over that often.
const pause = 100 * time.Millisecond

// look draws the window and reads it, from the bottom to the top.
func (u *user) look() []thing {
	layers := u.w.TestRender(nil) // makes the accessibility tree due
	u.w.TestStep(pause)
	var out []thing
	var walk func(l *gui.Layout, layer int, view area)
	walk = func(l *gui.Layout, layer int, view area) {
		s := l.Shape
		if s == nil {
			return
		}
		shown := view.and(areaOf(s))
		if s.A11YRole != gui.AccessRoleNone && !isIcon(s) {
			h := thing{A11yNode: u.desk.nodes[len(out)], focused: len(out) == u.desk.focus, x: (shown.x + shown.right) / 2, y: (shown.y + shown.bottom) / 2}
			h.hidden = !shown.has(h.x, h.y) || (u.w.DialogIsVisible() && layer < len(layers.Children)-1)
			for _, above := range layers.Children[layer+1:] {
				h.hidden = h.hidden || areaOf(above.Shape).has(h.x, h.y)
			}
			for name, role := range roles {
				if role == h.Role {
					h.role = name
				}
			}
			out = append(out, h)
		}
		if s.Clip {
			view = shown
		}
		for i := range l.Children {
			walk(&l.Children[i], layer, view)
		}
	}
	width, height := u.w.WindowSize()
	for i := range layers.Children {
		walk(&layers.Children[i], i, area{0, 0, float32(width), float32(height)})
	}
	return out
}

// isIcon reports whether s is an icon, a character for private use, which is not in
// the accessibility tree.
func isIcon(s *gui.Shape) bool {
	return s.A11YRole == gui.AccessRoleStaticText && s.TC != nil && s.TC.Text != "" && strings.TrimFunc(s.TC.Text, func(r rune) bool { return unicode.Is(unicode.Co, r) }) == ""
}

// outline is the accessibility tree in words, without what is part of a name.
func (u *user) outline() string {
	var out strings.Builder
	all := u.look()
	for _, h := range all {
		if h.role == "text" && h.ParentIdx >= 0 && slices.Contains([]string{"button", "link", "text", "treeitem"}, all[h.ParentIdx].role) {
			continue
		}
		fmt.Fprintf(&out, "%s %q", h.role, h.Label)
		if more := strings.TrimSpace(h.Value + " " + h.Description); more != "" {
			fmt.Fprintf(&out, " (%s)", more)
		}
		if h.focused {
			out.WriteString(" focused")
		}
		if h.hidden {
			out.WriteString(" hidden")
		}
		out.WriteByte('\n')
	}
	return out.String()
}

// compiled waits until something of the role says what a plugin's program
// computed. Compiling that is no step of the user's: on a machine with other
// work it takes longer than one may.
func (u *user) compiled(role, says string) {
	u.Helper()
	was := u.patience
	u.patience = 5 * time.Minute
	u.until("the plugin's program", func() bool {
		return slices.ContainsFunc(u.look(), func(h thing) bool {
			return h.role == role && strings.Contains(h.Label+h.Value+h.Description, says)
		})
	})
	u.patience = was
}

// until draws frames until done.
func (u *user) until(what string, done func() bool) {
	u.Helper()
	for late := time.Now().Add(u.patience); !done(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(late) {
			u.Fatalf("waited in vain for %s; on screen:\n%s", what, u.outline())
		}
		u.w.FrameFn() // what is queued for the window runs in a frame
		if u.main != nil {
			u.main.FrameFn()
		}
	}
}

// wait is the one thing with that role and name once it is as it should be.
func (u *user) wait(role, name, how string, is func(thing) bool) thing {
	u.Helper()
	if _, ok := roles[role]; !ok {
		u.Fatalf("no role is called %q", role)
	}
	var found []thing
	u.until(fmt.Sprintf("%s %q %s", role, name, how), func() bool {
		found = nil
		all := u.look()
		for i, h := range all {
			// The items and tables of a template are named by what is in them.
			holds := (h.role == "item" || h.role == "grid") && i+1 < len(all) && all[i+1].ParentIdx == i
			if h.Label == "" && !holds && slices.Contains([]string{"button", "checkbox", "combobox", "radio", "switch", "grid", "item", "link", "menuitem", "textarea", "textbox", "treeitem"}, h.role) {
				u.Fatalf("a %s has no name; on screen:\n%s", h.role, u.outline())
			}
			// What a line of text says is on the text in it too.
			again := h.ParentIdx >= 0 && all[h.ParentIdx].called(role, name)
			if h.called(role, name) && !again && is(h) {
				found = append(found, h)
			}
		}
		return len(found) == 1
	})
	return found[0]
}

// sees waits for a thing to be in view.
func (u *user) sees(role, name string) {
	u.Helper()
	u.wait(role, name, "in view", func(h thing) bool { return !h.hidden })
}

// reads waits for a thing to say something of itself.
func (u *user) reads(role, name, text string) {
	u.Helper()
	u.wait(role, name, fmt.Sprintf("saying %q", text), func(h thing) bool { return strings.Contains(h.Value+" "+h.Description, text) })
}

// misses waits for a thing to be gone.
func (u *user) misses(role, name string) {
	u.Helper()
	u.until(fmt.Sprintf("%s %q to go", role, name), func() bool {
		for _, h := range u.look() {
			if h.called(role, name) {
				return false
			}
		}
		return true
	})
}

// isAt waits for a thing to have the keyboard.
func (u *user) isAt(role, name string) {
	u.Helper()
	u.wait(role, name, "with the keyboard", func(h thing) bool { return h.focused })
}

// items are the names of the rows in view, from the top.
func (u *user) items() []string {
	var out []string
	for _, h := range u.look() {
		if h.role == "item" && !h.hidden {
			out = append(out, h.Label)
		}
	}
	return out
}

// settle draws until what the last step set off is done: a command may queue
// another one.
func (u *user) settle() {
	for range 4 {
		u.w.TestStep(pause)
	}
}

func (u *user) mouse(kind gui.EventType, button gui.MouseButton, x, y float32) {
	u.w.EventFn(&gui.Event{Type: kind, MouseButton: button, MouseX: x, MouseY: y})
	u.w.FrameFn()
}

// point moves the mouse to a thing that can be pressed, and after it if it goes elsewhere
// meanwhile, as a row does while its list fills.
func (u *user) point(role, name string) thing {
	u.Helper()
	find := func() thing {
		u.Helper()
		return u.wait(role, name, "to press", func(h thing) bool { return !h.hidden && !h.State.Has(gui.AccessStateDisabled) })
	}
	for h := find(); ; {
		u.mouse(gui.EventMouseMove, gui.MouseInvalid, h.x, h.y)
		now := find()
		if now.x == h.x && now.y == h.y {
			return now
		}
		h = now
	}
}

func (u *user) click(role, name string) {
	u.Helper()
	u.clickWith(gui.MouseLeft, role, name)
}

// hasRead waits until a question of klados takes a yes, on the button of that name.
func (u *user) hasRead(name string) {
	u.Helper()
	u.wait("button", name, "taking a yes", func(h thing) bool { return !h.hidden && h.State&gui.AccessStateDisabled == 0 })
}

// agrees is a yes to it.
func (u *user) agrees(name string) {
	u.Helper()
	u.hasRead(name)
	u.click("button", name)
}

func (u *user) clickWith(button gui.MouseButton, role, name string) {
	u.Helper()
	h := u.point(role, name)
	u.mouse(gui.EventMouseDown, button, h.x, h.y)
	u.mouse(gui.EventMouseUp, button, h.x, h.y)
	u.settle()
}

// spot is a place on a thing, or beside it: 0.5 is in the middle, 1 at the end.
type spot struct{ x, y float32 }

// drag takes a thing at a spot and drops it at another.
func (u *user) drag(role, name string, from, to spot) {
	u.Helper()
	h := u.point(role, name)
	x, y := h.X+from.x*h.W, h.Y+from.y*h.H
	dx, dy := (to.x-from.x)*h.W, (to.y-from.y)*h.H
	u.mouse(gui.EventMouseMove, gui.MouseInvalid, x, y)
	u.mouse(gui.EventMouseDown, gui.MouseLeft, x, y)
	u.mouse(gui.EventMouseMove, gui.MouseInvalid, x+dx/2, y+dy/2)
	u.mouse(gui.EventMouseMove, gui.MouseInvalid, x+dx, y+dy)
	u.mouse(gui.EventMouseUp, gui.MouseLeft, x+dx, y+dy)
	u.settle()
}

// wheel turns the wheel over a thing: 1 is a notch down, -1 one up.
func (u *user) wheel(role, name string, notches float32) {
	u.Helper()
	h := u.point(role, name)
	u.wheelAt(h.x, h.y, notches)
}

func (u *user) wheelAt(x, y, notches float32) {
	u.w.EventFn(&gui.Event{Type: gui.EventMouseScroll, MouseX: x, MouseY: y, ScrollY: -notches})
	u.settle()
}

var keyNames = map[string]gui.KeyCode{
	"Backspace": gui.KeyBackspace, "Delete": gui.KeyDelete, "Down": gui.KeyDown, "End": gui.KeyEnd, "Enter": gui.KeyEnter, "Escape": gui.KeyEscape,
	"F2": gui.KeyF2, "F3": gui.KeyF3, "F5": gui.KeyF5, "F6": gui.KeyF6, "F8": gui.KeyF8, "F10": gui.KeyF10, "Home": gui.KeyHome, "Left": gui.KeyLeft, "PageDown": gui.KeyPageDown, "PageUp": gui.KeyPageUp,
	"Right": gui.KeyRight, "Space": gui.KeySpace, "Tab": gui.KeyTab, "Up": gui.KeyUp,
}

// press presses keys that type nothing, one after another: "Ctrl+K", "Down".
func (u *user) press(chords ...string) {
	u.Helper()
	for _, chord := range chords {
		parts := strings.Split(chord, "+")
		var mods gui.Modifier
		for _, m := range parts[:len(parts)-1] {
			mods |= map[string]gui.Modifier{"Ctrl": gui.ModCtrl, "Alt": gui.ModAlt, "Shift": gui.ModShift}[m]
		}
		last := parts[len(parts)-1]
		code, ok := keyNames[last]
		if !ok && len(last) == 1 {
			code = gui.KeyCode(last[0])
		} else if !ok {
			u.Fatalf("no key is called %q", last)
		}
		u.w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: code, Modifiers: mods})
		u.w.EventFn(&gui.Event{Type: gui.EventKeyUp, KeyCode: code, Modifiers: mods})
		u.settle()
	}
}

// types types text, each letter as the key and then what it types.
func (u *user) types(text string) {
	for _, c := range text {
		u.w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: gui.KeyCode(strings.ToUpper(string(c))[0])})
		u.w.EventFn(&gui.Event{Type: gui.EventChar, CharCode: uint32(c)})
		u.w.FrameFn()
	}
	u.settle()
}

// titles are those of the columns, also of those scrolled away.
func (u *user) titles() []string {
	var at []string
	for _, h := range u.look() {
		if h.role == "button" && strings.HasSuffix(h.Description, fmt.Sprintf(", column %d of %s", len(at)+1, h.Description[strings.LastIndex(h.Description, " ")+1:])) {
			at = append(at, h.Label)
		}
	}
	return at
}

func (u *user) seesTitles(titles ...string) {
	u.Helper()
	u.until(fmt.Sprintf("the columns %v", titles), func() bool { return slices.Equal(u.titles(), titles) })
}
