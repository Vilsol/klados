// Package usage draws the Metrics tab of an object: an internal/ui/usage.Feed as
// charts that share the time they show and the cursor.
package usage

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/chart"
	"github.com/Vilsol/klados/internal/realtime"
	core "github.com/Vilsol/klados/internal/ui/chart"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/usage"
)

const (
	large, less = 200, 120 // heights of charts
	narrow      = 560      // two charts have no room side by side below that
	// fewest is how many containers or pods are shown before the user wants more:
	// a workload may have hundreds.
	fewest = 10
)

// Shown is what the user chose for the charts, of whatever object.
type Shown struct {
	Minutes int // 0 is the first of the ranges
	Auto    bool
}

type Options struct {
	// ID is unique in the window, and the start of the IDs in it. Label names the
	// tab for a screen reader.
	ID, Label string
	Shown     *Shown
}

// View is the tab. It reads while it is drawn, until Rest.
type View struct {
	Width float32

	ctx    context.Context
	opt    Options
	feed   *usage.Feed
	span   core.Span
	groups []usage.Group
	charts map[string]*chart.View
	more   int
	focus  string
}

func Open(ctx context.Context, w *gui.Window, reads usage.Reads, ref realtime.ObjectRef, opt Options) *View {
	if opt.Shown.Minutes == 0 {
		opt.Shown.Minutes = usage.Ranges[0].Minutes
	}
	v := &View{ctx: ctx, opt: opt, charts: map[string]*chart.View{}, more: fewest}
	v.feed = usage.New(reads, ref, usage.Options{
		Minutes: opt.Shown.Minutes, Plugins: true,
		Changed: func() {
			v.refill()
			w.InvalidateLayout()
		},
		After: look.After(w),
	})
	return v
}

func chartID(g usage.Group, c usage.Chart) string { return g.Title + ":" + c.Key }

// refill gives the charts what the feed has now. A chart that is still there
// keeps what the user chose.
func (v *View) refill() {
	v.groups = v.feed.Groups(!v.opt.Shown.Auto)
	usage.Shows(&v.span, v.groups)
	var first *chart.View
	for _, g := range v.groups {
		for _, c := range g.Charts {
			id := chartID(g, c)
			view := v.charts[id]
			if view == nil {
				view = chart.New(v.opt.ID+":"+id, &v.span)
				if g.Small {
					view.Height, view.Name = less, c.Title+" of "+g.Title
				}
				v.charts[id] = view
				view.Like = first
			}
			if first == nil {
				first = view
			}
			view.Set(c.Data)
		}
	}
}

// Rest reads nothing more until the next View. What is there stays.
func (v *View) Rest() { v.feed.Stop() }

// Settled says whether it shows what it is there for, or why not.
func (v *View) Settled() bool { return v.feed.Body() != usage.Loading }

func (v *View) HasText() bool          { return v.Settled() }
func (v *View) FocusID() string        { return v.opt.ID }
func (v *View) Focus(w *gui.Window)    { w.SetFocus(v.opt.ID) }
func (v *View) Types(*gui.Window) bool { return false }

func (v *View) Shortcut(*gui.Event, *gui.Window) bool { return false }

// Escape lets go of the zoom or the cursor of the chart that has the keyboard.
func (v *View) Escape(w *gui.Window) bool {
	for _, c := range v.charts {
		if w.IsFocus(c.ID) {
			return c.Escape(w)
		}
	}
	return false
}

func (v *View) View(w *gui.Window) gui.View {
	v.feed.Start(v.ctx)
	c := look.Current()
	var content []gui.View
	body := v.feed.Body()
	if body != usage.NoSource {
		content = append(content, v.bar(c))
	}
	// Of an outage the page tells while it lasts.
	if _, down := errors.AsType[*cluster.UnavailableError](v.feed.Err()); v.feed.Err() != nil && (!down || body != usage.Charts) {
		err := v.feed.Err()
		content = append(content, note(v.opt.ID+":error", "Failed to fetch metrics: "+cluster.Cause(err), c))
	}
	switch {
	case body == usage.Loading:
		content = append(content, says(v.opt.ID+":loading", gui.AccessStateBusy, c, "", "Loading metrics…"))
	case body == usage.NoSource:
		content = append(content, says(v.opt.ID+":none", gui.AccessStateNone, c, usage.NoSourceTitle, usage.NoSourceText))
	case body == usage.Empty && v.feed.Err() == nil:
		content = append(content, says(v.opt.ID+":empty", gui.AccessStateNone, c, "No values", "There are no metrics of this object in the time that is shown."))
	}
	if body == usage.Charts || body == usage.Empty && len(v.groups) > 1 {
		content = append(content, v.all(w, c)...)
	}
	return gui.Column(gui.ContainerCfg{
		ID: v.opt.ID, Sizing: gui.FillFill, Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, Focusable: true, Color: c.Bg, Padding: look.PadAll(look.SpaceXL), SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: v.opt.Label},
		Content: []gui.View{gui.Column(gui.ContainerCfg{
			Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceXL.Gap(), SizeBorder: gui.NoBorder, Content: content,
			AmendLayout: func(ctx gui.EventCtx) { look.RevealFocus(ctx.Window, ctx.Layout, &v.focus) },
		})},
	})
}

