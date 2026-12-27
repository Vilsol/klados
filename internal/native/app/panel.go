package app

import (
	"fmt"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/plugins"
)

// bannerSlot is what klados says above the tabs of an object.
const bannerSlot = "detailBanner"

// panelTab is a tab that the renderer of templates draws: a template of
// klados', whose model the panel manager evaluates, or one that klados makes
// itself: what an event says, the events, what is related.
type panelTab struct {
	opened
	tab   detail.Tab
	id    string
	width float32
	of    madeOf
}

// madeOf is all that the page of an event says something of.
type madeOf struct {
	rec, about *realtime.Record
	phase      detail.Phase // of about
	by         *resource.Descriptor
	kinds      bool // what the cluster serves is known
}

func (a *App) openPanel(p *page, tab detail.Tab) *panelTab {
	return a.openPanelIn(plugins.DetailTab, p, tab, fmt.Sprintf("object:%d-%s", p.n, tab.ID))
}

func (a *App) openPanelIn(slot string, p *page, tab detail.Tab, id string) *panelTab {
	o := p.o
	t := &panelTab{tab: tab, id: id}
	t.opened = opened{a: a, ctx: o.Ctx, page: p, about: o.ID, off: t.locked, req: realtime.PanelRequest{
		Plugin: tab.Plugin, Slot: slot, TemplateID: tab.TemplateID(), Context: o.Ref.Context, Target: &realtime.PanelTarget{GVR: o.Ref.GVR, Namespace: o.Ref.Namespace, Name: o.Ref.Name},
	}}
	t.place = t.site()
	t.draws(t.id+"-panel", t.tools(), panelview.Scope{Kind: tab.Plugin + "/" + slot + "/" + tab.ID + " " + o.ID.GVR, Object: o.Ref.Context + "/" + o.ID.Namespace + "/" + o.ID.Name})
	if slot != bannerSlot {
		t.p.Waits = func() bool { return !t.settled() }
	}
	if tab.ID == detail.Events {
		_ = t.p.Set(a.w, detail.Panel(tab.ID, o.Ref)) // klados' own
	}
	return t
}

// rest does no more work until the next View.
func (t *panelTab) rest() {
	if t.tab.Plugin == ui.App && t.tab.ID == detail.Related {
		t.leave() // it reads lists of the namespace
	}
	t.look(t.tab.Depends) // nothing else says when such a tab comes or goes
	t.p.Rest()
}

func (t *panelTab) close() { t.p.Close() }

// locked says why nothing can be changed here.
func (t *panelTab) locked() string {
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
		return t.scrolls(c, message(t.id+"-absent", title+". "+text, false, c, look.Strong(title, c.Fg, look.TextTitle.Set()), para(text, c.Muted)))
	}
	t.look(true)
	if t.tab.ID == detail.Overview && t.tab.Plugin == "" && o.Seen.Record != nil {
		phase, _ := o.About.State(false)
		if of := (madeOf{o.Detail.Record, o.About.Record, phase, o.Detail.Descriptor, t.a.sh.Snapshot().KindsKnown}); of != t.of {
			t.of, t.broken = of, t.p.Set(w, t.a.sh.Event(o))
		}
	}
	_, height := w.WindowSize()
	t.p.Width = t.width - 2*look.PagePad.Px()
	if t.tab.ID == detail.Events || t.tab.ID == detail.Related {
		t.p.High = max(float32(height)-look.Px(280), look.Px(200)) // what is above and below it
	}
	content := []gui.View{t.p.View(w)}
	if t.tab.ID == detail.Overview {
		content = append(content, t.a.fieldsOf(w, c, o, t.p.Width)...)
	}
	if text, again := t.note(); text != "" {
		n := note(t.id+"-note", text, list.Warn, c)
		if again {
			n = note(t.id+"-note", text, list.Bad, c, look.Button{ID: t.id + "-again", Label: "Try again", Do: func(w *gui.Window) {
				t.again()
				w.InvalidateLayout()
			}}.View(c))
		}
		content = append([]gui.View{n}, content...)
	}
	return t.scrolls(c, content...)
}

// panelPad is around the page of the plugins.
const panelPad = 16

func (t *panelTab) scrolls(c *look.Colors, content ...gui.View) gui.View {
	return pageBody(c, t.id, gui.A11YCfg{A11YLabel: t.tab.Label + " of " + t.page.o.Kind + " " + t.page.o.ID.Name}, content)
}

// pageBody is a page that scrolls.
func pageBody(c *look.Colors, id string, says gui.A11YCfg, content []gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFill, Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, Focusable: true, Color: c.Bg, Padding: look.PadAll(look.PagePad), Spacing: look.PageGap.Gap(),
		SizeBorder: gui.NoBorder, Radius: gui.NoRadius, A11YRole: gui.AccessRoleGroup, A11YCfg: says, Content: content,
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
