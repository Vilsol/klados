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

// maxInline is how many choices are buttons; more are found faster in a list
// with a search.
const maxInline = 20

// flip is a change of the toggle.
func (k control) flip(w *gui.Window) {
	k.f.Edit(panelview.Draft{On: !k.f.Draft.On}, false)
	w.InvalidateLayout()
}

// toggle is a switch or a box with the label after it.
func (k control) toggle(at Place) gui.View {
	c, on, off := at.Colors, k.f.Draft.On, k.f.Disabled()
	press := Press{ID: k.id, Role: gui.AccessRoleSwitchToggle, Says: k.name, Tells: k.more, State: k.states(), Off: off, Radius: look.SwitchHeight.Px() / 2, Do: k.flip}
	if on {
		press.State |= gui.AccessStateChecked
	}
	var sign gui.View
	if panelview.Or(k.f.Input.Style, "") == "checkbox" {
		press.Role, press.Radius = gui.AccessRoleCheckbox, look.CheckRadius.Px()
		sign = at.mark(on, false, off, k.border(c))
	} else {
		track, side := c.Thumb, gui.HAlignLeft
		if on {
			track, side = c.Fill, gui.HAlignRight
		}
		if off {
			track = c.Border
		}
		knob := look.SwitchHeight.Px() - 2*look.SwitchPad.Px()
		sign = gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: look.SwitchWidth.Px(), Height: look.SwitchHeight.Px(), Radius: gui.RadiusPx(look.SwitchHeight.Px() / 2), Color: track, HAlign: side, VAlign: gui.VAlignMiddle, Padding: look.PadAll(look.SwitchPad), Content: []gui.View{
			gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: knob, Height: knob, Radius: gui.RadiusPx(knob / 2), Color: gui.Hex(0xffffff)})),
		}}))
	}
	in := at.In(at.Width - look.SwitchWidth.Px() - look.SpaceM.Px())
	return at.row(look.SpaceM, press.View(at, sign), gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: in.Width, Content: []gui.View{in.Text(k.name, Ink{Size: medium(), Bold: true})}, OnClick: func(ctx gui.EventCtx) {
		ctx.Consume()
		ctx.Window.SetFocus(k.id)
		k.flip(ctx.Window)
	}})))
}

// mark is the box of a check box, or the ring of a radio button.
func (at Place) mark(on, round, off bool, border gui.Color) gui.View {
	c := at.Colors
	cfg := bare(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: look.CheckSize.Px(), Height: look.CheckSize.Px(), Radius: look.CheckRadius.Radius(), SizeBorder: look.CheckBorder.Border(), ColorBorder: border, Color: c.Bg, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle})
	if round {
		cfg.Radius = gui.RadiusPx(look.CheckSize.Px() / 2)
	}
	if on {
		cfg.Color = c.Fill
		if off {
			cfg.Color = c.Muted
		}
		cfg.ColorBorder = cfg.Color
		if round {
			point := look.Px(6)
			cfg.Content = []gui.View{gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: point, Height: point, Radius: gui.RadiusPx(point / 2), Color: gui.Hex(0xffffff)}))}
		} else {
			cfg.Content = []gui.View{at.Icon("check", "", look.IconSmall, gui.Hex(0xffffff))}
		}
	}
	return gui.Row(cfg)
}

const notThere = " (no longer available)"

// offered are the options of a select, after what is chosen and not among them:
// that can still be seen, and taken out.
func (k control) offered() []panelview.Choice {
	in := k.f.Input
	missing := k.f.Missing()
	var out []panelview.Choice
	for _, v := range k.f.Chosen() {
		if !slices.ContainsFunc(in.Options, func(o model.InputOptionsElem) bool { return o.Value == v }) {
			c := panelview.Choice{Key: v, Label: v}
			if slices.Contains(missing, v) {
				c.Label += notThere
			}
			out = append(out, c)
		}
	}
	for _, o := range in.Options {
		out = append(out, panelview.Choice{Key: o.Value, Label: panelview.Or(o.Label, o.Value), More: panelview.Or(o.Description, "")})
	}
	return out
}

