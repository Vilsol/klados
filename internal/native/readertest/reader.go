//go:build linux

// Package readertest reads a window of go-gui as a screen reader does: over
// AT-SPI, on a bus of its own, with every signature checked against those of
// at-spi2-core. Nothing of the session is touched.
package readertest

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/atspi"
	"github.com/godbus/dbus/v5"

	"github.com/Vilsol/klados/internal/desktop/portal/portaltest"
)

const (
	registry = "org.a11y.atspi.Registry"
	rootPath = dbus.ObjectPath("/org/a11y/atspi/accessible/root")
	patience = 20 * time.Second
	// frame is how far the clock of the window goes on while the reader waits.
	frame = 20 * time.Millisecond
)

// returns are the signatures of what a method gives back.
var returns = map[string]string{
	"Accessible.GetChildAtIndex": "(so)", "Accessible.GetChildren": "a(so)", "Accessible.GetIndexInParent": "i", "Accessible.GetRole": "u",
	"Accessible.GetRoleName": "s", "Accessible.GetState": "au", "Accessible.GetAttributes": "a{ss}", "Accessible.GetInterfaces": "as",
	"Accessible.GetApplication": "(so)", "Accessible.GetRelationSet": "a(ua(so))",
	"Component.GetExtents": "(iiii)", "Component.GetAccessibleAtPoint": "(so)", "Component.GrabFocus": "b", "Component.GetSize": "ii",
	"Action.GetActions": "a(sss)", "Action.DoAction": "b", "Action.GetName": "s",
	"Text.GetText": "s", "Text.GetStringAtOffset": "sii", "Text.GetCharacterAtOffset": "i", "Text.SetCaretOffset": "b",
	"Text.GetCharacterExtents": "iiii", "Text.GetRangeExtents": "iiii", "Text.GetOffsetAtPoint": "i", "Text.GetNSelections": "i",
	"Text.GetSelection": "ii", "Text.SetSelection": "b", "Text.AddSelection": "b", "Text.RemoveSelection": "b",
	"Text.GetAttributeRun": "a{ss}ii", "Text.GetDefaultAttributes": "a{ss}",
	"EditableText.InsertText": "b", "EditableText.DeleteText": "b", "EditableText.SetTextContents": "b",
}

// Ref names an object on the bus.
type Ref struct {
	Name string
	Path dbus.ObjectPath
}

// Event is what the window told, "object:text-changed:insert" for one.
type Event struct {
	Kind string
	Path dbus.ObjectPath
	A, B int32
	Any  any
}

// Reader is a screen reader at one window. It belongs to the goroutine of the
// test, which draws the window while the reader waits for an answer.
type Reader struct {
	testing.TB
	w      *gui.Window
	conn   *dbus.Conn
	events chan *dbus.Signal
	app    Ref
	apps   chan Ref
	heard  []Event
	// signature is that of the last answer.
	signature atomic.Value
}

// desk is the desktop of a window, with a bridge to the bus.
type desk struct {
	gui.NativePlatform
	w      *gui.Window
	bridge atspi.Bridge
}

func (d *desk) A11yInit(cb func(action, index int)) { d.bridge.Init(d.w, cb) }
func (d *desk) A11yDestroy()                        { d.bridge.Destroy() }
func (d *desk) A11yAnnounce(text string)            { d.bridge.Announce(text) }
func (d *desk) A11yListening() bool                 { return d.bridge.Listening() }
func (d *desk) A11ySync(nodes []gui.A11yNode, count, focused int) {
	d.bridge.Sync(nodes, count, focused)
	d.NativePlatform.A11ySync(nodes, count, focused)
}

// plain is a desktop that has nothing.
type plain struct{ gui.NativePlatform }

func (plain) A11ySync([]gui.A11yNode, int, int)                {}
func (plain) TitlebarDark(bool)                                {}
func (plain) SetSystemAppearanceCallback(func(gui.Appearance)) {}
func (plain) SystemAppearance() (gui.Appearance, bool)         { return gui.AppearanceDark, true }
func (plain) IMEStart()                                        {}
func (plain) IMEStop()                                         {}
func (plain) IMESetRect(_, _, _, _ int32)                      {}
func (plain) ShowSoftKeyboard(gui.KeyboardKind, bool)          {}
func (plain) HideSoftKeyboard()                                {}

