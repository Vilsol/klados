package tmpl

import (
	"fmt"
	"image"
	_ "image/png" // for image.DecodeConfig; the toolkit brings WebP
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

func valueOf(v model.Value) *panelview.Value {
	out, _ := v.(*panelview.Value)
	return out
}

// copyWidth is the room of a copy button, taken also while it does not show.
func copyWidth() float32 { return look.Px(24) }

// Value draws a value of any type: its state, or the value with its onClick and
// its copy button. id is an ID (Place.ID) that is only its own, and that of the
// row or tile around it, if there is one: while the pointer is in that, the
// copy button shows. name is what a bar or a chart is called, usually the label
// of its field.
func (at Place) Value(id string, v *panelview.Value, name string) gui.View {
	c := at.Colors
	if at.Ink.Size == 0 {
		at.Ink.Size = small()
	}
	if v == nil {
		return at.Line("—", Ink{Size: at.Ink.Size, Color: c.Muted}, "")
	}
	muted := Ink{Size: at.Ink.Size, Color: c.Muted}
	switch v.State {
	case panelview.Pending:
		return at.loading()
	case panelview.Failed:
		why := panelview.Plain(v.Error)
		return at.Tip(id+":why", why, at.stop(id+":why", why != "", gui.ContainerCfg{
			A11YRole: gui.AccessRoleImage, A11YCfg: gui.A11YCfg{A11YLabel: "Error", A11YDescription: why},
		}, at.Silent("!", Ink{Size: at.Ink.Size, Color: c.Tones[toneError].Text, Bold: true}, false)))
	case panelview.Unavailable:
		why := because("Not available", v.Error)
		return at.Tip(id+":why", why, at.stop(id+":why", true, gui.ContainerCfg{
			A11YRole: gui.AccessRoleStaticText, A11YCfg: gui.A11YCfg{A11YLabel: why},
		}, at.Silent("—", muted, false)))
	case panelview.Empty:
		empty := v.Empty
		if empty == "" {
			empty = "—"
		}
		return at.Line(empty, muted, "")
	}
	more := v.Tooltip
	var trail []gui.View
	if v.State == panelview.Stale {
		more = strings.TrimPrefix(more+", updating", ", ")
		trail = append(trail, look.Dot(c.Muted, look.DotSmall.Set()-2))
		at = at.In(at.Width - look.DotSmall.Px() - look.SpaceXS.Px())
	}
	handlers := at.Handlers()
	if v.Copy != nil && v.Type != "secret" {
		text := *v.Copy
		trail = append(trail, at.copyButton(id, "Copy "+panelview.Plain(text), func(w *gui.Window) { handlers.copy(w, text) }))
		at = at.In(at.Width - copyWidth() - look.SpaceXS.Px())
	}
	body := at.body(id, v, name, more)
	if len(trail) == 0 {
		return body
	}
	return at.fit(look.SpaceXS, append([]gui.View{body}, trail...)...)
}

// copy goes to the clipboard of the window if nobody wants it.
func (h Handlers) copy(w *gui.Window, text string) {
	if h.Copy != nil {
		h.Copy(w, text)
		return
	}
	w.SetClipboard(text)
}

// copyButton shows while the pointer is in the part of the panel that has the
// ID in, or while it has the keyboard.
func (at Place) copyButton(in, says string, do func(*gui.Window)) gui.View {
	return at.sign(in+":copy", "copy", says, at.Window.IsHovered(in) || at.Window.IsFocus(in+":copy"), gui.AccessStateNone, do)
}

// sign is a small button with an icon only.
func (at Place) sign(id, icon, says string, shown bool, state gui.AccessState, do func(*gui.Window)) gui.View {
	color := at.Colors.Muted
	if at.Window.IsHovered(id) || at.Window.IsFocus(id) {
		color = at.Colors.Fg
	}
	press := Press{ID: id, Role: gui.AccessRoleButton, Says: panelview.Head(says, 200), State: state, Width: copyWidth(), Height: look.Px(16), Sizing: gui.FixedFixed, Do: do}
	if !shown {
		return press.View(at)
	}
	return press.View(at, at.Icon(icon, "", look.IconSmall, color))
}

// loading is a value on its way.
func (at Place) loading() gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: min(look.Px(48), at.Width), Height: look.Px(12), Color: at.Colors.Placeholder, Radius: look.BadgeRadius.Radius(), SizeBorder: gui.NoBorder, Padding: gui.PaddingNone,
		A11YRole: gui.AccessRoleImage, A11YState: gui.AccessStateBusy, A11YCfg: gui.A11YCfg{A11YLabel: "Loading"},
	})
}

// stop is where Tab stops to read what a tooltip has to say, if on.
func (at Place) stop(id string, on bool, cfg gui.ContainerCfg, content ...gui.View) gui.View {
	cfg.ID, cfg.Focusable, cfg.Sizing, cfg.Radius, cfg.Content = id, on, gui.FitFit, gui.RadiusPx(look.Px(2)), content
	if on {
		cfg.AmendLayout = at.outline(id)
	}
	return gui.Row(bare(cfg))
}

// controls do something by themselves: an onClick would put one in another.
var controls = []string{"ref", "link", "chips", "labels", "secret"}