func (k control) choose(at Place) gui.View {
	in, style := k.f.Input, panelview.Or(k.f.Input.Style, "")
	custom := panelview.Or(in.AllowCustom, false)
	if (style == "radio" || style == "segmented" || style == "checkboxes") && !custom && len(in.Options) <= maxInline {
		if items := k.offered(); len(items) <= maxInline {
			return k.inline(at, items, style == "segmented")
		}
	}
	items := memo(at, in, "options "+strings.Join(k.f.Chosen(), "\x00"), k.offered)
	return k.pick(at, items, custom, func() panelview.Choices { return &panelview.Here{} })
}

// inline are radio buttons, check boxes, or one bar of buttons.
func (k control) inline(at Place, items []panelview.Choice, bar bool) gui.View {
	c, off, many := at.Colors, k.f.Disabled(), k.f.Many()
	chosen := k.f.Chosen()
	if len(items) == 0 {
		return at.Text("Nothing to choose from.", Ink{Size: medium(), Color: c.Muted})
	}
	id := func(i int) string { return k.id + "-" + fmt.Sprint(i) }
	// One stop of the keyboard for all radio buttons: that which is on.
	stop := 0
	if !many {
		stop = max(slices.IndexFunc(items, func(it panelview.Choice) bool { return slices.Contains(chosen, it.Key) }), 0)
	}
	k.v.first[k.f.ID] = id(stop)
	pick := func(w *gui.Window, i int) {
		if off {
			return
		}
		key := items[i].Key
		switch at := slices.Index(chosen, key); {
		case !many:
			k.f.Choose([]string{key})
		case at >= 0:
			k.f.Choose(slices.Delete(slices.Clone(chosen), at, at+1))
		default:
			k.f.Choose(append(slices.Clone(chosen), key))
		}
		w.InvalidateLayout()
	}
	parts := make([]gui.View, len(items))
	ink, around := Ink{Size: medium()}, inset(look.LargeButtonPadX, look.LargeButtonBorder)
	if off {
		ink.Color = c.Muted
	}
	for i, it := range items {
		on := slices.Contains(chosen, it.Key)
		press := Press{
			ID: id(i), Role: gui.AccessRoleRadioButton, Says: panelview.Clean(panelview.Head(it.Label, maxTitle)), Off: off, Skip: !many && i != stop, Radius: look.LargeButtonRadius.Px(), Hot: c.Hover, Left: true, Top: true, Gap: look.SpaceM.Px(),
			Do: func(w *gui.Window) { pick(w, i) },
			Keys: func(ctx gui.EventCtx) {
				by, ok := map[gui.KeyCode]int{gui.KeyUp: -1, gui.KeyLeft: -1, gui.KeyDown: 1, gui.KeyRight: 1}[ctx.Event.KeyCode]
				if !ok || many {
					return
				}
				ctx.Consume()
				to := (i + by + len(items)) % len(items)
				ctx.Window.SetFocus(id(to))
				pick(ctx.Window, to)
			},
		}
		press.Tells = panelview.Head(panelview.Clean(it.More), maxTitle)
		if on {
			press.State |= gui.AccessStateChecked
		}
		if many {
			press.Role = gui.AccessRoleCheckbox
		}
		if bar {
			in := at.In(min(at.width(it.Label, at.style(ink))+1, at.Width-around))
			press = press.Large()
			press.Border, press.Top = c.Border, false
			if on {
				press.Color, press.Border = c.Selected, c.Accent
			}
			parts[i] = press.View(at, in.sized(in.Width, in.Silent(it.Label, ink, false)))
			continue
		}
		in := at.In(at.Width - look.CheckSize.Px() - look.SpaceM.Px() - 2*look.SpaceXS.Px())
		texts := []gui.View{in.Silent(it.Label, ink, true)}
		if it.More != "" {
			texts = append(texts, in.Silent(panelview.Head(it.More, maxTitle), Ink{Color: c.Muted}, true))
		}
		press.Padding, press.Sizing = look.Pad(look.SpaceXS, look.SpaceXS), gui.FillFit
		parts[i] = press.View(at, at.mark(on, !many, off, k.border(c)), in.column(look.SpaceXXS, texts...))
	}
	role := gui.AccessRoleRadioGroup
	if many {
		role = gui.AccessRoleGroup
	}
	cfg := gui.ContainerCfg{A11YRole: role, A11YState: k.states(), A11YCfg: gui.A11YCfg{A11YLabel: k.name, A11YDescription: k.more}}
	if bar {
		cfg.Spacing = look.SpaceXS.Gap()
		return at.group(cfg, at.flow(items, parts, ink))
	}
	return at.group(cfg, parts...)
}

