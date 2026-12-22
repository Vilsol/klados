package tmpl

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"
	"github.com/go-gui-org/go-gui/gui/svg"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// noon is when the conformance suite draws.
var noon = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// desk is the desktop around a window: what listens to the accessibility tree.
type desk struct {
	gui.NativePlatform
	nodes []gui.A11yNode
	focus int
}

func (d *desk) A11yInit(func(action, index int))                 {}
func (d *desk) A11yDestroy()                                     {}
func (d *desk) A11yAnnounce(string)                              {}
func (d *desk) TitlebarDark(bool)                                {}
func (d *desk) SetSystemAppearanceCallback(func(gui.Appearance)) {}
func (d *desk) IMEStart()                                        {}
func (d *desk) IMEStop()                                         {}
func (d *desk) IMESetRect(_, _, _, _ int32)                      {}
func (d *desk) A11ySync(nodes []gui.A11yNode, count, focused int) {
	d.nodes, d.focus = append(d.nodes[:0], nodes[:count]...), focused
}

// rig is a Panel in a headless window, in a page that scrolls.
type rig struct {
	testing.TB
	w         *gui.Window
	p         *Panel
	desk      *desk
	now       time.Time
	clipboard string
	done      []string // what the handlers were asked for
	reveal    func(b64 string, err error)
}

func newRig(t testing.TB, width, height int, data string) *rig {
	t.Helper()
	r := &rig{TB: t, desk: &desk{}, now: noon}
	did := func(what string) { r.done = append(r.done, what) }
	r.p = New(context.Background(), Options{
		ID: "panel", Plugin: "example", Now: func() time.Time { return r.now },
		Handlers: Handlers{
			Open:      func(_ *gui.Window, ref *model.Ref) { did("open " + ref.Name) },
			External:  func(_ *gui.Window, url string) { did("external " + url) },
			Copy:      func(_ *gui.Window, text string) { did("copy " + text) },
			Filter:    func(_ *gui.Window, gvr, key, value string) { did("filter " + gvr + " " + key + "=" + value) },
			Action:    func(_ *gui.Window, a *model.Action) { did("action " + a.Label) },
			SelectTab: func(k, id string) { did("tab " + k + " " + id) },
			Reveal:    func(_ *model.ValueSecret, done func(string, error)) { r.reveal = done },
		},
	})
	t.Cleanup(r.p.Close)
	r.w = gui.NewTestWindow(t, gui.WindowCfg{Width: width, Height: height, Timings: true})
	r.w.SetNativePlatform(r.desk)
	r.w.SetSvgParser(svg.New())
	r.w.SetClipboardFn(func(s string) { r.clipboard = s })
	r.set(data)
	r.w.SetView(func(w *gui.Window) gui.View {
		full, _ := w.WindowSize()
		r.p.Width = float32(full) - 32
		return gui.Column(gui.ContainerCfg{
			ID: "page", Sizing: gui.FillFill, Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, Color: look.Current().Bg,
			Padding: gui.PadAll(16), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Content: []gui.View{r.p.View(w)},
		})
	})
	r.frames(3)
	return r
}

func (r *rig) set(data string) {
	r.Helper()
	testza.AssertNoError(r, r.p.Set(r.w, []byte(data)))
}

func (r *rig) frames(n int) {
	for range n {
		r.w.TestStep(100 * time.Millisecond)
	}
}

// shoot keeps a picture of the window in NATIVE_SCREENSHOTS, if set.
func (r *rig) shoot(name string) {
	r.Helper()
	if dir := os.Getenv("NATIVE_SCREENSHOTS"); dir != "" {
		testza.AssertNoError(r, os.MkdirAll(dir, 0o755))
		testza.AssertNoError(r, soft.RenderToPNG(r.w, 1, filepath.Join(dir, name+".png")))
	}
}
