package tmpl

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/svg"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// pictureOf is a drawing of 200 by 100 pixels, with a region of 50 by 25 for each
// of kinds, side by side.
func pictureOf(svg, size string, kinds ...string) string {
	regions := []map[string]any{}
	for i, kind := range kinds {
		name := string(rune('a' + i))
		action := map[string]any{"t": "action", "k": "0[" + name + "]:do", "id": "do", "label": "Do " + name, "kind": "copy", "text": name}
		switch kind {
		case "open":
			action["kind"], action["ref"] = kind, map[string]any{"gvr": "core.v1.pods", "namespace": "shop", "name": name}
		case "off":
			action["disabled"], action["disabledReason"] = true, "Not now"
		}
		regions = append(regions, map[string]any{"k": name, "label": "Region " + name, "x": i * 50, "y": 25, "w": 50, "h": 25, "action": action})
	}
	b, _ := json.Marshal(map[string]any{"t": "picture", "k": "0", "picture": map[string]any{
		"svg": `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100" viewBox="0 0 200 100">` + svg + `</svg>`, "width": 200, "height": 100, "alt": "Two nodes", "size": size, "regions": regions}})
	return page(string(b))
}

func TestPicture_Regions(t *testing.T) {
	r := newRig(t, 600, 400, pictureOf("", "l", "open", "off", "copy"))
	testza.AssertNotNil(t, r.hears(gui.AccessRoleImage, "Two nodes"))
	a := r.hears(gui.AccessRoleLink, "Region a")
	testza.AssertNotNil(t, a)
	testza.AssertNotNil(t, r.hears(gui.AccessRoleButton, "Region b"))
	at := func(k gui.KeyCode, id string) {
		t.Helper()
		r.key(r.w.FocusID(), k)
		testza.AssertEqual(t, "panel:0:r:"+id, r.w.FocusID())
	}
	r.w.SetFocus("panel:0:r:a")
	r.frames(1)
	at(gui.KeyEnter, "a")
	testza.AssertEqual(t, []string{"open Do a"}, r.done)
	at(gui.KeyRight, "b")
	at(gui.KeyEnter, "b")
	testza.AssertLen(t, r.done, 1)
	at(gui.KeyEnd, "c")
	at(gui.KeyDown, "c")
	r.set(pictureOf("", "l", "open", "off"))
	r.frames(3)
	testza.AssertEqual(t, "panel:0:r:b", r.w.FocusID())
	at(gui.KeyHome, "a")
	at(gui.KeyUp, "a")
}

func TestPicture_ScrollsWhereItWouldBeTooSmall(t *testing.T) {
	r := newRig(t, 120, 400, pictureOf("", "l", "open", "copy", "copy", "copy"))
	r.w.SetFocus("panel:0:r:a")
	r.frames(1)
	r.key(r.w.FocusID(), gui.KeyEnd)
	r.frames(3)
	x, _ := r.w.ScrollX().Get("panel:0:scroll")
	testza.AssertTrue(t, x < 0, x)
}

// What the sanitiser lets through is drawn, in the colour of the theme, and words
// are the words of the source.
func TestPicture_DrawsWhatIsLeft(t *testing.T) {
	defer gui.SetTheme(gui.CurrentTheme())
	gui.SetTheme(look.ThemeDark)
	r := newRig(t, 600, 400, pictureOf(`<path d="M0 0L200 0L200 50L0 50Z" fill="currentColor"/><path d="M0 60L200 60" fill="none" stroke="#ff0000" stroke-width="4" stroke-dasharray="8 4"/><text x="5" y="90" font-size="16" fill="currentColor">a &amp;lt;b&amp;gt; &lt;c&gt; &amp;copy;</text>`, "l"))
	fg := look.Current().Fg
	area, red, words := 0, 0, ""
	for _, c := range r.w.Renderers() {
		switch {
		case c.Kind == gui.RenderText && strings.Contains(c.Text, "&copy;"):
			words = c.Text
		case len(c.Triangles) > 0 && c.Color == fg:
			area += len(c.Triangles)
		case len(c.Triangles) > 0 && c.Color == gui.RGB(255, 0, 0):
			red += len(c.Triangles)
		}
	}
	testza.AssertEqual(t, "a &lt;b&gt; <c> &copy;", words)
	testza.AssertTrue(t, area > 0 && red > 17*6, fmt.Sprint(area, red))
}

