package app

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/gallery"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/prefs"
	"github.com/Vilsol/klados/internal/ui/shell"
)

const (
	setComponents = setID + "components"
	setSize       = setID + "size-"

	componentsWidth, sizesWidth = 190, 330
)

// demoTexts are the text sizes that a component can be looked at in.
var demoTexts = []int{12, 16, 20, 24}

// sizesPage is the page of the settings where the user changes the sizes of klados'
// components: what is in the table of look is on it. While it is shown they hold for all
// but the settings themselves (settingsView).
type sizesPage struct {
	on *look.Component
	// query is what is searched for in the list.
	query string
	// typed is what is in a box and no size, by the ID of that, and why has the reasons.
	typed, why map[string]string
	// undo is what Undo takes back, the last one at the end.
	undo []resized
	// going is the size that is being changed: a drag, or what is done to one size with
	// the keyboard, is one change.
	going string
	// demo is how the component is shown, as the window is where nothing was chosen.
	demo struct {
		other bool // the other one of dark and light
		text  int
	}
	// shown is the row of the list that is to come into view, and seen had the keyboard
	// when the sizes were last scrolled to it.
	shown, seen string
	demos       gallery.Shelf
}

// resized is a change of sizes: what it was of, and what the user had before it.
type resized struct {
	what   string
	before map[string]float64
}

// settleDemos ends the demos of the components once they are not on the screen.
func (a *App) settleDemos() {
	if a.prefs.Model == nil || !a.onSettings() || !a.onComponents() {
		a.prefs.sizes.demos.Close()
	}
}

func (a *App) onComponents() bool { return a.prefs.page == prefs.Components && a.prefs.Query == "" }

// usualSizes is the window as it is, with klados' own sizes.
func (a *App) usualSizes() look.Scope {
	return look.Scope{Dark: look.Current().Dark, Text: a.textSize(), Own: a.ownColors(), Usual: true}
}

// foundComponent is a component that a search finds: by its own words, or by the names of
// some of its sizes. They are in the order of their groups.
type foundComponent struct {
	*look.Component
	sizes []*look.Length
}

func findComponents(query string) (out []foundComponent) {
	for _, c := range look.Components() {
		if prefs.Finds(query, c.Name, c.Help, c.ID) {
			out = append(out, foundComponent{Component: c})
			continue
		}
		f := foundComponent{Component: c}
		for _, l := range c.Sizes {
			if prefs.Finds(query, c.Name, l.Name, l.Help, l.ID) {
				f.sizes = append(f.sizes, l)
			}
		}
		if f.sizes != nil {
			out = append(out, f)
		}
	}
	slices.SortStableFunc(out, func(a, b foundComponent) int {
		return cmp.Compare(slices.Index(look.Groups, a.Group), slices.Index(look.Groups, b.Group))
	})
	return out
}

func sizeNames(sizes []*look.Length) string {
	var names []string
	for _, l := range sizes {
		names = append(names, l.Name)
	}
	return strings.Join(names, ", ")
}

// changedSizes are those of a component that the user has otherwise than klados.
func changedSizes(c *look.Component) (out []*look.Length) {
	for _, l := range c.Sizes {
		if l.Users() != l.Default {
			out = append(out, l)
		}
	}
	return out
}

func pixels(px float32) string { return strconv.FormatFloat(float64(px), 'f', -1, 32) }

// componentLines are what the search of all settings finds.
func (a *App) componentLines(_ *gui.Window, c *look.Colors) (out []setLine) {
	if a.prefs.Query == "" {
		return nil
	}
	for _, f := range look.Components() {
		id := setComponents + "-open-" + f.ID
		out = append(out, setLine{
			id: "component-" + f.ID, title: prefs.Components + ": " + f.Name, help: "Sizes: " + sizeNames(f.Sizes), words: f.Help + "\n" + f.ID, beside: true, first: id,
			content: []gui.View{look.Button{ID: id, Label: "Change", Says: "Change the sizes: " + f.Name, Do: func(*gui.Window) {
				a.prefs.Query = ""
				a.toSettings(prefs.Components)
				a.toComponent(foundComponent{Component: f})
				a.prefs.to = setComponents
			}}.View(c)},
		})
	}
	return out
}

