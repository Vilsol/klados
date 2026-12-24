package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/spikes/nativeui/core"
	"github.com/Vilsol/klados/spikes/nativeui/editor"
	"github.com/Vilsol/klados/spikes/nativeui/editor/demo/objedit"
	egui "github.com/Vilsol/klados/spikes/nativeui/editor/gogui"
	"github.com/Vilsol/klados/spikes/nativeui/shell"
	"github.com/Vilsol/klados/spikes/pluginui/gogui/render"
	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

// detailPage is the drawer/detail view: Overview from the live object
// watch, YAML in the editor widget (spikes/nativeui/editor, read from the
// API server through objedit as the editor spike does), and, for
// Deployments, the hello-plugin's detail tab template rendered by the
// plugin UI spike's go-gui renderer over the live object.
type detailPage struct {
	d     *demo
	route shell.Route
	id    string
	pane  *core.ObjectPane
	tab   string

	obj     *objedit.Object
	objErr  string
	sess    *editor.Session
	ed      *egui.Editor
	readAt  time.Time
	srcVer  uint64
	lastVer uint64
	moved   bool

	plug    *tmpl.Compiled
	views   *viewSource
	evalDur time.Duration
}

func newDetailPage(d *demo, tabID int, r shell.Route) *detailPage {
	p := &detailPage{d: d, route: r, id: fmt.Sprintf("detail:%d", tabID), tab: firstNonEmpty(d.initialTab[r.Path()], "overview")}
	pane, err := d.eng.OpenObjectIn(r.Context, r.GVR, realtime.ObjectKey{Namespace: r.Namespace, Name: r.Name}, d.sh.Redraw)
	if err != nil {
		p.objErr = err.Error()
	}
	p.pane = pane
	if r.GVR == "apps.v1.deployments" && d.hello != nil {
		p.plug = d.hello
		p.views = &viewSource{d: d, ctx: r.Context, tables: map[string]*core.Table{}}
	}
	return p
}

func (p *detailPage) Close() {
	if p.pane != nil {
		p.pane.Close()
	}
	if p.views != nil {
		p.views.close()
	}
}

// loadYAML reads the object from the API server (never the realtime
// cache) into the editor, the first time the YAML tab shows and on Reload.
func (p *detailPage) loadYAML() {
	be := objedit.Klados{Resources: p.d.eng.Deps().Resource, Schemas: p.d.eng.Deps().Schema, Context: p.route.Context}
	kind := p.d.app.KindOf(p.route.Context, p.route.GVR).Kind
	o, err := objedit.Open(be, p.route.GVR, kind, p.route.Namespace, p.route.Name)
	if err != nil {
		p.objErr = err.Error()
		return
	}
	p.obj, p.objErr = o, ""
	text := o.YAML(nil)
	if p.sess == nil {
		p.sess = editor.NewSession(text)
		colors := egui.DarkColors
		if !p.d.app.Theme.Dark {
			colors = lightEditorColors
		}
		p.ed = egui.New(p.sess, egui.Options{ID: p.id + "-yaml", ReadOnly: true, FontSize: float32(p.d.app.FontSize()), Colors: &colors})
	} else {
		p.sess.Doc.SetText(text, "reload")
		p.ed.Invalidate()
	}
	p.readAt = time.Now()
	p.srcVer = p.lastVer
	p.moved = false
}

