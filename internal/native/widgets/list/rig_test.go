package list

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/boot"
	core "github.com/Vilsol/klados/internal/ui/list"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// patience ends a wait that a bug made endless.
const patience = 60 * time.Second

// engine is klados over a synthetic cluster.
type engine struct {
	api *synthetic.Cluster
	svc *boot.Services
	ctx string
}

func startEngine(t testing.TB, spec string) *engine {
	t.Helper()
	cfg, err := synthetic.ParseSpec(spec)
	testza.AssertNoError(t, err)
	e := &engine{api: synthetic.New(cfg)}
	srv := httptest.NewServer(e.api.Handler())
	ctx, cancel := context.WithCancel(context.Background())
	e.api.Start(ctx)
	kubeconfig := filepath.Join(t.TempDir(), "config")
	testza.AssertNoError(t, synthetic.WriteKubeconfig(kubeconfig, "fake", srv.URL))
	t.Setenv("KUBECONFIG", kubeconfig)
	e.svc, err = boot.Start(ctx, boot.Options{})
	testza.AssertNoError(t, err)
	t.Cleanup(func() {
		e.svc.Close()
		cancel()
		srv.CloseClientConnections()
		srv.Close()
	})
	e.ctx = string(e.svc.Cluster.ListContexts()[0].ID)
	testza.AssertNoError(t, e.svc.Cluster.Connect(e.ctx))
	testza.AssertNoError(t, e.svc.Cluster.Activate(e.ctx))
	return e
}

// rig is a List in a headless window, over the Views of an engine or over
// rows of the test's own.
type rig struct {
	testing.TB
	w      *gui.Window
	l      *List
	opened []string
	picked []string
}

func newRig(t testing.TB, width, height int, opt core.Options) *rig {
	r := &rig{TB: t}
	if opt.RowHeight == 0 {
		opt.RowHeight = look.ListRow.Px()
	}
	r.l = New(core.New(opt), Options{
		ID: "list", Label: "Pods",
		OnOpen:   func(_ *gui.Window, k realtime.ObjectKey) { r.opened = append(r.opened, k.Name) },
		OnSelect: func(_ *gui.Window, k realtime.ObjectKey) { r.picked = append(r.picked, k.Name) },
	})
	r.w = gui.NewTestWindow(t, gui.WindowCfg{Width: width, Height: height, Timings: true, OnInit: func(w *gui.Window) {
		w.SetView(r.l.View)
	}})
	t.Cleanup(r.l.Close)
	return r
}

// openList is the List of a kind over e, as the shell will wire one.
func openList(t testing.TB, e *engine, gvr string, width, height int) *rig {
	d, ok := e.svc.Resource.Registry().Get(gvr)
	testza.AssertTrue(t, ok, gvr)
	columns := core.Columns(d, nil)
	var r *rig
	var view realtime.View
	end := func() {}
	open := func(s realtime.Sort, f realtime.Filter) {
		q := realtime.Query{Scope: realtime.Scope{Context: e.ctx, GVR: gvr}, Sort: s, Filter: f}
		v, release, err := e.svc.Realtime.Views.Acquire(context.Background(), q)
		testza.AssertNoError(t, err)
		view = v
		var told atomic.Bool
		cancel := view.Subscribe(func() {
			if told.CompareAndSwap(false, true) {
				r.w.QueueCommand(func(w *gui.Window) {
					told.Store(false)
					r.l.Changed(w)
				})
			}
		})
		r.l.T.SetSource(view)
		r.l.Changed(r.w)
		end()
		end = func() { cancel(); release() }
	}
	r = newRig(t, width, height, core.Options{Layout: columns, Query: open})
	r.l.opt.Facets = func(reqs []realtime.FacetRequest, fn func([]realtime.FacetResult)) { fn(view.Facets(reqs)) }
	open(columns.Sort, realtime.Filter{})
	t.Cleanup(func() { end() })
	return r
}

// until draws frames until done.
func (r *rig) until(what string, done func() bool) {
	r.Helper()
	wait := patience
	if _, bench := r.TB.(*testing.B); bench {
		wait *= 8 // 100,000 pods on a machine that does other things too
	}
	late := time.Now().Add(wait)
	for r.w.FrameFn(); !done(); r.w.FrameFn() {
		if time.Now().After(late) {
			r.Fatalf("waited in vain for %s; body %d, %d rows, %+v", what, r.l.T.Body(), r.l.T.Total(), r.l.T.Status())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (r *rig) live(total int) {
	r.Helper()
	r.until("the rows", func() bool {
		return r.l.T.Total() == total && !r.l.T.Provisional() && r.l.T.Status().Label == "Live"
	})
	r.w.TestRender(nil)
}

func (r *rig) key(k gui.KeyCode) {
	r.Helper()
	testza.AssertNoError(r, r.w.TestKey("list:rows", k, gui.ModNone))
}

// rowIDs are the shapes of the rows on screen, from the top.
func (r *rig) rowIDs() (out []string) {
	for _, id := range r.w.EffectiveIDs() {
		if strings.HasPrefix(id, "list:row:") {
			out = append(out, id)
		}
	}
	return out
}

// names are the names of the rows on screen, from the top.
func (r *rig) names() (out []string) {
	r.l.T.Rows(func(_ int, _ float32, row *core.Row) {
		if row != nil {
			out = append(out, row.Key.Name)
		}
	})
	return out
}

func (r *rig) selected() string {
	k, _ := r.l.T.Selected()
	return k.Name
}

func (r *rig) event(e gui.Event) {
	r.w.EventFn(&e)
	r.w.FrameFn()
}

// texts are what the window writes, in drawing order.
func (r *rig) texts() (out []string) {
	for _, c := range r.w.Renderers() {
		if c.Text != "" {
			out = append(out, c.Text)
		}
	}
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

// shoot keeps a picture of the window in NATIVE_SCREENSHOTS, if set.
func (r *rig) shoot(name string, scale float32) {
	r.Helper()
	if dir := os.Getenv("NATIVE_SCREENSHOTS"); dir != "" {
		testza.AssertNoError(r, soft.RenderToPNG(r.w, scale, filepath.Join(dir, "list-"+name+".png")))
	}
}
