package tmpl

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"
	"github.com/go-gui-org/go-gui/gui/svg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/look/looktest"
	"github.com/Vilsol/klados/internal/native/widgets/podshell"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/detail/detailtest"
	"github.com/Vilsol/klados/internal/ui/panelview"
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
func (d *desk) ShowSoftKeyboard(gui.KeyboardKind, bool)          {}
func (d *desk) HideSoftKeyboard()                                {}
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
	copies    bool
	texts     []func(text string, err error) // those asked for
	klados    klados
	toasts    Toasts
	cluster   *detailtest.Cluster
	opened    []*toolStub
}

// toolStub is a log or an editor, which are tested with the window (app).
type toolStub struct {
	id      string
	unsaved bool
	rests   bool
	ctx     context.Context
	locked  func() string
}

func (s *toolStub) Draw(*gui.Window, float32) gui.View {
	return gui.Row(bare(gui.ContainerCfg{ID: s.id, Sizing: gui.FillFill, Focusable: true}))
}
func (s *toolStub) Tall() bool                            { return true }
func (s *toolStub) FocusID() string                       { return s.id }
func (s *toolStub) Types(*gui.Window) bool                { return false }
func (s *toolStub) Escape(*gui.Window) bool               { return false }
func (s *toolStub) Shortcut(*gui.Event, *gui.Window) bool { return false }
func (s *toolStub) Unsaved() bool                         { return s.unsaved }
func (s *toolStub) Rest(on bool)                          { s.rests = on }

type shellStub struct {
	*podshell.Tab
	toolStub
}

func (s *shellStub) Draw(w *gui.Window, width float32) gui.View {
	s.Width = width
	return s.Tab.View(w)
}
func (s *shellStub) Tall() bool                                { return false }
func (s *shellStub) FocusID() string                           { return s.Tab.FocusID() }
func (s *shellStub) Types(w *gui.Window) bool                  { return s.Tab.Types(w) }
func (s *shellStub) Escape(w *gui.Window) bool                 { return s.Tab.Escape(w) }
func (s *shellStub) Shortcut(e *gui.Event, w *gui.Window) bool { return s.Tab.Shortcut(e, w) }

// pods is a backend for shells that nobody opens.
type pods struct {
	backend.Backend
	c *detailtest.Cluster
}

func (p pods) WatchObject(ctx context.Context, ref realtime.ObjectRef, fn func(backend.Object)) {
	p.c.WatchObject(ctx, ref, fn)
}
func (pods) WatchContexts(context.Context, func([]cluster.KubeContext)) {}

func (r *rig) tools() Tools {
	stub := func(ctx context.Context, id string, locked func() string) Tool {
		s := &toolStub{id: id, ctx: ctx, locked: locked}
		r.opened = append(r.opened, s)
		return s
	}
	return Tools{
		Logs: func(ctx context.Context, _ *gui.Window, id string, _ realtime.ObjectRef, _ *model.BlockLogs) Tool {
			return stub(ctx, id, nil)
		},
		LogsOf: func(ctx context.Context, _ *gui.Window, id, _ string, _ *model.BlockLogs) Tool {
			return stub(ctx, id, nil)
		},
		YAML: func(ctx context.Context, _ *gui.Window, id string, _ realtime.ObjectRef, locked func() string) Tool {
			return stub(ctx, id, locked)
		},
		Shell: func(ctx context.Context, w *gui.Window, id string, of realtime.ObjectRef, d *model.BlockTerminal) Tool {
			tab := podshell.New(ctx, w, pods{c: r.cluster}, podshell.Options{ID: "shells", Refused: func(realtime.ObjectRef) string { return "" }, Changed: w.InvalidateLayout}).Tab(ctx, of)
			tab.ID, tab.Fits = id, true
			if len(d.Command) > 0 {
				tab.Model.Command = d.Command[0]
			}
			tab.Model.Choose(panelview.Or(d.Container, ""))
			return &shellStub{Tab: tab}
		},
	}
}

// klados answers the actions of a panel when the test says so.
type klados struct {
	off            string
	runs, previews []services.ActionRequest
	answers, shows []func(services.ActionResult, error)
}