// body is the value without its state and copy button. more is its description.
func (at Place) body(id string, v *panelview.Value, name, more string) gui.View {
	k := at.Ink
	k.Color = at.tint(v.Tone, k.Color)
	if v.OnClick != nil && at.Panel.actions.Can(v.OnClick) && !slices.Contains(controls, v.Type) {
		says, extra := at.says(v)
		if extra != "" && more == "" {
			more = extra
		}
		return at.action(id+":do", v.OnClick, says, more, at.plain(id, v, name, "", k))
	}
	view := at.plain(id, v, name, more, k)
	if v.Tooltip == "" || slices.Contains(controls, v.Type) {
		return view
	}
	return at.Tip(id+":more", v.Tooltip, at.stop(id+":more", true, gui.ContainerCfg{}, view))
}

// action is a link that runs an action, or says why it does not.
func (at Place) action(id string, a *model.Action, says, more string, content ...gui.View) gui.View {
	return at.does(id, gui.AccessRoleLink, a, says, more, content...)
}

func (at Place) does(id string, role gui.AccessRole, a *model.Action, says, more string, content ...gui.View) gui.View {
	run := at.Panel.actions
	off := run.Off(a)
	if off != "" {
		more = off
	} else if more == "" {
		if more = panelview.Plain(panelview.Or(a.Url, "")); more == "" {
			more = panelview.Plain(a.Label)
		}
	}
	return Press{ID: id, Role: role, Says: says, More: more, Off: off != "", Do: func(*gui.Window) { run.Run(a) }}.View(at, content...)
}

// says is a value in words, for the name of a link around it, with what its
// tooltip adds.
func (at Place) says(v *panelview.Value) (text, more string) {
	switch d := v.V.(type) {
	case *model.ValueText:
		return panelview.Or(d.Text, ""), ""
	case *model.ValueBadge:
		return panelview.Or(d.Text, ""), ""
	case *model.ValueNumber, *model.ValueQuantity, *model.ValueDuration, *model.ValueBool:
		return at.short(v)
	case *model.ValueTime:
		return timeWords(d, at.Now())
	case *model.ValueIcon:
		return panelview.Or(d.Label, panelview.Or(d.Icon, "")), ""
	case *model.ValueImage:
		return panelview.Or(d.Alt, ""), ""
	case *model.ValueProgress:
		return panelview.Or(d.Label, "Progress"), ""
	case *model.ValueMeter:
		return meterLabel(d), ""
	}
	return v.Type, ""
}

// short is the text of a value that is only that, and what its tooltip says if
// the model has none.
func (at Place) short(v *panelview.Value) (text, more string) {
	switch d := v.V.(type) {
	case *model.ValueNumber:
		if d.Text == nil && d.Value != nil {
			return strconv.FormatFloat(*d.Value, 'g', -1, 64), ""
		}
		return panelview.Or(d.Text, ""), ""
	case *model.ValueQuantity:
		if more = panelview.Or(d.Raw, ""); d.Of != nil {
			more += " / " + *d.Of
		}
		return panelview.Or(d.Text, panelview.Or(d.Raw, "")), more
	case *model.ValueBool:
		text = "No"
		if panelview.Or(d.Value, false) {
			text = "Yes"
		}
		return panelview.Or(d.Text, text), ""
	case *model.ValueDuration:
		precision := min(max(panelview.Or(d.Precision, 2), 1), 4)
		var until time.Time
		switch {
		case d.Since != nil:
			text, until = panelview.Live(*d.Since, at.Now(), true, precision)
		case d.Until != nil:
			text, until = panelview.Live(*d.Until, at.Now(), false, precision)
		case d.Text != nil:
			return *d.Text, ""
		default:
			return panelview.Duration(panelview.Or(d.Seconds, 0), precision), ""
		}
		at.Until(until)
		return text, ""
	}
	return "", ""
}

// plain is the value by its type.
func (at Place) plain(id string, v *panelview.Value, name, more string, k Ink) gui.View {
	c := at.Colors
	switch d := v.V.(type) {
	case *model.ValueText:
		return at.text(id, d, more, k)
	case *model.ValueBadge:
		return at.badge(panelview.Or(d.Text, ""), v.Tone, panelview.Or(d.Variant, "") == model.ValueBadgeVariantDot, more, k)
	case *model.ValueTime:
		return at.time(d, more, k)
	case *model.ValueNumber, *model.ValueQuantity, *model.ValueDuration:
		text, extra := at.short(v)
		if more == "" {
			more = extra
		}
		return at.Line(text, k, more)
	case *model.ValueBool:
		text, _ := at.short(v)
		icon := "x"
		if panelview.Or(d.Value, false) {
			icon = "check"
		}
		color := k.Color
		if !color.IsSet() {
			color = c.Fg
		}
		return at.fit(look.SpaceXS, at.Icon(icon, "", look.IconMedium, color), at.In(at.Width-look.IconMedium.Px()-look.SpaceXS.Px()).Line(text, k, more))
	case *model.ValueProgress:
		return at.progress(d, v.Tone, name, more)
	case *model.ValueMeter:
		return at.meter(d, v.Tone, name, more)
	case *model.ValueRef:
		return at.ref(id, d, more, k)
	case *model.ValueLink:
		return at.link(id, d, more, k)
	case *model.ValueChips:
		return at.chips(id, d, more)
	case *model.ValueLabels:
		return at.labels(id, d, more)
	case *model.ValueIcon:
		color := k.Color
		if !color.IsSet() {
			color = c.Fg
		}
		return at.Icon(panelview.Or(d.Icon, ""), panelview.Clean(panelview.Or(d.Label, panelview.Or(d.Icon, "icon"))), look.IconLarge, color)
	case *model.ValueImage:
		return at.image(d, more)
	case *model.ValueSecret:
		return at.secret(id, d, more)
	case *model.ValueSparkline:
		return at.sparkline(d, v.Tone, name, more)
	}
	return at.unknownValue(v.Type)
}

