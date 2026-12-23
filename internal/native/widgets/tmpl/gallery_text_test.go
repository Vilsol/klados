package tmpl

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
)

// The states of long texts and of lists with more, which the models of the suite
// have none of.
func TestGalleryOfMore(t *testing.T) {
	defer gui.SetTheme(gui.CurrentTheme())
	all := "apiVersion: v1 # of it\nkind: ConfigMap\ndata:\n" + strings.Repeat("  key: \"value\" # note\n  long: "+strings.Repeat("0123456789 ", 20)+"\n", 9000)
	text := func(k, title, more string) string {
		return fmt.Sprintf(`{"t":"code","k":%q,"title":%q,"language":"yaml","maxLines":3,"truncated":true,"size":2283000,"lines":18003,"sum":"1"%s}`, k, title, more)
	}
	head := `,"text":"apiVersion: v1 # of it\nkind: ConfigMap\ndata:\n"`
	model := page(strings.Join([]string{
		text("b", "a-name-that-is-much-longer-than-what-a-narrow-pane-has-room-for.yaml", head), text("c", "late.yaml", head), text("d", "loading.yaml", ""),
		`{"t":"code","k":"e","language":"yaml","truncated":true,"size":2283000,"lines":18003,"sum":"1"` + head + `}`,
		`{"t":"list","k":"f","total":500,"more":498,"next":200,"items":[{"k":"0","title":"entry 0","subtitle":"below it"},{"k":"1","title":"entry 1"}]}`,
		`{"t":"list","k":"g","total":3,"items":[{"k":"0","title":"entry 0"},{"k":"1","title":"entry 1"},{"k":"2","title":"entry 2"}]}`,
		fieldsOf("h", "Chips", `{"t":"chips","k":"h.0","items":[{"text":"one"},{"text":"two","tone":"ok"}],"more":40,"next":42}`),
		`{"t":"conditions","k":"i","rows":[{"type":"MemoryPressure","status":"False","reason":"KubeletHasSufficientMemory","message":"kubelet has sufficient memory available, and says so in a sentence that is long","lastTransitionTime":"2026-12-18T12:00:00Z","tone":"ok"},{"type":"Ready","status":"True","reason":"KubeletReady","message":"kubelet is posting ready status","lastTransitionTime":"2026-12-18T12:00:00Z","tone":"ok"}]}`,
		text("a", "app.yaml", head),
	}, ","))
	for _, width := range []int{280, 640, 1280} {
		for _, theme := range []gui.Theme{look.ThemeDark, look.ThemeLight} {
			gui.SetTheme(theme)
			r := newRig(t, width, 1500, model)
			r.texts = nil
			r.click("panel:a:all")
			r.text(all, nil)
			r.click("panel:b:all")
			r.text("", errors.New("the cluster cannot be reached"))
			r.click("panel:c:all")
			r.text("", outOfDate)
			r.p.wishes["g"] = &wish{from: 1, next: 3}
			r.w.SetFocus("panel:g:seam")
			r.w.ScrollVerticalTo("page", 0)
			r.now = r.now.Add(flash)
			r.w.InvalidateLayout()
			r.frames(2)
			inside(t, r, fmt.Sprintf("more at %d", width))
			r.shoot(fmt.Sprintf("more-%d-%s", width, strings.TrimPrefix(theme.Name, "klados-")))
		}
	}
}