func (k *klados) Shown() (services.ActionRequest, bool) {
	return services.ActionRequest{Plugin: "example", Revision: 7}, true
}
func (k *klados) Off() string { return k.off }
func (k *klados) Run(req services.ActionRequest, done func(services.ActionResult, error)) {
	k.runs, k.answers = append(k.runs, req), append(k.answers, done)
}
func (k *klados) Preview(req services.ActionRequest, done func(services.ActionResult, error)) {
	k.previews, k.shows = append(k.previews, req), append(k.shows, done)
}

// answer is klados' to the last click.
func (r *rig) answer(res services.ActionResult) {
	r.Helper()
	testza.AssertTrue(r, len(r.klados.answers) > 0, "nothing was asked")
	r.klados.answers[len(r.klados.answers)-1](res, nil)
	r.frames(3)
}

// read lets the question on the screen be read for as long as klados wants.
func (r *rig) read() {
	r.Helper()
	for late := time.Now().Add(time.Minute); !r.p.asking.Read; time.Sleep(5 * time.Millisecond) {
		testza.AssertTrue(r, time.Now().Before(late))
		r.frames(1)
	}
	r.frames(1)
}

// agree is a yes to it.
func (r *rig) agree() {
	r.Helper()
	r.read()
	r.key("panel:question:yes", gui.KeyEnter)
}

func newRig(t testing.TB, width, height int, data string) *rig {
	t.Helper()
	return newRigIn(t, width, height, data, "")
}

// newRigIn is one with the cluster.json of a case, if it has one.
func newRigIn(t testing.TB, width, height int, data, dir string) *rig {
	t.Helper()
	r := &rig{TB: t, desk: &desk{}, now: noon}
	did := func(what string) { r.done = append(r.done, what) }
	r.toasts.Now = func() time.Time { return r.now }
	var err error
	r.cluster, err = detailtest.Load(dir, func(fn func()) { r.w.QueueCommand(func(*gui.Window) { fn() }) })
	testza.AssertNoError(t, err)
	site := r.cluster.Site("example")
	if site.Object.Context == "" {
		site.Object.Context, site.Access = "k0a1b2c3d4e", nil // only tables over a view read there
	}
	r.p = New(context.Background(), Options{
		ID: "panel", Plugin: "example", Site: site, Tools: r.tools(), Host: &r.klados, Tell: r.toasts.Tell, Now: func() time.Time { return r.now },
		Handlers: Handlers{
			Open:      func(_ *gui.Window, ref *model.Ref) { did("open " + ref.Name) },
			External:  func(_ *gui.Window, url string) { did("external " + url) },
			Copy:      func(_ *gui.Window, text string) { did("copy " + text) },
			Filter:    func(_ *gui.Window, gvr, key, value string) { did("filter " + gvr + " " + key + "=" + value) },
			Action:    func(_ *gui.Window, a *model.Action) { did(string(a.Kind) + " " + a.Label) },
			SelectTab: func(k, id string) { did("tab " + k + " " + id) },
			OpenRows:  func(k string, rows []string) { did("rows " + k + " " + strings.Join(rows, " ")) },
			Page: func(k string, p panelview.Page) {
				did(fmt.Sprintf("page %s %d %q %q %d", k, p.Offset, p.Sort, p.Search, p.Again))
			},
			Text: func(k string, done func(string, error)) {
				did("text " + k)
				r.texts = append(r.texts, done)
			},
			Reveal: func(_ *model.ValueSecret, copy bool, done func(string, error)) { r.reveal, r.copies = done, copy },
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
		r.p.Width = float32(full) - 2*look.SpaceXL.Px()
		return gui.Column(gui.ContainerCfg{
			ID: "page", Sizing: gui.FillFill, Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, Color: look.Current().Bg,
			Padding: look.PadAll(look.SpaceXL), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Content: append([]gui.View{r.p.View(w)}, r.toasts.Views(w)...),
		})
	})
	if r.w.SetTextMeasurer(looktest.Metrics{}); os.Getenv("NATIVE_SCREENSHOTS") != "" {
		_, err := soft.RenderToImage(r.w, 1) // which gives the window real fonts
		testza.AssertNoError(t, err)
	}
	r.frames(6)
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