func (a *App) toComponent(f foundComponent) {
	p := &a.prefs.sizes
	p.on, p.shown = f.Component, setComponents+"-"+f.ID
	p.typed, p.why = nil, nil
	a.w.ScrollVerticalTo(setComponents+"-sizes", 0)
	a.w.ScrollVerticalTo(setComponents+"-demo", 0)
	a.w.InvalidateLayout()
}

// intoComponent goes to the sizes of the component that is shown, first to one that was
// searched for.
func (a *App) intoComponent(w *gui.Window, f foundComponent) {
	l := f.Sizes[0]
	if f.sizes != nil {
		l = f.sizes[0]
	}
	w.SetFocus(setSize + l.ID)
}

// components is the page in the room that is left for it.
func (a *App) components(w *gui.Window, c *look.Colors, room float32) gui.View {
	p := &a.prefs.sizes
	if p.on == nil {
		p.on = look.Components()[0]
	}
	line := func() gui.View {
		return box(gui.FixedFill, c.Border, gui.Row(gui.ContainerCfg{Width: 1, Sizing: gui.FixedFill}))
	}
	names, sizes := look.Px(componentsWidth), look.Px(sizesWidth)
	var parts []gui.View
	if room < names+look.Px(280) {
		names = 0
	} else {
		parts = append(parts, a.componentList(w, c, names), line())
		room -= names + 1
	}
	if room >= sizes+look.Px(280) {
		parts = append(parts, a.componentDemo(w, c, room-sizes-1, 0), line(), a.componentSizes(w, c, sizes))
	} else {
		_, window := w.WindowSize()
		var stacked []gui.View
		// In a low window the sizes have the room: they are what this page is for.
		if height := min(float32(window)*0.3, float32(window)-look.Px(400)); height >= look.Px(60) {
			stacked = append(stacked, a.componentDemo(w, c, room, height), look.Rule(c))
		}
		parts = append(parts, gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Content: append(stacked, a.componentSizes(w, c, room))}))
	}
	return gui.Column(gui.ContainerCfg{
		ID: setBody, Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true,
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: prefs.Components}, Content: []gui.View{a.sizeActions(w, c, names == 0), look.Rule(c), row(parts...)},
	})
}

// sizeActions are the buttons for more than one size. They stay where they are, so that
// the way back is always in reach.
func (a *App) sizeActions(w *gui.Window, c *look.Colors, choose bool) gui.View {
	p := &a.prefs.sizes
	own := a.ownSizes()
	undo := look.Button{ID: setID + "sizes-undo", Label: "Undo", Do: a.undoSizes}
	if n := len(p.undo); n > 0 {
		undo.Says = "Undo: " + p.undo[n-1].what
	} else {
		undo.Off = "Nothing was changed since you opened the settings"
	}
	reset := look.Button{ID: setID + "sizes-reset", Label: "Reset this component", Says: "Reset this component: " + p.on.Name, Do: func(w *gui.Window) {
		a.keepUndo("Reset of "+p.on.Name, "")
		a.resetSizes(w, p.on.Sizes...)
	}}
	if len(changedSizes(p.on)) == 0 {
		reset.Off = "It has klados’ own sizes"
	}
	all := look.Button{ID: setID + "sizes-reset-all", Label: "Reset all", Says: "Reset all sizes", Do: a.askResetSizes}
	share := look.Button{ID: setID + "sizes-copy", Label: "Copy my values", Do: func(w *gui.Window) {
		text, n := sizesAsText()
		w.SetClipboard(text)
		a.sh.Say("Copied " + counted(n, "size"))
	}}
	if len(own) == 0 {
		all.Off = "All sizes are klados’ own"
		share.Off = all.Off
	}
	var content []gui.View
	if choose {
		content = append(content, look.Button{ID: setComponents, Label: p.on.Name + "  ▾", Says: "Component: " + p.on.Name, Do: a.chooseComponent}.View(c))
	}
	for _, b := range []look.Button{undo, reset, all, share, {ID: setID + "sizes-paste", Label: "Paste values", Do: a.askPasteSizes}} {
		content = append(content, b.View(c))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: look.Pad(look.SpaceL, look.SpaceXL), Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, Content: []gui.View{
			wrapped("Sizes in pixels. They hold at once in all of klados, but for this page. All of them grow with the text size.", c.Muted, look.TextSmall.Set()),
			gui.Wrap(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, Content: content}),
		},
	})
}

