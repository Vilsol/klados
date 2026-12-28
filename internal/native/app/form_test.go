package app

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

const formTab = `schema: ui/1.0
slot: detailTab
id: mark
label: Mark
gvr: core.v1.pods
blocks:
  - text: "tag: ${metadata.?labels[?'tag'].orValue('none')}"
  - text: "all: ${metadata.?annotations[?'all'].orValue('none')}"
  - form:
      id: tag
      inputs:
        - {id: name, label: Name, type: text, format: dns1123Label, required: true, help: Of the tag, validate: [{rule: "input.name != 'taken'", message: "${input.name} is in use"}]}
        - {id: count, label: Count, type: number, min: 1, max: 5, default: "2"}
        - {id: size, label: Size, type: quantity, unit: bytes, default: "'1Gi'"}
        - {id: keep, label: Keep for, type: duration}
        - {id: at, label: Starts, type: datetime, dateOnly: true}
        - {id: pool, label: Pool, type: select, options: [{value: big, label: Big nodes}, {value: spot, label: Spot nodes, description: Cheap}]}
        - {id: zone, label: Zone, type: select, style: radio, options: "input.pool == null || input.pool == '' ? ['any'] : [input.pool + '-a', input.pool + '-b']"}
        - {id: days, label: Days, type: multiSelect, options: [mon, tue, wed]}
        - {id: live, label: Go live, type: toggle}
        - {id: why, label: Why, type: textarea, when: input.live}
        - {id: spaces, label: Spaces, type: namespacePicker, multi: true}
        - {id: like, label: Like, type: resourcePicker, gvr: core.v1.pods}
        - {id: extra, label: Extra, type: keyValue, keyFormat: labelKey}
        - {id: hosts, label: Hosts, type: stringList}
        - {id: spec, label: Spec, type: code, language: yaml}
        - {id: cert, label: Certificate, type: file, accept: [.pem]}
        - {id: token, label: Token, type: text, sensitive: true, validate: [{rule: "input.token != 'wrong'", message: This is no token}]}
      submit:
        label: Tag it
        patch:
          body: >-
            {'metadata': {'labels': {'tag': input.name, 'zone': input.zone},
             'annotations': {'all': string(input.count) + ' ' + input.size + ' ' + input.pool + ' ' + input.days.join('+') + ' ' + input.spaces.join('+')
             + ' ' + input.like.name + ' ' + input.extra['a'] + ' ' + input.hosts.join('+') + ' ' + input.why + ' ' + input.keep + ' ' + string(input.at) + ' ' + input.cert + ' ' + input.spec}}}
`

