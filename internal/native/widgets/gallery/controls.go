package gallery

import (
	"hash/fnv"
	"math"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/list"
)

const id = "gallery:"

func nothing(*gui.Window) {}

// typed is what is in the fields by now.
var typed = map[string]string{}

func button(b look.Button) gui.View {
	b.ID, b.Do = id+"button-"+b.ID, nothing
	return b.View(look.Current())
}

// wide is a component across the width that it is given.
func wide(width float32, view gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{Sizing: gui.FixedFit, Width: width, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Content: []gui.View{view}})
}

func init() {
	Register("space", func(*gui.Window, float32) (out []Demo) {
		c := look.Current()
		part := func() gui.View {
			return gui.Row(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: look.Px(28), Height: look.Px(18), Color: c.Tones[list.Info].Fill, ColorBorder: c.Tones[list.Info].Line, SizeBorder: gui.BorderPx(1), Radius: gui.NoRadius, Padding: gui.PaddingNone})
		}
		for _, l := range look.SpaceXXS.Of.Sizes {
			out = append(out, Demo{l.Name, gui.Row(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: l.Gap(), SizeBorder: gui.NoBorder, Content: []gui.View{part(), part()}})})
		}
		return out
	})
	Register("text", func(*gui.Window, float32) []Demo {
		c := look.Current()
		return []Demo{
			{"Label or note", look.Small("12 pods, 2 of them not ready", c.Muted)},
			{"To read", look.Text("The image could not be pulled.", c.Fg, look.TextBody.Set())},
		}
	})
	Register("button", func(*gui.Window, float32) []Demo {
		return []Demo{
			{"As it is", button(look.Button{ID: "plain", Label: "Refresh"})},
			{"On, or what to do next", button(look.Button{ID: "on", Label: "Apply", On: true})},
			{"With an icon", button(look.Button{ID: "with-icon", Label: "Settings", Icon: gui.IconGear})},
			{"An icon alone", button(look.Button{ID: "icon", Icon: gui.IconGear, Says: "Settings, an icon alone"})},
			{"Without a border", button(look.Button{ID: "bare", Label: "Copy", Bare: true})},
			{"Off", button(look.Button{ID: "off", Label: "Save", Off: "There is nothing to save"})},
			{"Cannot be undone", button(look.Button{ID: "danger", Label: "Delete", Danger: true})},
			{"The same, less loud", button(look.Button{ID: "outlined", Label: "Force delete", Danger: true, Outlined: true})},
		}
	})
	Register("badge", func(*gui.Window, float32) (out []Demo) {
		c := look.Current()
		for _, b := range []struct {
			state, word string
			tone        look.Tone
		}{
			{"No meaning", "nginx:1.29", c.Tones[list.NoTone]}, {"Neutral", "Completed", c.Tones[list.Neutral]}, {"Good", "Running", c.Tones[list.OK]}, {"Information", "Pending", c.Tones[list.Info]},
			{"Warning", "Not ready", c.Tones[list.Warn]}, {"Bad", "CrashLoopBackOff", c.Tones[list.Bad]}, {"Violet", "Controlled", c.Violet}, {"Teal", "v2", c.Teal},
		} {
			out = append(out, Demo{b.state, look.Badge(b.word, b.tone)})
		}
		return out
	})
	Register("strip", func(_ *gui.Window, width float32) []Demo {
		c := look.Current()
		return []Demo{{"", wide(width, look.Strip(id+"strip", c,
			look.Button{ID: id + "strip-one", Label: "Refresh", Do: nothing}.View(c), look.Button{ID: id + "strip-two", Label: "Follow", On: true, Do: nothing}.View(c),
			look.Small("30 items", c.Muted), look.Badge("Live", c.Tones[list.OK]),
		))}}
	})
	field := func(name string, small bool) {
		Register(name, func(w *gui.Window, width float32) (out []Demo) {
			c := look.Current()
			for _, f := range []struct{ state, text string }{{"Empty", ""}, {"With text", "nginx"}, {"Wrong", "Nginx!"}} {
				cfg := look.Field(c, small)
				cfg.ID, cfg.Placeholder, cfg.Sizing, cfg.A11YLabel = id+name+"-"+f.state, "Name", gui.FillFit, f.state
				if text, ok := typed[cfg.ID]; ok {
					f.text = text
				}
				if cfg.Text = f.text; f.state == "Wrong" {
					cfg.Colors.Border = c.Bad
				}
				cfg.OnTextChanged = func(t string, ctx gui.EventCtx) {
					typed[cfg.ID] = t
					ctx.Window.InvalidateLayout()
				}
				out = append(out, Demo{f.state, wide(min(width, look.Px(220)), gui.Input(cfg))})
			}
			return out
		})
	}
	field("field", false)
	field("field-small", true)
	Register("menu", menus)
	Register("tip", func(*gui.Window, float32) []Demo {
		const text = "What a button does that says it with an icon alone"
		b := button(look.Button{ID: "tipped", Icon: gui.IconGear, Says: "A button with a hint"})
		return []Demo{{"While the pointer or the keyboard is on it", look.TippedInPage(id+"tipped", text, b)}}
	})
	Register("scroll-bar", func(w *gui.Window, _ float32) []Demo {
		return []Demo{{"Down", down.view()}, {"Sideways", across.view()}}
	})
}

var menu look.Menu

func menus(w *gui.Window, _ float32) []Demo {
	items := func() []gui.MenuItemCfg {
		return []gui.MenuItemCfg{gui.MenuItemText("open", "Open"), gui.MenuItemText("copy", "Copy the name"), gui.MenuItemText("delete", "Delete…")}
	}
	return []Demo{
		{"Press it", menu.View(w, look.Current(), look.Button{ID: id + "menu", Label: "More ▾"}, items(), func(*gui.Window, string) {})},
		// The toolkit has a menu open only while that has the keyboard, so here are its
		// items as those of a bar.
		{"Its items, side by side; point at one", gui.Menubar(w, gui.MenubarCfg{ID: id + "items", Sizing: gui.FitFit, Items: items(), Padding: look.Pad(look.MenuPad, look.MenuPad), RadiusBorder: look.MenuRadius.Radius()})},
	}
}

// scrolled is a scroll bar beside nothing, of so much that its thumb is the shortest.
type scrolled struct {
	bar look.Bar
	pos float64
}

var down, across = newScrolled(false), newScrolled(true)

func newScrolled(sideways bool) *scrolled {
	s := &scrolled{}
	s.bar = look.Bar{
		ID: id + "bar", Across: sideways,
		Range: func() (float64, float64, float64) { return 100, 4000, s.pos },
		Scroll: func(w *gui.Window, pos float64) {
			s.pos = min(max(pos, 0), 3900)
			w.InvalidateLayout()
		},
		Wheel: func(gui.EventCtx) {},
	}
	if sideways {
		s.bar.ID += "-across"
	}
	return s
}

func (s *scrolled) view() gui.View {
	h := fnv.New64a() // the canvas keeps what it drew for as long as this stays
	_, _ = h.Write([]byte(gui.CurrentTheme().Name))
	version := h.Sum64() ^ math.Float64bits(s.pos)
	width, height := look.BarSize.Px()+2, look.Px(160)
	if s.bar.Across {
		width, height = look.Px(220), width
	}
	// It has no edge of its own: the line shows how wide it is.
	return gui.Row(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: width, Height: height, Padding: gui.PaddingNone, ColorBorder: look.Current().Border, SizeBorder: gui.BorderPx(1), Radius: gui.NoRadius, Content: []gui.View{s.bar.View(look.Current(), func() uint64 { return version })}})
}