// chooseComponent is the list where there is no room for one.
func (a *App) chooseComponent(w *gui.Window) {
	var all []shell.Command
	for _, f := range findComponents("") {
		command := shell.Command{Title: f.Name, Do: func() { a.toComponent(f) }}
		if n := len(changedSizes(f.Component)); n > 0 {
			command.Detail = strconv.Itoa(n) + " changed"
		}
		all = append(all, command)
	}
	choice := a.sh.OpenChoice(all)
	choice.Says = "Go to a component"
	a.openOverlay(w, overlay{kind: overPalette, palette: choice})
}

func (a *App) componentList(w *gui.Window, c *look.Colors, width float32) gui.View {
	p := &a.prefs.sizes
	found := findComponents(p.query)
	at, focused := slices.IndexFunc(found, func(f foundComponent) bool { return f.Component == p.on }), w.IsFocus(setComponents)
	search := a.named(setComponents+"-search", "Find a component or a size", "Component or size", p.query, "", func(t string) { p.query = t }, func(w *gui.Window) {
		if len(found) == 0 {
			return
		}
		if at < 0 {
			at = 0
			a.toComponent(found[0])
		}
		a.intoComponent(w, found[at])
	}, func(k gui.KeyCode, w *gui.Window) bool {
		switch {
		case k == gui.KeyEscape && p.query != "":
			p.query = ""
		case k == gui.KeyDown && len(found) > 0:
			if at < 0 {
				a.toComponent(found[0])
			}
			w.SetFocus(setComponents)
		default:
			return false
		}
		return true
	})
	var rows []gui.View
	for i, f := range found {
		id := setComponents + "-" + f.ID
		says, ink, bg, border, state := f.Name, c.Fg, c.Bg, c.Bg, gui.AccessStateNone
		if i == at {
			ink, bg, state = c.Link, c.Hover, gui.AccessStateSelected
			if border = bg; focused {
				border = c.Accent
			}
		}
		content := []gui.View{wrapped(f.Name, ink, look.TextBody.Set())}
		if n := len(changedSizes(f.Component)); n > 0 {
			content = []gui.View{gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceS.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: []gui.View{
				gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: content}), look.Badge(strconv.Itoa(n), c.Tones[list.Info]),
			}})}
			says += ", " + strconv.Itoa(n) + " changed"
		}
		if f.sizes != nil {
			content = append(content, wrapped(sizeNames(f.sizes), c.Muted, look.TextSmall.Set()))
			says += ": " + sizeNames(f.sizes)
		}
		cfg := gui.ContainerCfg{
			ID: id, Sizing: gui.FillFit, MinHeight: look.Px(32), VAlign: gui.VAlignMiddle, Color: bg, ColorBorder: border, SizeBorder: gui.BorderPx(1), Radius: gui.NoRadius, Padding: look.Pad(look.SpaceXS, look.SpaceL), Spacing: look.SpaceXXS.Gap(),
			Hover: gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorPointingHand}, AmendLayout: comesIntoView(&p.shown), A11YRole: gui.AccessRoleListItem, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: content,
			OnClick: func(ctx gui.EventCtx) {
				ctx.Consume()
				a.toComponent(f)
				if ctx.Window.SetFocus(setComponents); f.sizes != nil {
					a.intoComponent(ctx.Window, f)
				}
			},
		}
		if i > 0 && found[i-1].Group == f.Group {
			rows = append(rows, gui.Column(cfg))
			continue
		}
		// The first of a group comes into view with the title.
		whole := gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, AmendLayout: cfg.AmendLayout}
		cfg.AmendLayout = nil
		whole.Content = []gui.View{gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.NewPadding(look.SpaceL.Px(), look.SpaceL.Px(), look.SpaceXS.Px(), look.SpaceL.Px()), SizeBorder: gui.NoBorder, Content: []gui.View{look.Strong(f.Group, c.Muted, look.TextSmall.Set())}}), gui.Column(cfg)}
		rows = append(rows, gui.Column(whole))
	}
	if found == nil {
		rows = append(rows, gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: look.Pad(look.SpaceS, look.SpaceL), SizeBorder: gui.NoBorder, Content: []gui.View{wrapped("No component and no size is called that.", c.Muted, look.TextSmall.Set())}}))
	}
	chosen := ""
	if at >= 0 {
		chosen = setComponents + "-" + p.on.ID
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FixedFill, Width: width, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Content: []gui.View{
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: look.PadAll(look.SpaceL), SizeBorder: gui.NoBorder, Content: []gui.View{search}}),
			gui.Column(gui.ContainerCfg{
				ID: setComponents, Sizing: gui.FillFill, Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, Focusable: true, Color: c.Bg, Padding: gui.NewPadding(0, 0, look.SpaceM.Px(), 0), Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
				A11YRole: gui.AccessRoleList, A11YCfg: gui.A11YCfg{A11YLabel: prefs.Components}, A11YActive: chosen, Content: rows,
				OnKeyDown: func(ctx gui.EventCtx) {
					switch k := ctx.Event.KeyCode; {
					case ctx.Event.Modifiers != 0 || len(found) == 0:
						return
					case k == gui.KeyUp && at <= 0:
						ctx.Window.SetFocus(setComponents + "-search")
					case k == gui.KeyUp:
						a.toComponent(found[at-1])
					case k == gui.KeyDown:
						a.toComponent(found[min(at+1, len(found)-1)])
					case k == gui.KeyHome:
						a.toComponent(found[0])
					case k == gui.KeyEnd:
						a.toComponent(found[len(found)-1])
					case (k == gui.KeyEnter || k == gui.KeyRight) && at >= 0:
						a.intoComponent(ctx.Window, found[at])
					case k == gui.KeyLeft && !a.prefs.narrow(ctx.Window):
						ctx.Window.SetFocus(setNav)
					default:
						return
					}
					ctx.Consume()
				},
			}),
		},
	})
}