func (at Place) unknownValue(kind string) gui.View {
	return at.Line("—", Ink{Size: at.Ink.Size, Color: at.Colors.Muted}, "This part needs a newer version of this klados window ("+panelview.Head(panelview.Plain(kind), 40)+")")
}

// maxText bounds a value that wraps: a reader opens the YAML for more.
const maxText = 64 << 10

func (at Place) text(id string, d *model.ValueText, more string, k Ink) gui.View {
	k.Mono = k.Mono || panelview.Or(d.Mono, false)
	text := panelview.Or(d.Text, "")
	switch lines := panelview.Or(d.MaxLines, 1); {
	case lines == 1:
		if more == "" && at.cutShort(text, k) {
			return at.Tip(id+":all", panelview.Clean(text), at.stop(id+":all", false, gui.ContainerCfg{}, at.Line(text, k, "")))
		}
		return at.Line(text, k, more)
	case lines > 1:
		if short := at.clamp(text, k, lines); short != text {
			return at.Tip(id+":all", panelview.Clean(text), at.stop(id+":all", false, gui.ContainerCfg{}, at.sized(at.Width, at.labelled(short, text, k, more))))
		}
	}
	return at.sized(at.Width, at.wrapped(panelview.Head(text, maxText), k, gui.TextAlignLeft, more))
}

// labelled is a text that a screen reader reads as another.
func (at Place) labelled(text, says string, k Ink, more string) gui.View {
	style := at.style(k)
	return gui.Text(gui.TextCfg{
		Text: at.breakable(panelview.Clean(text), style), TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit,
		A11YCfg: gui.A11YCfg{A11YLabel: panelview.Clean(says), A11YDescription: more},
	})
}

// clamp is as much of a text as fits on that many lines.
func (at Place) clamp(text string, k Ink, lines int) string {
	type clamped struct {
		text  string
		lines int
	}
	key := clamped{text, lines}
	return memo(at, key, "clamp", func() string {
		tm, style := at.Window.TextMeasurer(), at.style(k)
		text := panelview.Head(panelview.Clean(text), maxLine)
		if tm == nil {
			return text
		}
		fits := func(s string) bool {
			l, err := tm.LayoutText(at.breakable(s, style), style, at.Width)
			return err != nil || len(l.Lines) <= lines
		}
		if len(text) >= len(key.text) && fits(text) {
			return key.text
		}
		runes := []rune(text)
		lo, hi := 0, len(runes)
		for lo < hi {
			if mid := (lo + hi + 1) / 2; fits(string(runes[:mid]) + "…") {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		return strings.TrimRight(string(runes[:lo]), " \n") + "…"
	})
}

func (at Place) badge(text, tone string, dot bool, more string, k Ink) gui.View {
	if dot {
		k.Color = at.Ink.Color
		return at.fit(look.DotGap, look.Dot(at.solid(tone), look.DotSize.Set()), at.In(at.Width-look.DotSize.Px()-look.DotGap.Px()).Line(text, k, more))
	}
	t := at.Colors.Tones[toneOf(tone)]
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFit, Color: t.Fill, ColorBorder: t.Line, SizeBorder: look.BadgeBorder.Border(), Radius: look.BadgeRadius.Radius(),
		Padding: look.Pad(look.BadgePadY, look.BadgePadX), Content: []gui.View{at.In(at.Width-inset(look.BadgePadX, look.BadgeBorder)).Line(text, Ink{Size: look.BadgeText.Set(), Color: t.Text}, more)},
	})
}

// button is a chip that does something, and looks like it.
func (at Place) button(text, tone string, does *model.Action) gui.View {
	t := at.Colors.Tones[toneOf(tone)]
	ink := Ink{Size: look.BadgeText.Set(), Color: t.Text}
	if tone == "" && at.Panel.actions.Off(does) == "" {
		ink.Color, t.Line, t.Fill = at.Colors.Link, at.Colors.Link, gui.ColorTransparent
	}
	content := []gui.View{at.In(at.Width-inset(look.BadgePadX, look.BadgeBorder)-look.IconSmall.Px()-look.SpaceXS.Px()).Line(text, ink, "")}
	if icon := panelview.Or(does.Icon, ""); icon != "" {
		content = append(content, at.Icon(icon, "", look.IconSmall, ink.Color))
	}
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFit, Color: t.Fill, ColorBorder: t.Line, SizeBorder: look.BadgeBorder.Border(), Radius: look.BadgeRadius.Radius(), VAlign: gui.VAlignMiddle,
		Padding: look.Pad(look.BadgePadY, look.BadgePadX), Spacing: look.SpaceXS.Gap(), Content: content,
	})
}

func timeWords(d *model.ValueTime, now time.Time) (words, more string) {
	at := panelview.Or(d.At, time.Time{})
	switch panelview.Or(d.Format, model.ValueTimeFormatRelative) {
	case model.ValueTimeFormatAbsolute:
		return panelview.Absolute(at), panelview.Words(at, now)
	case model.ValueTimeFormatDate:
		return panelview.Date(at), panelview.Words(at, now)
	case model.ValueTimeFormatBoth:
		return panelview.Words(at, now) + ", " + panelview.Absolute(at), ""
	}
	return panelview.Words(at, now), panelview.Absolute(at)
}

