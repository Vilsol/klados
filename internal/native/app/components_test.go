package app

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/gallery"
	"github.com/Vilsol/klados/internal/ui/prefs"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// startSized is a user at a client, after which klados has its own sizes again.
func startSized(t *testing.T, m *uitest.Machine) *user {
	t.Cleanup(func() {
		look.SetSizes(nil)
		gui.SetTheme(look.ThemeDark)
	})
	return start(t, m)
}

// sizedAs waits for a size to be set.
func (u *user) sizedAs(l *look.Length, px float32) {
	u.Helper()
	u.until(l.ID+" of "+pixels(px), func() bool { return l.Set() == px })
}

func (u *user) wide(role, name string) float32 {
	u.Helper()
	return u.wait(role, name, "on screen", func(thing) bool { return true }).W
}

func TestComponents_AUserChangesSizes(t *testing.T) {
	m := uitest.New(t, two())
	settings(t, `{"theme":"dark"}`)
	u := startSized(t, m)
	u.check("find a component, and a size by its name", func(u *user) {
		u.press("Ctrl+K")
		u.types("change the sizes")
		u.press("Enter")
		u.sees("group", "Components")
		u.reads("button", "Reset all sizes", "All sizes are klados’ own")
		u.click("textbox", "Find a component or a size")
		u.types("shortest")
		u.press("Enter")
		u.sees("heading", "Scroll bar")
		u.isAt("slider", "Shortest thumb")
		u.click("textbox", "Find a component or a size")
		u.press("Ctrl+A")
		u.types("no such")
		u.sees("text", "No component and no size is called that.")
		u.press("Escape", "Down")
		u.isAt("list", "Components")
		u.press("Home", "Down", "Down", "Up", "Down")
		u.sees("heading", "Badge")
		u.press("End")
		var last string
		for _, c := range look.Components() {
			if c.Group == look.Window {
				last = c.Name
			}
		}
		u.sees("heading", last)
		u.sees("text", look.Window)
		u.client.toComponent(foundComponent{Component: look.ButtonText.Of})
		u.sees("heading", "Button")
		u.press("Enter")
		u.isAt("slider", "Text")
	})
	pad := look.ButtonPadX
	u.check("drag a slider: the demo and klados follow, the page stays", func(u *user) {
		demo, page := u.wide("button", "Refresh"), u.wide("button", "Reset all sizes")
		u.drag("slider", "Space left and right", spot{0.26, 0.5}, spot{0.5, 0.5})
		u.sizedAs(pad, 20)
		testza.AssertEqual(u, demo+20, u.wide("button", "Refresh"))
		testza.AssertEqual(u, page, u.wide("button", "Reset all sizes"))
		u.reads("slider", "Space left and right", "20 Default 10, from 0 to 40")
		u.sees("item", "Button, 1 changed")
	})
	u.check("by keys, and the wheel leaves it alone", func(u *user) {
		u.press("Right", "Shift+Right", "Left", "Shift+Left", "Shift+Left")
		u.sizedAs(pad, 10)
		u.press("End")
		u.sizedAs(pad, 40)
		u.wheel("slider", "Space left and right", -1)
		u.sizedAs(pad, 40)
	})
	u.check("Undo takes back what was done to it by keys at once, then the drag", func(u *user) {
		u.click("button", "Undo: Button: Space left and right")
		u.sizedAs(pad, 20)
		u.click("button", "Undo: Button: Space left and right")
		u.sizedAs(pad, 10)
		u.reads("button", "Undo", "Nothing was changed")
	})
	u.check("type a number, and a wrong one", func(u *user) {
		u.click("textbox", "Space above and below")
		u.press("Ctrl+A")
		u.types("9")
		u.sizedAs(look.ButtonPadY, 9)
		u.types("0")
		u.sees("group", "Space above and below is from 0 to 24")
		u.sees("text", "90")
		u.press("Ctrl+A")
		u.types("much")
		u.sees("group", "That is no number from 0 to 24")
		testza.AssertEqual(u, float32(9), look.ButtonPadY.Set())
		u.press("Ctrl+A")
		u.types("13")
		u.misses("group", "That is no number from 0 to 24")
		u.press("Up")
		u.sizedAs(look.ButtonPadY, 14)
		u.sees("text", "14")
	})
	u.check("take one back", func(u *user) {
		u.click("button", "Space above and below: back to 5")
		u.sizedAs(look.ButtonPadY, 5)
		u.isAt("slider", "Space above and below")
		u.misses("button", "Space above and below: back to 5")
		u.click("button", "Undo: Button: Space above and below")
		u.sizedAs(look.ButtonPadY, 14)
	})
	u.check("reset the component, and undo that", func(u *user) {
		u.w.SetFocus(setSize + pad.ID)
		u.press("Right")
		u.sees("item", "Button, 2 changed")
		u.click("button", "Reset this component: Button")
		u.sizedAs(pad, 10)
		u.sees("item", "Button")
		u.click("button", "Undo: Reset of Button")
		u.sizedAs(pad, 11)
	})
	u.check("copy, reset all, paste", func(u *user) {
		u.click("button", "Copy my values")
		testza.AssertEqual(u, "button.pad-x 11, was 10\nbutton.pad-y 14, was 5\n", u.desk.clipboard)
		u.click("button", "Reset all sizes")
		u.sees("dialog", "Reset all sizes?")
		u.press("Escape")
		testza.AssertEqual(u, float32(11), pad.Set())
		u.click("button", "Reset all sizes")
		u.click("button", "Reset all")
		u.sizedAs(pad, 10)
		u.desk.clipboard += "badge.radius 90, was 4\nbutton.colour 3\n  badge.pad-x 7\nand more"
		u.click("button", "Paste values")
		u.sees("group", "Button: Space left and right: 11, now 10\nButton: Space above and below: 14, now 5\nBadge: Space left and right: 7, now 6")
		u.sees("group", "3 lines left out:\nbadge.radius 90, was 4: Corners is from 0 to 24\nbutton.colour 3: there is no such size\nand more: not understood")
		testza.AssertEqual(u, float32(10), pad.Set(), "before it was agreed to")
		u.click("button", "Take 3 sizes")
		u.sizedAs(pad, 11)
		u.sizedAs(look.BadgePadX, 7)
		u.click("button", "Paste values")
		u.sees("text", "All sizes in the clipboard are as they are here.")
		u.press("Escape")
		u.desk.clipboard = "hello"
		u.click("button", "Paste values")
		u.sees("text", "There are no sizes in the clipboard…")
		u.click("button", "Close")
	})
	u.client.close()

	u = startSized(t, m)
	testza.AssertEqual(t, float32(11), pad.Set(), "after a restart")
	u.click("button", "Settings")
	u.click("textbox", "Search all settings")
	u.types("badge")
	u.click("button", "Change the sizes: Badge")
	u.sees("heading", "Badge")
	u.isAt("list", "Components")
	u.sees("item", "Badge, 1 changed")
	u.sees("item", "Button, 2 changed")
	u.reads("button", "Undo", "Nothing was changed")
}