// componentDemo shows the component as klados draws it, in the theme and the text size that
// are chosen above it. height is 0 for all there is.
func (a *App) componentDemo(w *gui.Window, c *look.Colors, width, height float32) gui.View {
	p := &a.prefs.sizes
	in := look.Scope{Dark: c.Dark != p.demo.other, Text: a.textSize(), Own: a.ownColors()}
	texts := demoTexts
	if !slices.Contains(texts, in.Text) {
		texts = slices.Sorted(slices.Values(append([]int{in.Text}, texts...)))
	}
	if p.demo.text != 0 {
		in.Text = p.demo.text
	}
	var looks []gui.View
	for _, dark := range []bool{true, false} {
		label := "Light"
		if dark {
			label = "Dark"
		}
		looks = append(looks, look.Button{ID: setID + "demo-" + label, Label: label, Says: "Show it in " + strings.ToLower(label) + " colours", On: dark == in.Dark, Do: func(*gui.Window) { p.demo.other = dark != c.Dark }}.View(c))
	}
	looks = append(looks, look.Small("Text", c.Muted))
	for _, px := range texts {
		label := strconv.Itoa(px)
		looks = append(looks, look.Button{ID: setID + "demo-" + label, Label: label, Says: "Show it with text of " + label + " pixels", On: px == in.Text, Do: func(*gui.Window) { p.demo.text = px }}.View(c))
	}
	pad := look.SpaceXL.Px()
	component := p.on.ID
	sizing := gui.FixedFill
	if height > 0 {
		sizing = gui.FixedFixed
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: sizing, Width: width, Height: height, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true, Content: []gui.View{
			gui.Wrap(gui.ContainerCfg{Sizing: gui.FillFit, Padding: look.Pad(look.SpaceL, look.SpaceXL), Spacing: look.SpaceS.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: looks}),
			in.View(func(w *gui.Window) gui.View {
				c := look.Current()
				var states []gui.View
				for _, d := range p.demos.Of(component, w, width-2*pad-look.Px(12)) {
					state := []gui.View{d.View}
					if d.State != "" {
						state = []gui.View{look.Small(d.State, c.Muted), d.View}
					}
					states = append(states, gui.Column(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: look.SpaceS.Gap(), SizeBorder: gui.NoBorder, Content: state}))
				}
				return gui.Column(gui.ContainerCfg{
					ID: setComponents + "-demo", Sizing: gui.FillFill, Scrollable: true, Color: c.Bg, Padding: gui.PadAll(pad), SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
					A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "How it looks"}, Content: []gui.View{gui.Wrap(gui.ContainerCfg{
						Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(look.Px(18)), SizeBorder: gui.NoBorder, VAlign: gui.VAlignTop, Content: states,
					})},
				})
			}),
		},
	})
}