func (at Place) time(d *model.ValueTime, more string, k Ink) gui.View {
	if d.At == nil {
		return at.Line("—", Ink{Size: k.Size, Color: at.Colors.Muted}, more)
	}
	words, extra := timeWords(d, at.Now())
	if more == "" {
		more = extra
	}
	text := words
	switch panelview.Or(d.Format, model.ValueTimeFormatRelative) {
	case model.ValueTimeFormatBoth:
		relative, until := panelview.Relative(*d.At, at.Now(), false)
		at.Until(until)
		text = relative + " (" + panelview.Absolute(*d.At) + ")"
	case model.ValueTimeFormatRelative:
		var until time.Time
		text, until = panelview.Relative(*d.At, at.Now(), at.Short)
		at.Until(until)
		if at.Short && !k.Color.IsSet() {
			k.Color = at.Colors.Muted
		}
	}
	style := at.style(k)
	return gui.Text(gui.TextCfg{
		Text: list.Cut(text, at.Width, func(s string) float32 { return at.width(s, style) }), TextStyle: style,
		A11YCfg: gui.A11YCfg{A11YLabel: words, A11YDescription: more},
	})
}

// leastGauge is how narrow a gauge gets beside its text.
func leastGauge() float32 { return look.Px(32) }

// gauge is a bar and the text beside it, which says the same.
func (at Place) gauge(info gui.ContainerCfg, fraction float64, color gui.Color, marks []float64, label string) gui.View {
	// The bar gives way to its text, down to what can still be read; those above
	// each other are as long as each other. Without room for both the text is under it.
	text := max(at.width(label, at.style(Ink{})), at.width("100%", at.style(Ink{}))) + 1
	most, gaugeHeight, over, gap := look.GaugeWidth.Px(), look.GaugeHeight.Px(), look.Px(2), look.SpaceM.Px()
	width := min(most, at.Width-gap-text)
	under := width < leastGauge()
	if under {
		width = min(most, at.Width)
	}
	part := float32(panelview.Percent(fraction)) / 100
	c := at.Colors
	info.Sizing, info.Width, info.Height, info.A11YRole = gui.FixedFixed, width, gaugeHeight+2*over, gui.AccessRoleProgressBar
	content := []gui.View{at.put(0, over, at.bar(width, gaugeHeight, c.Placeholder))}
	if part > 0 {
		content = append(content, at.put(0, over, at.bar(max(width*part, over), gaugeHeight, color)))
	}
	for _, m := range marks {
		content = append(content, at.put(float32(panelview.Percent(m))/100*(width-over), 0, at.bar(over, gaugeHeight+2*over, c.Fg)))
	}
	info.Content = content
	if under {
		return at.column(look.SpaceXXS, gui.Canvas(bare(info)), at.Silent(label, Ink{Size: small(), Color: c.Muted}, true))
	}
	return at.fit(look.SpaceM, gui.Canvas(bare(info)), at.In(at.Width-width-gap).Silent(label, Ink{Size: small(), Color: c.Muted}, false))
}

// put is a part of a canvas at a place in it.
func (at Place) put(x, y float32, view gui.View) gui.View {
	return gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit, X: x, Y: y, Content: []gui.View{view}}))
}

func (at Place) progress(d *model.ValueProgress, tone, name, more string) gui.View {
	fraction := panelview.Or(d.Fraction, 0)
	if d.TimeRange != nil {
		var until time.Time
		fraction, until = panelview.Elapsed(d.TimeRange.Start, d.TimeRange.End, at.Now())
		at.Until(until)
	}
	if name == "" {
		name = "Progress"
	}
	info := gui.ContainerCfg{A11YCfg: gui.A11YCfg{A11YLabel: name, A11YDescription: more}}
	if panelview.Or(d.Indeterminate, false) {
		info.A11YState = gui.AccessStateBusy
		return at.gauge(info, 1.0/3, at.solid(tone), nil, panelview.Or(d.Label, "In progress"))
	}
	percent := panelview.Percent(fraction)
	info.A11YValue = gui.AccessValue{Now: float32(percent), Max: 100}
	return at.gauge(info, fraction, at.solid(tone), nil, panelview.Or(d.Label, strconv.Itoa(percent)+"%"))
}

func meterLabel(d *model.ValueMeter) string {
	return panelview.Or(d.Label, panelview.Number(panelview.Or(d.Value, 0))+" / "+panelview.Number(panelview.Or(d.Max, 0)))
}

func (at Place) meter(d *model.ValueMeter, tone, name, more string) gui.View {
	low, high, value := panelview.Or(d.Min, 0), panelview.Or(d.Max, 1), panelview.Or(d.Value, 0)
	fraction := panelview.Or(d.Fraction, (value-low)/(high-low))
	if reached := panelview.Reached(d.Thresholds, fraction); reached != "" {
		tone = reached
	}
	label := meterLabel(d)
	if name == "" {
		name = label
	}
	notes := []string{}
	if more != "" {
		notes = append(notes, more)
	}
	var marks []float64
	for _, m := range d.Markers[:min(len(d.Markers), 20)] {
		marks = append(marks, m.At)
		notes = append(notes, fmt.Sprintf("%s at %d%%", panelview.Plain(m.Label), panelview.Percent(m.At)))
	}
	return at.gauge(gui.ContainerCfg{
		A11YCfg:   gui.A11YCfg{A11YLabel: name, A11YDescription: strings.Join(notes, "; ")},
		A11YValue: gui.AccessValue{Now: float32(value), Min: float32(low), Max: float32(high)},
	}, fraction, at.solid(tone), marks, label)
}