// flow is the buttons of a bar, in as many lines as they need.
func (at Place) flow(items []panelview.Choice, parts []gui.View, ink Ink) gui.View {
	var lines []gui.View
	var line []gui.View
	used, around, gap := float32(0), inset(look.LargeButtonPadX, look.LargeButtonBorder), look.SpaceXS.Px()
	for i, part := range parts {
		width := min(at.width(items[i].Label, at.style(ink))+1, at.Width-around) + around
		if len(line) > 0 && used+width+gap > at.Width {
			lines = append(lines, at.fit(look.SpaceXS, line...))
			line, used = nil, 0
		}
		line, used = append(line, part), used+width+gap
	}
	return at.column(look.SpaceXS, append(lines, at.fit(look.SpaceXS, line...))...)
}

// picker is the open list of a control.
type picker struct {
	id    string
	from  panelview.Choices
	all   []panelview.Choice // that a Here has
	first []string           // what was chosen when it opened comes first
	query string
	at    int
	// enter was pressed on one that could not be taken yet.
	enter bool
}

const (
	pickRow  = 32
	pickHigh = 46 // with a description
	pickRows = 8
)

// pick is a button that has what is chosen, and opens a list with a search.
func (k control) pick(at Place, items []panelview.Choice, custom bool, open func() panelview.Choices) gui.View {
	v, c, off, many := k.v, at.Colors, k.f.Disabled(), k.f.Many()
	chosen := k.f.Chosen()
	texts := make([]string, len(chosen))
	for i, key := range chosen {
		texts[i] = key
		if j := slices.IndexFunc(items, func(it panelview.Choice) bool { return it.Key == key }); j >= 0 {
			texts[i] = strings.TrimSuffix(items[j].Label, notThere)
		}
		if i == maxInline {
			texts = append(texts[:i], "…")
			break
		}
	}
	text, ink := panelview.Plain(panelview.Head(strings.Join(texts, ", "), maxTitle)), Ink{Size: medium(), Color: c.Fg}
	if len(chosen) == 0 {
		text = or(k.hint(), "Choose…")
	}
	if off || len(chosen) == 0 {
		ink.Color = c.Muted
	}
	clear := len(chosen) > 0 && !off && (many || !panelview.Or(k.f.Input.Required, false))
	width := at.Width
	if clear {
		width -= smallSide() + look.SpaceXS.Px()
	}
	empty := func(w *gui.Window) {
		k.f.Choose(nil)
		w.SetFocus(k.id)
		w.InvalidateLayout()
	}
	find := k.id + "-find"
	if v.picker != nil && v.picker.id == k.id && (at.Window.FocusID() != find || off) { // the keyboard is elsewhere
		v.shut()
	}
	is := v.picker != nil && v.picker.id == k.id
	press := Press{
		ID: k.id, Role: gui.AccessRoleCombobox, Says: k.name, Tells: strings.TrimSpace(text + " " + k.more), State: k.states(), Off: off, Border: k.border(c), Color: c.Bg, Hot: c.Bg, Radius: look.FieldRadius.Px(), Edge: look.FieldBorder,
		Sizing: gui.FixedFit, Width: width, Padding: gui.NewPadding(look.FieldPadY.Px(), look.SpaceM.Px(), look.FieldPadY.Px(), look.FieldPadX.Px()), Left: true, Gap: look.SpaceM.Px(),
		Do: func(w *gui.Window) {
			if is {
				v.shut()
			} else {
				v.shut()
				v.picker = &picker{id: k.id, from: open(), first: chosen}
				w.SetFocus(find)
			}
			w.InvalidateLayout()
		},
		Keys: func(ctx gui.EventCtx) {
			switch e := ctx.Event; {
			case off:
				return
			case e.KeyCode == gui.KeyDown && !is, e.KeyCode == gui.KeyUp && !is:
				v.shut()
				v.picker = &picker{id: k.id, from: open(), first: chosen}
				ctx.Window.SetFocus(find)
			case clear && (e.KeyCode == gui.KeyDelete || e.KeyCode == gui.KeyBackspace):
				empty(ctx.Window)
			default:
				return
			}
			ctx.Consume()
			ctx.Window.InvalidateLayout()
		},
	}
	if is {
		press.State |= gui.AccessStateExpanded
	}
	if off {
		press.Color = c.Surface
	}
	in := at.In(width - look.FieldPadX.Px() - 2*look.SpaceM.Px() - 2*look.FieldBorder.Set() - look.IconLarge.Px())
	button := press.View(at, in.sized(in.Width, in.Silent(text, ink, false)), at.Icon("chevron-down", "", look.IconLarge, c.Muted))
	line := []gui.View{button}
	if clear {
		line = append(line, Press{ID: k.id + "-clear", Role: gui.AccessRoleButton, Says: "Clear " + k.name, More: "Clear (Delete)", Sizing: gui.FixedFixed, Width: smallSide(), Height: smallSide(), Radius: look.ButtonRadius.Px(), Hot: c.Hover, Do: empty}.
			View(at, at.Icon("x", "", look.IconMedium, c.Muted)))
	}
	content := []gui.View{at.fit(look.SpaceXS, line...)}
	if is {
		content = append(content, k.list(at, v.picker, find, items, custom, max(min(width, look.Px(420)), look.Px(200))))
	}
	return gui.Column(bare(gui.ContainerCfg{Content: content}))
}