func (a *App) componentSizes(w *gui.Window, c *look.Colors, width float32) gui.View {
	p := &a.prefs.sizes
	content := []gui.View{gui.Row(gui.ContainerCfg{
		ID: setComponents + "-title", Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleHeading, A11YState: gui.AccessStateLive,
		A11YCfg: gui.A11YCfg{A11YLabel: p.on.Name, A11YDescription: p.on.Help}, Content: []gui.View{wrappedStrong(p.on.Name, c.Fg, look.TextTitle.Set())},
	})}
	if p.on.Help != "" {
		content = append(content, wrapped(p.on.Help, c.Muted, look.TextSmall.Set()))
	}
	pad := look.SpaceXL.Px()
	for _, l := range p.on.Sizes {
		content = append(content, a.sizeView(w, c, l, width-2*pad-look.Px(8)))
	}
	return gui.Column(gui.ContainerCfg{
		ID: setComponents + "-sizes", Sizing: gui.FixedFill, Width: width, Scrollable: true, Color: c.Bg, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Content: []gui.View{gui.Column(gui.ContainerCfg{
			Sizing: gui.FillFit, Padding: gui.NewPadding(look.SpaceL.Px(), pad, look.SpaceXXL.Px(), pad), Spacing: look.SpaceXL.Gap(), SizeBorder: gui.NoBorder, Content: content,
			AmendLayout: func(ctx gui.EventCtx) { look.RevealFocus(ctx.Window, ctx.Layout, &p.seen) },
		})},
	})
}

// sizeView is one size: a slider, which is as wide whatever is set, and a box.
func (a *App) sizeView(w *gui.Window, c *look.Colors, l *look.Length, width float32) gui.View {
	p := &a.prefs.sizes
	now := l.Users()
	about := "Default " + pixels(l.Default) + ", from " + pixels(l.Least) + " to " + pixels(l.Most)
	if also := l.Also(); also != nil {
		var names []string
		for _, c := range also {
			names = append(names, c.Name)
		}
		about += ". Also in: " + strings.Join(names, ", ")
	}
	text, typing := p.typed[l.ID]
	if !typing {
		text = pixels(now)
	}
	foot := []gui.View{gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{wrapped(about, c.Muted, look.TextSmall.Set())}})}
	if now != l.Default {
		foot = append(foot, look.Button{ID: setID + "size-back-" + l.ID, Label: "Back to " + pixels(l.Default), Says: l.Name + ": back to " + pixels(l.Default), Do: func(w *gui.Window) {
			a.keepUndo(p.on.Name+": "+l.Name, "")
			a.resetSizes(w, l)
			w.SetFocus(setSize + l.ID) // the button is gone
		}}.View(c))
	}
	content := []gui.View{
		gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: []gui.View{
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{wrappedStrong(l.Name, c.Fg, look.TextBody.Set())}}),
			gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: look.Px(64), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{
				a.sizeBox(c, l, text),
			}}),
		}}),
	}
	if why := p.why[l.ID]; why != "" {
		content = append(content, live(setID+"size-wrong-"+l.ID, why, c.Bad))
	}
	if l.Help != "" {
		content = append(content, wrapped(l.Help, c.Muted, look.TextSmall.Set()))
	}
	content = append(content, look.Slider{
		ID: setSize + l.ID, Says: l.Name, Hint: about, Width: width, Least: l.Least, Most: l.Most, Step: l.Step, Value: now,
		Do: func(w *gui.Window, px float32) { _ = a.size(w, l, float64(px)) }, Done: func() { p.going = "" },
	}.View(w, c), gui.Row(gui.ContainerCfg{
		// As high with the button as without it: what is below stays where it is while it is dragged.
		Sizing: gui.FillFit, MinHeight: look.Px(28), Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: foot,
	}))
	return gui.Column(gui.ContainerCfg{
		ID: setID + "size-line-" + l.ID, Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceXS.Gap(), SizeBorder: gui.NoBorder, Content: content,
	})
}