// health is the dot that the list of its kind has for an object, a ring for one that
// does not exist.
func (at Place) health(id string, h *model.Health) gui.View {
	c, says := at.Colors, string(h.Level)
	if why := panelview.Plain(panelview.Or(h.Reason, "")); why != "" {
		says += ": " + why
	}
	cfg := gui.ContainerCfg{ID: id + ":health", Sizing: gui.FixedFixed, Width: look.DotSize.Px(), Height: look.DotSize.Px(), Radius: gui.RadiusPx(look.DotSize.Px() / 2), A11YRole: gui.AccessRoleImage, A11YCfg: gui.A11YCfg{A11YLabel: says}}
	switch h.Level {
	case model.HealthLevelHealthy:
		cfg.Color = c.Healthy
	case model.HealthLevelProgressing:
		cfg.Color = c.Creating
	case model.HealthLevelUnhealthy:
		cfg.Color = c.Failed
	default:
		cfg.ColorBorder, cfg.SizeBorder = c.Muted, gui.BorderPx(look.Px(2))
	}
	return at.Tip(cfg.ID, says, gui.Row(bare(cfg)))
}

func (at Place) ref(id string, d *model.ValueRef, more string, k Ink) gui.View {
	if d.Ref == nil {
		return at.Line(panelview.Or(d.Text, ""), k, more)
	}
	ref := d.Ref
	if ref.Health != nil {
		own := *ref
		own.Health = nil
		link := *d
		link.Ref = &own
		in := at.In(at.Width - look.DotSize.Px() - look.DotGap.Px())
		return at.fit(look.DotGap, at.health(id, ref.Health), in.ref(id, &link, more, k))
	}
	kind := panelview.Or(ref.Kind, "")
	text := panelview.Or(d.Text, panelview.Or(ref.Text, ref.Name))
	if panelview.Or(d.ShowKind, false) && kind != "" && !strings.HasPrefix(text, kind+"/") {
		text = kind + " " + text
	}
	open := at.Handlers().Open
	if !panelview.Or(ref.Served, true) || open == nil {
		if !panelview.Or(ref.Served, true) {
			more = "Kind " + panelview.Plain(panelview.Or(ref.Kind, panelview.Or(ref.Gvr, ""))) + " is not served by this cluster"
		} else if more == "" {
			more = kind
		}
		return at.Line(text, k, more)
	}
	if more == "" {
		more = kind
	}
	return at.linked(id, text, more, k, func(w *gui.Window) { open(w, ref) })
}

// linked is a text that leads somewhere.
func (at Place) linked(id, text, more string, k Ink, do func(*gui.Window), after ...gui.View) gui.View {
	k.Color = at.Colors.Link
	in, long := at.In(at.Width-(look.IconSmall.Px()+look.SpaceXS.Px())*float32(len(after))), at.width(text, at.style(k))+1
	// The name of an object is whole, an address has its end in the tip.
	line := in.Silent(text, k, false)
	if long > in.Width && len(after) == 0 {
		line = in.sized(in.Width, in.Silent(text, k, true))
	}
	return Press{ID: id + ":open", Role: gui.AccessRoleLink, Says: panelview.Clean(text), More: more, Do: do}.View(at, append([]gui.View{line}, after...)...)
}

func (at Place) link(id string, d *model.ValueLink, more string, k Ink) gui.View {
	url := panelview.Or(d.Url, "")
	if more == "" {
		more = url
	}
	if !panelview.Or(d.Safe, true) || !panelview.WebURL(url) {
		return at.Line(panelview.Or(d.Text, url), k, panelview.Plain(more))
	}
	text := panelview.Or(d.Text, panelview.HostPath(url))
	open := at.Handlers().External
	if open == nil {
		return at.Line(text, k, more)
	}
	return at.linked(id, text, more, k, func(w *gui.Window) { open(w, url) }, at.Icon("external-link", "", look.IconSmall, at.Colors.Link))
}

func more(n int) string { return "+" + strconv.Itoa(n) + " more" }

// rest is what a list of small things lacks, and how to ask for more of it.
type rest struct {
	k          string
	shown      int
	more, next *int
}

func (at Place) items(id, says string, gap *look.Length, items []gui.View, rest rest) gui.View {
	if i := at.seam(rest.k, id, len(items)); i >= 0 {
		items[i] = at.began(rest.k, id, len(items), gui.FitFit, items[i])
	}
	if n := panelview.Or(rest.more, 0); n > 0 {
		last := gui.ContainerCfg{Sizing: gui.FitFit, A11YRole: gui.AccessRoleListItem}
		if to := panelview.Or(rest.next, 0); rest.k != "" && to > 0 && at.Handlers().SelectTab != nil {
			last.Content = []gui.View{at.pressed(id+":more", more(n), "Show "+list.Count(to-rest.shown)+" more", "", at.ask(rest.k, rest.shown, to))}
		} else {
			last.A11YDescription = strconv.Itoa(n) + " more not shown"
			last.Content = []gui.View{at.Line(more(n), Ink{Size: small(), Color: at.Colors.Muted}, "")}
		}
		items = append(items, gui.Row(bare(last)))
	}
	return gui.Wrap(bare(gui.ContainerCfg{
		ID: id + ":items", Sizing: gui.FixedFit, Width: at.Width, Spacing: gap.Gap(), VAlign: gui.VAlignMiddle,
		A11YRole: gui.AccessRoleList, A11YCfg: gui.A11YCfg{A11YDescription: says}, Content: items,
	}))
}

