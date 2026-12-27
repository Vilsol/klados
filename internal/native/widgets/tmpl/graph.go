package tmpl

import (
	"fmt"
	"slices"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

func init() {
	Register("graph", func(at Place, b *panelview.Block) gui.View { return at.graph(b.Key, b.V.(*model.BlockGraph)) })
}

// graphed is a graph of the panel. Its lines are drawn again only when they look
// different: 1,000 of them are most of what the largest graph costs.
type graphed struct {
	panelview.GraphState
	is      look.Drawing
	drawn   drawnLines
	version uint64
}

type drawnLines struct {
	first          *model.GraphEdge
	count, focused int
	c              *look.Colors
	raised         bool
}

// maxCurves is how many curves a canvas gets: the toolkit drops one with more than
// 200,000 triangles of a colour, which 2,000 long curves can have.
const maxCurves = 500

// maxEdgeLabel is how much there is room for of the words of a line, in letters.
const maxEdgeLabel = 20

// graph draws what klados laid out (PLUGIN_UI.md 4.7.5): lines on a canvas and
// boxes over them, or, if the user wants it, a list of the nodes with their lines.
func (at Place) graph(k string, d *model.BlockGraph) gui.View {
	g := d.Graph
	if g == nil || len(g.Nodes) == 0 {
		return at.column(look.SpaceM, at.empty(d.Empty)...)
	}
	p, id := at.Panel, at.ID(k)
	s := p.graphs[k]
	if s == nil {
		s = &graphed{is: look.NewDrawing()}
		p.graphs[k] = s
	}
	toggle := look.Button{ID: id + ":list", Label: "As a list", Says: "As a list", On: s.List, Do: func(w *gui.Window) {
		s.List = !s.List
		w.InvalidateLayout()
	}}.View(at.Colors)
	if s.List {
		return at.column(look.SpaceS, at.wrap(look.SpaceS, toggle), at.nodes(id, g))
	}
	return at.column(look.SpaceS, at.wrap(look.SpaceS, toggle), at.drawing(id, d, s))
}

func (at Place) drawing(id string, d *model.BlockGraph, s *graphed) gui.View {
	g, c := d.Graph, at.Colors
	names := memo(at, d, "names", func() []string {
		return panelview.Names(len(g.Nodes), func(i int) string { return string(g.Nodes[i].K) })
	})
	box := func(i int) string { return id + ":n:" + names[i] }
	focused, stop := at.stops(id+":n:", names, &s.Stop)
	onward, back, down, up := gui.KeyRight, gui.KeyLeft, gui.KeyDown, gui.KeyUp
	if g.Layout == model.GraphLayoutLayeredTb {
		onward, back, down, up = down, up, onward, back
	}
	keys := func(i int) func(gui.EventCtx) {
		return func(ctx gui.EventCtx) {
			var to int
			switch ctx.Event.KeyCode {
			case onward:
				to = panelview.Along(g, i, true)
			case back:
				to = panelview.Along(g, i, false)
			case down:
				to = min(i+1, len(names)-1)
			case up:
				to = max(i-1, 0)
			case gui.KeyHome:
				to = 0
			case gui.KeyEnd:
				to = len(names) - 1
			default:
				return
			}
			ctx.Consume()
			ctx.Window.SetFocus(box(to))
			ctx.Window.InvalidateLayout()
		}
	}
	lines := drawnLines{count: len(g.Edges), focused: focused, c: c, raised: at.Raised}
	if len(g.Edges) > 0 {
		lines.first = &g.Edges[0]
	}
	if s.version == 0 || s.drawn != lines {
		s.drawn, s.version = lines, s.version+1
	}
	width, height := float32(g.Width)*look.Scale(), float32(g.Height)*look.Scale()
	content := make([]gui.View, 0, len(names)+1)
	canvas := func(what string, draw func(*gui.DrawContext)) {
		content = append(content, gui.DrawCanvas(gui.DrawCanvasCfg{ID: id + ":" + what, Version: s.is.Version(s.version), Sizing: gui.FixedFixed, Width: width, Height: height, OnDraw: draw}))
	}
	for from := 0; from < len(g.Edges); {
		to, curves := from, 0
		for to < len(g.Edges) && (to == from || curves+len(g.Edges[to].Path)/6 <= maxCurves) {
			curves += len(g.Edges[to].Path) / 6
			to++
		}
		some := g.Edges[from:to]
		canvas(fmt.Sprint("lines-", from), func(dc *gui.DrawContext) { at.edges(dc, some, focused) })
		from = to
	}
	canvas("words", func(dc *gui.DrawContext) { at.edgeWords(dc, g.Edges) })
	for i := range g.Nodes {
		content = append(content, at.node(box(i), g, i, i == stop, keys(i)))
	}
	return gui.Column(gui.ContainerCfg{
		ID: id + ":graph", Sizing: gui.FillFit, MaxHeight: at.tall(), Scrollable: true, ScrollMode: gui.ScrollBoth, Clip: true, Color: gui.ColorTransparent, ColorBorder: c.Border, SizeBorder: look.TableBorder.Border(), Radius: look.TableRadius.Radius(), Padding: gui.PaddingNone,
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Graph"},
		Content: []gui.View{gui.Canvas(bare(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: width, Height: height, Content: content}))},
	})
}