// The demo in the other theme and with larger text; the window stays as it is.
func TestComponents_TheDemo(t *testing.T) {
	m := uitest.New(t, two())
	settings(t, `{"theme":"dark","fontSize":14}`)
	u := startSized(t, m)
	u.client.openSettings("", prefs.Components)
	u.client.toComponent(foundComponent{Component: look.ButtonText.Of})
	u.sees("heading", "Button")
	demo, page := u.wide("button", "Refresh"), u.wide("button", "Reset all sizes")
	u.wait("button", "Show it with text of 14 pixels", "on", func(h thing) bool { return h.State.Has(gui.AccessStateSelected) })
	u.click("button", "Show it with text of 24 pixels")
	testza.AssertTrue(t, u.wide("button", "Refresh") > demo*1.5)
	testza.AssertEqual(t, page, u.wide("button", "Reset all sizes"))
	u.click("button", "Show it in light colours")
	u.wait("button", "Show it in light colours", "on", func(h thing) bool { return h.State.Has(gui.AccessStateSelected) })
	testza.AssertTrue(t, look.Current().Dark)
	// It is alive, and does nothing.
	u.click("button", "Delete")
	u.isAt("button", "Delete")
	u.press("Enter", "Space")
	u.reads("button", "Save", "There is nothing to save")
	u.client.toComponent(foundComponent{Component: look.FieldText.Of})
	u.click("textbox", "Empty")
	u.types("abc")
	u.sees("text", "abc")
	u.client.toComponent(foundComponent{Component: look.MenuPad.Of})
	u.click("button", "More ▾")
	u.press("Down", "Enter")
	u.client.toComponent(foundComponent{Component: look.ListRow.Of})
	u.click("item", "search-5c9d")
	u.press("Up", "Enter", "Space")
	u.sees("item", "payment-7f4d")
	testza.AssertLen(t, u.client.ownSizes(), 0)
	u.client.sh.ClosePage()
	u.settle()
	testza.AssertEqual(t, gallery.Shelf{}, u.client.prefs.sizes.demos, "nothing is kept of the demos")
}