// bar has the ranges, if there is a past to choose from, where the axis begins,
// and where the values are from.
func (v *View) bar(c *look.Colors) gui.View {
	var content []gui.View
	if v.feed.Ranged() {
		for _, r := range usage.Ranges {
			content = append(content, look.Button{ID: v.opt.ID + ":range-" + r.Label, Label: r.Label, Says: "Show the last " + r.Label, On: r.Minutes == v.feed.Minutes(), Do: func(w *gui.Window) {
				v.opt.Shown.Minutes = r.Minutes
				v.span.Reset()
				v.feed.SetRange(r.Minutes)
				w.InvalidateLayout()
			}}.View(c))
		}
	}
	if len(content) > 0 {
		content = append(content, gui.Row(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: look.SpaceM.Px(), Height: 1, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder}))
	}
	label, tells := "min: 0", "The axes begin at zero"
	if v.opt.Shown.Auto {
		label, tells = "min: auto", "The axes are as narrow as the values"
	}
	from := v.feed.Source()
	if v.feed.Pending() && v.Settled() {
		from = "Loading…"
	}
	content = append(content, look.Button{ID: v.opt.ID + ":min", Label: label, Says: tells, On: !v.opt.Shown.Auto, Do: func(w *gui.Window) {
		v.opt.Shown.Auto = !v.opt.Shown.Auto
		v.refill()
		w.InvalidateLayout()
	}}.View(c), look.Small(from, c.Muted))
	return gui.Wrap(gui.ContainerCfg{
		ID: v.opt.ID + ":bar", Sizing: gui.FixedFit, Width: v.Width - 2*look.SpaceXL.Px(), Padding: gui.PaddingNone, Spacing: look.SpaceS.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle,
		A11YRole: gui.AccessRoleToolbar, A11YCfg: gui.A11YCfg{A11YLabel: "What the charts show"}, Content: content,
	})
}

func (v *View) all(w *gui.Window, c *look.Colors) (out []gui.View) {
	width := v.Width - 2*look.SpaceXL.Px()
	small := 0
	for _, g := range v.groups {
		if g.Small {
			if small++; small > v.more {
				continue
			}
		}
		if g.Heads != "" {
			out = append(out, heading(g.Heads, look.Strong(g.Heads, c.Fg, look.TextBody.Set())))
		}
		if v.feed.Body() == usage.Empty && g.Title == "" {
			continue
		}
		each, row := width, gui.Column
		if g.Small && width >= look.Px(narrow) {
			each, row = (width-look.SpaceXL.Px())/float32(len(g.Charts)), gui.Row
		}
		var charts []gui.View
		for _, one := range g.Charts {
			charts = append(charts, v.charts[chartID(g, one)].View(w, each))
		}
		content := []gui.View{row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceXL.Gap(), SizeBorder: gui.NoBorder, Content: charts})}
		if g.Title != "" {
			content = slices.Insert(content, 0, heading(g.Title, look.Strong(look.Cut(w, g.Title, look.TextSmall.Set(), true, width), c.Muted, look.TextSmall.Set())))
		}
		out = append(out, gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceXS.Gap(), SizeBorder: gui.NoBorder, Content: content}))
	}
	if left := small - v.more; left > 0 {
		out = append(out, look.Button{ID: v.opt.ID + ":more", Label: fmt.Sprintf("Show %d more", min(left, fewest)), Says: fmt.Sprintf("Show %d more of %d", min(left, fewest), small), Do: func(w *gui.Window) {
			v.more += fewest
			w.InvalidateLayout()
		}}.View(c))
	}
	return out
}

func heading(name string, text gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleHeading, A11YCfg: gui.A11YCfg{A11YLabel: name}, Content: []gui.View{text}})
}

// says stands in place of the charts.
func says(id string, state gui.AccessState, c *look.Colors, title, text string) gui.View {
	wrapped := func(s string, style gui.TextStyle) gui.View {
		style.Align = gui.TextAlignCenter
		return gui.Text(gui.TextCfg{Text: s, TextStyle: style, Mode: gui.TextModeWrap})
	}
	var content []gui.View
	if title != "" {
		content = append(content, wrapped(title, look.StrongStyle(c.Fg, look.TextBody.Set())))
	}
	content = append(content, wrapped(text, look.PlainStyle(c.Muted, look.TextSmall.Set())))
	return gui.Column(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFit, HAlign: gui.HAlignCenter, Padding: gui.NewPadding(look.Px(48), look.SpaceXL.Px(), look.SpaceXL.Px(), look.SpaceXL.Px()), Spacing: look.SpaceS.Gap(), SizeBorder: gui.NoBorder,
		A11YRole: gui.AccessRoleGroup, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: strings.TrimSpace(title + " " + text)}, Content: content,
	})
}

func note(id, text string, c *look.Colors) gui.View {
	t := c.Tones[list.Bad]
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFit, Color: look.Over(t.Fill, c.Bg), Padding: look.Pad(look.SpaceS, look.SpaceL), SizeBorder: gui.NoBorder, Radius: look.BadgeRadius.Radius(),
		A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: text},
		Content: []gui.View{gui.Text(gui.TextCfg{Text: text, TextStyle: look.PlainStyle(t.Text, look.TextSmall.Set()), Mode: gui.TextModeWrap})},
	})
}
