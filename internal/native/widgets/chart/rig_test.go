package chart

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/look/looktest"
	"github.com/Vilsol/klados/internal/testenv"
	core "github.com/Vilsol/klados/internal/ui/chart"
	"github.com/Vilsol/klados/internal/ui/list"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	testenv.Main(m)
}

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

// rig is a page of charts in a headless window.
type rig struct {
	testing.TB
	w      *gui.Window
	desk   *desk
	span   *core.Span
	charts []*View
	width  float32
}

func open(t testing.TB, width, height int, data ...core.Data) *rig {
	t.Helper()
	gui.SetTheme(look.ThemeDark)
	r := &rig{TB: t, desk: &desk{}, span: &core.Span{}, width: float32(width)}
	for i, d := range data {
		v := New("page:"+string(rune('a'+i)), r.span)
		v.Set(d)
		if all, ok := core.New(d).Extent(); ok {
			r.span.SetAll(all)
		}
		r.charts = append(r.charts, v)
	}
	r.w = gui.NewTestWindow(t, gui.WindowCfg{Width: width, Height: height, Timings: true, OnInit: func(w *gui.Window) {
		w.UpdateView(func(w *gui.Window) gui.View {
			c := look.Current()
			var content []gui.View
			for _, v := range r.charts {
				content = append(content, v.View(w, r.width-20))
			}
			return gui.Column(gui.ContainerCfg{ID: "page", Sizing: gui.FixedFixed, Width: float32(width), Height: float32(height), Color: c.Bg, Padding: gui.PadAll(10), Spacing: gui.SpacingPx(12), SizeBorder: gui.NoBorder, Content: content})
		})
	}})
	r.w.SetTextMeasurer(looktest.Metrics{})
	r.w.SetNativePlatform(r.desk)
	r.settle()
	return r
}

func (r *rig) settle() {
	r.w.InvalidateLayout()
	r.w.FrameFn()
	r.w.InvalidateLayout()
	r.w.TestStep(100 * time.Millisecond) // a screen reader is told ten times a second
}

func (r *rig) key(k gui.KeyCode, mods ...gui.Modifier) {
	e := &gui.Event{Type: gui.EventKeyDown, KeyCode: k}
	for _, m := range mods {
		e.Modifiers |= m
	}
	r.w.EventFn(e)
	r.settle()
}

func (r *rig) char(c rune) {
	r.w.EventFn(&gui.Event{Type: gui.EventChar, CharCode: uint32(c)})
	r.settle()
}

// mouse sends the pointer to a place of a chart: a part of the width of what it
// shows, in the middle of its height.
func (r *rig) mouse(kind gui.EventType, v *View, at float64) {
	r.Helper()
	found, ok := r.w.TestRender(nil).FindByID(v.ID)
	testza.AssertTrue(r, ok, v.ID)
	s := found.Shape
	r.w.EventFn(&gui.Event{Type: kind, MouseX: s.X + v.px.gutter + float32(at)*v.plotW(), MouseY: s.Y + s.Height/2, MouseButton: gui.MouseLeft})
	r.settle()
}

func (r *rig) click(id string) {
	r.Helper()
	testza.AssertNoError(r, r.w.TestClick(id))
	r.settle()
}

// node is what a screen reader is told of a control.
func (r *rig) node(role gui.AccessRole, name string) gui.A11yNode {
	r.Helper()
	for _, n := range r.desk.nodes {
		if n.Role == role && n.Label == name {
			return n
		}
	}
	r.Fatalf("no %v %q in %v", role, name, r.desk.nodes)
	return gui.A11yNode{}
}

func (r *rig) has(role gui.AccessRole, name string) bool {
	for _, n := range r.desk.nodes {
		if n.Role == role && strings.Contains(n.Label, name) {
			return true
		}
	}
	return false
}

func (r *rig) shot(name string, scale float32) {
	r.Helper()
	if out := os.Getenv("NATIVE_SCREENSHOTS"); out != "" {
		r.settle()
		testza.AssertNoError(r, soft.RenderToPNG(r.w, scale, filepath.Join(out, name+".png")))
		soft.Release(r.w)
	}
}

const start = 1_766_239_200 // 20 Dec 2025, 14:00

func series(name string, n int, step, size, phase float64) core.Series {
	s := core.Series{Name: name}
	for i := range n {
		at := start + float64(i)*step
		s.Points = append(s.Points, core.Point{T: at, V: size * (1 + 0.4*math.Sin(at/170+phase) + 0.15*math.Sin(at/37) + 0.08*math.Sin(at*at))})
	}
	return s
}

func cpu() core.Data {
	return core.Data{
		Title: "CPU Usage", Unit: core.Cores, FromZero: true,
		Series: []core.Series{series("web", 61, 15, 0.12, 0), series("sidecar", 61, 15, 0.05, 2)},
		Limits: []core.Limit{{Label: "Limit web", Tone: list.Bad, Points: []core.Point{{T: start, V: 0.4}}}, {Label: "Request web", Tone: list.Info, Points: []core.Point{{T: start, V: 0.1}}}},
		Marks:  []core.Mark{{T: start + 300, Label: "OOMKilled", Tone: list.Bad}},
	}
}

func memory() core.Data {
	return core.Data{Title: "Memory Usage", Unit: core.Bytes, FromZero: true, Series: []core.Series{series("web", 61, 15, 180<<20, 1)}}
}
