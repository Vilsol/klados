package app

import (
	"errors"
	"image"
	"strconv"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

func TestDrawing_WithoutAGPUIsSaid(t *testing.T) {
	const link, says = "Drawn by the processor, not the graphics card. What that means", "Klados draws without the graphics card…"
	u := start(t, uitest.New(t, two()))
	u.misses("link", link)

	gui.SetWindowCPURenderer(u.w, gui.CPURenderer{Asked: true})
	u.client.tellDrawing(u.w)
	u.w.InvalidateLayout()
	u.sees("link", link)
	u.misses("group", says) // who asked for it knows

	gui.SetWindowCPURenderer(u.w, gui.CPURenderer{Err: errors.New("dlopen libEGL.so.1: libEGL.so.1: cannot open shared object file: No such file or directory")})
	u.client.tellDrawing(u.w)
	u.sees("group", says)
	for name, theme := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
		u.w.SetTheme(theme)
		for _, width := range []int{1280, 700} {
			u.client.resize(width, 800)
			u.client.shot("cpu-"+name+"-"+strconv.Itoa(width), 1)
		}
	}
	u.click("button", "Dismiss")
	u.misses("group", says)
	u.click("link", link)
	u.click("button", "Copy this")
	testza.AssertContains(t, u.desk.clipboard, "It did not find libEGL.so.1")
}

func TestAboutCPU_NamesWhatHelps(t *testing.T) {
	missing, broken := errors.New("dlopen libEGL.so.1: no such file"), errors.New("eglInitialize failed (egl error 0x3001)")
	for _, c := range []struct {
		why   gui.CPURenderer
		nixos bool
		has   string
	}{
		{gui.CPURenderer{Err: missing}, true, "mise run native:build\nElse start it with: nix run github:Vilsol/klados#native"},
		{gui.CPURenderer{Err: missing}, false, "libegl1 on Debian"},
		{gui.CPURenderer{Err: broken}, true, "mise run native:build\nElse try: nix run github:Vilsol/klados#native --override-input nixpkgs nixpkgs"},
		{gui.CPURenderer{Err: broken}, false, "0x3001"},
		{gui.CPURenderer{Driver: "llvmpipe (LLVM 21.1.8, 256 bits)"}, true, "hardware.graphics.enable"},
		{gui.CPURenderer{Driver: "llvmpipe (LLVM 21.1.8, 256 bits)"}, false, "offers only llvmpipe"},
		{gui.CPURenderer{Asked: true}, false, "GOGUI_RENDERER=soft"},
	} {
		s := aboutCPU(c.why, c.nixos)
		testza.AssertContains(t, s, c.has)
		testza.AssertTrue(t, len(s) <= 500, "a toast has room for no more: %d", len(s))
	}
}

// What the CPU renderer draws of a frame, over the one before, is what it draws of
// the frame alone.
func TestCPURenderer_DrawsWhatChanged(t *testing.T) {
	const width, height, scale = 1280, 800, 1.5
	const right, bottom = int(width * scale), int(height * scale)
	r := open(t, uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(200)}), width, height)
	parts, err := soft.NewRenderer(r.w, scale)
	testza.AssertNoError(t, err)
	whole, err := soft.NewRenderer(r.w, scale)
	testza.AssertNoError(t, err)
	draw := func(lr *soft.Renderer, w int) *image.RGBA {
		r.w.Lock()
		defer r.w.Unlock()
		img, err := lr.Draw(r.w, w, bottom)
		testza.AssertNoError(t, err)
		return img
	}
	frame := 0
	check := func(what string) image.Rectangle {
		t.Helper()
		r.w.FrameFn()
		got := draw(parts, right)
		// In a buffer of another size all is drawn.
		frame++
		want := draw(whole, right+1+frame%2)
		worst, at := 0, image.Point{}
		for y := range bottom {
			a, b := got.Pix[got.PixOffset(0, y):][:right*4], want.Pix[want.PixOffset(0, y):]
			for i := range a {
				if d := max(int(a[i]), int(b[i])) - min(int(a[i]), int(b[i])); d > worst {
					worst, at = d, image.Pt(i/4, y)
				}
			}
		}
		// The coverage of an edge depends a little on the box that it is computed in.
		testza.AssertTrue(t, worst <= 3, "%s: %d levels off at %v; drawn was %v", what, worst, at, parts.Damage())
		return parts.Damage()
	}
	move := func(x, y float32) { r.w.EventFn(&gui.Event{Type: gui.EventMouseMove, MouseX: x, MouseY: y}) }

	check("the clusters")
	r.sh.OpenCluster(r.id("prod"))
	r.rows(200)
	check("the rows")
	r.settle()
	check("at rest")
	r.w.InvalidateLayout()
	testza.AssertTrue(t, check("the same again").Empty(), "nothing changed: %v", parts.Damage())
	move(700, 300)
	check("a row under the pointer")
	move(700, 336)
	d := check("the row below it")
	testza.AssertTrue(t, !d.Empty() && d.Dy() < 200, "two rows: %v", d)
	for i := range 5 {
		r.list.T.ScrollBy(float64(i)-0.3, false)
		r.w.InvalidateLayout()
		check("scrolled")
	}
	r.w.EventFn(&gui.Event{Type: gui.EventMouseScroll, MouseX: 700, MouseY: 400, ScrollY: -3})
	check("the wheel")
	r.sh.OpenObject(r.nth(synthetic.GVRPods, 1))
	check("an object that loads")
	r.reads(detail.Overview)
	check("its overview")
	r.toYAML()
	check("its YAML")
	r.openOverlay(r.w, overlay{kind: overPalette, palette: r.sh.OpenPalette(r.offered(r.w))})
	check("the palette, with a shadow, over it")
	for _, q := range []string{"p", "po", ""} {
		r.overlay.palette.SetQuery(q)
		r.w.InvalidateLayout()
		check("the palette after a key")
	}
	r.closeOverlay(r.w)
	check("without it")
	r.tell(r.w, "warn", "Something", "with details\nin two lines")
	check("a message")
	r.w.SetTheme(look.ThemeLight)
	check("the light theme")
	r.sh.Go(shell.Place{})
	check("another page")
}

// BenchmarkCPURenderer is what a frame takes to draw where there is no GPU, on a
// screen at 4K with a scale of 1.5.
//
//	mise run native:bench
func BenchmarkCPURenderer(b *testing.B) {
	r := open(b, uitest.New(b, map[string]synthetic.Config{"prod": uitest.Pods(1000)}), 2560, 1440)
	lr, err := soft.NewRenderer(r.w, 1.5)
	testza.AssertNoError(b, err)
	r.sh.OpenCluster(r.id("prod"))
	r.until("the rows", func() bool { return r.list != nil && r.list.T.Total() == 1000 && r.sh.Snapshot().KindsKnown })
	draw := func() {
		r.w.InvalidateLayout()
		r.w.FrameFn()
		r.w.Lock()
		defer r.w.Unlock()
		_, err := lr.Draw(r.w, 3840, 2160)
		testza.AssertNoError(b, err)
	}
	for _, bench := range []struct {
		name string
		step func(i int)
	}{
		{"scroll", func(i int) { r.list.T.ScrollBy([]float64{100, -100}[i/8%2], false) }},
		{"pointer", func(i int) {
			r.w.EventFn(&gui.Event{Type: gui.EventMouseMove, MouseX: 1200, MouseY: float32(500 + i%8*36)})
		}},
		{"nothing", func(int) {}},
	} {
		b.Run(bench.name, func(b *testing.B) {
			r.settle()
			draw()
			for i := range b.N {
				bench.step(i)
				draw()
			}
		})
	}
}