func (at Place) chips(id string, d *model.ValueChips, says string) gui.View {
	square := panelview.Or(d.Variant, "") == model.ValueChipsVariantSquare
	open := at.Handlers().Open
	out := make([]gui.View, 0, len(d.Items))
	for i, chip := range d.Items[:min(len(d.Items), maxDrawn)] {
		tone := string(panelview.Or(chip.Tone, ""))
		tip := panelview.Or(chip.Tooltip, "")
		part := id + ":chip" + strconv.Itoa(i)
		cfg := gui.ContainerCfg{Sizing: gui.FitFit, A11YRole: gui.AccessRoleListItem}
		if square {
			if tip == "" {
				tip = chip.Text
			}
			cfg.ID, cfg.A11YLabel = part, tip
			cfg.Sizing, cfg.Width, cfg.Height, cfg.Color, cfg.Radius = gui.FixedFixed, look.SquareSize.Px(), look.SquareSize.Px(), at.solid(tone), look.SquareRadius.Radius()
			out = append(out, at.Tip(part, tip, gui.Row(bare(cfg))))
			continue
		}
		if tip == "" && at.In(at.Width-inset(look.BadgePadX, look.BadgeBorder)).cutShort(chip.Text, Ink{Size: small()}) {
			tip = panelview.Clean(chip.Text)
		}
		if ref := chip.Ref; ref != nil && panelview.Or(ref.Served, true) && open != nil {
			if tip == "" {
				tip = panelview.Or(ref.Kind, "")
			}
			t := at.Colors.Tones[toneOf(tone)]
			cfg.Content = []gui.View{Press{
				ID: part, Role: gui.AccessRoleLink, Says: panelview.Clean(chip.Text), More: tip, Color: t.Fill, Border: t.Line, Radius: look.BadgeRadius.Px(), Edge: look.BadgeBorder, Padding: look.Pad(look.BadgePadY, look.BadgePadX),
				Do: func(w *gui.Window) { open(w, ref) },
			}.View(at, at.In(at.Width-inset(look.BadgePadX, look.BadgeBorder)).Silent(chip.Text, Ink{Size: look.BadgeText.Set(), Color: t.Text}, false))}
		} else if chip.OnClick != nil && at.Panel.actions.Can(chip.OnClick) {
			cfg.Content = []gui.View{at.does(part, gui.AccessRoleButton, chip.OnClick, panelview.Clean(chip.Text), tip, at.button(chip.Text, tone, chip.OnClick))}
		} else {
			cfg.Content = []gui.View{at.badge(chip.Text, tone, false, tip, Ink{Size: small()})}
			if tip != "" {
				cfg.Content[0] = at.Tip(part, tip, at.stop(part, true, gui.ContainerCfg{}, cfg.Content[0]))
			}
		}
		if chip.Ref != nil && chip.Ref.Health != nil {
			cfg.Spacing, cfg.VAlign = look.DotGap.Gap(), gui.VAlignMiddle
			cfg.Content = append([]gui.View{at.health(part, chip.Ref.Health)}, cfg.Content...)
		}
		out = append(out, gui.Row(bare(cfg)))
	}
	return at.items(id, says, look.SpaceXS, out, rest{string(panelview.Or(d.K, "")), len(d.Items), d.More, d.Next})
}

func (at Place) labels(id string, d *model.ValueLabels, says string) gui.View {
	h := at.Handlers()
	c := at.Colors
	gvr := panelview.Or(d.Gvr, "")
	filters := h.Filter != nil && gvr != "" && panelview.Or(d.FilterLink, true)
	key, value := at.style(Ink{Size: small(), Color: c.Link, Mono: true}), at.style(Ink{Size: small(), Mono: true})
	equals := key
	equals.Color = c.Muted
	build := func(part string, item model.ValueLabelsItemsElem) gui.View {
		text := item.Key + "=" + item.Value
		room := at.In(at.Width - copyWidth() - look.SpaceXS.Px() - inset(look.LabelPadX, look.LabelBorder))
		measure := func(s string) float32 { return at.width(s, value) }
		name, rest := panelview.Head(panelview.Plain(item.Key), maxLine), panelview.Head(panelview.Plain(item.Value), maxLine)
		cfg := gui.RTFCfg{A11YCfg: gui.A11YCfg{A11YLabel: panelview.Clean(text)}}
		cfg.RichText.Runs = []gui.RichTextRun{gui.RichRun(name, key), gui.RichRun("=", equals), gui.RichRun(rest, value)}
		line := gui.RTF(cfg)
		if measure(name+"="+rest) > room.Width { // the value under its key
			cfg.Mode, cfg.RichText.Runs = gui.TextModeWrap, []gui.RichTextRun{gui.RichRun(room.breakable(name+"=", key), key)}
			under := gui.RTFCfg{Mode: gui.TextModeWrap, RichText: gui.RichText{Runs: []gui.RichTextRun{gui.RichRun(room.breakable(rest, value), value)}}}
			line = room.sized(room.Width, gui.RTF(cfg), gui.RTF(under))
		}
		label := gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit, Padding: look.Pad(look.LabelPadY, look.LabelPadX), Content: []gui.View{line}}))
		if filters {
			label = Press{
				ID: part + ":filter", Role: gui.AccessRoleButton, Says: panelview.Clean(text), More: "List " + panelview.Plain(gvr) + " with " + panelview.Plain(text), Padding: look.Pad(look.LabelPadY, look.LabelPadX),
				Do: func(w *gui.Window) { h.Filter(w, gvr, item.Key, item.Value) },
			}.View(at, line)
		}
		return gui.Row(bare(gui.ContainerCfg{
			ID: part, Sizing: gui.FitFit, Color: c.Bg, ColorBorder: c.Border, SizeBorder: look.LabelBorder.Border(), Radius: look.LabelRadius.Radius(), VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleListItem,
			Content: []gui.View{label, at.sign(part+":copy", "copy", "Copy "+panelview.Plain(text), true, gui.AccessStateNone, func(w *gui.Window) { h.copy(w, text) })},
		}))
	}
	focus := at.Window.FocusID()
	out := make([]gui.View, 0, len(d.Items))
	for _, item := range d.Items[:min(len(d.Items), maxDrawn)] {
		part := id + ":" + strings.ReplaceAll(panelview.Head(panelview.Plain(item.Key), maxID), ":", ".")
		if at.Window.IsHovered(part) || strings.HasPrefix(focus, part) {
			out = append(out, build(part, item))
			continue
		}
		// There can be hundreds, and only the ones above ever look different.
		out = append(out, memo(at, [2]string{part, item.Value}, gvr, func() gui.View { return build(part, item) }))
	}
	return at.items(id, says, look.LabelGap, out, rest{string(panelview.Or(d.K, "")), len(d.Items), d.More, d.Next})
}

