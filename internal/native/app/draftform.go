package app

import (
	"cmp"
	"context"
	"strconv"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/tmpl"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/manifest"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// createForm is a template of a plugin with a form for new objects of a kind
// (docs/PLUGIN_UI.md 4.11).
type createForm struct{ Plugin, ID, Label string }

type panelOpener func(ctx context.Context, req realtime.PanelRequest, see func(realtime.PanelState)) backend.Panel

// maker is such a form in the dialog of a draft, beside the text. While it
// leads, the text is the YAML that it comes to and cannot be edited; once the
// user edits that, the form changes nothing of it. Creating is the draft's.
type maker struct {
	f      *draft
	of     createForm
	req    realtime.PanelRequest
	ctx    context.Context
	end    context.CancelFunc
	p      *tmpl.Panel
	live   backend.Panel
	state  realtime.PanelState
	draft  *model.Draft
	broken error
	leads  bool
	// put is the text that the form came to last.
	put string
}

// lead has the form that makes the object lead, from its own values if it is
// another one than before.
func (f *draft) lead(w *gui.Window, of createForm) {
	if m := f.maker; m == nil || m.of != of {
		f.unmake()
		f.maker = f.a.openMaker(f, of)
	}
	f.maker.leads = true
	f.text.SetEditable(w, false)
	f.maker.write()
	w.InvalidateLayout()
}

// takeOver gives the text to the user.
func (f *draft) takeOver(w *gui.Window) {
	f.maker.leads = false
	f.text.SetEditable(w, true)
	f.text.Focus(w)
	w.InvalidateLayout()
}

func (f *draft) led() bool { return f.maker != nil && f.maker.leads }

// written: the user changed the text that the form made.
func (f *draft) written() bool {
	return f.m.Unsent() || f.maker != nil && !f.maker.leads && f.m.Session.Doc.Text().String() != f.maker.put
}

func (f *draft) unmake() {
	if m := f.maker; m != nil {
		f.maker = nil
		m.p.Close()
		m.end()
	}
}

func (a *App) openMaker(f *draft, of createForm) *maker {
	m := &maker{f: f, of: of}
	m.ctx, m.end = context.WithCancel(a.ctx)
	id := string(f.id)
	m.req = realtime.PanelRequest{
		Plugin: of.Plugin, Slot: "createForm", TemplateID: of.ID, Context: id, Host: realtime.PanelHost{Namespaces: a.sh.Snapshot().Selected, Locale: a.locale},
		Target: &realtime.PanelTarget{GVR: f.m.Kind().GVR}, Caps: realtime.RendererCaps{Model: "model/1.0", Missing: tmpl.Missing()},
	}
	host := func(change func(*realtime.PanelHost)) {
		if m.live != nil {
			change(&m.req.Host)
			m.live.SetHost(m.req.Host)
		}
	}
	shown := func() (services.ActionRequest, bool) {
		return services.ActionRequest{Plugin: of.Plugin, Slot: m.req.Slot, Template: of.ID, Context: id, Revision: m.state.Revision}, m.live != nil && m.state.Revision != 0
	}
	m.p = tmpl.New(m.ctx, tmpl.Options{
		ID: draftID + "maker", Plugin: of.Plugin, Bare: true, Tell: a.toasts.Tell, Host: panelview.NewHost(a.ctx, a.b, func() string { return a.lockedFor(f.id) }, shown),
		Handlers: tmpl.Handlers{
			External:  a.openLink,
			SelectTab: func(k, id string) { host(func(h *realtime.PanelHost) { h.Tabs = with(h.Tabs, k, id) }) },
			OpenRows: func(k string, rows []string) {
				host(func(h *realtime.PanelHost) { h.Tables = expanded(h.Tables, k, rows) })
			},
			Page: func(k string, page panelview.Page) {
				host(func(h *realtime.PanelHost) { h.Tables = turned(h.Tables, k, page) })
			},
		},
		Input: func(in realtime.PanelInput) {
			if m.live != nil {
				m.live.SetInput(in)
			}
		},
		Sources: a.sources(nil),
	})
	open := a.makerPanel
	if open == nil {
		open = a.b.OpenPanel
	}
	m.live = open(m.ctx, m.req, m.see)
	return m
}

func (m *maker) see(st realtime.PanelState) {
	if m.state = st; st.Ended != nil {
		m.live = nil
	} else if len(st.Model) > 0 {
		m.broken = m.p.Set(m.f.a.w, st.Model)
		m.draft = m.p.Draft()
		m.write()
	}
	m.f.a.w.InvalidateLayout()
}

// write puts what the form comes to into the text.
func (m *maker) write() {
	f := m.f
	if !m.leads || f.maker != m || f.m.Stage != manifest.Writing || m.draft == nil {
		return
	}
	if text := panelview.Or(m.draft.Yaml, ""); text != m.put || f.m.Session.Doc.Text().String() != text {
		m.put = text
		f.m.Put(text)
		f.text.Changed(f.a.w)
		f.text.Recheck(f.a.w)
	}
}

// trouble is why the form makes nothing that can be sent, "" if it does or may
// still.
func (m *maker) trouble() string {
	d := m.draft
	switch {
	case m.state.Ended != nil:
		return m.state.Ended.Error()
	case m.broken != nil:
		return "The form cannot be read: " + m.broken.Error()
	case m.state.Status == realtime.PanelError:
		return m.state.Message
	case d != nil && panelview.Or(d.Error, "") != "":
		return "The form makes no object yet: " + panelview.Plain(string(*d.Error))
	case d != nil && panelview.Or(d.Masked, false):
		return "It holds a value that was typed as a secret, which this client cannot send yet"
	}
	return ""
}

// view is the form, as high as there is room with a height of 0.
func (m *maker) view(w *gui.Window, c *look.Colors, width, height float32) gui.View {
	m.p.Width = width - 2*look.SpaceL.Px() - 2 - look.Px(10) // the scroll bar
	sizing := gui.FixedFixed
	if height == 0 {
		sizing = gui.FixedFill
	}
	return gui.Column(gui.ContainerCfg{
		ID: draftID + "form", Sizing: sizing, Width: width, Height: height, Padding: look.PadAll(look.SpaceL), Spacing: look.DialogGap.Gap(), Scrollable: true, ScrollMode: gui.ScrollVerticalOnly,
		ColorBorder: c.Border, SizeBorder: gui.BorderPx(1), Radius: gui.NoRadius, Clip: true,
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Form of the plugin " + m.of.Plugin},
		Content: []gui.View{look.Small("Form of the plugin "+m.of.Plugin, c.Muted), m.p.View(w)},
	})
}

// formTools are the ways to write the object, and what follows from the one that
// was chosen.
func (f *draft) formTools(about string, tools []gui.View) (string, []gui.View) {
	c := look.Current()
	for i, of := range f.forms {
		leads := f.led() && f.maker.of == of
		label := cmp.Or(panelview.Plain(of.Label), "Form")
		tools = append(tools, look.Button{ID: draftID + "form-" + strconv.Itoa(i), Label: label + " · " + of.Plugin, Says: label + ", a form of the plugin " + of.Plugin, On: leads, Do: func(w *gui.Window) {
			if !leads && f.maker != nil && f.written() {
				f.leaves = func() {}
				f.loses = func(w *gui.Window) { f.lead(w, of) }
				w.SetFocus(draftID + "keep")
				w.InvalidateLayout()
			} else if !leads {
				f.lead(w, of)
			}
		}}.View(c))
	}
	switch {
	case f.led():
		tools = append(tools, look.Button{ID: draftID + "take", Label: "Edit the YAML", Off: f.maker.trouble(), Do: f.takeOver}.View(c))
		about = "The YAML of the new " + f.m.Kind().Kind + " follows the form."
	case f.maker != nil:
		about = "You edit the YAML now, and the form does not change it."
	}
	return about, tools
}

// beside is the form with the text that it makes: beside it, or below in a
// narrow window.
func (f *draft) beside(w *gui.Window, c *look.Colors, width float32) gui.View {
	room, gap := insideOf(width), look.SpaceM
	cfg := gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gap.Gap(), SizeBorder: gui.NoBorder}
	if room < look.Px(640) {
		_, height := f.size(w)
		cfg.Content = []gui.View{f.maker.view(w, c, room, height*0.4), f.framed(c, f.text.View(w))}
		return gui.Column(cfg)
	}
	cfg.Content = []gui.View{f.maker.view(w, c, (room-gap.Px())/2, 0), f.framed(c, f.text.View(w))}
	return gui.Row(cfg)
}
