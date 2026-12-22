package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/boot"
)

func TestMain(m *testing.M) {
	testenv.Main(m)
}

// texts is every text of the window, in drawing order.
func texts(l *gui.Layout) []string {
	var out []string
	if s := l.Shape; s != nil && s.TC != nil && s.TC.Text != "" {
		out = append(out, s.TC.Text)
	}
	for i := range l.Children {
		out = append(out, texts(&l.Children[i])...)
	}
	return out
}

// The window over real services: it says what it is, lists the contexts and
// follows the kubeconfigs, and closing it leaves its size for the next start.
func TestWindow(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "config"), filepath.Join(dir, "work.yaml")
	testza.AssertNoError(t, synthetic.WriteKubeconfig(first, "prod", "http://127.0.0.1:1"))
	t.Setenv("KUBECONFIG", first+string(os.PathListSeparator)+second)
	svc, err := boot.Start(context.Background())
	testza.AssertNoError(t, err)

	a := New(svc, Title)
	cfg := a.WindowCfg()
	testza.AssertEqual(t, "klados-native", cfg.WMClass)
	testza.AssertContains(t, cfg.Title, "native preview, read-only")
	cfg.Width, cfg.Height = 900, 600
	w := gui.NewTestWindow(t, cfg)
	shown := texts(w.TestRender(nil))
	testza.AssertContains(t, shown, Mark)
	testza.AssertContains(t, shown, "prod")

	// The same name in a second file: both get told apart.
	testza.AssertNoError(t, synthetic.WriteKubeconfig(second, "prod", "http://127.0.0.1:1"))
	svc.App.ClusterManager().ReloadKubeconfigs(nil)
	svc.Hub.Emit("kubeconfigs:updated", nil)
	w.TestStep(0) // a frame, which runs what the event queued
	shown = texts(w.TestRender(nil))
	testza.AssertContains(t, shown, "prod · config")
	testza.AssertContains(t, shown, "prod · work.yaml")
	testza.AssertContains(t, shown, Mark)

	// NATIVE_SCREENSHOTS=<dir> keeps what the CPU renderer draws.
	if out := os.Getenv("NATIVE_SCREENSHOTS"); out != "" {
		testza.AssertNoError(t, soft.RenderToPNG(w, 1, filepath.Join(out, "contexts.png")))
		soft.Release(w)
	}

	a.Close(w)
	svc.Close()
	next, err := session.LoadNative()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, session.WindowState{Width: 900, Height: 600}, next.Window)
}