// sizeBox is where a size is typed. Up and Down change it by a step.
func (a *App) sizeBox(c *look.Colors, l *look.Length, text string) gui.View {
	p := &a.prefs.sizes
	cfg := look.Field(c, true)
	cfg.ID, cfg.Text, cfg.Sizing, cfg.NoMinWidthFloor, cfg.A11YCfg = setID+"size-box-"+l.ID, text, gui.FillFit, true, gui.A11YCfg{A11YLabel: l.Name, A11YDescription: p.why[l.ID]}
	if p.why[l.ID] != "" {
		cfg.Colors.Border = c.Bad
	}
	cfg.OnTextChanged = func(t string, ctx gui.EventCtx) {
		a.typeSize(ctx.Window, l, t)
		ctx.Window.InvalidateLayout()
	}
	cfg.OnEnter = func(ctx gui.EventCtx) {
		ctx.Consume()
		p.left(cfg.ID)
	}
	cfg.OnKeyDown = func(ctx gui.EventCtx) {
		by := map[gui.KeyCode]float32{gui.KeyUp: l.Step, gui.KeyDown: -l.Step}[ctx.Event.KeyCode]
		if by != 0 && ctx.Event.Modifiers == 0 {
			ctx.Consume()
			_ = a.size(ctx.Window, l, float64(min(max(l.Users()+by, l.Least), l.Most)))
		}
	}
	return gui.Input(cfg)
}

// size gives a size another value.
func (a *App) size(w *gui.Window, l *look.Length, px float64) error {
	p := &a.prefs.sizes
	if float32(px) == l.Users() {
		return nil
	}
	if err := l.Fits(px); err != nil {
		return err
	}
	if p.going != l.ID {
		a.keepUndo(l.Of.Name+": "+l.Name, l.ID)
	}
	delete(p.typed, l.ID)
	delete(p.why, l.ID)
	return a.setSize(w, l, px)
}

// typeSize takes what is in the box, which holds as soon as it is a size.
func (a *App) typeSize(w *gui.Window, l *look.Length, text string) {
	p := &a.prefs.sizes
	why := ""
	if px, err := strconv.ParseFloat(strings.TrimSpace(text), 64); err != nil {
		why = "That is no number from " + pixels(l.Least) + " to " + pixels(l.Most)
	} else if err := a.size(w, l, px); err != nil {
		why = err.Error()
	}
	if p.typed == nil {
		p.typed, p.why = map[string]string{}, map[string]string{}
	}
	p.typed[l.ID], p.why[l.ID] = text, why
}

// left ends what was done to one size, and forgets what is in its box in another form
// ("14 "). What is wrong stays, with the reason.
func (p *sizesPage) left(id string) {
	p.going = ""
	if l, ok := strings.CutPrefix(id, setID+"size-box-"); ok && p.why[l] == "" {
		delete(p.typed, l)
	}
}

// keepUndo is called before sizes change. going is the size that is changed, "" for more
// than one, or if it is done with that.
func (a *App) keepUndo(what, going string) {
	p := &a.prefs.sizes
	p.undo, p.going = append(p.undo, resized{what, a.ownSizes()}), going
	if going == "" {
		p.typed, p.why = nil, nil
	}
}

func (a *App) undoSizes(w *gui.Window) {
	p := &a.prefs.sizes
	last := len(p.undo) - 1
	was := p.undo[last]
	p.undo, p.going, p.typed, p.why = p.undo[:last], "", nil, nil
	a.putSizes(w, was.before)
	a.sh.Say("Taken back: " + was.what)
}

// askSizes asks about sizes, in a dialog that has klados' own whatever is set.
func (a *App) askSizes(w *gui.Window, title, yes string, do func(*gui.Window), body func(*look.Colors) []gui.View) {
	usual := a.usualSizes()
	no := look.Button{ID: sheetID + "no", Label: "Cancel", Do: a.closeSheet}
	focus := no.ID
	if do == nil {
		no.Label = "Close"
	} else {
		focus = sheetID + "yes"
	}
	take := func(w *gui.Window) {
		a.closeSheet(w)
		do(w)
	}
	a.openSheet(w, &sheet{
		title: title,
		view: func(*gui.Window, *look.Colors) []gui.View {
			return []gui.View{usual.View(func(*gui.Window) gui.View {
				return gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, Content: body(look.Current())})
			})}
		},
		foot: func(*look.Colors) gui.View {
			return usual.View(func(*gui.Window) gui.View {
				c := look.Current()
				content := []gui.View{no.View(c)}
				if do != nil {
					content = append(content, look.Button{ID: focus, Label: yes, On: true, Careful: true, Do: take}.View(c))
				}
				return buttons(content...)
			})
		},
		submit: func() func(*gui.Window) {
			if do == nil {
				return nil
			}
			return take
		},
	}, focus)
}

