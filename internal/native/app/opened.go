package app

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/widgets/tmpl"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/plugins"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// opened is a template in the window: klados' own or a plugin's in a tab of an
// object, or a plugin's in any other slot.
type opened struct {
	a   *App
	ctx context.Context
	req realtime.PanelRequest // without a Plugin there is nothing to open
	// page is the one that it is a tab of, nil for any other place, and about the
	// object that it is for, the zero one for none.
	page  *page
	about shell.ObjectID
	place *detail.Site
	// off says why nothing can be changed here.
	off func() string

	p      *tmpl.Panel
	live   backend.Panel // nil until it is opened, and once it ended
	end    context.CancelFunc
	state  realtime.PanelState
	broken error  // the last model cannot be read
	ups    int    // how often the cluster had come up when it was looked at last
	news   func() // after each state, nil for nobody
}

// draws makes its panel, whose IDs begin with id.
func (t *opened) draws(id string, tools tmpl.Tools, memory panelview.Scope) {
	a := t.a
	t.p = tmpl.New(t.ctx, tmpl.Options{
		ID: id, Plugin: t.req.Plugin, Site: t.place, Tools: tools, Said: true, Tell: a.toasts.Tell, Host: panelview.NewHost(a.ctx, a.b, t.off, t.shown), Memory: a.panels.Memory(memory),
		Handlers: tmpl.Handlers{
			Open: func(_ *gui.Window, ref *model.Ref) { a.openRef(ref) }, External: a.openLink, Filter: func(_ *gui.Window, gvr, key, value string) { a.sh.OpenFiltered(gvr, "label:"+key+"="+value) },
			Action: t.do, SelectTab: t.selectTab, OpenRows: t.openRows, Page: t.turn, Text: t.text, Asset: t.asset,
			Reveal: func(secret *model.ValueSecret, copies bool, done func(string, error)) {
				a.reveal(t.ctx, t.shown, secret, copies, done)
			},
		},
		Input: func(in realtime.PanelInput) {
			if t.live != nil {
				t.live.SetInput(in)
			}
		},
		Sources: a.sources(nil),
	})
}

// asset is the file of an image that the plugin brought.
func (t *opened) asset(src string) string {
	rel, ok := strings.CutPrefix(src, "/plugins/"+t.req.Plugin+"/")
	p, known := t.a.plugins.Plugin(t.req.Plugin)
	if !ok || !known || !strings.HasPrefix(rel, "assets/") || !filepath.IsLocal(rel) {
		return ""
	}
	return filepath.Join(p.Dir, rel)
}

// look opens the template at the first look, and tells it since then whether
// anybody looks.
func (t *opened) look(shown bool) {
	if t.state.Ended != nil && t.ups != t.a.added.ups {
		t.again() // it ended for the want of a connection
	}
	t.ups = t.a.added.ups
	host := realtime.PanelHost{Namespaces: t.a.sh.Snapshot().Selected, Locale: t.a.locale, Hidden: !shown, Tabs: t.req.Host.Tabs, Tables: t.req.Host.Tables}
	if t.req.Plugin == "" || t.live != nil && t.req.Host.Hidden == host.Hidden && slices.Equal(t.req.Host.Namespaces, host.Namespaces) || t.live == nil && (!shown || t.state.Ended != nil) {
		return
	}
	t.req.Host = host
	if t.live != nil {
		t.live.SetHost(host)
		return
	}
	ctx, end := context.WithCancel(t.ctx)
	t.live, t.end = t.a.b.OpenPanel(ctx, t.request(), t.see), end
	t.p.Reopened()
}

// leave has klados read nothing more for it, until the next look.
func (t *opened) leave() {
	if t.live != nil {
		t.end()
		t.live = nil
	}
}

func (t *opened) request() realtime.PanelRequest {
	req := t.req
	req.Caps = realtime.RendererCaps{Model: "model/1.0", Missing: tmpl.Missing()}
	return req
}

func (t *opened) see(st realtime.PanelState) {
	if t.state = st; st.Ended != nil {
		t.live = nil
	} else if len(st.Model) > 0 {
		t.broken = t.p.Set(t.a.w, st.Model)
	}
	if t.news != nil {
		t.news()
	}
	t.a.w.InvalidateLayout()
}

// again opens one that ended once more.
func (t *opened) again() { t.state = realtime.PanelState{} }

// shown names the state on screen, for an action.
func (t *opened) shown() (services.ActionRequest, bool) {
	return services.ActionRequest{
		Plugin: t.req.Plugin, Slot: t.req.Slot, Template: t.req.TemplateID, Context: t.req.Context, Revision: t.state.Revision, TargetUID: t.state.TargetUID,
	}, (t.page == nil || t.a.page == t.page) && t.live != nil && t.state.Revision != 0
}