// maxPixels is how wide and how high an image may be: a small file can unpack
// to more than there is memory for.
const maxPixels = 4096

// sizeOf is the size of an image, the zero one if it is not to be drawn.
func sizeOf(file string) image.Config {
	f, err := os.Open(file)
	if err != nil {
		return image.Config{}
	}
	defer f.Close()
	size, _, err := image.DecodeConfig(f)
	if err != nil || min(size.Width, size.Height) < 1 || max(size.Width, size.Height) > maxPixels {
		return image.Config{}
	}
	return size
}

// drawingFile is a file of an image as it is now. Many rows may have the same.
type drawingFile struct {
	path     string
	size     int64
	modified time.Time
}

// drawing is an SVG file as klados writes it, "" if it is not to be drawn.
func (p *Panel) drawing(file string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	key := drawingFile{file, fi.Size(), fi.ModTime()}
	svg, done := p.drawings[key]
	if !done {
		if src, err := io.ReadAll(io.LimitReader(f, ui.MaxPicture+1)); err == nil {
			svg = ui.Drawing(string(src))
		}
		p.drawings[key] = svg
	}
	return svg
}

func (at Place) image(d *model.ValueImage, more string) gui.View {
	src, alt := panelview.Or(d.Src, ""), panelview.Clean(panelview.Or(d.Alt, ""))
	file := ""
	if asset := at.Handlers().Asset; asset != nil && strings.HasPrefix(src, "/plugins/") && !strings.Contains(src, "..") {
		file = asset(src)
	}
	if file == "" {
		return at.Line(alt, Ink{Size: at.Ink.Size, Color: at.Colors.Muted}, "Image not from the plugin's assets")
	}
	height := map[model.ValueImageSize]float32{"s": 16, "l": 64}[panelview.Or(d.Size, "m")]
	if height == 0 {
		height = 32
	}
	none := func() gui.View {
		return at.Line(alt, Ink{Size: at.Ink.Size, Color: at.Colors.Muted}, "This image cannot be shown")
	}
	info := gui.A11YCfg{A11YLabel: alt, A11YDescription: more}
	if strings.EqualFold(filepath.Ext(file), ".svg") {
		svg := memo(at, d, "svg", func() string { return at.ink(at.Panel.drawing(file)) })
		if svg == "" {
			return none()
		}
		return gui.Svg(gui.SvgCfg{SvgData: svg, Width: height, Height: height, Sizing: gui.FixedFixed, NoAnimate: true, Padding: gui.PaddingNone, A11YCfg: info})
	}
	shape := memo(at, d, "size", func() image.Config { return sizeOf(file) })
	if shape.Width == 0 {
		return none()
	}
	width := min(height*float32(shape.Width)/float32(shape.Height), at.Width)
	return gui.Image(gui.ImageCfg{Src: file, Width: width, Height: width * float32(shape.Height) / float32(shape.Width), A11YCfg: info})
}

// points of a line are as many as it has pixels, at most.
const maxPoints = 1000

