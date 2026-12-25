package app

import (
	"fmt"
	"os"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// Going back to a cluster, and to an object in it, connects it; the user can leave
// it at that, and then it stays so.
func TestVisit(t *testing.T) {
	m := uitest.New(t, two())
	u := start(t, m)
	a := u.client
	prod := a.id("prod")
	m.Clusters["prod"].Net.Silence()
	a.sh.Go(shell.Place{Context: prod, GVR: podsGVR, Object: shell.ObjectID{GVR: podsGVR, Namespace: "ns-002", Name: "pod-0000029"}, Full: true})
	u.sees("text", "Connecting to prod…")
	u.sees("text", "You will see pod-0000029 as soon as the cluster answers.")
	u.click("button", "Cancel")
	u.sees("text", "prod is not connected")
	u.sees("text", "You disconnected it. It stays so until you connect it, or klados ends.")
	m.Clusters["prod"].Net.Restore()

	u.press("Alt+Home")
	u.sees("item", "prod")
	u.press("Alt+Left")
	u.sees("text", "prod is not connected")
	u.press("Alt+Right", "Alt+Left")
	u.sees("text", "prod is not connected")

	a.sh.OpenPage(shell.Forwards)
	u.sees("group", "prod is not connected. You disconnected it. It stays so until you connect it, or klados ends.")
	a.sh.Back()
	u.sees("text", "prod is not connected")
	u.press("Enter")
	u.sees("group", "Overview of Pod pod-0000029")
	testza.AssertTrue(t, a.sh.Place().Full)
}

// Escape goes from an object to its list also while the cluster of both is not there.
func TestVisit_EscapeLeavesTheObject(t *testing.T) {
	m := uitest.New(t, two())
	u := start(t, m)
	a := u.client
	list := shell.Place{Context: a.id("prod"), GVR: podsGVR}
	object := list
	object.Object = shell.ObjectID{GVR: podsGVR, Namespace: "ns-002", Name: "pod-0000029"}
	m.Clusters["prod"].Net.Silence()
	a.sh.Go(object)
	u.sees("text", "You will see pod-0000029 as soon as the cluster answers.")
	u.press("Escape")
	u.sees("text", "You will see Pods as soon as the cluster answers.")
	testza.AssertEqual(t, list, a.sh.Place())
	u.press("Escape")
	testza.AssertEqual(t, list, a.sh.Place(), "there is nothing on top")

	u.click("button", "Cancel")
	object.Full = true
	a.sh.Go(object)
	u.isAt("button", "Connect")
	u.press("Escape")
	testza.AssertEqual(t, list, a.sh.Place())
	u.isAt("button", "Connect")
	u.sees("text", "prod is not connected")
}

// TestScreensOfConnecting keeps pictures of a place whose cluster is not there.
func TestScreensOfConnecting(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for theme, th := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
		for _, width := range []int{1280, 700} {
			m := uitest.New(t, two())
			r := open(t, m, width, 800)
			r.w.SetTheme(th)
			_, err := soft.NewRenderer(r.w, 1)
			testza.AssertNoError(t, err)
			shot := func(name string, is func(shell.Page) bool) {
				r.until(name, func() bool { p, ok := r.sh.Page(); return ok && is(p) })
				r.shot(fmt.Sprintf("native-%s-%s-%d", name, theme, width), 1)
			}
			m.Clusters["prod"].Net.Silence()
			r.sh.Go(shell.Place{Context: r.id("prod"), GVR: podsGVR})
			shot("connecting", func(p shell.Page) bool { return p.Cancel })
			r.sh.Cancel()
			shot("by-hand", func(p shell.Page) bool { return p.Connect == "Connect" })
			m.Clusters["staging"].Net.Refuse()
			r.sh.Go(shell.Place{Context: r.id("staging"), GVR: podsGVR})
			shot("failed", func(p shell.Page) bool { return p.Connect == "Retry now" })
			r.close()
		}
	}
}
