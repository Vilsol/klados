package app

import (
	"os"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// tellDrawing says, once for each start and until it is closed, that there is no GPU
// to draw with, unless that was asked for.
func (a *App) tellDrawing(w *gui.Window) {
	if why := w.CPURenderer(); why != nil && !why.Asked {
		a.explainDrawing(w)
	}
}

func (a *App) explainDrawing(w *gui.Window) {
	_, err := os.Stat("/etc/NIXOS")
	details := aboutCPU(*w.CPURenderer(), err == nil)
	a.toasts.Tell(w, panelview.Toast{
		Tone: "warn", Text: "Klados draws without the graphics card", Details: details, For: 24 * time.Hour,
		Button: "Copy this", Do: func() { w.SetClipboard(details) },
	})
}

// drawingLink is in the status bar while the CPU draws the window.
func (a *App) drawingLink(w *gui.Window, c *look.Colors) []gui.View {
	if w.CPURenderer() == nil {
		return nil
	}
	const label = "Drawn by the processor"
	return []gui.View{look.Small("·", c.Muted), a.link("status:drawing", label, label+", not the graphics card. What that means", c, func() { a.explainDrawing(w) })}
}

// aboutCPU is what it means that the CPU draws, and what to do about it.
func aboutCPU(why gui.CPURenderer, nixos bool) string {
	s := "The processor draws the windows, so scrolling can be choppy, the more so the larger a window is. "
	const app = "github:Vilsol/klados#native"
	switch {
	case why.Asked:
		return s + "GOGUI_RENDERER=soft, in the environment, asks for that."
	case why.Driver != "" && nixos:
		return s + "The system offers only " + why.Driver + ". Outside of a virtual machine, set hardware.graphics.enable = true in the configuration of NixOS."
	case why.Driver != "":
		return s + "The system offers only " + why.Driver + ". Outside of a virtual machine or a remote session, install the driver of the graphics card."
	case why.Err != nil:
		if _, missing, ok := strings.Cut(why.Err.Error(), "dlopen "); ok {
			name, _, _ := strings.Cut(missing, ":")
			s += "It did not find " + name + ", which leads to the driver. "
			if nixos {
				return s + "If you built klados yourself, build it again with: mise run native:build\nElse start it with: nix run " + app
			}
			return s + "Install the package that has it, and start klados again. For libEGL.so.1 that is libegl1 on Debian and Ubuntu, libglvnd-egl on Fedora, libglvnd on Arch."
		}
		s += "The driver of the graphics card did not start: " + panelview.Head(why.Err.Error(), 120) + ". "
		if nixos {
			return s + "It may need newer libraries than klados has. If you built klados yourself, update the source, and build it again with: mise run native:build\nElse try: nix run " + app + " --override-input nixpkgs nixpkgs"
		}
		return s + "Update it, and start klados again."
	}
	return strings.TrimSpace(s)
}
