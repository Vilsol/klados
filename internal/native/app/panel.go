package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/tmpl"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/shell"
)

const detailTab = "detailTab"

// panelTab is a tab that the renderer of templates draws: a template of
// klados', whose model the panel manager evaluates, or one that klados makes
// itself: the overview, the events, what is related.
type panelTab struct {
	a     *App
	page  *page
	tab   detail.Tab
	id    string
	p     *tmpl.Panel
	width float32

	// Of a template.
	live  backend.Panel // nil until it is opened, and once it ended
	host  realtime.PanelHost
	state realtime.PanelState

	of     madeOf
	broken error // the last model cannot be read
}

// madeOf is all that an overview says something of.
type madeOf struct {
	rec, about *realtime.Record
	phase      detail.Phase // of about
	by         *resource.Descriptor
	kinds      bool // what the cluster serves is known
}

func (a *App) openPanel(p *page, tab detail.Tab) *panelTab {
	o := p.o
	t := &panelTab{a: a, page: p, tab: tab, id: fmt.Sprintf("object:%d-%s", p.n, tab.ID)}
	t.p = tmpl.New(o.Ctx, tmpl.Options{
		ID: t.id + "-panel", Plugin: tab.Plugin, Site: t.site(), Tools: t.tools(), Said: true, Tell: a.toasts.Tell, Host: panelview.NewHost(a.ctx, a.b, t.off, t.shown),
		Memory: a.panels.Memory(panelview.Scope{Kind: tab.Plugin + "/" + detailTab + "/" + tab.ID + " " + o.ID.GVR, Object: o.Ref.Context + "/" + o.ID.Namespace + "/" + o.ID.Name}),
		Handlers: tmpl.Handlers{
			Open: func(_ *gui.Window, ref *model.Ref) { a.openRef(ref) }, External: a.openLink, Filter: func(_ *gui.Window, gvr, key, value string) { a.sh.OpenFiltered(gvr, "label:"+key+"="+value) },
			Action: t.do, SelectTab: t.selectTab, OpenRows: t.openRows, Page: t.turn, Text: t.text,
			Reveal: func(secret *model.ValueSecret, copies bool, done func(string, error)) {
				a.reveal(t.page.o.Ctx, t.shown, secret, copies, done)
			},
		},
		Input: func(in realtime.PanelInput) {
			if t.live != nil {
				t.live.SetInput(in)
			}
		},
		Sources: a.sources(nil),
	})
	if tab.ID == detail.Events || tab.ID == detail.Related {
		_ = t.p.Set(a.w, detail.Panel(tab.ID, o.Ref)) // klados' own
	}
	return t
}

// Slot of a template: opened at the first look, and told since then whether
// anybody looks.
func (t *panelTab) look(shown bool) {
	host := realtime.PanelHost{Namespaces: t.a.sh.Snapshot().Selected, Locale: "en", Hidden: !shown, Tabs: t.host.Tabs, Tables: t.host.Tables}
	if t.tab.Plugin == "" || t.live != nil && t.host.Hidden == host.Hidden || t.live == nil && (!shown || t.state.Ended != nil) {
		return
	}
	t.host = host
	if t.live != nil {
		t.live.SetHost(host)
		return
	}
	t.live = t.a.b.OpenPanel(t.page.o.Ctx, t.request(), t.see)
	t.p.Reopened()
}

func (t *panelTab) request() realtime.PanelRequest {
	ref := t.page.o.Ref
	return realtime.PanelRequest{
		Plugin: t.tab.Plugin, Slot: detailTab, TemplateID: t.tab.ID, Context: ref.Context, Host: t.host,
		Target: &realtime.PanelTarget{GVR: ref.GVR, Namespace: ref.Namespace, Name: ref.Name}, Caps: realtime.RendererCaps{Model: "model/1.0", Missing: tmpl.Missing()},
	}
}

func (t *panelTab) see(st realtime.PanelState) {
	if t.state = st; st.Ended != nil {
		t.live = nil
	} else if len(st.Model) > 0 {
		t.broken = t.p.Set(t.a.w, st.Model)
	}
	t.a.w.InvalidateLayout()
}

// selectTab asks for the blocks of a tab inside the panel.
func (t *panelTab) selectTab(k, id string) {
	if t.live == nil || t.host.Tabs[k] == id {
		return
	}
	t.host.Tabs = with(t.host.Tabs, k, id)
	t.live.SetHost(t.host)
}

