package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/tmpl"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// dialog is a dialog of a template (PLUGIN_UI.md 4.9.1): a panel of its own over
// the window, whose panels go on below it. What was typed is kept here whatever
// becomes of the object, the cluster and the plugin.
type dialog struct {
	a     *App
	name  string // the action's, for as long as the dialog has no title
	req   realtime.PanelRequest
	uid   string // the object it was opened for: nothing is sent to another one
	p     *tmpl.Panel
	ctx   context.Context
	end   context.CancelFunc
	since time.Time

	live   backend.Panel // nil once it ended
	state  realtime.PanelState
	drawn  bool // it has a model
	broken error

	// up: it is on the screen; aside: it made room for a question; hidden: it was
	// closed while its submit runs.
	up, aside, hidden, over bool
	focus                   string // where the keyboard was, and goes again
}

// late is when a dialog is shown without its model.
const late = 150 * time.Millisecond

// openDialog opens one for an action of t, in place of the one that is open.
func (a *App) openDialog(t *opened, act *model.Action) {
	if a.dialog != nil {
		a.leaveDialog(func() { a.openDialog(t, act) })
		return
	}
	req, _ := t.shown()
	d := &dialog{a: a, name: panelview.Plain(act.Label), uid: req.TargetUID, since: a.now()}
	d.req = t.request()
	d.req.TemplateID += "#" + panelview.Or(act.Dialog, "")
	if act.Params != nil {
		d.req.Params, _ = json.Marshal(act.Params) // it came as JSON
	}
	d.ctx, d.end = context.WithCancel(a.ctx)
	away := func(do func()) { a.leaveDialog(do) }
	d.p = tmpl.New(d.ctx, tmpl.Options{
		ID: "dialog:plugin", Plugin: t.req.Plugin, Site: t.place, Tell: a.toasts.Tell, Host: panelview.NewHost(a.ctx, a.b, t.off, d.shown), Level: 3,
		Input: d.input, Sources: a.sources(d),
		Frame: &tmpl.Frame{Blocked: d.lost, Leave: func() { away(func() {}) }, Done: d.close, Aside: d.stepAside, Back: d.comeBack, Hidden: func() bool { return d.hidden }},
		Handlers: tmpl.Handlers{
			Open:     func(_ *gui.Window, ref *model.Ref) { away(func() { a.openRef(ref) }) },
			External: a.openLink,
			Filter: func(_ *gui.Window, gvr, key, value string) {
				away(func() { a.sh.OpenFiltered(gvr, "label:"+key+"="+value) })
			},
			Action: func(w *gui.Window, act *model.Action) {
				if act.Kind == model.ActionKindExternal {
					t.do(w, act)
				} else {
					away(func() { t.do(w, act) })
				}
			},
			SelectTab: d.selectTab,
			OpenRows:  func(k string, rows []string) { d.table(expanded(d.req.Host.Tables, k, rows)) },
			Page:      func(k string, page panelview.Page) { d.table(turned(d.req.Host.Tables, k, page)) },
			Reveal: func(secret *model.ValueSecret, copies bool, done func(string, error)) {
				a.reveal(d.ctx, d.shown, secret, copies, done)
			},
			Text: func(k string, done func(string, error)) {
				a.readText(d.ctx, d.req, func() uint64 { return d.state.Revision }, k, done)
			},
		},
	})
	a.dialog = d
	d.open()
	time.AfterFunc(late, func() { a.w.QueueCommand(func(w *gui.Window) { w.InvalidateLayout() }) })
	a.w.InvalidateLayout()
}

func (d *dialog) open() {
	d.state, d.broken = realtime.PanelState{}, nil
	d.live = d.a.b.OpenPanel(d.ctx, d.req, d.see)
	d.p.Reopened()
}

func (d *dialog) input(in realtime.PanelInput) {
	if d.live != nil {
		d.live.SetInput(in)
	}
}

func (d *dialog) selectTab(k, id string) {
	if d.live != nil && d.req.Host.Tabs[k] != id {
		d.req.Host.Tabs = with(d.req.Host.Tabs, k, id)
		d.live.SetHost(d.req.Host)
	}
}

func (d *dialog) table(tables map[string]realtime.PanelTable) {
	if d.live != nil {
		d.req.Host.Tables = tables
		d.live.SetHost(d.req.Host)
	}
}