// Whatever is set, the sizes can be taken back: on the page with the mouse or with the
// keyboard, and by the palette.
func TestComponents_AnySizeCanBeTakenBack(t *testing.T) {
	m := uitest.New(t, two())
	settings(t, `{"theme":"dark"}`)
	u := startSized(t, m)
	all := func(px func(*look.Length) float32) func() {
		return func() {
			own := map[string]float64{}
			for _, c := range look.Components() {
				for _, l := range c.Sizes {
					own[l.ID] = float64(px(l))
				}
			}
			u.client.putSizes(u.w, own)
			u.settle()
		}
	}
	agree := func(u *user) {
		u.sees("dialog", "Reset all sizes?")
		u.isAt("button", "Reset all")
		u.press("Enter")
		u.until("klados' own sizes", func() bool { return len(u.client.ownSizes()) == 0 })
	}
	for _, c := range []struct {
		name string
		set  func()
	}{{"the least", all(func(l *look.Length) float32 { return l.Least })}, {"the most", all(func(l *look.Length) float32 { return l.Most })}} {
		for _, size := range [][2]int{{1280, 800}, {700, 600}, {480, 420}} {
			u.check(c.name+" at "+strconv.Itoa(size[0]), func(u *user) {
				u.client.resize(size[0], size[1])
				c.set()
				u.client.sh.ClosePage()
				u.settle()
				u.press("Ctrl+K")
				u.types("change the sizes")
				u.press("Enter")
				u.sees("group", "Components")
				for _, of := range look.Components() {
					u.client.toComponent(foundComponent{Component: of})
					u.sees("heading", of.Name)
					u.w.SetFocus(setSize + of.Sizes[len(of.Sizes)-1].ID)
					u.sees("slider", of.Sizes[len(of.Sizes)-1].Name)
				}
				u.click("button", "Reset all sizes")
				u.click("button", "Reset all")
				u.until("klados' own sizes", func() bool { return len(u.client.ownSizes()) == 0 })

				c.set()
				u.w.SetFocus(setSearch)
				for range 40 {
					if u.press("Tab"); u.w.FocusID() == setID+"sizes-reset-all" {
						break
					}
				}
				u.isAt("button", "Reset all sizes")
				u.press("Enter")
				agree(u)

				c.set()
				u.client.sh.ClosePage()
				u.settle()
				u.press("Ctrl+K")
				u.types("reset all sizes")
				u.press("Enter")
				agree(u)
			})
		}
	}
}

func TestSizesFromText(t *testing.T) {
	sizes, wrong := sizesFromText("\n button.pad-x 14, was 10\r\nbadge.text 12.5\nbutton.pad-x\nbutton.pad-x -3\nbutton.pad-x 1.2.3\n" + strings.Repeat("x", 100))
	testza.AssertEqual(t, map[*look.Length]float64{look.ButtonPadX: 14, look.BadgeText: 12.5}, sizes)
	testza.AssertEqual(t, []string{"button.pad-x: not understood", "button.pad-x -3: not understood", "button.pad-x 1.2.3: not understood", strings.Repeat("x", 60) + "…: not understood"}, wrong)
}

func TestScreenshots_Components(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS says where to")
	}
	m := uitest.New(t, two())
	settings(t, `{"theme":"dark"}`)
	u := startSized(t, m)
	most := map[string]float64{}
	for _, l := range look.ButtonText.Of.Sizes {
		most[l.ID] = float64(l.Most)
	}
	for _, theme := range []string{"dark", "light"} {
		u.client.setTheme(u.w, theme)
		for _, c := range look.Components() {
			for _, size := range []struct {
				name          string
				width, height int
				scale         float32
			}{{"1280", 1280, 800, 1}, {"700", 700, 800, 1}, {"4k", 2560, 1440, 1.5}} {
				if size.name != "1280" && c.ID != "button" && c.ID != "list" {
					continue
				}
				u.client.resize(size.width, size.height)
				u.client.openSettings("", prefs.Components)
				u.client.toComponent(foundComponent{Component: c})
				u.client.shot("components-"+theme+"-"+size.name+"-"+c.ID, size.scale)
				if c.ID == "button" {
					u.client.putSizes(u.w, most)
					u.client.shot("components-"+theme+"-"+size.name+"-button-most", size.scale)
					u.client.putSizes(u.w, nil)
				}
			}
		}
		u.client.setTextSize(u.w, maxText)
		for name, width := range map[string]int{"1280": 1280, "700": 700} {
			u.client.resize(width, 800)
			u.client.toComponent(foundComponent{Component: look.ButtonText.Of})
			u.client.shot("components-"+theme+"-"+name+"-largest-text", 1)
		}
		u.client.setTextSize(u.w, 0)
	}
}