// A form with every type of input, filled in with the keyboard and submitted.
func TestAUserAtAForm(t *testing.T) {
	u, prod := templatedAt(t, true, formTab, 1280, 840)
	u.sees("text", "tag: none")
	u.isAt("group", "Mark of Pod "+pod(0))
	u.check("what is missing shows at the submit, and the keyboard goes there", func(u *user) {
		u.press("Tab")
		u.isAt("textbox", "Name")
		u.reads("textbox", "Name", "Of the tag")
		u.press("Ctrl+Enter")
		u.sees("text", "This field is required.")
		u.isAt("textbox", "Name")
		u.reads("textbox", "Name", "This field is required.")
	})
	u.check("the window checks what is typed, and klados what the template says", func(u *user) {
		u.types("Taken")
		u.sees("text", "Use at most 63 lowercase letters, digits and “-”, starting and ending with a letter or digit.")
		u.press("Ctrl+A")
		u.types("taken")
		u.sees("text", "taken is in use")
		u.press("Ctrl+A")
		u.types("blue")
		u.misses("text", "taken is in use")
	})
	u.check("numbers", func(u *user) {
		u.press("Tab")
		u.isAt("textbox", "Count")
		u.press("Up", "PageUp", "Down")
		u.sees("text", "4")
		u.press("Tab", "Ctrl+A")
		u.types("512Ki")
		u.press("Tab")
		u.isAt("combobox", "Unit of Size")
		u.reads("combobox", "Unit of Size", "Ki (1024)")
		u.press("Down")
		u.press("Enter")
		u.isAt("menuitem", "Ki (1024)")
		u.press("Down", "Enter")
		u.reads("combobox", "Unit of Size", "Mi (1024²)")
	})
	u.check("times", func(u *user) {
		u.press("Tab")
		u.types("2d")
		u.press("Tab")
		u.sees("text", "Days are not supported. Write 48h.")
		u.press("Shift+Tab", "Ctrl+A")
		u.types("48h")
		u.press("Tab")
		u.isAt("textbox", "Starts")
		u.types("2026-12-31")
		u.press("Up")
		u.sees("text", "2027-01-01")
	})
	u.check("a choice, and one that depends on it", func(u *user) {
		u.client.resize(1280, 900)
		u.sees("radio", "any")
		u.press("Tab")
		u.isAt("combobox", "Pool")
		u.press("Enter")
		u.isAt("textbox", "Find in Pool")
		u.press("Down")
		u.reads("textbox", "Find in Pool", "Spot nodes")
		u.press("Up")
		u.types("chea")
		u.misses("item", "Big nodes")
		u.press("Enter")
		u.isAt("combobox", "Pool")
		u.reads("combobox", "Pool", "Spot nodes")
		u.press("Tab", "Tab")
		u.isAt("radio", "spot-a")
		u.press("Down")
		u.isAt("radio", "spot-b")
		u.wait("radio", "spot-b", "on", func(h thing) bool { return h.State.Has(gui.AccessStateChecked) })
	})
	u.check("several choices", func(u *user) {
		u.press("Tab", "Down", "Enter", "Down", "Down", "Enter", "Escape")
		u.isAt("combobox", "Days")
		u.reads("combobox", "Days", "mon, wed")
	})
	u.check("an input that comes with a switch", func(u *user) {
		u.press("Tab", "Tab")
		u.isAt("switch", "Go live")
		u.misses("textarea", "Why")
		u.press("Space")
		u.wait("textarea", "Why", "there", func(thing) bool { return true })
		u.press("Tab")
		u.sees("textarea", "Why")
		u.isAt("textarea", "Why")
		u.types("so")
	})
	u.check("what the cluster has", func(u *user) {
		u.press("Tab")
		u.isAt("combobox", "Spaces")
		u.press("Enter")
		u.types("ns-001")
		u.press("Enter", "Escape")
		u.reads("combobox", "Spaces", "ns-001")
		u.press("Tab", "Tab")
		u.isAt("combobox", "Like")
		u.press("Enter")
		u.types(pod(3))
		u.wait("item", pod(3), "among the objects", func(h thing) bool { return h.Description == "ns-000" })
		u.press("Enter")
		u.reads("combobox", "Like", "ns-000/"+pod(3))
	})
	u.check("rows", func(u *user) {
		u.press("Tab", "Tab")
		u.isAt("button", "Add entry to Extra")
		u.press("Enter")
		u.isAt("textbox", "Key 1")
		u.types("a")
		u.press("Enter")
		u.isAt("textbox", "Value 1")
		u.types("1")
		u.press("Enter")
		u.isAt("textbox", "Key 2")
		u.types("a")
		u.press("Tab", "Tab")
		u.isAt("button", "Remove a")
		u.press("Tab")
		u.isAt("button", "Add entry to Extra")
		u.press("Tab")
		u.sees("text", "The key “a” is there twice.")
		u.press("Shift+Tab", "Shift+Tab", "Enter")
		u.misses("textbox", "Key 2")
		u.misses("text", "The key “a” is there twice.")
		u.isAt("textbox", "Key 1")
		u.press("Tab", "Tab", "Tab", "Tab")
		u.isAt("button", "Add item to Hosts")
		u.press("Enter")
		u.desk.clipboard = "x.example\n y.example\n"
		u.press("Ctrl+V")
		u.isAt("textbox", "Item 2")
	})
	u.check("an editor, which Escape and Tab leave", func(u *user) {
		u.press("Tab", "Tab", "Tab")
		u.isAt("textarea", "Spec")
		u.types("a: 1")
		u.press("Tab")
		u.isAt("textarea", "Spec")
		u.press("Escape", "Tab")
		u.isAt("button", "Choose a file…")
	})
	u.check("a file", func(u *user) {
		u.desk.openFrom = testFile(t, "a.txt", "no")
		u.press("Enter")
		u.sees("group", "a.txt is not a .pem file.")
		u.desk.openFrom = testFile(t, "a.pem", "yes")
		u.press("Enter")
		u.sees("text", "a.pem, 3 bytes")
		u.misses("group", "a.txt is not a .pem file.")
	})
	u.check("a secret is not on the screen, nor what a screen reader hears", func(u *user) {
		u.press("Tab", "Tab")
		u.isAt("textbox", "Token")
		u.types("wrong")
		u.press("Tab")
		u.sees("text", "This is no token")
		u.sees("text", "•••••")
		testza.AssertNotContains(t, u.outline(), "wrong")
		u.isAt("button", "Show Token")
		u.press("Shift+Tab", "Ctrl+A", "Ctrl+C")
		testza.AssertNotContains(t, u.desk.clipboard, "wrong")
		u.click("button", "Show Token")
		u.sees("text", "wrong")
		u.click("button", "Show Token")
		u.misses("text", "wrong")
	})
	u.check("klados refuses it, and the keyboard goes to what is wrong", func(u *user) {
		u.press("Tab")
		u.isAt("button", "Tag it")
		u.press("Enter")
		u.isAt("textbox", "Token")
		testza.AssertEqual(t, 0, patched(prod))
		u.press("Ctrl+A")
		u.types("right")
		u.press("Enter")
		u.sees("group", "Changed "+pod(0)+" (pods)")
		u.wait("text", "tag: blue", "there", func(thing) bool { return true })
	})
	u.wait("text", "all: 4 512Mi spot mon+wed ns-001 "+pod(3)+" 1 x.example+y.example so 48h 2027-01-01T00:00:00Z yes   a: 1", "", func(thing) bool { return true })
}

func testFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	testza.AssertNoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

const dialogTab = `schema: ui/1.0
slot: detailTab
id: mark
label: Mark
gvr: core.v1.pods
blocks:
  - text: "note: ${metadata.?annotations[?'note'].orValue('none')}"
  - actions:
      - {id: note, label: Annotate, dialog: note, params: {from: metadata.name}}
      - {id: about, label: About, dialog: about}
  - form:
      id: f
      inputs: [{id: x, label: Aside, type: text}]
      submit: {label: Go, patch: {body: "{'metadata': {'labels': {'x': input.x}}}"}}
dialogs:
  about:
    title: About ${metadata.name}
    blocks:
      - actions: [{id: again, label: Annotate it, dialog: note, params: {from: "'about'"}}, {id: where, label: Its events, navigate: {to: tab, tab: events}}]
  note:
    title: Annotate ${metadata.name}
    steps:
      - id: what
        title: What
        inputs:
          - {id: text, label: Text, type: text, required: true, placeholder: Say something}
          - {id: more, label: Say why, type: toggle}
        validate: [{rule: "input.text != 'no'", message: Say something else}]
      - id: why
        title: Why
        when: input.more
        inputs: [{id: why, label: Why, type: textarea}]
      - id: sum
        title: Summary
        inputs: []
        blocks: [{text: "Will say ${input.text} from ${params.from}"}]
    submit:
      id: save
      label: Save the note
      patch: {body: "{'metadata': {'annotations': {'note': input.text}}}", undo: {body: "{'metadata': {'annotations': {'note': null}}}"}}
      confirm: {title: "Really?", preview: true}
    submitLabel: Save
`