// stops keeps the keyboard at the part that it was at, or moves it to the one in
// its place: names are those of parts whose IDs begin with prefix. focused is the
// place of the one with the keyboard, -1 for none, stop that of Tab's.
func (at Place) stops(prefix string, names []string, s *panelview.Stop) (focused, stop int) {
	focused = -1
	if name, in := strings.CutPrefix(at.Window.FocusID(), prefix); in {
		if focused = slices.Index(names, name); focused >= 0 {
			s.Name, s.Index = name, focused
		} else if len(names) > 0 {
			next := prefix + names[min(s.Index, len(names)-1)]
			at.Window.QueueCommand(func(w *gui.Window) {
				w.SetFocus(next)
				w.InvalidateLayout()
			})
		}
	}
	return focused, s.At(names)
}

// edges draws lines, those of the node with the keyboard in the accent colour.
func (at Place) edges(dc *gui.DrawContext, edges []model.GraphEdge, focused int) {
	c, k := at.Colors, look.Scale() // the layout is made for the usual text size
	on := func(v int) float32 { return float32(v) * k }
	for _, e := range edges {
		color, path := c.Muted, e.Path
		if focused >= 0 && (e.From == focused || e.To == focused) {
			color = c.Accent
		}
		for i := 2; i+5 < len(path); i += 6 {
			dc.CubicBezier(on(path[i-2]), on(path[i-1]), on(path[i]), on(path[i+1]), on(path[i+2]), on(path[i+3]), on(path[i+4]), on(path[i+5]), color, 1.25)
		}
		head := panelview.Arrow(path)
		for i := range head {
			head[i] *= k
		}
		dc.FilledPolygon(head[:], color)
	}
}

func (at Place) edgeWords(dc *gui.DrawContext, edges []model.GraphEdge) {
	c := at.Colors
	ground, style := c.Bg, at.style(Ink{Size: small() - 1})
	if at.Raised {
		ground = c.Surface
	}
	for _, e := range edges {
		if e.Label == nil || len(e.At) != 2 {
			continue
		}
		text := panelview.Clean(*e.Label)
		if r := []rune(text); len(r) > maxEdgeLabel {
			text = string(r[:maxEdgeLabel-1]) + "…"
		}
		w, h := dc.TextWidth(text, style), dc.FontHeight(style)
		x, y := float32(e.At[0])*look.Scale()-w/2, float32(e.At[1])*look.Scale()-h/2
		dc.FilledRect(x-2, y, w+4, h, ground)
		dc.Text(x, y, text, style)
	}
}

// node is the box of node i.
func (at Place) node(id string, g *model.Graph, i int, stop bool, keys func(gui.EventCtx)) gui.View {
	c, n := at.Colors, &g.Nodes[i]
	k := look.Scale()
	width, height, tone := float32(g.BoxWidth)*k, float32(g.BoxHeight)*k, string(panelview.Or(n.Tone, ""))
	badge, group, detail := valueOf(n.Badge), panelview.Or(n.Group, ""), panelview.Clean(panelview.Or(n.Detail, ""))
	cfg := bare(gui.ContainerCfg{
		ID: id, Sizing: gui.FixedFixed, X: float32(n.X) * k, Y: float32(n.Y) * k, Width: width, Height: height, Clip: true, Color: c.Bg, ColorBorder: c.Muted.WithOpacity(0.5), SizeBorder: gui.BorderPx(1), Radius: look.BadgeRadius.Radius(),
		Focusable: true, FocusSkip: !stop, ClickOnEnter: true, OnKeyDown: keys, AmendLayout: at.reached(id), VAlign: gui.VAlignMiddle, Spacing: look.SpaceM.Gap(),
		A11YRole: gui.AccessRoleImage, A11YCfg: gui.A11YCfg{A11YLabel: panelview.Clean(strings.Join(strings.Fields(group+" "+n.Label+" "+panelview.ValueText(badge)), " ")), A11YDescription: detail},
	})
	if at.refLeads(n.Ref) {
		cfg.A11YRole, cfg.Hover = gui.AccessRoleLink, gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorPointingHand}
		cfg.OnClick = func(ctx gui.EventCtx) {
			ctx.Consume()
			at.Handlers().Open(ctx.Window, n.Ref)
		}
	}
	strip := gui.ColorTransparent
	if tone != "" {
		strip = at.solid(tone)
	}
	room := width - look.Px(4) - 2*look.SpaceM.Px() - 2
	var above []gui.View
	if group != "" || badge != nil {
		beside := float32(0)
		if badge != nil {
			in := at.In(room * 0.6)
			in.Ink, in.Short = Ink{Size: small()}, true
			beside = min(in.natural(badge)+1, in.Width)
			above = append(above, look.Gap(), mute{in.In(beside).Value(id+":b", badge, n.Label)})
		}
		above = append([]gui.View{at.In(max(room-beside-look.SpaceS.Px(), 1)).Silent(group, Ink{Size: small() - 1, Color: c.Muted}, false)}, above...)
	}
	cfg.Content = []gui.View{
		gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: look.Px(4), Height: height - 2, Color: strip, Radius: gui.RadiusPx(look.Px(2))})),
		gui.Column(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: room, Content: []gui.View{
			gui.Row(bare(gui.ContainerCfg{VAlign: gui.VAlignMiddle, Content: above})),
			at.In(room).Silent(look.CutMiddle(at.Window, panelview.Clean(panelview.Head(n.Label, maxTitle)), small(), true, room), Ink{Bold: true}, false),
		}})),
	}
	return at.Tip(id, or(detail, at.whole(n.Label, Ink{Size: small(), Bold: true}, room)), gui.Row(cfg))
}

