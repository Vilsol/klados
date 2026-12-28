package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/look/looktest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// atTheFrame is a user on the pods, with something to see on each screen without an
// object: these plugins, a filter, a favourite and a kubeconfig that is none.
func atTheFrame(t *testing.T, theme string, plugins map[string]pluginFiles) *user {
	t.Cleanup(func() {
		look.SetSizes(nil)
		gui.SetTheme(look.ThemeDark)
	})
	m := installed(t, uitest.New(t, two()), plugins)
	broken := filepath.Join(filepath.Dir(m.Kubeconfig), "broken.yaml")
	must(t, os.WriteFile(broken, []byte("this: [is no kubeconfig"), 0o600))
	t.Setenv("KUBECONFIG", m.Kubeconfig+string(os.PathListSeparator)+broken)
	settings(t, `{"schemaVersion":1,"theme":"`+theme+`","keybindings":{"theme-dark":"Alt+k"}}`)
	u := start(t, m)
	u.client.b.SaveFilters("", synthetic.GVRPods, []config.SavedFilter{{Name: "First namespace", Search: "ns:ns-000"}, {Name: "Broken", Search: "status:Error"}})
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.client.sh.Sidebar.ToggleFavorite(synthetic.GVRPods)
	return u
}

// screens goes to each screen of the frame, from the pods and back to them.
func (u *user) screens(at func(name string)) {
	u.Helper()
	show := func(name string) {
		u.settle()
		at(name)
	}
	r := u.client
	u.w.SetFocus(sideID)
	u.press("Home", "Down")
	show("sidebar")
	r.openNamespaces(u.w)
	show("namespaces")
	u.press("Escape")
	for _, o := range []struct {
		name string
		open func(*gui.Window)
	}{{"palette", r.togglePalette}, {"switcher", r.openSwitcher}, {"connection", r.openConnection}, {"columns", r.openColumns}, {"filters", r.openFilters}, {"help", r.openHelp}} {
		o.open(u.w)
		show(o.name)
		if o.name == "palette" {
			u.types("pod")
			show("palette-query")
		}
		u.press("Escape")
	}
	r.openSettings("", "")
	u.settle()
	for _, page := range r.settingPages() {
		if r.toSettings(page); page == ofPlugin+"tuned" {
			u.sees("textbox", "Every")
		}
		show("settings-" + page)
	}
	r.openSettings(r.id("prod"), "")
	show("settings-cluster")
	r.openSettings("", "")
	u.settle()
	r.prefs.Query = "colour"
	show("settings-search")
	r.sh.OpenPlugin(shell.ManagePlugins)
	r.manages.open["kit"] = true
	show("plugins")
	r.sh.Go(shell.Place{})
	r.clusters.problems, r.clusters.said = true, true
	show("clusters")
	r.sh.OpenCluster(r.id("prod"))
	u.reads("grid", "Pods", "Live")
	u.settle()
}

// cutOff says which of what can be pressed or read is not whole: something around it that
// does not scroll ends before it, or it sticks out of what it is in.
func cutOff(l *gui.Layout) (wrong []string) {
	var walk func(l *gui.Layout, view area, in *gui.Shape)
	walk = func(l *gui.Layout, view area, in *gui.Shape) {
		s := l.Shape
		if s == nil {
			return
		}
		name := s.ID
		if s.TC != nil && s.TC.Text != "" {
			name = fmt.Sprintf("%.40q", s.TC.Text)
			if in != nil && in.Width > 0 && s.X+s.Width > in.X+in.Width+1.5 {
				wrong = append(wrong, fmt.Sprintf("%s is %.0f wider than %s", name, s.X+s.Width-in.X-in.Width, in.ID))
			}
		}
		if s.Float {
			view = area{0, 0, 1e6, 1e6}
		}
		role := s.A11YRole
		if (role == gui.AccessRoleButton || role == gui.AccessRoleLink || role == gui.AccessRoleTextField || role == gui.AccessRoleCombobox || s.TC != nil && s.TC.Text != "") &&
			s.Width > 1 && (s.X < view.x-1 || s.X+s.Width > view.right+1 || s.Y < view.y-1 || s.Y+s.Height > view.bottom+1) {
			wrong = append(wrong, fmt.Sprintf("%s is cut off: %.0f, %.0f, %.0fx%.0f in %.0f", name, s.X, s.Y, s.Width, s.Height, view))
		}
		if s.Scrollable {
			view = area{-1e6, -1e6, 1e6, 1e6}
		} else if s.Clip {
			view = view.and(areaOf(s))
		}
		for i := range l.Children {
			walk(&l.Children[i], view, s)
		}
	}
	walk(l, area{0, 0, 1e6, 1e6}, nil)
	return wrong
}