// A flow in a dialog, with the keyboard, from the click to the undo.
func TestAUserAtADialogOfATemplate(t *testing.T) {
	u, prod := templated(t, true, dialogTab)
	u.sees("text", "note: none")
	u.isAt("group", "Mark of Pod "+pod(0))
	u.press("Tab", "Enter")
	title := "Annotate " + pod(0)
	u.check("it opens over the window, at its first field", func(u *user) {
		u.sees("dialog", title)
		u.isAt("textbox", "Text")
		u.sees("group", "Step 1 of 2: What")
		u.sees("text", "Plugin marker")
		u.press("Ctrl+K", "Alt+C")
		u.misses("dialog", "Switch cluster")
	})
	u.check("next waits for klados, and what is wrong stops it", func(u *user) {
		u.press("Enter")
		u.sees("text", "This field is required.")
		u.isAt("textbox", "Text")
		u.types("no")
		u.press("Enter")
		u.sees("text", "Say something else")
		u.press("Ctrl+A")
		u.types("hello")
		u.press("Tab", "Space")
		u.sees("group", "Step 1 of 3: What")
	})
	u.check("steps keep what was typed", func(u *user) {
		u.press("Ctrl+Enter")
		u.sees("group", "Step 2 of 3: Why")
		u.isAt("textarea", "Why")
		u.types("because")
		u.press("Tab", "Tab")
		u.isAt("button", "Back")
		u.press("Enter")
		u.isAt("textbox", "Text")
		u.sees("text", "hello")
		u.press("Enter")
		u.isAt("textarea", "Why")
		u.sees("text", "because")
		u.press("Ctrl+Enter")
		u.sees("text", "Will say hello from "+pod(0))
		u.isAt("button", "Save")
	})
	u.check("closing asks, and a no leads back", func(u *user) {
		u.press("Escape")
		u.sees("group", "Discard what you entered?")
		u.isAt("button", "Keep editing")
		u.press("Escape")
		u.misses("group", "Discard what you entered?")
		u.sees("text", "Will say hello from "+pod(0))
	})
	u.check("the question of klados comes on top, and a no leads back", func(u *user) {
		u.press("Enter")
		u.sees("dialog", "Change Pod ns-000/"+pod(0)+"?")
		u.sees("group", "The cluster checked this. What changes:")
		u.press("Escape")
		u.sees("dialog", title)
		u.isAt("button", "Save")
	})
	u.check("a yes closes it, and the keyboard is where it was", func(u *user) {
		before := patched(prod)
		u.press("Enter")
		u.sees("group", "The cluster checked this. What changes:")
		u.hasRead("Change")
		u.press("Enter")
		u.misses("dialog", "…")
		u.isAt("button", "Annotate")
		u.sees("text", "note: hello")
		testza.AssertEqual(t, before+1, patched(prod))
		u.click("button", "Undo")
		u.sees("text", "note: none")
	})
	u.check("nothing typed, nothing asked", func(u *user) {
		u.click("button", "Annotate")
		u.isAt("textbox", "Text")
		u.press("Escape")
		u.misses("dialog", title)
		u.isAt("button", "Annotate")
	})
	u.check("a dialog that opens another one, or leads elsewhere, goes first", func(u *user) {
		u.click("button", "About")
		u.sees("dialog", "About "+pod(0))
		u.click("button", "Annotate it")
		u.sees("dialog", title)
		u.misses("dialog", "About "+pod(0))
		u.press("Escape")
		u.click("button", "About")
		u.click("button", "Its events")
		u.misses("dialog", "…")
		u.sees("group", "Events of Pod "+pod(0))
	})
}

// A dialog that opens before its template came has the title for its name once it is
// there, and the keyboard at its first field.
func TestADialogThatComesLate(t *testing.T) {
	u, _ := templated(t, true, dialogTab)
	h := u.point("button", "Annotate")
	u.w.EventFn(&gui.Event{Type: gui.EventMouseDown, MouseButton: gui.MouseLeft, MouseX: h.x, MouseY: h.y})
	u.w.EventFn(&gui.Event{Type: gui.EventMouseUp, MouseButton: gui.MouseLeft, MouseX: h.x, MouseY: h.y})
	d := u.client.dialog
	d.end() // nothing of what it asked for comes
	d.since = d.since.Add(-late)
	u.sees("dialog", "Annotate")
	u.sees("text", "Loading…")
	d.ctx, d.end = context.WithCancel(u.client.ctx)
	d.open()
	u.sees("dialog", "Annotate "+pod(0))
	u.isAt("textbox", "Text")
}