func (d *dialog) see(st realtime.PanelState) {
	if d.state = st; st.Ended != nil {
		d.live = nil
	}
	if d.uid == "" {
		d.uid = st.TargetUID
	}
	if st.Ended == nil && len(st.Model) > 0 && !d.replaced() {
		d.broken = d.p.Set(d.a.w, st.Model)
		d.drawn = d.broken == nil
	}
	d.a.w.InvalidateLayout()
}

// replaced: another object has the name now.
func (d *dialog) replaced() bool { return d.state.TargetUID != "" && d.state.TargetUID != d.uid }

// lost is what became of what the dialog is about, so that nothing can be sent,
// "" for nothing.
func (d *dialog) lost() string {
	name := "this"
	if t := d.req.Target; t != nil {
		name = t.Name
	}
	switch {
	case d.state.Ended != nil:
		return d.state.Ended.Error()
	case d.replaced():
		return name + " was deleted, and another object has its name now. What you entered stays here, and is not sent to the new one."
	case d.state.Status == realtime.PanelLive && len(d.state.Model) == 0:
		return "The plugin does not offer this for " + name + " any more."
	case d.state.Status == realtime.PanelError:
		return d.state.Message
	case d.broken != nil:
		return "This dialog cannot be read: " + d.broken.Error()
	}
	return ""
}

// shown names the state on screen, for an action. The UID is that of the object
// that the dialog was opened for, whatever has its name now.
func (d *dialog) shown() (services.ActionRequest, bool) {
	r := d.req
	return services.ActionRequest{Plugin: r.Plugin, Slot: r.Slot, Template: r.TemplateID, Context: r.Context, Revision: d.state.Revision, TargetUID: d.uid}, d.live != nil && d.state.Revision != 0 && d.lost() == ""
}

// settleDialog shows the dialog once there is something in it, or it takes long.
func (a *App) settleDialog(w *gui.Window) {
	d := a.dialog
	if d == nil || d.up || d.aside || w.DialogIsVisible() || !d.drawn && d.lost() == "" && a.now().Sub(d.since) < late {
		return
	}
	w.QueueCommand(func(w *gui.Window) {
		if a.dialog == d && !d.up && !d.aside && !w.DialogIsVisible() {
			d.show(w)
		}
	})
}

// dialogPad is around the panel, which leaves a little room by itself.
const dialogPad = 15

func (d *dialog) width(w *gui.Window) float32 {
	width, _ := w.WindowSize()
	return min(d.p.DialogWidth(), float32(width)-16)
}

func (d *dialog) show(w *gui.Window) {
	d.up = true
	c := look.Current()
	focus := d.focus
	if focus == "" {
		focus = dialogClose
	}
	w.Dialog(gui.DialogCfg{
		DialogType: gui.DialogCustom, A11YCfg: gui.A11YCfg{A11YLabel: cmp.Or(d.p.DialogTitle(), d.name)}, FocusID: focus, CustomView: d.view, EscapeDisabled: true,
		Width: d.width(w), Padding: gui.PadAll(dialogPad), Color: c.Bg, ColorBorder: c.Border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(8),
	})
	w.InvalidateLayout()
}

// down takes it off the screen. The keyboard goes back to where it was.
func (d *dialog) down(w *gui.Window) {
	if d.up {
		d.up = false
		w.DialogDismiss()
	}
	w.InvalidateLayout()
}

func (d *dialog) stepAside(w *gui.Window) {
	d.focus, d.aside = w.FocusID(), true
	d.down(w)
}

func (d *dialog) comeBack(w *gui.Window) {
	d.aside = false
	w.InvalidateLayout()
}

// close ends it, with what was typed.
func (d *dialog) close() {
	if d.over {
		return
	}
	d.over = true
	d.down(d.a.w)
	if d.a.dialog == d {
		d.a.dialog = nil
	}
	d.p.Close()
	d.end()
}

// leaveDialog closes the open dialog and does then what the user left it for,
// after a question if something would be lost. While its submit runs it only goes
// out of sight.
func (a *App) leaveDialog(then func()) {
	d := a.dialog
	of := d.p.Dialog()
	switch {
	case d.p.Leaving(): // Escape, once more
		d.p.Stay(a.w)
		return
	case of != nil && of.Running:
		d.hidden = true
		a.dialog = nil
		d.down(a.w)
	case of != nil && of.Dirty():
		d.p.AskToLeave(a.w, func() {
			d.close()
			then()
		})
		return
	default:
		d.close()
	}
	then()
}

const (
	dialogClose = "dialog:close"
	dialogAgain = "dialog:again"
)

