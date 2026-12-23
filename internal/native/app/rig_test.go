package app

import (
	"net/http"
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
	"github.com/Vilsol/klados/internal/native/look/looktest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/boot"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// patience ends a wait that a bug made endless.
const patience = 30 * time.Second

// rig is the client in a headless window, on a machine with synthetic
// clusters.
type rig struct {
	testing.TB
	*App
	w      *gui.Window
	m      *uitest.Machine
	svc    *boot.Services
	closed bool
	// desktop has the windows that the client wants to open.
	desktop *gui.App
}

func open(t testing.TB, m *uitest.Machine, width, height int) *rig {
	t.Helper()
	r := &rig{TB: t, m: m, svc: m.Boot(t)}
	// Which takes a busy machine for an outage, and then lists everything again.
	if os.Getenv("NATIVE_BUDGET") == "" {
		r.svc.App.ClusterManager().QuickMonitorForTest()
	}
	r.App = New(r.svc, Title(m.AllowWrites))
	cfg := r.WindowCfg()
	cfg.Timings = true
	if width > 0 {
		cfg.Width, cfg.Height = width, height
	}
	r.w = gui.NewTestWindow(t, cfg)
	r.desktop = gui.NewApp()
	r.desktop.Register(1, r.w)
	r.w.SetSvgParser(svg.New())
	r.w.SetTextMeasurer(looktest.Metrics{})
	if os.Getenv("NATIVE_SCREENSHOTS") != "" {
		// Before anything is measured, as the toolkit keeps what a text looked
		// like: without fonts, nothing.
		_, err := soft.NewRenderer(r.w, 1)
		testza.AssertNoError(t, err)
		t.Cleanup(func() { soft.Release(r.w) })
	}
	t.Cleanup(r.close)
	r.until("the contexts", func() bool { return r.sh.Ready() })
	return r
}

// close ends the client as main does. In all it did, it changed no cluster, if
// it was not started to.
func (r *rig) close() {
	if !r.closed {
		r.closed = true
		r.App.Close(r.w)
		r.svc.Close()
		for _, c := range r.m.Clusters {
			if r.m.AllowWrites {
				break
			}
			testza.AssertLen(r, c.Writes(), 0, c.Name)
		}
	}
}

// until draws frames until done.
func (r *rig) until(what string, done func() bool) {
	r.Helper()
	wait := patience
	if _, bench := r.TB.(*testing.B); bench || os.Getenv("NATIVE_BUDGET") != "" {
		wait *= 8 // 100,000 pods on a machine that does other things too
	}
	late := time.Now().Add(wait)
	for r.w.FrameFn(); !done(); r.w.FrameFn() {
		if time.Now().After(late) {
			r.Fatalf("waited in vain for %s; on screen: %q", what, r.texts()[7:])
		}
		time.Sleep(2 * time.Millisecond)
	}
	// What was found out is drawn, and the keyboard is where it is to be.
	for range 4 {
		r.w.FrameFn()
	}
}

// texts is every text of the window, in drawing order, but for that of the
// canvases.
func (r *rig) texts() []string {
	var out []string
	var walk func(l *gui.Layout)
	walk = func(l *gui.Layout) {
		if s := l.Shape; s != nil && s.TC != nil && s.TC.Text != "" {
			out = append(out, s.TC.Text)
		}
		for i := range l.Children {
			walk(&l.Children[i])
		}
	}
	walk(r.w.TestRender(nil))
	return out
}

func (r *rig) shows(text string) bool {
	for _, s := range r.texts() {
		if strings.Contains(s, text) {
			return true
		}
	}
	return false
}

func (r *rig) see(text string) {
	r.Helper()
	r.until(text, func() bool { return r.shows(text) })
}

func (r *rig) id(name string) cluster.ContextID { return r.m.Clusters[name].ID }

// key sends a key as the keyboard does, to whatever has the focus.
func (r *rig) key(k gui.KeyCode, mods gui.Modifier) {
	r.w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: k, Modifiers: mods})
	r.settle()
}

func (r *rig) typed(text string) {
	for _, c := range text {
		r.w.EventFn(&gui.Event{Type: gui.EventChar, CharCode: uint32(c)})
		r.w.FrameFn()
	}
	r.settle()
}

func (r *rig) settle() {
	for range 4 {
		r.w.FrameFn()
	}
}

func (r *rig) click(id string) {
	r.Helper()
	testza.AssertNoError(r, r.w.TestClick(id))
	r.settle()
}

func (r *rig) focused(id string) {
	r.Helper()
	testza.AssertEqual(r, id, r.w.FocusID())
}

// reads waits for a tab of the open object to show what it has.
func (r *rig) reads(tab string) {
	r.Helper()
	r.until("the tab "+tab, func() bool { return r.page != nil && r.page.on == tab && settled(r.tab()) })
}

// toYAML goes to the YAML of the open object, as Ctrl+PageDown does.
func (r *rig) toYAML() {
	r.Helper()
	r.until("the tabs", func() bool { return r.page.has(detail.YAML) })
	r.choose(r.w, detail.YAML)
	r.reads(detail.YAML)
}

// rows waits for the list on screen to have n rows.
func (r *rig) rows(n int) {
	r.Helper()
	r.until("the rows", func() bool {
		return r.list != nil && r.list.T.Total() == n && r.list.T.Status().Label == "Live"
	})
}

// shot keeps the window as the CPU renderer draws it, if NATIVE_SCREENSHOTS
// names a directory.
func (r *rig) shot(name string, scale float32) {
	r.Helper()
	out := os.Getenv("NATIVE_SCREENSHOTS")
	if out == "" {
		return
	}
	r.settle()
	testza.AssertNoError(r, soft.RenderToPNG(r.w, scale, filepath.Join(out, name+".png")))
}

// resize makes the window another size, as the compositor does.
func (r *rig) resize(width, height int) {
	r.w.EventFn(&gui.Event{Type: gui.EventResized, WindowWidth: width, WindowHeight: height})
	r.settle()
}

func two() map[string]synthetic.Config {
	return map[string]synthetic.Config{"prod": uitest.Pods(30), "staging": uitest.Pods(7)}
}

// forbid has the cluster refuse a list to the user.
func forbid(c *uitest.Cluster, suffix string) {
	c.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, suffix) {
				api.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"pods is forbidden: User \"dev\" cannot list resource \"pods\" in API group \"\" at the cluster scope"}`))
		})
	})
}
