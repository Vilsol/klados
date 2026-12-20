package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/spikes/nativeui/core"
	"github.com/Vilsol/klados/spikes/nativeui/shell"
	sg "github.com/Vilsol/klados/spikes/nativeui/shell/gogui"
)

const listRowH = 26

// listPage is the list spike's table (spikes/nativeui/gogui) as a page:
// a core.Table over the realtime View for the route's kind and the
// selected namespaces, drawn with go-gui's VirtualList. The spike's table
// was a main package welded to its window's state (gui.State[App]); this
// is the same code as a value with its own IDs, so several can live in
// one window.
type listPage struct {
	d     *demo
	route shell.Route
	id    string
	tbl   *core.Table
	rows  core.Rows
	ns    []string

	filter    string
	first     int
	seenMin   int
	lastFocus int
	sel       realtime.ObjectKey
	selIndex  int
	now       time.Time
	page      int
	clickAt   time.Time
}

func newListPage(d *demo, tabID int, r shell.Route) *listPage {
	p := &listPage{d: d, route: r, id: fmt.Sprintf("list:%d", tabID), lastFocus: -1, seenMin: 1 << 62}
	p.ns = slices.Clone(d.app.SelectedNamespaces())
	extra := []string{}
	if r.GVR == "core.v1.pods" {
		extra = append(extra, "Node")
	}
	p.tbl = d.eng.OpenTableIn(r.Context, r.GVR, p.ns, d.sh.Redraw, extra...)
	p.rows.T = p.tbl
	return p
}

func (p *listPage) Close() { p.tbl.Close() }

func (p *listPage) filterID() string { return p.id + "-filter" }

func (p *listPage) View(w *gui.Window) gui.View {
	d := p.d
	c := d.sh.C
	p.now = time.Now()
	if ns := d.app.SelectedNamespaces(); !slices.Equal(ns, p.ns) {
		p.ns = slices.Clone(ns)
		p.tbl.SetNamespaces(p.ns)
		w.ScrollToIndex(p.id, 0)
	}
	_, wh := w.WindowSize()
	page := max((wh-200)/listRowH, 1)
	if p.seenMin < 1<<62 && d.test.listFirst(p) < 0 {
		p.first = p.seenMin
	}
	p.seenMin = 1 << 62
	p.page = page
	p.rows.Frame(p.first, page)
	if fi := w.VirtualListFocusedIndex(p.id); fi != p.lastFocus && fi >= 0 {
		p.lastFocus = fi
		if k, ok := p.tbl.KeyAt(fi); ok {
			p.sel, p.selIndex = k, fi
		}
	}
	d.sh.TextField(p.filterID())
	kind := d.app.KindOf(p.route.Context, p.route.GVR)
	header := make([]gui.View, len(p.tbl.Columns))
	sortID, desc := p.tbl.Sort()
	for i, col := range p.tbl.Columns {
		title := col.Title
		if col.ID == sortID {
			title += map[bool]string{false: " ▲", true: " ▼"}[desc]
		}
		id := col.ID
		header[i] = p.cell(col, p.text(title, c.Muted), func(ctx gui.EventCtx) {
			p.tbl.ToggleSort(id)
			ctx.Window.ScrollToIndex(p.id, 0)
			ctx.Consume()
		})
	}
	status := p.tbl.StatusLine(p.rows.Total)
	if len(p.ns) > 0 {
		status += " · " + strings.Join(p.ns, ", ")
	}
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Padding: gui.PaddingNone,
		Spacing: gui.NoSpacing,
		Content: []gui.View{
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PadAll(8), Spacing: gui.SpacingMedium, VAlign: gui.VAlignMiddle, Content: []gui.View{
				p.bold(kind.Title(), c.Fg),
				gui.Input(gui.InputCfg{
					ID:          p.filterID(),
					Text:        p.filter,
					Placeholder: "Filter by name (/)",
					Width:       320,
					A11YCfg:     gui.A11YCfg{A11YLabel: "Filter " + kind.Title()},
					OnTextChanged: func(s string, ctx gui.EventCtx) {
						p.filter = s
						p.tbl.SetSearch(s)
						ctx.Window.ScrollToIndex(p.id, 0)
					},
					OnEnter: func(ctx gui.EventCtx) { ctx.Window.SetFocus(p.id) },
				}),
				p.text(status, c.Muted),
			}}),
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: listRowH, Color: c.Surface, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, Content: header}),
			gui.VirtualList(gui.VirtualListCfg{
				ID:         p.id,
				ItemCount:  p.rows.Total,
				Sizing:     gui.FillFill,
				Color:      c.Bg,
				SizeBorder: gui.NoBorder,
				OverscanPx: listRowH,
				Padding:    gui.PaddingNone,
				ItemHeight: func(int, float32) float32 { return listRowH },
				ItemView:   func(i int, _ float32) gui.View { return p.row(w, i) },
				OnKeyDown: func(ctx gui.EventCtx) {
					if ctx.Event != nil && ctx.Event.KeyCode == gui.KeyEnter && p.sel.Name != "" {
						p.open(p.sel, false)
						ctx.Consume()
					}
				},
			}),
		},
	})
}