// Open reads w, which has the keyboard. around is the desktop that the window
// has for all else, nil for none.
func Open(t testing.TB, w *gui.Window, around gui.NativePlatform) *Reader {
	t.Helper()
	addr := portaltest.Bus(t)
	t.Setenv("AT_SPI_BUS_ADDRESS", addr)
	r := &Reader{TB: t, w: w, events: make(chan *dbus.Signal, 4096), apps: make(chan Ref, 1)}
	conn, err := dbus.Connect(addr, dbus.WithIncomingInterceptor(func(m *dbus.Message) {
		signature, _ := m.Headers[dbus.FieldSignature].Value().(dbus.Signature)
		switch iface, _ := m.Headers[dbus.FieldInterface].Value().(string); {
		case m.Type == dbus.TypeMethodReply:
			r.signature.Store(signature.String())
		case strings.HasPrefix(iface, "org.a11y.atspi.Event.") && signature.String() != "siiva{sv}":
			t.Errorf("libatspi throws an event away with the signature %s", signature)
		}
	}))
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	r.conn = conn
	serve := func(path dbus.ObjectPath, iface string, methods map[string]any) {
		testza.AssertNoError(t, r.conn.ExportMethodTable(methods, path, iface))
	}
	serve(rootPath, "org.a11y.atspi.Socket", map[string]any{"Embed": func(app Ref) (Ref, *dbus.Error) {
		r.apps <- app
		return Ref{r.conn.Names()[0], rootPath}, nil
	}})
	serve("/org/a11y/atspi/registry", registry, map[string]any{"GetRegisteredEvents": func() ([]Ref, *dbus.Error) {
		return []Ref{{r.conn.Names()[0], "/object"}}, nil // a(so) for a(ss) is all the same to who counts them
	}})
	reply, err := r.conn.RequestName(registry, dbus.NameFlagDoNotQueue)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, dbus.RequestNameReplyPrimaryOwner, reply)
	r.conn.Signal(r.events)
	for _, category := range []string{"Object", "Window"} {
		testza.AssertNoError(t, r.conn.AddMatchSignal(dbus.WithMatchInterface("org.a11y.atspi.Event."+category)))
	}

	if around == nil {
		around = plain{}
	}
	w.SetNativePlatform(&desk{NativePlatform: around, w: w})
	w.EventFn(&gui.Event{Type: gui.EventFocused})
	select {
	case r.app = <-r.pumped():
	case <-time.After(patience):
		t.Fatal("the window did not come to the registry")
	}
	r.Hear("window:activate")
	return r
}

// pumped draws the window until its application is there.
func (r *Reader) pumped() <-chan Ref {
	out := make(chan Ref, 1)
	for late := time.Now().Add(patience); time.Now().Before(late); r.step() {
		select {
		case app := <-r.apps:
			out <- app
			return out
		default:
		}
	}
	return out
}

// Step draws a frame, 20 ms after the last one by the clock of the window.
func (r *Reader) Step() { r.step() }

func (r *Reader) step() {
	r.w.TestStep(frame)
	time.Sleep(time.Millisecond)
	for {
		select {
		case s := <-r.events:
			r.take(s)
		default:
			return
		}
	}
}

// take gives an event the name that libatspi has for it.
func (r *Reader) take(s *dbus.Signal) {
	category, ok := strings.CutPrefix(s.Name, "org.a11y.atspi.Event.")
	if !ok {
		return
	}
	var kind strings.Builder
	for i, c := range category {
		switch {
		case c == '.':
			kind.WriteByte(':')
		case c >= 'A' && c <= 'Z':
			if i > 0 && category[i-1] != '.' {
				kind.WriteByte('-')
			}
			kind.WriteRune(c + 'a' - 'A')
		default:
			kind.WriteRune(c)
		}
	}
	if detail := s.Body[0].(string); detail != "" {
		kind.WriteString(":" + detail)
	}
	r.heard = append(r.heard, Event{Kind: kind.String(), Path: s.Path, A: s.Body[1].(int32), B: s.Body[2].(int32), Any: s.Body[3].(dbus.Variant).Value()})
}

// Hear waits for the next event of a kind, and forgets it and those before it.
func (r *Reader) Hear(kind string) Event {
	r.Helper()
	for late := time.Now().Add(patience); time.Now().Before(late); r.step() {
		if i := slices.IndexFunc(r.heard, func(e Event) bool { return e.Kind == kind }); i >= 0 {
			e := r.heard[i]
			r.heard = r.heard[i+1:]
			return e
		}
	}
	r.Fatalf("nothing was told of %s, but %v", kind, r.heard)
	return Event{}
}

// Heard is what was told until now, and forgets it. It gives the window the time
// to tell all.
func (r *Reader) Heard() []Event {
	for range 20 {
		r.step()
	}
	out := r.heard
	r.heard = nil
	return out
}

func (r *Reader) call(o Ref, method string, args ...any) []any {
	r.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	call := r.conn.Object(o.Name, o.Path).GoWithContext(ctx, method, 0, make(chan *dbus.Call, 1), args...)
	for {
		select {
		case <-call.Done:
			if call.Err != nil {
				r.Fatalf("%s of %s: %v", method, o.Path, call.Err)
			}
			return call.Body
		default:
			r.step()
		}
	}
}

// Thing is an object of the window.
type Thing struct {
	r *Reader
	Ref
}

// Call calls a method, "Text.GetText", and checks what kind of answer it gives.
func (x Thing) Call(method string, args ...any) []any {
	x.r.Helper()
	body := x.r.call(x.Ref, "org.a11y.atspi."+method, args...)
	want, known := returns[method]
	testza.AssertTrue(x.r, known, method)
	testza.AssertEqual(x.r, want, x.r.signature.Load(), method)
	return body
}

