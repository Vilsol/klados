package tmpl

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-glyph"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"
	"github.com/go-gui-org/go-gui/gui/svg"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/services"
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

// metrics measure texts where there are no fonts: every letter is as wide.
type metrics struct{}

func (metrics) TextWidth(text string, s gui.TextStyle) float32 {
	return float32(utf8.RuneCountInString(strings.ReplaceAll(text, "\u200b", ""))) * s.Size * 0.6
}
func (metrics) TextHeight(_ string, s gui.TextStyle) float32 { return s.Size * 1.2 }
func (metrics) FontHeight(s gui.TextStyle) float32           { return s.Size * 1.2 }
func (metrics) FontAscent(s gui.TextStyle) float32           { return s.Size }
func (m metrics) LayoutText(text string, s gui.TextStyle, wrap float32) (glyph.Layout, error) {
	return m.LayoutRichText(glyph.RichText{Runs: []glyph.StyleRun{{Text: text, Style: s.ToGlyphStyle()}}}, glyph.TextConfig{Block: glyph.BlockStyle{Width: wrap}})
}

// LayoutRichText breaks lines at spaces, and has an item for every word.
func (m metrics) LayoutRichText(rich glyph.RichText, cfg glyph.TextConfig) (glyph.Layout, error) {
	var l glyph.Layout
	x, y, high, start := float32(0), float32(0), float32(12), 0
	end := func(at int) {
		l.Lines = append(l.Lines, glyph.Line{StartIndex: start, Length: at - start, Rect: glyph.Rect{Y: y, Width: x, Height: high * 1.2}})
		l.Width = max(l.Width, x)
		x, y, start = 0, y+high*1.2, at
	}
	for _, run := range rich.Runs {
		high = run.Style.Size
		for _, word := range regexp.MustCompile("\n|\u200b|[^ \n\u200b]+ *| +").FindAllString(run.Text, -1) {
			at := len(l.Text)
			if l.Text += word; word == "\n" {
				end(at + 1)
				continue
			}
			width := m.TextWidth(word, gui.TextStyle{Size: high})
			if bare := m.TextWidth(strings.TrimRight(word, " "), gui.TextStyle{Size: high}); cfg.Block.Width > 0 && x > 0 && x+bare > cfg.Block.Width {
				end(at)
			}
			l.Items = append(l.Items, glyph.Item{RunText: word, StartIndex: at, Length: len(word), X: float64(x), Y: float64(y + high), Width: float64(width), Ascent: float64(high), Descent: float64(high * 0.2)})
			x += width
		}
	}
	end(len(l.Text))
	l.Height = y
	l.VisualWidth, l.VisualHeight = l.Width, l.Height
	return l, nil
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
	klados    klados
	toasts    Toasts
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

func newRig(t testing.TB, width, height int, data string) *rig {
	t.Helper()
	r := &rig{TB: t, desk: &desk{}, now: noon}
	did := func(what string) { r.done = append(r.done, what) }
	r.toasts.Now = func() time.Time { return r.now }
	r.p = New(context.Background(), Options{
		ID: "panel", Plugin: "example", Host: &r.klados, Tell: r.toasts.Tell, Now: func() time.Time { return r.now },
		Handlers: Handlers{
			Open:      func(_ *gui.Window, ref *model.Ref) { did("open " + ref.Name) },
			External:  func(_ *gui.Window, url string) { did("external " + url) },
			Copy:      func(_ *gui.Window, text string) { did("copy " + text) },
			Filter:    func(_ *gui.Window, gvr, key, value string) { did("filter " + gvr + " " + key + "=" + value) },
			Action:    func(_ *gui.Window, a *model.Action) { did(string(a.Kind) + " " + a.Label) },
			SelectTab: func(k, id string) { did("tab " + k + " " + id) },
			OpenRows:  func(k string, rows []string) { did("rows " + k + " " + strings.Join(rows, " ")) },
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
			Padding: gui.PadAll(16), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Content: append([]gui.View{r.p.View(w)}, r.toasts.Views(w)...),
		})
	})
	if r.w.SetTextMeasurer(metrics{}); os.Getenv("NATIVE_SCREENSHOTS") != "" {
		_, err := soft.RenderToImage(r.w, 1) // which gives the window real fonts
		testza.AssertNoError(t, err)
	}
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
