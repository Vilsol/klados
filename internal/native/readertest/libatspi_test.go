//go:build linux

package readertest

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/desktop/portal/portaltest"
)

// TestLibatspi has the registry of at-spi2-core and the library of its clients
// on the bus of the test: `mise run native:atspi`.
func TestLibatspi(t *testing.T) {
	python, registryd := os.Getenv("ATSPI_PYTHON"), os.Getenv("ATSPI_REGISTRYD")
	if python == "" || registryd == "" {
		t.Skip("without at-spi2-core; mise run native:atspi has it")
	}
	addr := portaltest.Bus(t)
	t.Setenv("AT_SPI_BUS_ADDRESS", addr)
	alone := []string{"AT_SPI_BUS_ADDRESS=" + addr, "DBUS_SESSION_BUS_ADDRESS=" + addr, "HOME=" + t.TempDir(), "PYTHONPATH=" + os.Getenv("ATSPI_PYTHONPATH"), "GI_TYPELIB_PATH=" + os.Getenv("ATSPI_TYPELIBS")}
	registry := exec.CommandContext(t.Context(), registryd)
	registry.Env = alone
	testza.AssertNoError(t, registry.Start())
	bus := portaltest.Connect(t, addr)
	for late := time.Now().Add(patience); ; time.Sleep(10 * time.Millisecond) {
		var owned bool
		testza.AssertNoError(t, bus.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.a11y.atspi.Registry").Store(&owned))
		if owned {
			break
		}
		testza.AssertTrue(t, time.Now().Before(late), "the registry did not start")
	}

	text := "日本 abc"
	w := gui.NewTestWindow(t, gui.WindowCfg{Title: "Window", Width: 400, Height: 300, OnInit: func(w *gui.Window) {
		w.SetView(func(*gui.Window) gui.View {
			return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Content: []gui.View{gui.Input(gui.InputCfg{
				ID: "f:in", Text: text, Width: 300, A11YCfg: gui.A11YCfg{A11YLabel: "Field"}, OnTextChanged: func(now string, _ gui.EventCtx) { text = now },
			})}})
		})
	}})
	w.TestRender(nil)
	testza.AssertNoError(t, w.TestFocus("f:in"))
	w.SetNativePlatform(&desk{NativePlatform: plain{}, w: w})
	w.EventFn(&gui.Event{Type: gui.EventFocused})

	client := exec.CommandContext(t.Context(), python, "testdata/libatspi.py")
	client.Env = alone
	type result struct {
		says []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		says, err := client.CombinedOutput()
		done <- result{says, err}
	}()
	for {
		select {
		case r := <-done:
			testza.AssertNoError(t, r.err, string(r.says))
			t.Logf("%s", r.says)
			return
		default:
			w.TestStep(frame)
			time.Sleep(time.Millisecond)
		}
	}
}