// shut closes the open list.
func (v *formView) shut() {
	if v.picker != nil {
		v.picker.from.Close()
		v.picker = nil
	}
}

// list is the open one, under its control.
func (k control) list(at Place, pk *picker, find string, items []panelview.Choice, custom bool, width float32) gui.View {
	v, c, many := k.v, at.Colors, k.f.Many()
	if here, ok := pk.from.(*panelview.Here); ok && (pk.all == nil || len(items) > 0 && &pk.all[0] != &items[0] || len(pk.all) != len(items)) {
		pk.all = items
		if many && len(pk.first) > 0 {
			items = slices.Clone(items)
			slices.SortStableFunc(items, func(a, b panelview.Choice) int {
				return slices.Index([]bool{true, false}, slices.Contains(pk.first, a.Key)) - slices.Index([]bool{true, false}, slices.Contains(pk.first, b.Key))
			})
		}
		here.Set(items)
	}
	chosen := k.f.Chosen()
	n := pk.from.Len()
	own := strings.TrimSpace(pk.query)
	if !custom || own == "" {
		own = ""
	} else if first, ok := pk.from.At(0); ok && first.Key == own {
		own = ""
	}
	if own != "" { // what was typed is a choice too, the last one
		n++
	}
	pk.at = max(min(pk.at, n-1), 0)
	item := func(i int) (panelview.Choice, bool) {
		if own != "" && i == n-1 {
			return panelview.Choice{Key: own, Label: "Use “" + own + "”"}, true
		}
		return pk.from.At(i)
	}
	done := func(w *gui.Window) {
		v.shut()
		w.SetFocus(k.id)
	}
	take := func(w *gui.Window, i int) {
		it, ok := item(i)
		if pk.enter = !ok && i < n; pk.enter || i >= n {
			return
		}
		switch at := slices.Index(chosen, it.Key); {
		case !many:
			k.f.Choose([]string{it.Key})
			done(w)
		case at >= 0:
			k.f.Choose(slices.Delete(slices.Clone(chosen), at, at+1))
		default:
			k.f.Choose(append(slices.Clone(chosen), it.Key))
		}
		w.InvalidateLayout()
	}
	list := k.id + "-list"
	move := func(w *gui.Window, by int) {
		pk.at, pk.enter = max(min(pk.at+by, n-1), 0), false
		w.ScrollIndexIntoView(list, pk.at)
	}
	window, height := at.Window.WindowSize()
	width = min(width, float32(window)-look.SpaceXXL.Px())
	in := at.In(width - inset(look.SpaceS, look.MenuBorder))
	now := pk.from.Status()
	if it, ok := item(pk.at); ok && n > 0 {
		if pk.enter {
			at.Window.QueueCommand(func(w *gui.Window) {
				if v.picker == pk && pk.enter {
					take(w, pk.at)
				}
			})
		}
		now = panelview.Plain(panelview.Head(it.Label, maxTitle))
		if slices.Contains(chosen, it.Key) {
			now += ", chosen"
		}
	}
	content := []gui.View{in.textBox(textBox{
		id: find, name: "Find in " + k.name, more: now, text: pk.query, hint: "Find…",
		change: func(text string) {
			pk.query, pk.at, pk.enter = text, 0, false
			pk.from.Search(text)
			at.Window.ScrollIndexIntoView(list, 0)
		},
		enter: func(w *gui.Window) { take(w, pk.at) },
		keys: func(ctx gui.EventCtx) {
			w := ctx.Window
			switch ctx.Event.KeyCode {
			case gui.KeyDown:
				move(w, 1)
			case gui.KeyUp:
				move(w, -1)
			case gui.KeyPageDown:
				move(w, pickRows)
			case gui.KeyPageUp:
				move(w, -pickRows)
			case gui.KeyEscape:
				done(w)
			case gui.KeyTab: // goes on from the control
				done(w)
				w.InvalidateLayout()
				return
			default:
				return
			}
			ctx.Consume()
			w.InvalidateLayout()
		},
	})}
	if n == 0 {
		content = append(content, in.group(gui.ContainerCfg{ID: k.id + "-status", Padding: look.PadAll(look.SpaceM), A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: pk.from.Status()}}, in.In(in.Width-2*look.SpaceM.Px()).Silent(pk.from.Status(), Ink{Color: c.Muted}, true)))
	} else {
		first := int(max(-at.Window.ScrollVerticalOffset(list), 0) / look.Px(pickRow))
		pk.from.See(max(first-pickRows, 0), 4*pickRows)
		most := min(pickRows*look.Px(pickRow), max(float32(height)/2-look.Px(60), look.Px(pickRow)))
		content = append(content, gui.VirtualList(gui.VirtualListCfg{
			ID: list, Sizing: gui.FillFit, MaxHeight: most, Color: c.Bg, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Padding: gui.PaddingNone, FocusDisabled: true,
			A11YCfg: gui.A11YCfg{A11YLabel: k.name}, ItemCount: n,
			ItemKey: func(i int) string {
				if it, ok := item(i); ok {
					return it.Key
				}
				return fmt.Sprint(i)
			},
			ItemView: func(i int, _ float32) gui.View {
				it, ok := item(i)
				if it.Label == "" && !ok {
					it.Label = "Loading…"
				}
				return in.pickLine(list+":"+fmt.Sprint(i), it, slices.Contains(chosen, it.Key) && ok, i == pk.at, func(w *gui.Window) {
					pk.at = i
					take(w, i)
				})
			},
		}))
	}
	return gui.Column(gui.ContainerCfg{
		ID: k.id + "-open", Float: true, FloatZIndex: 20, FloatAutoFlip: true, FloatAnchor: gui.FloatBottomLeft, FloatTieOff: gui.FloatTopLeft, FloatOffsetY: look.SpaceXS.Px(),
		Sizing: gui.FixedFit, Width: width, Color: c.Bg, ColorBorder: c.Border, SizeBorder: look.MenuBorder.Border(), Radius: look.MenuRadius.Radius(), Padding: look.PadAll(look.SpaceS), Spacing: look.SpaceS.Gap(),
		Shadow: &gui.BoxShadow{Color: gui.RGBA(0, 0, 0, 90), OffsetY: 8, BlurRadius: 24}, OnClick: func(ctx gui.EventCtx) { ctx.Consume() }, Content: content,
	})
}