// Whatever the size of the text, all of a screen can be read and pressed, and nothing
// touches a line or an edge.
func TestFrame_NothingIsCutOffOrCramped(t *testing.T) {
	t.Setenv("NATIVE_SCREENSHOTS", t.TempDir()) // texts are measured with the font
	u := atTheFrame(t, "dark", map[string]pluginFiles{"kit": kit, "tuned": tuned})
	for _, in := range []struct{ size, width, height int }{{12, 1280, 800}, {16, 1280, 800}, {24, 1280, 800}, {16, 700, 800}} {
		u.client.resize(in.width, in.height)
		u.client.setTextSize(u.w, in.size)
		k := float32(in.size) / look.UsualSize
		seen := map[string]bool{}
		u.screens(func(name string) {
			drawn := u.w.TestRender(nil)
			for _, w := range slices.Concat(cutOff(drawn), looktest.Cramped(looktest.Take(drawn), 1.5*k)) {
				if !seen[w] {
					seen[w] = true
					t.Errorf("text of %d at %d, %s: %s", in.size, in.width, name, w)
				}
			}
		})
	}
}

// In a window that is as much larger as the text, every screen looks as before: no size
// stays as it was.
func TestFrame_GrowsWithTheText(t *testing.T) {
	t.Setenv("NATIVE_SCREENSHOTS", t.TempDir())
	u := atTheFrame(t, "dark", map[string]pluginFiles{"tuned": tuned})
	sized := func(size int) { // without the message in the status bar
		testza.AssertNoError(t, u.client.b.SaveSetting("", "fontSize", size))
		u.client.dress(u.w)
	}
	sized(look.UsualSize)
	u.screens(func(string) {}) // after which it can go back, in the header and in the palette
	usual := map[string]looktest.Drawn{}
	u.screens(func(name string) { usual[name] = looktest.Take(u.w.TestRender(nil)) })
	for _, size := range []int{12, 24} {
		u.client.resize(1280*size/look.UsualSize, 800*size/look.UsualSize)
		sized(size)
		seen := map[string]bool{}
		u.screens(func(name string) {
			wrong, flips := looktest.Grown(usual[name], looktest.Take(u.w.TestRender(nil)), float32(size)/look.UsualSize)
			if size < look.UsualSize {
				flips = nil // whole pixels are more of a small window
			}
			for _, w := range slices.Concat(flips, wrong) {
				if strings.HasPrefix(w, setComponents+"/") {
					continue // the thumb of its scroll bar
				}
				if !seen[w] {
					seen[w] = true
					t.Errorf("text of %d, %s: %s", size, name, w)
				}
			}
		})
	}
}

// How each screen looks (NATIVE_SCREENSHOTS).
func TestScreensOfTheFrameBySize(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for _, in := range []struct {
		theme       string
		size, width int
	}{{"dark", 16, 1280}, {"dark", 24, 1280}, {"light", 16, 1280}, {"dark", 16, 700}} {
		t.Run(in.theme+strconv.Itoa(in.size)+"-"+strconv.Itoa(in.width), func(t *testing.T) {
			u := atTheFrame(t, in.theme, map[string]pluginFiles{"kit": kit, "tuned": tuned})
			u.sees("group", "Kit notice")
			u.client.resize(in.width, 800)
			u.client.setTextSize(u.w, in.size)
			n := 0
			u.screens(func(name string) {
				n++
				u.client.shot(fmt.Sprintf("%s-%d-%s-%d", name, in.width, in.theme, in.size), 1)
			})
			testza.AssertGreater(t, n, 15)
		})
	}
}
