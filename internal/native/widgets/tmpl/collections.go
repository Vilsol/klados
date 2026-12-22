package tmpl

import (
	"slices"
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

func init() {
	Register("list", func(at Place, b *panelview.Block) gui.View { return at.list(b.Key, b.V.(*model.BlockList)) })
	Register("steps", func(at Place, b *panelview.Block) gui.View { return at.steps(b.V.(*model.BlockSteps)) })
	Register("timeline", func(at Place, b *panelview.Block) gui.View { return at.timeline(b.Key, b.V.(*model.BlockTimeline)) })
}

// maxDrawn bounds what is drawn of a collection that does not scroll by itself;
// the host sends no more than 200.
const maxDrawn = 500

// more says how many there are besides those drawn.
func (at Place) more(more *int, n int) []gui.View {
	left := panelview.Or(more, 0) + max(n-maxDrawn, 0)
	if left <= 0 {
		return nil
	}
	return []gui.View{at.Text(list.Count(left)+" more not shown", Ink{Color: at.Colors.Muted})}
}

func (at Place) listOf(content ...gui.View) gui.View {
	return at.group(gui.ContainerCfg{A11YRole: gui.AccessRoleList}, content...)
}

func (at Place) list(k string, d *model.BlockList) gui.View {
	if len(d.Items) == 0 {
		return at.column(8, append(at.empty(d.Empty), at.more(d.More, 0)...)...)
	}
	id, items := at.ID(k), d.Items[:min(len(d.Items), maxDrawn)]
	names := memo(at, d, "names", func() []string { return panelview.Names(len(items), func(i int) string { return string(items[i].K) }) })
	title := func(i int) string { return id + ":" + names[i] + ":title" }
	// The arrows go from title to title of those that lead somewhere.
	var stops []string
	for i := range items {
		if at.leads(&items[i]) {
			stops = append(stops, title(i)+leadSuffix(&items[i]))
		}
	}
	at.keep(id, stops)
	rows := make([]gui.View, 0, 2*len(items))
	for i := range items {
		if i > 0 {
			rows = append(rows, gui.Row(bare(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 1, Color: at.Colors.Border.WithOpacity(0.6)})))
		}
		rows = append(rows, at.item(id+":"+names[i], title(i), &items[i], stops))
	}
	return at.column(8, append([]gui.View{at.listOf(rows...)}, at.more(d.More, len(d.Items))...)...)
}

// leads says whether the title of an item is a link.
func (at Place) leads(d *model.BlockListItemsElem) bool {
	if d.OnClick != nil {
		return at.Panel.actions.Can(d.OnClick)
	}
	return at.refLeads(d.Ref)
}

func (at Place) refLeads(ref *model.Ref) bool {
	return ref != nil && panelview.Or(ref.Served, true) && at.Handlers().Open != nil
}

func leadSuffix(d *model.BlockListItemsElem) string {
	if d.OnClick != nil {
		return ""
	}
	return ":open"
}

func (at Place) item(id, titleID string, d *model.BlockListItemsElem, stops []string) gui.View {
	c := at.Colors
	name := panelview.Head(d.Title, maxTitle)
	bar := actionBar{id: id + ":do", actions: d.Actions, inline: 2, small: true, more: "More actions for " + panelview.Plain(name)}
	// What stands beside the title does so while the title has room.
	side := at.In(at.Width)
	side.Ink, side.Short = Ink{Size: small}, true
	beside := float32(0)
	if width := bar.room(at); width > 0 {
		beside = width + 8
	}
	for _, v := range d.Accessories {
		beside += min(side.natural(valueOf(v)), at.Width) + 8
	}
	beside = min(max(beside-8, 0), at.Width)
	room := at.Width
	apart := beside > 0 && at.Width-beside-12 < 128
	if beside > 0 && !apart {
		room -= beside + 12
	}
	var head []gui.View
	in := at.In(room)
	if icon := panelview.Or(d.Icon, ""); icon != "" {
		in = in.In(room - 22)
		head = append(head, gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.NewPadding(2, 0, 0, 0), Content: []gui.View{at.Icon(icon, "", 14, c.Muted)}})))
	}
	ink := Ink{Size: medium}
	var text gui.View
	switch {
	case d.OnClick != nil && at.Panel.actions.Can(d.OnClick):
		ink.Color = c.Link
		if at.Panel.actions.Off(d.OnClick) != "" {
			ink.Color = c.Muted
		}
		text = in.action(titleID, d.OnClick, panelview.Clean(name), "", in.sized(min(in.Width, at.width(name, at.style(ink))+1), in.Silent(name, ink, true)))
	case d.Ref != nil:
		text = in.titled(titleID, name, d.Ref, ink)
	default:
		text = in.Text(name, ink)
	}
	texts := []gui.View{text}
	if d.Subtitle != nil {
		texts = append(texts, in.Text(panelview.Head(*d.Subtitle, maxText), Ink{Color: c.Muted}))
	}
	head = append(head, in.sized(in.Width, texts...))
	content := []gui.View{gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: room, Spacing: gui.SpacingPx(8), Content: head}))}
	if beside > 0 {
		side = side.In(beside)
		var parts []gui.View
		for i, v := range d.Accessories {
			value := valueOf(v)
			width := min(side.natural(value), beside)
			parts = append(parts, gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit, MaxWidth: beside, Content: []gui.View{side.In(width+1).Value(id+":v"+strconv.Itoa(i), value, name)}})))
		}
		if bar.room(at) > 0 {
			parts = append(parts, side.actions(bar))
		}
		content = append(content, gui.Wrap(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: beside, Spacing: gui.SpacingPx(8), VAlign: gui.VAlignMiddle, Content: parts})))
	}
	cfg := bare(gui.ContainerCfg{
		ID: id, Padding: gui.NewPadding(6, 0, 6, 0), Spacing: gui.SpacingPx(12), A11YRole: gui.AccessRoleListItem, Content: content,
		OnKeyDown: func(ctx gui.EventCtx) {
			focus, w := ctx.Window.FocusID(), ctx.Window
			if focus != titleID+leadSuffix(d) {
				return
			}
			if to, ok := step(ctx.Event.KeyCode, slices.Index(stops, focus), len(stops)); ok {
				w.SetFocus(stops[to])
				w.InvalidateLayout()
				ctx.Consume()
			}
		},
	})
	if apart {
		cfg.Spacing = gui.SpacingPx(4)
		return gui.Column(cfg)
	}
	return gui.Row(cfg)
}