func (p *listPage) text(s string, col gui.Color) gui.View {
	st := gui.CurrentTheme().TextStyleBody
	st.Color, st.Size = col, float32(p.d.app.FontSize())
	return gui.Text(gui.TextCfg{Text: s, TextStyle: st})
}

func (p *listPage) bold(s string, col gui.Color) gui.View {
	st := gui.CurrentTheme().TextStyleTitleSmall
	st.Color = col
	return gui.Text(gui.TextCfg{Text: s, TextStyle: st})
}

func (p *listPage) cell(col core.Column, content gui.View, onClick func(gui.EventCtx)) gui.View {
	cfg := gui.ContainerCfg{
		Sizing:  gui.FixedFill,
		Width:   float32(col.Width),
		Clip:    true,
		Padding: gui.NewPadding(0, 8, 0, 8),
		VAlign:  gui.VAlignMiddle,
		OnClick: onClick,
		Content: []gui.View{content},
	}
	if col.Width == 0 {
		cfg.Sizing, cfg.MinWidth = gui.FillFill, 120
	}
	return gui.Row(cfg)
}

func (p *listPage) open(k realtime.ObjectKey, newTab bool) {
	r := shell.Route{Kind: shell.RouteDetail, Context: p.route.Context, GVR: p.route.GVR, Namespace: k.Namespace, Name: k.Name}
	if newTab {
		p.d.app.OpenTab(r)
	} else {
		p.d.app.Navigate(r)
	}
}

func (p *listPage) row(w *gui.Window, i int) gui.View {
	c := p.d.sh.C
	p.seenMin = min(p.seenMin, i)
	rec := p.rows.At(i)
	if rec == nil {
		return gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: listRowH})
	}
	cells := make([]gui.View, len(p.tbl.Columns))
	for j, col := range p.tbl.Columns {
		cells[j] = p.cell(col, p.text(core.CellText(rec, col, p.now), c.Fg), nil)
	}
	bg := gui.Color{}
	if rec.UID == p.sel.UID {
		bg = c.Accent
		bg.A = 110
	}
	key := realtime.ObjectKey{UID: rec.UID, Namespace: rec.Namespace, Name: rec.Name}
	isPod := p.route.GVR == "core.v1.pods"
	row := gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFixed,
		Height:  listRowH,
		Color:   bg,
		Padding: gui.PaddingNone,
		Spacing: gui.NoSpacing,
		Hover:   gui.HoverStyle{Color: c.SurfaceHover},
		OnClick: func(ctx gui.EventCtx) {
			// go-gui reports no click count: a second click on the
			// selected row within 400 ms opens it.
			if p.sel.UID == key.UID && time.Since(p.clickAt) < 400*time.Millisecond {
				p.open(key, false)
			}
			p.clickAt = time.Now()
			p.sel, p.selIndex, p.lastFocus = key, i, i
			ctx.Window.SetVirtualListFocusedIndex(p.id, i)
			ctx.Window.SetFocus(p.id)
			ctx.Consume()
		},
		Content: cells,
	})
	items := []gui.MenuItemCfg{gui.MenuItemText("open", "Open"), gui.MenuItemText("tab", "Open in New Tab")}
	if isPod {
		items = append(items, gui.MenuItemText("logs", "Logs"), gui.MenuItemText("shell", "Shell"))
	}
	items = append(items, gui.MenuSeparator(), gui.MenuItemText("copy", "Copy Name"), gui.MenuItemText("delete", "Delete…"))
	return gui.ContextMenu(w, gui.ContextMenuCfg{
		Padding: gui.PaddingNone,
		ID:      fmt.Sprintf("%s-menu-%d", p.id, i),
		Items:   items,
		Sizing:  gui.FillFit,
		Action: func(item string, ctx gui.EventCtx) {
			a := p.d.app
			switch item {
			case "open":
				p.open(key, false)
			case "tab":
				p.open(key, true)
			case "logs":
				a.OpenPanelTab(shell.PanelTab{Kind: shell.PanelLogs, Context: p.route.Context, GVR: p.route.GVR, Namespace: key.Namespace, Name: key.Name})
			case "shell":
				p.d.focusPanel(a.OpenPanelTab(shell.PanelTab{Kind: shell.PanelTerminal, Context: p.route.Context, GVR: p.route.GVR, Namespace: key.Namespace, Name: key.Name, Container: "app"}))
			case "copy":
				ctx.Window.SetClipboard(key.Name)
				a.Toast(shell.ToastSuccess, "Copied "+key.Name, "")
			case "delete":
				a.AskConfirm(shell.Confirm{Title: "Delete " + key.Name, Body: fmt.Sprintf("Deletes %s/%s in cluster %s. This cannot be undone. (The spike deletes nothing.)", key.Namespace, key.Name, a.Label(p.route.Context)),
					Action: "Delete", Destructive: true, Run: func() { a.Toast(shell.ToastInfo, "Not deleted: the shell spike never writes", "") }})
			}
		},
		Content: []gui.View{row},
	})
}

var _ sg.Page = (*listPage)(nil)