// reached marks the box that has the keyboard, and brings it into sight.
func (at Place) reached(id string) func(gui.EventCtx) {
	mark := at.inline(id)
	return func(ctx gui.EventCtx) {
		if mark(ctx); ctx.Window.IsFocus(id) {
			at.Panel.sight(ctx)
		}
	}
}

// whole is a text that Line would cut in that room, or "".
func (at Place) whole(text string, k Ink, room float32) string {
	if at.In(room).cutShort(text, k) {
		return panelview.Clean(panelview.Head(text, maxTitle))
	}
	return ""
}

// nodes is a graph as a list: each node with the lines that leave it.
func (at Place) nodes(id string, g *model.Graph) gui.View {
	muted := Ink{Size: small(), Color: at.Colors.Muted}
	leaving := make([][]gui.View, len(g.Nodes))
	in := at.In(at.Width - look.SpaceXL.Px())
	for _, e := range g.Edges {
		to := &g.Nodes[e.To]
		leaving[e.From] = append(leaving[e.From], in.group(gui.ContainerCfg{A11YRole: gui.AccessRoleListItem},
			in.Text("→ "+strings.TrimSpace(panelview.Or(to.Group, "")+" "+to.Label)+suffix(": ", panelview.Or(e.Label, "")), muted)))
	}
	rows := at.parts(id, len(g.Nodes), -1, look.SpaceS, func(i int) []gui.View {
		n, key := &g.Nodes[i], id+":l:"+string(g.Nodes[i].K)
		var title []gui.View
		room := at.Width
		if group := panelview.Or(n.Group, ""); group != "" {
			title, room = append(title, at.Line(group, muted, "")), room-at.width(group, at.style(muted))-look.SpaceM.Px()
		}
		badge := valueOf(n.Badge)
		beside := at.natural(badge)
		name := at.In(max(room-beside-look.SpaceM.Px(), room/2))
		if n.Ref == nil {
			title = append(title, name.sized(min(name.Width, at.width(n.Label, at.style(Ink{Bold: true}))+1), name.Text(n.Label, Ink{Bold: true})))
		} else {
			title = append(title, name.titled(key, n.Label, n.Ref, Ink{Bold: true}))
		}
		if badge != nil {
			title = append(title, at.In(max(beside+1, 1)).Value(key+":v", badge, n.Label))
		}
		parts := []gui.View{at.wrap(look.SpaceM, title...)}
		if detail := panelview.Or(n.Detail, ""); detail != "" {
			parts = append(parts, at.Text(detail, muted))
		}
		if len(leaving[i]) > 0 {
			parts = append(parts, gui.Row(bare(gui.ContainerCfg{Padding: gui.NewPadding(0, 0, 0, look.SpaceXL.Px()), Content: []gui.View{in.listOf(leaving[i]...)}})))
		}
		return []gui.View{at.group(gui.ContainerCfg{A11YRole: gui.AccessRoleListItem, Padding: gui.NewPadding(0, 0, look.SpaceS.Px(), 0)}, parts...)}
	})
	return at.listOf(rows...)
}

func suffix(before, s string) string {
	if s == "" {
		return ""
	}
	return before + s
}

// mute is a view of which a screen reader hears nothing, and where the keyboard
// does not stop: what it is in says it.
type mute struct{ gui.View }

func (m mute) GenerateLayout(w *gui.Window) gui.Layout {
	out := m.View.GenerateLayout(w)
	silence(&out)
	return out
}

func silence(l *gui.Layout) {
	l.Shape.A11YRole, l.Shape.A11YState, l.Shape.Focusable = gui.AccessRoleNone, gui.AccessStateNone, false
	for i := range l.Children {
		silence(&l.Children[i])
	}
}