func (d *dialog) view(w *gui.Window) gui.View {
	c := look.Current()
	d.p.Width = d.width(w) - 2*dialogPad - 2
	var content []gui.View
	lost := d.lost()
	if lost != "" {
		var again []gui.View
		if d.state.Ended != nil {
			again = append(again, look.Button{ID: dialogAgain, Label: "Try again", Do: func(w *gui.Window) {
				d.open()
				w.InvalidateLayout()
			}}.View(c))
		}
		content = append(content, note("dialog:lost", lost, list.Bad, c, again...))
	} else if d.state.Status == realtime.PanelStale {
		content = append(content, note("dialog:stale", d.state.Message, list.Warn, c))
	}
	// What follows is the plugin's, whatever it says it is.
	if d.req.Plugin != ui.App {
		content = append(content, gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.NewPadding(0, 3, 0, 3), SizeBorder: gui.NoBorder, Content: []gui.View{look.Small("Plugin "+panelview.Plain(d.req.Plugin), c.Muted)}}))
	}
	// What the user may not see any more is kept, and not shown.
	if withdrawn := d.state.Status == realtime.PanelError && len(d.state.Model) == 0; d.drawn && !withdrawn {
		content = append(content, d.p.View(w))
	} else {
		content = append(content, wrappedStrong(d.name, c.Fg, 16))
		if lost == "" {
			content = append(content, look.Small("Loading…", c.Muted))
		}
		content = append(content, gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{
			look.Gap(), look.Button{ID: dialogClose, Label: "Close", Do: func(*gui.Window) { d.a.leaveDialog(func() {}) }}.View(c),
		}}))
	}
	return gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder, Content: content})
}

// behind is the dialog where it was, under a question about it.
func (d *dialog) behind(w *gui.Window) gui.View {
	c := look.Current()
	return gui.Column(gui.ContainerCfg{
		ID: "dialog:behind", Float: true, FloatZIndex: 90, FloatAnchor: gui.FloatMiddleCenter, FloatTieOff: gui.FloatMiddleCenter, Sizing: gui.FixedFit, Width: d.width(w),
		Padding: gui.PadAll(dialogPad), Color: c.Bg, ColorBorder: c.Border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(8), Content: []gui.View{d.view(w)},
	})
}

// sources are what the inputs of a panel offer; d is the dialog it is in, nil
// for none.
func (a *App) sources(d *dialog) tmpl.Sources {
	return tmpl.Sources{
		Namespaces: func() ([]string, bool) {
			ns := a.sh.Snapshot().Namespaces
			return ns.Names, len(ns.Names) > 0
		},
		Objects: func(view map[string]any, changed func()) panelview.Choices {
			return panelview.NewObjects(a.ctx, a.b, view, changed)
		},
		File: func(w *gui.Window, accept []string, most int, done func(string, []byte, error)) {
			if d != nil {
				d.stepAside(w) // the toolkit may show files in a dialog of its own
			}
			filters := []gui.NativeFileFilter{}
			if len(accept) > 0 {
				filters = append(filters, gui.NativeFileFilter{Name: "Files", Extensions: accept})
			}
			w.NativeOpenDialog(gui.NativeOpenDialogCfg{Title: "Choose a file", Filters: filters, OnDone: func(r gui.NativeDialogResult, w *gui.Window) {
				if d != nil {
					d.comeBack(w)
				}
				if r.Status != gui.DialogOK || len(r.Paths) == 0 {
					return
				}
				path := r.Paths[0].Path
				go func() {
					data, err := readFile(path, most)
					w.QueueCommand(func(*gui.Window) { done(filepath.Base(path), data, err) })
				}()
			}})
		},
	}
}

// readFile reads no more than says that a file is too large.
func readFile(path string, most int) ([]byte, error) {
	if at, err := os.Stat(path); err != nil || !at.Mode().IsRegular() {
		return nil, cmp.Or(err, errors.New("it is no regular file"))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, int64(most)+1))
}

// form submits the form that has the keyboard, nil for none.
func (a *App) form() func(*gui.Window) {
	switch {
	case a.sheet != nil:
		return a.sheet.submit()
	case a.dialog != nil && a.dialog.up:
		return a.dialog.p.AtForm(a.w)
	case a.draft != nil:
		return a.draft.submit()
	case a.modal():
		return nil
	}
	if p := a.settingsPanel(); p != nil {
		return p.p.AtForm(a.w)
	}
	if a.page == nil {
		return nil
	}
	if t, ok := a.tab().(*panelTab); ok {
		return t.p.AtForm(a.w)
	}
	return nil
}