// namespaces are those of the cluster. Who may not list them types the name, and
// a name that is not among them is only marked: the list may be incomplete.
func (k control) namespaces(at Place) gui.View {
	var names []string
	known := false
	if of := k.v.p.opt.Sources.Namespaces; of != nil {
		names, known = of()
	}
	items := make([]panelview.Choice, 0, len(names))
	for _, key := range k.f.Chosen() {
		if !slices.Contains(names, key) {
			it := panelview.Choice{Key: key, Label: key}
			if known {
				it.More = "Not in the list of namespaces"
			}
			items = append(items, it)
		}
	}
	for _, name := range names {
		items = append(items, panelview.Choice{Key: name, Label: name})
	}
	none := ""
	if !known {
		none = "The namespaces cannot be listed. Type a name."
	}
	return k.pick(at, items, !known, func() panelview.Choices { return &panelview.Here{None: none} })
}

// objects are those of one kind, from a view that is open only while the list is.
func (k control) objects(at Place) gui.View {
	return k.pick(at, nil, false, func() panelview.Choices {
		view, of := k.f.Input.View, k.v.p.opt.Sources.Objects
		if view == nil || of == nil {
			return &panelview.Here{None: "The objects cannot be listed here."}
		}
		return of(view, at.Window.InvalidateLayout)
	})
}