func (p *detailPage) View(w *gui.Window) gui.View {
	d := p.d
	c := d.sh.C
	var raw []byte
	if p.pane != nil {
		raw, p.lastVer = p.pane.Raw()
	}
	if p.sess != nil && p.lastVer != p.srcVer {
		p.moved = true
	}
	var obj map[string]any
	if raw != nil {
		_ = json.Unmarshal(raw, &obj)
	}
	kind := d.app.KindOf(p.route.Context, p.route.GVR)
	actions := []gui.View{}
	if p.route.GVR == "core.v1.pods" {
		pt := shell.PanelTab{Context: p.route.Context, GVR: p.route.GVR, Namespace: p.route.Namespace, Name: p.route.Name}
		actions = append(actions,
			d.button(p.id+"-logs", "Logs", "Open the pod's logs in the bottom panel", func() { pt.Kind = shell.PanelLogs; d.app.OpenPanelTab(pt) }),
			d.button(p.id+"-shell", "Shell", "Open a shell in the pod in the bottom panel", func() {
				pt.Kind, pt.Container = shell.PanelTerminal, "app"
				d.focusPanel(d.app.OpenPanelTab(pt))
			}))
	}
	actions = append(actions, d.button(p.id+"-back", "Back to list", "Escape", func() {
		d.app.Navigate(shell.Route{Kind: shell.RouteList, Context: p.route.Context, GVR: p.route.GVR})
	}))
	items := []gui.TabItemCfg{
		{ID: "overview", Label: "Overview", Content: []gui.View{p.overview(obj)}},
		{ID: "yaml", Label: "YAML", Content: []gui.View{p.yamlTab(w)}},
	}
	if p.plug != nil {
		items = append(items, gui.TabItemCfg{ID: "plugin", Label: "Hello (plugin)", Content: []gui.View{p.pluginTab(w, obj)}})
	}
	if p.tab == "yaml" && p.sess == nil && p.objErr == "" {
		p.loadYAML()
	}
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Padding: gui.PadAll(12),
		Spacing: gui.SpacingSmall,
		Content: []gui.View{
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingMedium, VAlign: gui.VAlignMiddle, Content: append([]gui.View{
				d.title(p.route.Name), d.muted(kind.Kind + " · " + firstNonEmpty(p.route.Namespace, "cluster-scoped")),
				gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone}),
			}, actions...)}),
			gui.TabControl(gui.TabControlCfg{
				ID:       p.id + "-tabs",
				Selected: p.tab,
				Items:    items,
				OnSelect: func(id string, ctx gui.EventCtx) { p.tab = id; ctx.Window.UpdateWindow() },
				Color:    c.Bg,
			}),
		},
	})
}

func (p *detailPage) overview(obj map[string]any) gui.View {
	d := p.d
	if obj == nil {
		msg := "Loading…"
		if p.objErr != "" {
			msg = p.objErr
		}
		return d.muted(msg)
	}
	md, _ := obj["metadata"].(map[string]any)
	rows := []gui.View{
		d.kv("Name", str(md["name"])), d.kv("Namespace", str(md["namespace"])), d.kv("UID", str(md["uid"])),
		d.kv("Created", str(md["creationTimestamp"])), d.kv("Resource version", str(md["resourceVersion"])),
	}
	if labels, ok := md["labels"].(map[string]any); ok {
		keys := make([]string, 0, len(labels))
		for k := range labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b []string
		for _, k := range keys {
			b = append(b, k+"="+str(labels[k]))
		}
		rows = append(rows, d.kv("Labels", strings.Join(b, ", ")))
	}
	if st, ok := obj["status"].(map[string]any); ok {
		for _, k := range []string{"phase", "podIP", "hostIP", "replicas", "readyReplicas", "availableReplicas"} {
			if v, ok := st[k]; ok {
				rows = append(rows, d.kv("status."+k, str(v)))
			}
		}
	}
	if spec, ok := obj["spec"].(map[string]any); ok {
		if n, ok := spec["nodeName"]; ok {
			rows = append(rows, d.kv("Node", str(n)))
		}
		if cs, ok := spec["containers"].([]any); ok {
			var names []string
			for _, x := range cs {
				if m, ok := x.(map[string]any); ok {
					names = append(names, str(m["name"])+" ("+str(m["image"])+")")
				}
			}
			rows = append(rows, d.kv("Containers", strings.Join(names, ", ")))
		}
	}
	return gui.Column(gui.ContainerCfg{ID: p.id + "-overview", Sizing: gui.FillFill, Scrollable: true, Padding: gui.PadAll(8), Spacing: gui.SpacingSmall, Content: rows})
}

func str(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		if t == float64(int64(t)) {
			return fmt.Sprint(int64(t))
		}
	}
	return fmt.Sprint(v)
}

func (p *detailPage) yamlTab(w *gui.Window) gui.View {
	d := p.d
	if p.objErr != "" && p.ed == nil {
		return d.muted(p.objErr)
	}
	if p.ed == nil {
		return d.muted("Loading…")
	}
	d.sh.TextField(p.ed.ID())
	note := fmt.Sprintf("Read from the API server %s ago · %d lines · read-only", time.Since(p.readAt).Round(time.Second), p.sess.Doc.Text().Lines())
	bar := []gui.View{d.muted(note)}
	if p.moved {
		bar = append(bar, d.badge("changed at the source", d.sh.C.Warning))
	}
	bar = append(bar, d.button(p.id+"-reload", "Reload", "Read the object again", p.loadYAML))
	return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.SpacingSmall, Content: []gui.View{
		gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingMedium, VAlign: gui.VAlignMiddle, Content: bar}),
		p.ed.View(w),
	}})
}

