package tmpl

import (
	"fmt"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

func init() {
	Register("picture", func(at Place, b *panelview.Block) gui.View { return at.picture(b.Key, b.V.(*model.BlockPicture)) })
}

// picture draws the SVG that klados wrote (PLUGIN_UI.md 4.4.9), and over it its
// regions, which one goes through with the arrows.
func (at Place) picture(k string, d *model.BlockPicture) gui.View {
	p, id := d.Picture, at.ID(k)
	if p == nil || p.Width <= 0 || p.Height <= 0 {
		return at.column(none)
	}
	width := float32(panelview.PictureWidth(p, float64(at.Width)))
	by := width / float32(p.Width)
	height := float32(p.Height) * by
	content := []gui.View{gui.Svg(gui.SvgCfg{
		ID: id + ":svg", SvgData: memo(at, d, "svg", func() string { return at.ink(p.Svg) }), Width: width, Height: height, Sizing: gui.FixedFixed, NoAnimate: true, Padding: gui.PaddingNone,
		A11YCfg: gui.A11YCfg{A11YLabel: panelview.Clean(p.Alt)},
	})}
	regions := make([]*model.PictureRegion, 0, len(p.Regions))
	for i := range p.Regions {
		if at.Panel.actions.Can(&p.Regions[i].Action) {
			regions = append(regions, &p.Regions[i])
		}
	}
	if len(regions) > 0 {
		content = append(content, at.regions(id, k, regions, width, height, by))
	}
	drawing := gui.Canvas(bare(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: width, Height: height, Clip: len(regions) == 0, Content: content}))
	if width <= at.Width {
		return drawing
	}
	return gui.Column(bare(gui.ContainerCfg{ID: id + ":scroll", Sizing: gui.FixedFit, Width: at.Width, Scrollable: true, ScrollMode: gui.ScrollHorizontalOnly, Clip: true, Padding: gui.NewPadding(0, 0, look.SpaceL.Px(), 0), Content: []gui.View{drawing}}))
}

// ink is an SVG with the colour of the text in it, for go-gui, which makes &lt; of
// &amp;lt; again.
func (at Place) ink(svg string) string {
	fg := at.Colors.Fg
	return strings.NewReplacer(`="currentColor"`, fmt.Sprintf(`="#%02x%02x%02x"`, fg.R, fg.G, fg.B), "&amp;", "&amp;amp;").Replace(svg)
}

func (at Place) regions(id, k string, regions []*model.PictureRegion, width, height, by float32) gui.View {
	names := panelview.Names(len(regions), func(i int) string { return string(regions[i].K) })
	s := at.Panel.pictures[k]
	if s == nil {
		s = &panelview.Stop{}
		at.Panel.pictures[k] = s
	}
	prefix, run := id+":r:", at.Panel.actions
	_, stop := at.stops(prefix, names, s)
	keys := func(i int) func(gui.EventCtx) {
		return func(ctx gui.EventCtx) {
			var to int
			switch ctx.Event.KeyCode {
			case gui.KeyRight, gui.KeyDown:
				to = min(i+1, len(names)-1)
			case gui.KeyLeft, gui.KeyUp:
				to = max(i-1, 0)
			case gui.KeyHome:
				to = 0
			case gui.KeyEnd:
				to = len(names) - 1
			default:
				return
			}
			ctx.Consume()
			ctx.Window.SetFocus(prefix + names[to])
			ctx.Window.InvalidateLayout()
		}
	}
	views := make([]gui.View, len(regions))
	for i, r := range regions {
		role := gui.AccessRoleButton
		switch r.Action.Kind {
		case model.ActionKindOpen, model.ActionKindNavigate, model.ActionKindExternal:
			role = gui.AccessRoleLink
		}
		label, off := panelview.Clean(r.Label), run.Off(&r.Action)
		more := or(off, panelview.Plain(r.Action.Label))
		views[i] = at.Tip(prefix+names[i], label+": "+more, Press{
			ID: prefix + names[i], Role: role, Says: label, Tells: more, Off: off != "", Skip: i != stop, Keys: keys(i), Do: func(*gui.Window) { run.Run(&r.Action) },
			X: float32(r.X) * by, Y: float32(r.Y) * by, Width: float32(r.W) * by, Height: float32(r.H) * by, Sizing: gui.FixedFixed, Hot: at.Colors.Accent.WithOpacity(0.2),
		}.View(at))
	}
	return gui.Canvas(bare(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: width, Height: height, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "In the picture"}, Content: views}))
}