// Get is a property, "Accessible.Name".
func (x Thing) Get(property string) any {
	x.r.Helper()
	iface, name, _ := strings.Cut(property, ".")
	return x.r.call(x.Ref, "org.freedesktop.DBus.Properties.Get", "org.a11y.atspi."+iface, name)[0].(dbus.Variant).Value()
}

func (x Thing) Name() string        { x.r.Helper(); return x.Get("Accessible.Name").(string) }
func (x Thing) Description() string { x.r.Helper(); return x.Get("Accessible.Description").(string) }
func (x Thing) Role() string        { x.r.Helper(); return x.Call("Accessible.GetRoleName")[0].(string) }

// Is reports whether a state is set, by its number in AtspiStateType.
func (x Thing) Is(state int) bool {
	x.r.Helper()
	return x.Call("Accessible.GetState")[0].([]uint32)[state/32]>>(state%32)&1 == 1
}

// Text is what is between two characters, up to the end for to = -1.
func (x Thing) Text(from, to int) string {
	x.r.Helper()
	return x.Call("Text.GetText", int32(from), int32(to))[0].(string)
}

// Units of a text, by their number in AtspiTextGranularity.
const (
	Char, Word, Line, Paragraph = uint32(0), uint32(1), uint32(3), uint32(4)
)

// Around is the unit at a character, and where it begins and ends.
func (x Thing) Around(at int, unit uint32) (string, int, int) {
	x.r.Helper()
	body := x.Call("Text.GetStringAtOffset", int32(at), unit)
	return body[0].(string), int(body[1].(int32)), int(body[2].(int32))
}

// Caret and Len are the caret and the length in characters.
func (x Thing) Caret() int { x.r.Helper(); return int(x.Get("Text.CaretOffset").(int32)) }
func (x Thing) Len() int   { x.r.Helper(); return int(x.Get("Text.CharacterCount").(int32)) }

// Box is where a character is drawn: x, y, width, height.
func (x Thing) Box(at int) [4]int {
	x.r.Helper()
	b := x.Call("Text.GetCharacterExtents", int32(at), uint32(1))
	return [4]int{int(b[0].(int32)), int(b[1].(int32)), int(b[2].(int32)), int(b[3].(int32))}
}

// AtPoint is the character at a point.
func (x Thing) AtPoint(px, py int) int {
	x.r.Helper()
	return int(x.Call("Text.GetOffsetAtPoint", int32(px), int32(py), uint32(1))[0].(int32))
}

// Selection is what is selected, false for nothing.
func (x Thing) Selection() (from, to int, ok bool) {
	x.r.Helper()
	if x.Call("Text.GetNSelections")[0].(int32) == 0 {
		return 0, 0, false
	}
	body := x.Call("Text.GetSelection", int32(0))
	return int(body[0].(int32)), int(body[1].(int32)), true
}

// The states that tests ask for.
const (
	Active, Editable, Focused, MultiLine, Selected, SingleLine, ReadOnly = 1, 7, 12, 17, 23, 26, 43
)

// Kids are what is directly in a thing.
func (x Thing) Kids() []Thing {
	x.r.Helper()
	var out []Thing
	for _, kid := range x.Call("Accessible.GetChildren")[0].([][]any) {
		out = append(out, Thing{x.r, Ref{kid[0].(string), kid[1].(dbus.ObjectPath)}})
	}
	return out
}

// App is the application, and Window its window.
func (r *Reader) App() Thing    { return Thing{r, r.app} }
func (r *Reader) Window() Thing { r.Helper(); return r.App().Kids()[0] }

// At is the thing that an event is about.
func (r *Reader) At(path dbus.ObjectPath) Thing { return Thing{r, Ref{r.app.Name, path}} }

// Everything is all that the window gives: a line for each thing, with its name,
// its description and its text.
func (r *Reader) Everything() string {
	r.Helper()
	var out strings.Builder
	var walk func(x Thing)
	walk = func(x Thing) {
		for _, kid := range x.Kids() {
			fmt.Fprintf(&out, "%s %q %q", kid.Role(), kid.Name(), kid.Description())
			if slices.Contains(kid.Call("Accessible.GetInterfaces")[0].([]string), "org.a11y.atspi.Text") {
				fmt.Fprintf(&out, " %q", kid.Text(0, -1))
			}
			out.WriteByte('\n')
			walk(kid)
		}
	}
	walk(r.Window())
	return out.String()
}

// Find is the first thing of a role with a name.
func (r *Reader) Find(role, name string) Thing {
	r.Helper()
	var found *Thing
	var met []string
	var walk func(x Thing)
	walk = func(x Thing) {
		for _, kid := range x.Kids() {
			if found != nil {
				return
			}
			met = append(met, kid.Role()+" "+kid.Name())
			if kid.Name() == name && kid.Role() == role {
				found = &kid
				return
			}
			walk(kid)
		}
	}
	for range 50 {
		met = nil
		if walk(r.Window()); found != nil {
			return *found
		}
		r.step()
	}
	r.Fatalf("there is no %s %q, but %q", role, name, met)
	return Thing{}
}