func (at Place) sparkline(d *model.ValueSparkline, tone, name, more string) gui.View {
	points := d.Points[:min(len(d.Points), maxPoints)]
	usage := panelview.Or(d.Usage, "")
	if len(points) == 0 && usage != "" {
		return at.loading()
	}
	unit := string(panelview.Or(d.Unit, ""))
	what := name
	switch usage {
	case model.ValueSparklineUsageCpu:
		unit, what = or(unit, "cpu"), or(what, "CPU")
	case model.ValueSparklineUsageMemory:
		unit, what = or(unit, "bytes"), or(what, "Memory")
	}
	says := or(what, "Trend") + ", no data"
	if n := len(points); n > 0 {
		f := func(v float64) string { return panelview.Unit(v, unit) }
		says = fmt.Sprintf("%s, min %s, max %s, latest %s", or(what, "Trend"), f(slices.Min(points)), f(slices.Max(points)), f(points[n-1]))
	}
	color := at.solid(tone)
	return gui.DrawCanvas(gui.DrawCanvasCfg{
		Sizing: gui.FixedFixed, Width: min(look.Px(96), at.Width), Height: look.Px(20), Clip: true, A11YCfg: gui.A11YCfg{A11YLabel: says, A11YDescription: more},
		OnDraw: func(dc *gui.DrawContext) {
			if len(points) < 2 {
				if len(points) == 1 {
					dc.Line(0, dc.Height/2, dc.Width, dc.Height/2, color, 1.5)
				}
				return
			}
			low, high := slices.Min(points), slices.Max(points)
			line := make([]float32, 0, 2*len(points))
			for i, v := range points {
				y := 0.0
				if high > low {
					y = (v/2 - low/2) / (high/2 - low/2) // halves: the span of two huge numbers is not finite
				}
				line = append(line, float32(i)*dc.Width/float32(len(points)-1), dc.Height-1-float32(y)*(dc.Height-2))
			}
			dc.Polyline(line, color, 1.5)
		},
	})
}

func or(a, b string) string {
	if a == "" {
		return b
	}
	return a
}

// secret is a value that the user asked to see. It is nowhere else, and gone with
// the frame that does not draw it, with the panel's rest and with a change of the
// Secret (rev).
type secret struct {
	text   panelview.SecretText
	shown  bool
	busy   bool
	copied time.Time // until then
	rev    string
	failed string
	frame  uint64
}

func (at Place) secret(id string, d *model.ValueSecret, more string) gui.View {
	p, h, c := at.Panel, at.Handlers(), at.Colors
	s, rev := p.secrets[id], fmt.Sprintf("%q", []string{panelview.Or(d.Namespace, ""), panelview.Or(d.Name, ""), panelview.Or(d.Key, ""), panelview.Or(d.Rev, "")})
	if s == nil || s.rev != rev {
		s = &secret{rev: rev}
		p.secrets[id] = s
	}
	s.frame = p.frame
	k := Ink{Size: at.Ink.Size, Mono: true}
	buttons := float32(0)
	if h.Reveal != nil {
		buttons = 2 * (copyWidth() + look.SpaceXS.Px())
	}
	in := at.In(at.Width - buttons)
	content := []gui.View{at.Line("••••••", k, more)}
	switch {
	case !s.shown:
	case s.text.Text == "":
		content[0] = at.Line("(empty)", Ink{Size: at.Ink.Size, Color: c.Muted}, "")
	case at.Short:
		content[0] = in.Line(s.text.Text, k, s.text.Note)
	default:
		text := []gui.View{in.Text(s.text.Text, k)}
		if s.text.Note != "" {
			text = append(text, in.Text(s.text.Note, Ink{Size: small(), Color: c.Muted}))
		}
		content[0] = at.sized(in.Width, gui.Column(bare(gui.ContainerCfg{Sizing: gui.FillFit, Spacing: look.SpaceXXS.Gap(), Content: text})))
	}
	if s.failed != "" {
		content = append(content, at.Tip(id+":why", s.failed, at.stop(id+":why", true, gui.ContainerCfg{
			A11YRole: gui.AccessRoleImage, A11YCfg: gui.A11YCfg{A11YLabel: "Error", A11YDescription: s.failed},
		}, at.Silent("!", Ink{Size: small(), Color: c.Tones[toneError].Text, Bold: true}, false))))
	}
	if h.Reveal == nil {
		return at.fit(look.SpaceXS, content...)
	}
	read := func(copies bool, then func(w *gui.Window, b64 string)) func(*gui.Window) {
		return func(w *gui.Window) {
			if s.busy {
				return
			}
			s.busy, s.failed = true, ""
			w.InvalidateLayout()
			h.Reveal(d, copies, func(b64 string, err error) {
				if s.busy = false; p.secrets[id] != s || p.closed {
					return
				}
				w.InvalidateLayout()
				if err != nil {
					s.failed = panelview.Plain(err.Error())
					return
				}
				then(w, b64)
			})
		}
	}
	decode := string(panelview.Or(d.Decode, ""))
	key, state := panelview.Plain(panelview.Or(d.Key, "")), gui.AccessStateNone
	if s.busy {
		state = gui.AccessStateBusy
	}
	icon, verb := "eye", "Reveal"
	toggle := read(false, func(_ *gui.Window, b64 string) { s.text, s.shown = panelview.Secret(b64, decode), true })
	if s.shown {
		icon, verb = "eye-off", "Hide"
		toggle = func(w *gui.Window) {
			s.text, s.shown = panelview.SecretText{}, false
			w.InvalidateLayout()
		}
	}
	taken, takes := "copy", "Copy value of "
	if p.now.Before(s.copied) {
		at.Until(s.copied)
		taken, takes = "check", "Copied value of "
	}
	content = append(content, at.sign(id+":reveal", icon, verb+" value of "+key, true, state, toggle),
		at.sign(id+":copy", taken, takes+key, true, gui.AccessStateNone, read(true, func(w *gui.Window, b64 string) {
			h.copy(w, panelview.SecretCopy(b64, decode))
			s.copied = p.opt.Now().Add(copiedFor)
		})))
	return at.fit(look.SpaceXS, content...)
}