func (t *panelTab) openRows(k string, rows []string) { t.table(opened(t.host.Tables, k, rows)) }

func (t *panelTab) turn(k string, page panelview.Page) { t.table(turned(t.host.Tables, k, page)) }

func (t *panelTab) table(tables map[string]realtime.PanelTable) {
	if t.live != nil {
		t.host.Tables = tables
		t.live.SetHost(t.host)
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

func opened(tables map[string]realtime.PanelTable, k string, rows []string) map[string]realtime.PanelTable {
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
func (t *panelTab) text(k string, done func(string, error)) {
	t.a.readText(t.page.o.Ctx, t.request(), func() uint64 { return t.state.Revision }, k, done)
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

// rest does no more work until the next View.
func (t *panelTab) rest() {
	t.look(false)
	t.p.Rest()
}

func (t *panelTab) close() { t.p.Close() }

// shown names the state on screen, for an action.
func (t *panelTab) shown() (services.ActionRequest, bool) {
	return services.ActionRequest{
		Plugin: t.tab.Plugin, Slot: detailTab, Template: t.tab.ID, Context: t.page.o.Ref.Context, Revision: t.state.Revision, TargetUID: t.state.TargetUID,
	}, t.a.page == t.page && t.live != nil && t.state.Revision != 0
}

// off says why nothing can be changed here.
func (t *panelTab) off() string {
	if phase, _ := t.a.sh.PhaseOf(t.page.o); phase == detail.Gone {
		return gone
	}
	return t.a.sh.ReadOnly()
}

// absent is why there is nothing to show of the object, "" if there is or may
// still be something.
func (t *panelTab) absent() (title, text string) {
	o := t.page.o
	phase, message := t.a.sh.PhaseOf(o)
	switch {
	case o.Seen.Record != nil || phase == detail.Loading:
		return "", ""
	case phase == detail.Missing:
		return o.Kind + " " + o.ID.Name + " was not found", "It is not in the cluster, or not any more."
	case phase == detail.Behind:
		return o.Kind + " " + o.ID.Name + " cannot be read now", "The cluster cannot be reached. This appears as soon as it is back."
	}
	return o.Kind + " " + o.ID.Name + " cannot be shown", message
}

// ready says whether there is a model to draw.
func (t *panelTab) ready() bool {
	if t.tab.Plugin != "" {
		return len(t.state.Model) > 0
	}
	return t.page.o.Seen.Record != nil
}

func (t *panelTab) settled() bool {
	if title, _ := t.absent(); title != "" {
		return true
	}
	switch {
	case t.tab.Plugin != "":
		st := t.state.Status
		return t.state.Ended != nil || st == realtime.PanelError || (st == realtime.PanelLive || st == realtime.PanelStale) && (!t.ready() || t.p.Settled())
	case t.tab.ID == detail.Overview:
		return detail.OverviewReady(t.page.o.Detail) && t.p.Settled()
	}
	return t.p.Settled()
}

func (t *panelTab) HasText() bool       { return t.settled() }
func (t *panelTab) FocusID() string     { return t.id }
func (t *panelTab) Focus(w *gui.Window) { w.SetFocus(t.id) }

// Types: in the search of a table or of a long text.
func (t *panelTab) Types(w *gui.Window) bool {
	id := w.FocusID()
	if tool := t.p.Tool(w); tool != nil && tool.Types(w) {
		return true
	}
	return strings.HasPrefix(id, t.id) && (strings.HasSuffix(id, ":search") || strings.HasSuffix(id, ":find") || strings.HasSuffix(id, ":line"))
}

func (t *panelTab) Escape(w *gui.Window) bool {
	tool := t.p.Tool(w)
	return tool != nil && tool.Escape(w)
}

func (t *panelTab) Shortcut(e *gui.Event, w *gui.Window) bool {
	tool := t.p.Tool(w)
	return tool != nil && tool.Shortcut(e, w)
}

// panelGrabs says whether all keys are those of a shell in a panel.
func (a *App) panelGrabs(w *gui.Window) bool {
	t, ok := a.tab().(*panelTab)
	if !ok {
		return false
	}
	shell, ok := t.p.Tool(w).(shellTool)
	return ok && shell.Grabs(w)
}

// View is the tab, which scrolls.
func (t *panelTab) View(w *gui.Window) gui.View {
	c, o := look.Current(), t.page.o
	if title, text := t.absent(); title != "" {
		return t.scrolls(c, message(t.id+"-absent", title+". "+text, false, c, look.Strong(title, c.Fg, 16), para(text, c.Muted)))
	}
	t.look(true)
	if t.tab.ID == detail.Overview && o.Seen.Record != nil {
		phase, _ := o.About.State(false)
		if of := (madeOf{o.Detail.Record, o.About.Record, phase, o.Detail.Descriptor, t.a.sh.Snapshot().KindsKnown}); of != t.of {
			t.of, t.broken = of, t.p.Set(w, t.a.sh.Overview(o))
		}
	}
	_, height := w.WindowSize()
	t.p.Width = t.width - 2*panelPad
	if t.tab.ID == detail.Events || t.tab.ID == detail.Related {
		t.p.High = max(float32(height)-250, 200)
	}
	content := []gui.View{t.p.View(w)}
	if text, again := t.note(); text != "" {
		n := note(t.id+"-note", text, list.Warn, c)
		if again {
			n = note(t.id+"-note", text, list.Bad, c, look.Button{ID: t.id + "-again", Label: "Try again", Do: func(w *gui.Window) {
				t.state = realtime.PanelState{}
				w.InvalidateLayout()
			}}.View(c))
		}
		content = append([]gui.View{n}, content...)
	}
	return t.scrolls(c, content...)
}

const panelPad = 16

func (t *panelTab) scrolls(c *look.Colors, content ...gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{
		ID: t.id, Sizing: gui.FillFill, Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, Focusable: true, Color: c.Bg, Padding: gui.PadAll(panelPad), Spacing: gui.SpacingPx(12),
		SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: t.tab.Label + " of " + t.page.o.Kind + " " + t.page.o.ID.Name}, Content: content,
	})
}

// note is what is wrong with the panel, and whether only the user can help.
func (t *panelTab) note() (string, bool) {
	switch {
	case t.state.Ended != nil:
		return t.state.Ended.Error(), true
	case t.broken != nil:
		return "This view cannot be read: " + t.broken.Error(), false
	case t.state.Status == realtime.PanelStale, t.state.Status == realtime.PanelError:
		if phase, _ := t.a.sh.PhaseOf(t.page.o); phase == detail.Live || !t.ready() {
			return t.state.Message, false
		} // else the page says so already
	}
	return "", false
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
func (t *panelTab) do(w *gui.Window, act *model.Action) {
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

func (t *panelTab) navigate(w *gui.Window, n *model.ActionNavigate, notYet func(string)) {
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
		a.sh.OpenFiltered(panelview.Or(n.Gvr, t.page.o.ID.GVR), strings.Join(append(words, panelview.Or(n.Search, "")), " "))
	case "events":
		a.sh.OpenKind("core.v1.events")
	case "tab":
		if a.page.has(id) {
			a.choose(w, id)
		} else {
			notYet("the tab " + id)
		}
	case "overview":
		notYet("the overview of a cluster")
	default:
		notYet("the pages of plugins")
	}
}

// openPanel goes to the tab of an object that has what the template asks for:
// the window has no other place for it.
func (t *panelTab) openPanel(w *gui.Window, act *model.Action, notYet func(string)) {
	a, panel, of := t.a, panelview.Or(act.Panel, ""), t.page.o.ID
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
		notYet("port-forwards")
		return
	}
	a.goal = goal{of: of, container: panelview.Or(act.Container, ""), edit: panel == model.ActionPanelEdit}
	if of != t.page.o.ID {
		a.chosen[of.GVR] = id
		a.sh.OpenObject(of)
		return
	}
	a.choose(w, id)
	switch g := a.goal; {
	case g.of != of: // the tab was opened with it
	case g.edit:
		a.editYAML(w)
	case g.container == "":
	case id == detail.Logs:
		a.logs.view.Model.Show(g.container)
	case id == detail.AggregateLogs: // of all its containers
	case id == detail.Terminal:
		a.term.view.Model.Choose(g.container)
	}
	a.goal = goal{}
}

// goal is what an openPanel wants of the tab that it opens.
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