// written is what klados makes of an SVG of a plugin.
func written(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	testza.AssertNoError(t, os.Mkdir(dir+"/ui", 0o755))
	testza.AssertNoError(t, os.WriteFile(dir+"/ui/t.yaml", []byte("schema: ui/1.1\nslot: detailTab\nid: t\ngvr: core.v1.pods\nblocks:\n  - picture: \"{'svg': spec.svg, 'alt': 'x'}\"\n"), 0o644))
	var m types.ManifestV1Json
	testza.AssertNoError(t, json.Unmarshal([]byte(`{"schemaVersion": 1, "name": "a-plugin", "version": "1.0.0", "displayName": "A plugin", "minHostVersion": "0.1.0", "extensions": {"ui": ["ui/"]}}`), &m))
	set := ui.Load(ui.Input{Dir: dir, Manifest: &m, OwnKey: "aPlugin"})
	testza.AssertLen(t, set.Templates, 1)
	b := ui.Evaluate(t.Context(), set.Templates[0], &ui.Bindings{Object: map[string]any{"spec": map[string]any{"svg": src}}}).Model.Blocks[0]
	if b.Picture == nil {
		return b.Error
	}
	return b.Picture.SVG
}

// filled tells whether triangles of go-gui cover a point.
func filled(paths []gui.TessellatedPath, x, y float32) bool {
	for _, p := range paths {
		for t := p.Triangles; len(t) >= 6; t = t[6:] {
			side := func(i, j int) float32 { return (t[j]-t[i])*(y-t[i+1]) - (t[j+1]-t[i+1])*(x-t[i]) }
			a, b, c := side(0, 2), side(2, 4), side(4, 0)
			if a >= 0 && b >= 0 && c >= 0 || a <= 0 && b <= 0 && c <= 0 {
				return true
			}
		}
	}
	return false
}

// go-gui fills any shape that klados lets through as SVG says, which is what a
// browser does: by the winding number, or by the even-odd rule.
func TestPicture_ShapesAreFilledAsInABrowser(t *testing.T) {
	rnd := rand.New(rand.NewSource(3))
	for run := range 60 {
		var d strings.Builder
		var corners [][][2]float64
		for range 1 + rnd.Intn(3) {
			var part [][2]float64
			for i := range 3 + rnd.Intn(4+3*run) {
				p := [2]float64{float64(rnd.Intn(100)), float64(rnd.Intn(100))}
				part = append(part, p)
				fmt.Fprintf(&d, "%s%g %g", map[bool]string{true: "M", false: "L"}[i == 0], p[0], p[1])
			}
			d.WriteString("Z")
			corners = append(corners, part)
		}
		rule := []string{"nonzero", "evenodd"}[run%2]
		svgText := written(t, `<svg width="100" height="100"><path fill-rule="`+rule+`" d="`+d.String()+`"/></svg>`)
		parsed, err := svg.New().ParseSvg(svgText)
		testza.AssertNoError(t, err, svgText)
		wrong, asked := 0, 0
		for range 300 {
			x, y := rnd.Float64()*100, rnd.Float64()*100
			winding, near := 0, false
			for _, part := range corners {
				for i, a := range part {
					b := part[(i+1)%len(part)]
					side := (b[0]-a[0])*(y-a[1]) - (b[1]-a[1])*(x-a[0])
					near = near || math.Abs(side) < 0.1*math.Hypot(b[0]-a[0], b[1]-a[1])
					if a[1] <= y && b[1] > y && side > 0 {
						winding++
					} else if a[1] > y && b[1] <= y && side < 0 {
						winding--
					}
				}
			}
			if near {
				continue
			}
			if asked++; filled(parsed.Paths, float32(x), float32(y)) != (winding != 0 && (rule == "nonzero" || winding%2 != 0)) {
				wrong++
			}
		}
		testza.AssertTrue(t, wrong == 0 && asked > 0, fmt.Sprintf("%d of %d points of %s %s", wrong, asked, rule, svgText))
	}
}