// step is where a key goes from the i-th of n things under each other.
func step(key gui.KeyCode, i, n int) (int, bool) {
	to, ok := map[gui.KeyCode]int{gui.KeyDown: i + 1, gui.KeyUp: i - 1, gui.KeyHome: 0, gui.KeyEnd: n - 1}[key]
	return min(max(to, 0), n-1), ok && i >= 0
}

// titled is a title that leads to an object, if anything here opens it.
func (at Place) titled(id, name string, ref *model.Ref, ink Ink) gui.View {
	if !at.refLeads(ref) {
		more := panelview.Or(ref.Kind, "")
		if !panelview.Or(ref.Served, true) {
			more = "Kind " + panelview.Plain(panelview.Or(ref.Kind, panelview.Or(ref.Gvr, ""))) + " is not served by this cluster"
		}
		return at.wrapped(name, ink, gui.TextAlignLeft, more)
	}
	ink.Color = at.Colors.Link
	open := at.Handlers().Open
	return Press{ID: id + ":open", Role: gui.AccessRoleLink, Says: panelview.Clean(name), More: panelview.Plain(panelview.Or(ref.Kind, "")), Do: func(w *gui.Window) { open(w, ref) }}.
		View(at, at.sized(min(at.Width, at.width(name, at.style(ink))+1), at.Silent(name, ink, true)))
}

// stepMarks: each state has a shape and a word, so that the colour is not its
// only sign.
var stepMarks = map[model.BlockStepsStepsElemState]struct{ icon, word, tone string }{
	model.BlockStepsStepsElemStateDone:    {"circle-check", "Done", "ok"},
	model.BlockStepsStepsElemStateCurrent: {"circle-dot", "In progress", "info"},
	model.BlockStepsStepsElemStatePending: {"circle", "Not started", "neutral"},
	model.BlockStepsStepsElemStateFailed:  {"circle-x", "Failed", "error"},
	model.BlockStepsStepsElemStateSkipped: {"minus", "Skipped", "neutral"},
}