// selectTab asks for the blocks of a tab inside the panel.
func (t *opened) selectTab(k, id string) {
	if t.live == nil || t.req.Host.Tabs[k] == id {
		return
	}
	t.req.Host.Tabs = with(t.req.Host.Tabs, k, id)
	t.live.SetHost(t.req.Host)
}

func (t *opened) openRows(k string, rows []string) { t.table(expanded(t.req.Host.Tables, k, rows)) }

func (t *opened) turn(k string, page panelview.Page) { t.table(turned(t.req.Host.Tables, k, page)) }

func (t *opened) table(tables map[string]realtime.PanelTable) {
	if t.live != nil {
		t.req.Host.Tables = tables
		t.live.SetHost(t.req.Host)
	}
}

// with is what a window chose, by block, with another choice in block k: klados
// has the old one.
func with[T any](all map[string]T, k string, choice T) map[string]T {
	out := map[string]T{}
	maps.Copy(out, all)
	out[k] = choice
	return out
}

func expanded(tables map[string]realtime.PanelTable, k string, rows []string) map[string]realtime.PanelTable {
	t := tables[k]
	t.Expanded = rows
	return with(tables, k, t)
}

func turned(tables map[string]realtime.PanelTable, k string, page panelview.Page) map[string]realtime.PanelTable {
	t := tables[k]
	t.Offset, t.Count, t.Sort, t.Search, t.Again = page.Offset, panelview.PageSize, page.Sort, page.Search, page.Again
	return with(tables, k, t)
}

// text reads a long text of the state on screen.
func (t *opened) text(k string, done func(string, error)) {
	t.a.readText(t.ctx, t.request(), func() uint64 { return t.state.Revision }, k, done)
}

// readText reads one of the state that a panel shows.
func (a *App) readText(ctx context.Context, of realtime.PanelRequest, shown func() uint64, k string, done func(string, error)) {
	revision := shown()
	a.b.PanelText(ctx, services.PanelTextRequest{Plugin: of.Plugin, Slot: of.Slot, Template: of.TemplateID, Context: of.Context, Revision: revision, Key: k}, func(text string, err error) {
		if refusal, ok := errors.AsType[*services.ActionRefusal](err); ok && refusal.Code == services.RefusedRevision && shown() != revision {
			a.readText(ctx, of, shown, k, done) // of the state that came meanwhile
			return
		}
		done(text, err)
	})
}

// reveal reads a value of a Secret of the state that a panel shows, or shows
// meanwhile.
func (a *App) reveal(ctx context.Context, shown func() (services.ActionRequest, bool), secret *model.ValueSecret, copies bool, done func(string, error)) {
	of, _ := shown()
	a.b.RevealSecret(ctx, services.SecretRequest{
		Plugin: of.Plugin, Slot: of.Slot, Template: of.Template, Context: of.Context, Revision: of.Revision, TargetUID: of.TargetUID, Copy: copies,
		Secret: ui.SecretKey{Namespace: panelview.Or(secret.Namespace, ""), Name: panelview.Or(secret.Name, ""), Key: panelview.Or(secret.Key, "")},
	}, func(value string, err error) {
		if refusal, ok := errors.AsType[*services.ActionRefusal](err); ok && refusal.Code == services.RefusedRevision {
			if now, ok := shown(); ok && now.Revision != of.Revision {
				a.reveal(ctx, shown, secret, copies, done)
				return
			}
		}
		done(value, err)
	})
}

func (a *App) openRef(ref *model.Ref) {
	if gvr := panelview.Or(ref.Gvr, ""); gvr != "" && ref.Name != "" {
		a.sh.OpenObject(shell.ObjectID{GVR: gvr, Namespace: panelview.Or(ref.Namespace, ""), Name: ref.Name})
	}
}

func (a *App) tell(w *gui.Window, tone, text, details string) {
	toast := panelview.Toast{Tone: tone, Text: text, Details: details, For: 6 * time.Second}
	if tone == "error" {
		toast.Button, toast.Do = "Copy", func() { w.SetClipboard(strings.TrimSpace(text + "\n" + details)) }
	}
	a.toasts.Tell(w, toast)
}

// do is what an action does by itself, without a change of the cluster.
func (t *opened) do(w *gui.Window, act *model.Action) {
	a, notYet := t.a, func(what string) { t.a.tell(w, "warn", "This preview does not show "+what+" yet", "") }
	switch act.Kind {
	case model.ActionKindOpen:
		if act.Ref != nil {
			a.openRef(act.Ref)
			if panelview.Or(act.In, "") == model.ActionInPage {
				a.sh.SetFull(true)
			}
		}
	case model.ActionKindExternal:
		a.openLink(w, panelview.Or(act.Url, ""))
	case model.ActionKindNavigate:
		if n := act.Navigate; n != nil {
			t.navigate(w, n, notYet)
		}
	case model.ActionKindOpenPanel:
		t.openPanel(w, act, notYet)
	case model.ActionKindDialog:
		a.openDialog(t, act)
	default:
		notYet("this")
	}
}

