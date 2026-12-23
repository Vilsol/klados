package tmpl

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// walk visits the shapes of a layout, with whether something around them hides
// what leaves it.
func walk(l *gui.Layout, clipped bool, visit func(s *gui.Shape, clipped bool)) {
	if l.Shape == nil {
		return
	}
	visit(l.Shape, clipped)
	for i := range l.Children {
		walk(&l.Children[i], clipped || l.Shape.Clip, visit)
	}
}

// Nothing leaves the panel, whatever its width. The pictures of this test are
// the native half of the gallery (mise run ui:gallery has the web's): with
// NATIVE_SCREENSHOTS=<dir>, and fonts (nix develop "path:$PWD/spikes/nativeui#gogui").
func TestGallery(t *testing.T) {
	pictures := os.Getenv("NATIVE_SCREENSHOTS") != ""
	defer gui.SetTheme(gui.CurrentTheme())
	cases(t, func(name, dir string, data []byte) {
		t.Run(name, func(t *testing.T) { gallery(t, name, dir, data, pictures) })
	})
}

func gallery(t *testing.T, name, dir string, data []byte, pictures bool) {
	t.Helper()
	name = strings.ReplaceAll(strings.TrimPrefix(name, "render/"), "/", "_")
	for _, width := range []int{280, 1280, 3840} {
		for _, theme := range []gui.Theme{look.ThemeDark, look.ThemeLight} {
			if width == 3840 && theme.Name == look.ThemeLight.Name {
				continue
			}
			gui.SetTheme(theme)
			r := newRigIn(t, width, 800, string(data), dir)
			page := r.w.TestRender(nil)
			bottom := float32(0)
			walk(page, true, func(s *gui.Shape, _ bool) {
				if s.ID == "page" {
					bottom = 0
					return
				}
				bottom = max(bottom, s.Y+s.Height)
			})
			panel := &page.Children[0]
			if panel.Shape.ID == "page" {
				panel = &panel.Children[0]
			}
			walk(panel, false, func(s *gui.Shape, clipped bool) {
				if right := s.X + s.Width; !clipped && right > panel.Shape.X+r.p.Width+0.5 {
					text := ""
					if s.TC != nil {
						text = s.TC.Text
					}
					t.Errorf("%s at %d: %s %q ends %.0f px outside", name, width, s.ID, text, right-panel.Shape.X-r.p.Width)
				}
			})
			if pictures {
				r = newRigIn(t, width, int(min(max(bottom+16, 60), 4000)), string(data), dir)
				r.now = noon.Add(flash) // what loads shows its bars
				r.w.InvalidateLayout()
				r.frames(2)
				r.shoot(fmt.Sprintf("%s-%d-%s", name, width, strings.TrimPrefix(theme.Name, "klados-")))
			}
		}
	}
}

// What an action brings up, in the states that the model has none of: running,
// off, an open menu, a question with its preview, and the toasts.
func TestGalleryOfActions(t *testing.T) {
	defer gui.SetTheme(gui.CurrentTheme())
	data, err := os.ReadFile(suite + "/render/actions/model.json")
	testza.AssertNoError(t, err)
	table, err := os.ReadFile(suite + "/render/table/model.json")
	testza.AssertNoError(t, err)
	for _, width := range []int{280, 1280, 3840} {
		for _, theme := range []gui.Theme{look.ThemeDark, look.ThemeLight} {
			gui.SetTheme(theme)
			shoot := func(r *rig, name string) {
				inside(t, r, fmt.Sprintf("%s at %d", name, width))
				r.shoot(fmt.Sprintf("%s-%d-%s", name, width, strings.TrimPrefix(theme.Name, "klados-")))
			}
			r := newRig(t, width, 700, string(data))
			r.click("panel:0:0.delete")
			r.click("panel:0:more")
			shoot(r, "menu")
			r.key("panel:0:more:item-0.open", gui.KeyEscape)
			r.answer(question(true))
			r.click("panel:question:preview")
			r.klados.shows[0](services.ActionResult{Status: services.ActionDone, Preview: &services.ActionPreview{Outcome: services.PreviewChecked, More: 3, Changes: []services.PreviewChange{
				{Path: "metadata.labels.mark", Op: "add", After: `"yes"`}, {Path: "spec.suspend", Op: "change", Before: "false", After: "true"}, {Path: "data.password", Op: "change", Hidden: true},
			}}}, nil)
			r.frames(3)
			shoot(r, "question")
			r.key("panel:question:typed", gui.KeyEscape)
			for _, toast := range []panelview.Toast{
				{Tone: "ok", Text: "Changed apps (kustomizations). The plugin says: Suspended", Button: "Undo", Do: func() {}},
				{Tone: "warn", Text: "Delete release: Read-only mode is on for prod-eu"},
				{Tone: "error", Text: "Sync: the cluster refused it: spec.interval: Invalid value: must be more than 0"},
				{Tone: "warn", Text: "Sync may have taken effect", Details: "The connection to prod-eu broke while it ran.", Button: "Ask again", Do: func() {}},
			} {
				toast.For = time.Hour
				r.toasts.Tell(r.w, toast)
			}
			r.frames(3)
			shoot(r, "toasts")
			r = newRig(t, width, 700, string(table))
			r.click("panel:0:r:u1:select:box")
			r.w.ScrollVerticalTo("page", 0)
			r.w.InvalidateLayout()
			r.frames(2)
			r.click("panel:0:columns")
			shoot(r, "table-menu")
		}
	}
}

// inside fails for a dialog, menu or toast that leaves the window.
func inside(t *testing.T, r *rig, name string) {
	t.Helper()
	width, height := r.w.WindowSize()
	page := r.w.TestRender(nil)
	for i := range page.Children[1:] {
		if s := page.Children[i+1].Shape; s.X < -0.5 || s.Y < -0.5 || s.X+s.Width > float32(width)+0.5 || s.Y+s.Height > float32(height)+0.5 {
			t.Errorf("%s: %q is at %.0f, %.0f, %.0f x %.0f", name, s.ID, s.X, s.Y, s.Width, s.Height)
		}
	}
}