// steps stand beside each other where each has room, else under each other.
func (at Place) steps(d *model.BlockSteps) gui.View {
	steps := d.Steps[:min(len(d.Steps), maxDrawn)]
	if len(steps) == 0 {
		return at.Text("No steps", Ink{Color: at.Colors.Muted})
	}
	c := at.Colors
	across := panelview.Or(d.Orientation, "") != model.BlockStepsOrientationVertical && len(steps) <= 8 && at.panelWidth() >= beside
	// The step the run stands at: the current one, or the one that failed.
	now := -1
	for _, state := range []model.BlockStepsStepsElemState{model.BlockStepsStepsElemStateCurrent, model.BlockStepsStepsElemStateFailed} {
		for i := range steps {
			if steps[i].State == state {
				now = max(now, i)
				break
			}
		}
	}
	width := at.Width
	if across {
		width = at.Width / float32(len(steps))
	}
	views := make([]gui.View, len(steps))
	for i := range steps {
		s := &steps[i]
		mark, ok := stepMarks[s.State]
		if !ok {
			mark = stepMarks[model.BlockStepsStepsElemStatePending]
		}
		ink := Ink{Size: medium, Bold: i == now}
		if s.State == model.BlockStepsStepsElemStatePending || s.State == model.BlockStepsStepsElemStateSkipped {
			ink.Color = c.Muted
		}
		in := at.In(width - 24)
		if across {
			in = at.In(width - 12)
		}
		texts := []gui.View{in.Text(panelview.Head(s.Label, maxTitle), ink)}
		if s.Detail != nil {
			texts = append(texts, in.Text(panelview.Head(*s.Detail, maxText), Ink{Color: c.Muted}))
		}
		info := bare(gui.ContainerCfg{A11YRole: gui.AccessRoleListItem, Sizing: gui.FillFit})
		if i == now {
			info.A11YState = gui.AccessStateSelected
		}
		icon := at.Icon(mark.icon, mark.word, 16, at.tint(mark.tone, c.Fg))
		last := i == len(steps)-1
		if across {
			line := []gui.View{icon}
			if !last {
				line = append(line, gui.Row(bare(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 1, Color: c.Border})))
			}
			info.Sizing, info.Width, info.Spacing, info.Padding = gui.FixedFit, width, gui.SpacingPx(4), gui.NewPadding(0, 0, 0, 0)
			info.Content = []gui.View{gui.Row(bare(gui.ContainerCfg{Spacing: gui.SpacingPx(8), Padding: gui.NewPadding(0, 8, 0, 0), VAlign: gui.VAlignMiddle, Content: line})), in.sized(in.Width, texts...)}
			views[i] = gui.Column(info)
			continue
		}
		info.Spacing = gui.SpacingPx(8)
		info.Content = []gui.View{at.rail(16, icon, last), at.onRail(in, last, texts...)}
		views[i] = gui.Row(info)
	}
	if across {
		return gui.Row(bare(gui.ContainerCfg{A11YRole: gui.AccessRoleList, Content: views}))
	}
	return at.listOf(views...)
}

// rail is a sign with the line that leads down to the next one.
func (at Place) rail(width float32, sign gui.View, last bool) gui.View {
	content := []gui.View{sign}
	if !last {
		content = append(content, gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFill, Width: 1, Color: at.Colors.Border})))
	}
	return gui.Column(bare(gui.ContainerCfg{Sizing: gui.FixedFill, Width: width, HAlign: gui.HAlignCenter, Spacing: gui.SpacingPx(4), Padding: gui.NewPadding(1, 0, 4, 0), Content: content}))
}

// onRail are the texts beside it.
func (at Place) onRail(in Place, last bool, texts ...gui.View) gui.View {
	pad := float32(12)
	if last {
		pad = 0
	}
	return gui.Column(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: in.Width, Padding: gui.NewPadding(0, 0, pad, 0), Content: texts}))
}

// timeline has the entries in the order of the host along a rail. The tone
// colours the mark only: the text says what happened.
func (at Place) timeline(k string, d *model.BlockTimeline) gui.View {
	c := at.Colors
	if len(d.Items) == 0 {
		return at.column(8, append([]gui.View{at.Text("Nothing to show", Ink{Color: c.Muted})}, at.more(d.More, 0)...)...)
	}
	id, items := at.ID(k), d.Items[:min(len(d.Items), maxDrawn)]
	names := memo(at, d, "names", func() []string { return panelview.Names(len(items), func(i int) string { return string(items[i].K) }) })
	views := make([]gui.View, len(items))
	for i := range items {
		item := &items[i]
		tone, last := string(panelview.Or(item.Tone, "neutral")), i == len(items)-1
		in := at.In(at.Width - 28)
		name, ink := panelview.Head(item.Title, maxTitle), Ink{Size: medium}
		words, _ := panelview.Relative(item.Time, at.Now(), false)
		when := func(at Place) gui.View { return at.time(&model.ValueTime{At: &item.Time}, "", Ink{Color: c.Muted}) }
		title := func(at Place) gui.View {
			if item.Ref != nil {
				return at.titled(id+":"+names[i], name, item.Ref, ink)
			}
			return at.Text(name, ink)
		}
		long, short := at.width(name, at.style(ink))+4, at.width(words, at.style(Ink{}))+1
		var texts []gui.View
		if long+8+short <= in.Width {
			texts = append(texts, gui.Row(bare(gui.ContainerCfg{Spacing: gui.SpacingPx(8), VAlign: gui.VAlignMiddle, Content: []gui.View{in.sized(long, title(in.In(long))), when(in)}})))
		} else {
			texts = append(texts, title(in), when(in))
		}
		if item.Body != nil {
			texts = append(texts, in.Text(strings.TrimSpace(panelview.Head(*item.Body, maxText)), Ink{Color: c.Muted}))
		}
		sign := gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.NewPadding(5, 0, 0, 0), Content: []gui.View{look.Dot(at.solid(tone), 8)}}))
		if item.Icon != nil {
			sign = at.Icon(*item.Icon, "", 14, at.tint(tone, c.Fg))
		}
		views[i] = gui.Row(bare(gui.ContainerCfg{Spacing: gui.SpacingPx(12), A11YRole: gui.AccessRoleListItem, Content: []gui.View{at.rail(16, sign, last), at.onRail(in, last, texts...)}}))
	}
	return at.column(8, append([]gui.View{at.listOf(views...)}, at.more(d.More, len(d.Items))...)...)
}