func (a *App) askResetSizes(w *gui.Window) {
	n := len(a.ownSizes())
	a.askSizes(w, "Reset all sizes?", "Reset all", func(w *gui.Window) {
		a.keepUndo("Reset of all sizes", "")
		a.resetAllSizes(w)
		a.sh.Say("All sizes are klados’ own again")
	}, func(c *look.Colors) []gui.View {
		return []gui.View{wrapped(counted(n, "size")+" that you changed will be klados’ own again. To keep them, copy your values first.", c.Muted, look.TextBody.Set())}
	})
}

// sizesAsText has a line for each size that differs, and how many these are.
func sizesAsText() (string, int) {
	var out []string
	for _, c := range look.Components() {
		for _, l := range changedSizes(c) {
			out = append(out, l.ID+" "+pixels(l.Users())+", was "+pixels(l.Default)+"\n")
		}
	}
	return strings.Join(out, ""), len(out)
}

// sizeLine is a line of sizesAsText.
var sizeLine = regexp.MustCompile(`^([a-z-]+\.[a-z-]+)\s+([0-9.]+)(,.*)?$`)

// sizesFromText are the sizes that are in a text, and what is no size in it, with the
// reason.
func sizesFromText(text string) (sizes map[*look.Length]float64, wrong []string) {
	sizes = map[*look.Length]float64{}
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		why := "not understood"
		if m := sizeLine.FindStringSubmatch(line); m != nil {
			px, err := strconv.ParseFloat(m[2], 64)
			l := look.Sized(m[1])
			if l == nil {
				why = "there is no such size"
			} else if err == nil {
				if err = l.Fits(px); err == nil {
					sizes[l] = px
					continue
				}
				why = err.Error()
			}
		}
		if r := []rune(line); len(r) > 60 {
			line = string(r[:60]) + "…"
		}
		wrong = append(wrong, line+": "+why)
	}
	return sizes, wrong
}

// askPasteSizes says what the sizes in the clipboard would change.
func (a *App) askPasteSizes(w *gui.Window) {
	sizes, wrong := sizesFromText(w.GetClipboard())
	own := a.ownSizes()
	var changes []string
	for _, c := range look.Components() {
		for _, l := range c.Sizes {
			px, has := sizes[l]
			if !has || float32(px) == l.Users() {
				continue
			}
			changes = append(changes, fmt.Sprintf("%s: %s: %s, now %s", c.Name, l.Name, pixels(float32(px)), pixels(l.Users())))
			if own[l.ID] = px; float32(px) == l.Default {
				delete(own, l.ID)
			}
		}
	}
	const most = 30
	left := counted(len(wrong), "line") + " left out"
	if n := len(wrong) - most; n > 0 {
		wrong = append(wrong[:most], "and "+strconv.Itoa(n)+" more")
	}
	title, does := "Take these sizes?", func(w *gui.Window) {
		a.keepUndo("Pasted values", "")
		a.putSizes(w, own)
		a.sh.Say("Took " + counted(len(changes), "size"))
	}
	about := "All others stay as they are."
	if len(changes) == 0 {
		title, does = "Nothing to take", nil
		if about = "All sizes in the clipboard are as they are here."; len(sizes) == 0 {
			about = "There are no sizes in the clipboard. Copy lines such as “button.pad-x 14”, as Copy my values makes them."
		}
	}
	a.askSizes(w, title, "Take "+counted(len(changes), "size"), does, func(c *look.Colors) []gui.View {
		var out []gui.View
		if len(changes) > 0 {
			out = append(out, live(sheetID+"changes", strings.Join(changes, "\n"), c.Fg))
		}
		if out = append(out, wrapped(about, c.Muted, look.TextBody.Set())); len(wrong) > 0 {
			out = append(out, live(sheetID+"wrong", left+":\n"+strings.Join(wrong, "\n"), c.Bad))
		}
		return out
	})
}