// The object goes while its dialog is open.
func TestADialogWhoseObjectIsGone(t *testing.T) {
	u, prod := templated(t, true, dialogTab)
	u.click("button", "Annotate")
	u.isAt("textbox", "Text")
	u.types("kept")
	testza.AssertNoError(t, prod.API.Delete(synthetic.GVRPods, 0))
	u.sees("text", "core.v1.pods ns-000/"+pod(0)+" does not exist")
	u.sees("text", "kept")
	u.press("Enter")
	u.sees("group", "Step 1 of 2: What")
}

// What was typed stays, whatever becomes of the plugin and the object.
func TestADialogKeepsWhatWasTyped(t *testing.T) {
	u, prod := templated(t, true, dialogTab)
	u.click("button", "Annotate")
	u.isAt("textbox", "Text")
	u.types("kept")
	d := u.client.dialog
	u.check("the plugin goes and comes back", func(u *user) {
		d.see(realtime.PanelState{Ended: errors.New("the plugin marker was disabled")})
		u.sees("text", "the plugin marker was disabled")
		u.sees("text", "kept")
		u.reads("button", "Next", "the plugin marker was disabled")
		u.click("button", "Try again")
		u.misses("text", "the plugin marker was disabled")
		u.sees("text", "kept")
		u.click("textbox", "Text")
		u.press("Enter")
		u.sees("text", "Will say kept from "+pod(0)) // klados has it again
	})
	u.check("another object gets the name", func(u *user) {
		st := d.state
		st.TargetUID = "another"
		d.see(st)
		u.sees("text", pod(0)+" was deleted, and another object has its name now. What you entered stays here, and is not sent to the new one.")
		u.sees("text", "Will say kept from "+pod(0))
		u.reads("button", "Save", "another object")
		u.press("Ctrl+Enter")
		testza.AssertEqual(t, 0, patched(prod))
	})
}

// Read-only, which this client is unless it was started otherwise: everything
// can be tried but the submit.
func TestAFormWhereNothingMayBeChanged(t *testing.T) {
	u, prod := templated(t, false, dialogTab)
	u.sees("text", "Read-only mode is on for prod")
	u.click("textbox", "Aside")
	u.types("abc")
	u.sees("text", "abc")
	u.reads("button", "Go", "Read-only mode is on for prod")
	u.press("Enter")
	u.click("button", "Annotate")
	u.isAt("textbox", "Text")
	u.types("hello")
	u.press("Enter")
	u.sees("text", "Will say hello from "+pod(0))
	u.reads("button", "Save", "Read-only mode is on for prod")
	u.press("Ctrl+Enter")
	u.isAt("button", "Save")
	u.press("Escape", "Tab", "Enter")
	u.misses("dialog", "…")
	testza.AssertLen(t, prod.Writes(), 0)
}

// What was typed into a form is not thrown away without a question.
func TestAFormThatWasNotSent(t *testing.T) {
	u, prod := templated(t, true, dialogTab)
	u.click("textbox", "Aside")
	u.press("Escape")
	u.misses("textbox", "Aside") // nothing was typed
	u.click("item", pod(0))
	u.click("textbox", "Aside")
	u.types("abc")
	u.press("Escape")
	u.sees("dialog", "Discard what you entered?")
	u.press("Enter")
	u.misses("dialog", "…")
	u.isAt("textbox", "Aside")
	u.press("Enter")
	u.sees("group", "Changed "+pod(0)+" (pods)")
	testza.AssertEqual(t, 1, patched(prod))
	u.press("Escape")
	u.misses("textbox", "Aside")
}