// pluginTab evaluates the template over the live object every frame it
// shows (a few hundred microseconds; the evaluation time is in the tab).
func (p *detailPage) pluginTab(w *gui.Window, obj map[string]any) gui.View {
	d := p.d
	if obj == nil {
		return d.muted("Loading…")
	}
	start := time.Now()
	env := &tmpl.Env{Object: obj, Views: p.views, Host: tmpl.Host{
		Cluster: d.app.Label(p.route.Context), ReadOnly: d.app.Prefs.ReadOnly, Now: time.Now(),
		Namespaces: d.app.SelectedNamespaces(), Plugin: p.plug.Plugin, Version: "0.1.0",
	}}
	v, diags := p.plug.Evaluate(env)
	p.evalDur = time.Since(start)
	opt := render.Options{
		OnOpen: func(ref tmpl.VRef) {
			d.app.OpenTab(shell.Route{Kind: shell.RouteDetail, Context: p.route.Context, GVR: ref.GVR, Namespace: ref.Namespace, Name: ref.Name})
		},
		OnCommand: func(a tmpl.VAction) error {
			return fmt.Errorf("the shell spike sends no plugin commands (%s)", a.Command)
		},
	}
	foot := fmt.Sprintf("hello-plugin template, evaluated in %.2f ms", float64(p.evalDur.Microseconds())/1000)
	if len(diags) > 0 {
		foot += fmt.Sprintf(" · %d diagnostics: %s", len(diags), diags[0].Err)
	}
	return gui.Column(gui.ContainerCfg{ID: p.id + "-plugin", Sizing: gui.FillFill, Scrollable: true, Padding: gui.PadAll(8), Spacing: gui.SpacingSmall, Content: []gui.View{
		render.Content(w, v, opt), d.muted(foot),
	}})
}

// viewSource answers a template's view tables from realtime Views, as
// the product's host would (the gallery answers from fixtures).
type viewSource struct {
	d      *demo
	ctx    string
	tables map[string]*core.Table
}

func (v *viewSource) Query(q tmpl.ViewQuery) ([]map[string]any, int, error) {
	key := q.GVR + "|" + strings.Join(q.Namespaces, ",")
	t, ok := v.tables[key]
	if !ok {
		t = v.d.eng.OpenTableIn(v.ctx, q.GVR, slices.Clone(q.Namespaces), v.d.sh.Redraw)
		v.tables[key] = t
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	win := t.Window(0, limit)
	rows := make([]map[string]any, 0, len(win.Records))
	for _, rec := range win.Records {
		var m map[string]any
		if rec.Object.None() || json.Unmarshal(rec.Object.JSON(), &m) != nil {
			continue
		}
		if q.Filter != nil {
			ok, err := q.Filter.Eval(m)
			if err != nil {
				return nil, 0, err
			}
			if b, _ := ok.(bool); !b {
				continue
			}
		}
		rows = append(rows, m)
	}
	return rows, win.Total, nil
}

func (v *viewSource) close() {
	for _, t := range v.tables {
		t.Close()
	}
}

// lightEditorColors are the editor's colours on the light theme (the
// editor spike only shipped dark ones; One Light's token colours).
var lightEditorColors = egui.Colors{
	Bg: gui.Hex(0xffffff), Fg: gui.Hex(0x0f172a), Muted: gui.Hex(0x64748b), Surface: gui.Hex(0xf8fafc), Border: gui.Hex(0xe2e8f0),
	Accent: gui.Hex(0x3b82f6), Selection: gui.RGBA(59, 130, 246, 60), ActiveLine: gui.RGBA(241, 245, 249, 255),
	Error: gui.Hex(0xdc2626), Warning: gui.Hex(0xca8a04), Match: gui.RGBA(250, 204, 21, 80), MatchCurrent: gui.RGBA(250, 204, 21, 160),
	Key: gui.Hex(0xe45649), String: gui.Hex(0x50a14f), Number: gui.Hex(0x986801), Atom: gui.Hex(0x986801),
	Comment: gui.Hex(0xa0a1a7), Punct: gui.Hex(0x383a42), Meta: gui.Hex(0x0184bc), Block: gui.Hex(0x383a42),
}