func (t *opened) navigate(w *gui.Window, n *model.ActionNavigate, notYet func(string)) {
	a := t.a
	if n.Namespaces != nil {
		a.sh.SelectNamespaces(n.Namespaces...)
	}
	switch id := panelview.Or(n.Tab, ""); string(n.To) {
	case "list":
		var words []string
		for _, term := range strings.Split(panelview.Or(n.LabelSelector, ""), ",") {
			if term = strings.TrimSpace(term); term != "" && !strings.ContainsAny(term, " ()") {
				if key, value, not := strings.Cut(term, "!="); not {
					words = append(words, "-label:"+key+"="+value)
				} else {
					words = append(words, "label:"+strings.Replace(term, "==", "=", 1))
				}
			}
		}
		a.sh.OpenFiltered(panelview.Or(n.Gvr, t.about.GVR), strings.Join(append(words, panelview.Or(n.Search, "")), " "))
	case "events":
		a.sh.OpenEvents(panelview.Or(n.Search, ""), len(n.Types) == 1 && n.Types[0] == "Warning")
	case "tab":
		if own := t.req.Plugin + "/" + id; a.page.has(own) || t.page == nil && a.plugins.Known {
			if _, ok := a.plugins.Find(t.req.Plugin, plugins.DetailTab, id); ok {
				id = own
			}
		}
		switch {
		case t.page != nil && a.page.has(id):
			a.choose(w, id)
		case t.page == nil && t.about.Name != "":
			a.chosen[t.about.GVR] = id
			a.sh.OpenObject(t.about)
		default:
			notYet("the tab " + id)
		}
	case "overview":
		a.sh.OpenPlugin(shell.ClusterOverview)
	default:
		a.openPage(t.req.Plugin, panelview.Or(n.Page, ""), id, n.Params)
	}
}

// openPanel shows what the template asks for: of the object on screen in its own tab,
// and of another one in the bottom panel, so that the user stays where they are.
func (t *opened) openPanel(w *gui.Window, act *model.Action, notYet func(string)) {
	a, panel, of := t.a, panelview.Or(act.Panel, ""), t.about
	if ref := cmp.Or(act.Target, act.Ref); ref != nil {
		of = shell.ObjectID{GVR: panelview.Or(ref.Gvr, of.GVR), Namespace: panelview.Or(ref.Namespace, ""), Name: ref.Name}
	}
	id := ""
	switch panel {
	case model.ActionPanelLogs:
		if id = detail.LogsOf(of.GVR); id == "" {
			notYet("the logs of such an object")
			return
		}
	case model.ActionPanelTerminal:
		if id = detail.Terminal; of.GVR != podsGVR {
			notYet("shells of anything but a pod")
			return
		}
	case model.ActionPanelYaml, model.ActionPanelEdit:
		id = detail.YAML
	default:
		a.forward(w, realtime.ObjectRef{Context: t.req.Context, GVR: of.GVR, Namespace: of.Namespace, Name: of.Name}, int(panelview.Or(act.Port, 0)))
		return
	}
	container := panelview.Or(act.Container, "")
	if a.page == nil || of != a.page.o.ID {
		a.showBelow(w, id, realtime.ObjectRef{Context: t.req.Context, GVR: of.GVR, Namespace: of.Namespace, Name: of.Name}, container)
		return
	}
	a.goal = goal{of: of, container: container, edit: panel == model.ActionPanelEdit}
	a.choose(w, id)
	if a.page != nil && len(a.page.tabs) == 0 {
		return // the object is read anew: the tab opens with the goal then
	}
	switch g := a.goal; {
	case a.page == nil || a.page.on != id: // it has no such tab any more
	case g.of != of: // the tab was opened with it
	case g.edit:
		a.editYAML(w)
	case id == detail.Terminal:
		a.term.view.Model.Want(g.container)
	case g.container == "":
	case id == detail.Logs:
		a.logs.view.Model.Show(g.container)
	case id == detail.AggregateLogs: // of all its containers
	}
	a.goal = goal{}
}

// goal is what an openPanel wants of the tab that it opens, and that the user asked for a
// terminal.
type goal struct {
	of        shell.ObjectID
	container string
	edit      bool
}

// takeGoal is that of a page, once.
func (a *App) takeGoal(p *page) goal {
	if a.goal.of != p.o.ID {
		return goal{}
	}
	g := a.goal
	a.goal = goal{}
	return g
}
