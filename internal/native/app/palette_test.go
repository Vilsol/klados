package app

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const paletteSays = "Find a kind, an object, a cluster or a command"

// The palette is open before all is known of the object that was just opened.
func TestPalette_OfAnObjectThatIsOpening(t *testing.T) {
	u := start(t, uitest.New(t, two()))
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")
	pod := u.client.nth(synthetic.GVRPods, 3)
	u.client.sh.OpenObject(pod)
	u.client.togglePalette(u.w)
	u.types("yaml of the object in the bottom")
	u.sees("item", "Show the YAML of the object in the bottom panel, too…")
	u.press("Enter")
	u.isAt("textarea", "YAML of Pod "+pod.Name)
}

// The palette finds all there is to go to and to do.
func TestPalette_FindsEverything(t *testing.T) {
	m := uitest.New(t, two())
	m.Clusters["prod"].Wrap(func(api http.Handler) http.Handler { return uitest.CustomKinds(30, api) })
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")
	find := func(u *user, text string) {
		u.press("Ctrl+K")
		u.isAt("textbox", paletteSays)
		u.types(text)
	}

	u.check("nothing typed: the groups of the web app", func(u *user) {
		u.press("Ctrl+K")
		u.sees("heading", "Navigate")
		u.sees("item", "Pods, Kind ")
		u.press("Up")
		u.sees("item", "staging, Cluster not connected")
		u.sees("heading", "Clusters")
		u.press("Escape")
		u.isAt("grid", "Pods")
	})
	u.check("a custom kind", func(u *user) {
		find(u, "kind0012")
		u.sees("heading", "Custom Resources")
		u.press("Enter")
		u.sees("text", "Kind0012")
	})
	u.check("a place, and an object of the list", func(u *user) {
		find(u, "pods")
		u.sees("heading", "Navigate")
		u.sees("heading", "Places")
		u.sees("item", "Pods, Place prod")
		u.press("Escape")
		u.press("Alt+Left")
		u.reads("grid", "Pods", "30 items, Live")
		find(u, "0000007")
		u.sees("heading", "Objects")
		u.press("Enter")
		u.sees("group", "Overview of Pod pod-0000007")
	})
	u.check("a command, with its keys", func(u *user) {
		find(u, "apply")
		u.sees("heading", "Actions")
		u.sees("text", "Ctrl+O or Ctrl+Shift+A")
		u.press("Escape")
	})
	u.check("a cluster by its display name", func(u *user) {
		find(u, "stag")
		u.press("Enter")
		u.reads("grid", "Pods", "7 items, Live")
	})
}

// With many of them the keys reach the last one, in view.
func TestPalette_WithManyContexts(t *testing.T) {
	m := uitest.New(t, two())
	names := make([]string, 1000)
	for i := range names {
		names[i] = fmt.Sprintf("team-%03d", i)
		m.Clusters[names[i]] = m.Clusters["staging"]
	}
	m.WriteKubeconfig(t, append(names, "prod")...)
	u := start(t, m)
	u.press("Alt+C", "Up")
	u.sees("item", "team-999, Cluster not connected")
	u.press("Escape", "Ctrl+K")
	u.types("team-512")
	u.sees("item", "team-512, Cluster not connected")
	u.press("Enter")
	u.sees("text", "team-512")
}