func (at Place) pickLine(id string, it panelview.Choice, on, now bool, do func(*gui.Window)) gui.View {
	c, state, color := at.Colors, gui.AccessStateNone, at.Colors.Bg
	if now {
		state, color = gui.AccessStateSelected, c.Selected
	}
	var sign []gui.View
	if on {
		state |= gui.AccessStateChecked
		sign = append(sign, at.Icon("check", "", look.IconMedium, c.Fg))
	}
	in := at.In(at.Width - look.IconLarge.Px() - 2*look.SpaceS.Px() - look.BarSize.Px() - 2)
	texts, high := []gui.View{in.Silent(it.Label, Ink{Size: medium()}, false)}, look.Px(pickRow)
	if it.More != "" {
		texts, high = append(texts, in.Silent(it.More, Ink{Color: c.Muted}, false)), look.Px(pickHigh)
	}
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFixed, Height: high, Color: color, Radius: look.MenuItemRadius.Radius(), SizeBorder: gui.NoBorder, Padding: gui.NewPadding(0, look.BarSize.Px()+2, 0, look.SpaceS.Px()), Spacing: look.SpaceS.Gap(), VAlign: gui.VAlignMiddle, Clip: true,
		Hover: gui.HoverStyle{Color: c.Selected, Cursor: gui.CursorPointingHand}, A11YRole: gui.AccessRoleListItem, A11YState: state,
		A11YCfg: gui.A11YCfg{A11YLabel: panelview.Clean(panelview.Head(it.Label, maxTitle)), A11YDescription: panelview.Clean(panelview.Head(it.More, maxTitle))},
		OnClick: func(ctx gui.EventCtx) {
			ctx.Consume()
			do(ctx.Window)
		},
		Content: []gui.View{at.sized(look.IconLarge.Px(), sign...), in.column(none, texts...)},
	})
}