// A dialog that is closed while its submit runs asks nothing, and its end is
// told in a toast.
func TestADialogThatIsClosedWhileItRuns(t *testing.T) {
	u, prod := templated(t, true, strings.Replace(dialogTab, "      confirm: {title: \"Really?\", preview: true}\n", "", 1))
	held, release := prod.Hold(func(r *http.Request) bool { return r.Method == http.MethodPatch })
	u.click("button", "Annotate")
	u.isAt("textbox", "Text")
	u.types("hello")
	u.press("Enter")
	u.isAt("button", "Save")
	u.press("Enter")
	u.until("the request", func() bool { return len(held) > 0 })
	u.sees("button", "Working…")
	u.press("Escape")
	u.misses("dialog", "…")
	u.misses("group", "Discard what you entered?")
	release()
	u.sees("group", "Changed "+pod(0)+" (pods)")
	u.sees("text", "note: hello")
}

// What a dialog looks like (NATIVE_SCREENSHOTS), and that it is in the window.
func TestGalleryOfDialogs(t *testing.T) {
	for name, size := range map[string][2]int{"wide": {1280, 800}, "narrow": {500, 420}} {
		for _, theme := range []gui.Theme{look.ThemeDark, look.ThemeLight} {
			u, _ := templatedAt(t, true, dialogTab, size[0], size[1])
			u.w.SetTheme(theme)
			shoot := func(state string) {
				u.settle()
				page := u.w.TestRender(nil)
				s := page.Children[len(page.Children)-1].Shape
				testza.AssertTrue(t, s.X >= 0 && s.Y >= 0 && s.X+s.Width <= float32(size[0]) && s.Y+s.Height <= float32(size[1]), name, state)
				if dir := os.Getenv("NATIVE_SCREENSHOTS"); dir != "" {
					testza.AssertNoError(t, soft.RenderToPNG(u.w, 1, filepath.Join(dir, "dialog-"+state+"-"+name+"-"+theme.Name+".png")))
				}
			}
			if os.Getenv("NATIVE_SCREENSHOTS") != "" { // which gives the window real fonts
				_, err := soft.RenderToImage(u.w, 1)
				testza.AssertNoError(t, err)
			}
			u.isAt("group", "Mark of Pod "+pod(0))
			u.click("button", "Annotate")
			u.isAt("textbox", "Text")
			shoot("first")
			u.press("Tab", "Space")
			u.wait("group", "Step 1 of 3: What", "there", func(thing) bool { return true })
			u.press("Ctrl+Enter")
			u.sees("text", "This field is required.")
			shoot("missing")
			u.types("hello")
			u.press("Enter")
			u.isAt("textarea", "Why")
			u.press("Ctrl+Enter")
			u.isAt("button", "Save")
			shoot("last")
			u.press("Escape")
			shoot("leaving")
			u.press("Escape")
			u.isAt("button", "Save")
			u.press("Enter")
			u.sees("dialog", "Change Pod ns-000/"+pod(0)+"?")
			u.sees("group", "The cluster checked this. What changes:")
			shoot("asked")
		}
	}
}

// A dialog has the size and the colours of the window as it is now, not as it was when
// the dialog was opened.
func TestADialogFollowsTheWindow(t *testing.T) {
	u, _ := templated(t, true, dialogTab)
	r := u.client
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	u.click("button", "Annotate")
	u.isAt("textbox", "Text")
	var find func(l *gui.Layout) *gui.Shape
	find = func(l *gui.Layout) *gui.Shape {
		if l.Shape.ID == popupID {
			return l.Shape
		}
		for i := range l.Children {
			if s := find(&l.Children[i]); s != nil {
				return s
			}
		}
		return nil
	}
	frame := func() *gui.Shape { return find(r.w.TestRender(nil)) }
	wide := frame().Width
	testza.AssertEqual(t, look.Dark.Bg, frame().Color)
	r.shot("native-dialog-before", 1)
	r.resize(420, 700)
	testza.AssertTrue(t, frame().Width < wide && frame().X >= 0 && frame().X+frame().Width <= 420, "%v of 420, was %v", frame().Width, wide)
	r.w.SetTheme(look.ThemeLight)
	r.settle()
	testza.AssertEqual(t, look.Light.Bg, frame().Color)
	r.shot("native-dialog-after", 1)
	r.resize(1280, 900)
	testza.AssertEqual(t, wide, frame().Width)
	u.isAt("textbox", "Text")
}
