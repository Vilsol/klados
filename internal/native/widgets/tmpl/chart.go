package tmpl

import (
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/chart"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	core "github.com/Vilsol/klados/internal/ui/chart"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/usage"
)

func init() {
	Register("chart", func(at Place, b *panelview.Block) gui.View { return at.chart(b.Key, b.V.(*model.BlockChart)) })
}

// charted is a chart block of the panel.
type charted struct {
	view   *chart.View
	span   *core.Span
	of     *model.BlockChart
	turn   int // of the usage in it
	extent core.Range
	shows  bool
}

// used is what the panel's object uses, for the charts that the template gave the
// same range: they share it, the time they show, the cursor, and the range that the
// user chooses instead.
type used struct {
	feed  *usage.Feed
	span  core.Span
	turn  int // another one whenever feed has something new
	frame uint64
}

func (p *Panel) restUsages(frame uint64) {
	for _, u := range p.usages {
		if u.frame != frame {
			u.feed.Stop()
		}
	}
}

var chartUnits = map[model.BlockChartUnit]core.Unit{model.BlockChartUnitCpu: core.Cores, model.BlockChartUnitBytes: core.Bytes, model.BlockChartUnitRatio: core.Ratio}

func (at Place) chart(k string, d *model.BlockChart) gui.View {
	p, id := at.Panel, at.ID(k)
	ch := p.charts[k]
	if ch == nil {
		ch = &charted{span: &core.Span{}}
		ch.view = chart.New("", ch.span)
		p.charts[k] = ch
	}
	ch.view.ID = id + ":chart"
	var u *used
	var notes []string
	for _, s := range d.Series {
		label := panelview.Plain(s.Label)
		switch {
		case s.State != nil:
			notes = append(notes, because(label+": not available", string(panelview.Or(s.Error, ""))))
		case s.Usage != nil:
			to, _, refused := p.opt.Site.Allowed("chart", s.Ref)
			if refused != "" {
				notes = append(notes, because(label+": not available", refused))
				continue
			}
			if u == nil {
				minutes := usage.Minutes(string(panelview.Or(d.Range, model.BlockChartRangeA1H)))
				if u = p.usages[minutes]; u == nil {
					u = &used{}
					u.feed = usage.New(p.opt.Site.Reads, to, usage.Options{Minutes: minutes, After: look.After(p.ctx, at.Window), Changed: func() {
						u.turn++
						p.w.InvalidateLayout()
					}})
					p.usages[minutes] = u
				}
			}
		}
	}
	first := u != nil && u.frame != p.frame
	if u != nil {
		u.feed.Start(p.ctx)
		u.frame, ch.view.Span = p.frame, &u.span
	} else {
		ch.view.Span = ch.span
	}
	if ch.of != d || u != nil && ch.turn != u.turn {
		at.fill(ch, u, d)
	}

	content := []gui.View{}
	if u != nil {
		switch body := u.feed.Body(); {
		case body == usage.Loading:
			return at.skeleton("chart", k)
		case body == usage.NoSource:
			notes = append(notes, because(usage.NoSourceTitle, usage.NoSourceText))
		case u.feed.Err() != nil:
			notes = append(notes, because("Failed to fetch metrics", u.feed.Err().Error()))
		}
		if first && u.feed.Ranged() {
			content = append(content, at.ranges(id, u))
		}
	}
	if ch.shows || len(notes) == 0 {
		content = append(content, ch.view.View(at.Window, at.Width))
	}
	for _, n := range notes {
		content = append(content, at.Text(n, Ink{Size: small, Color: at.Colors.Muted}))
	}
	return at.group(gui.ContainerCfg{ID: id, Spacing: gui.SpacingPx(6)}, content...)
}

// fill gives the widget what the block and the usage have now.
func (at Place) fill(ch *charted, u *used, d *model.BlockChart) {
	at.Panel.Made++
	data := core.Data{
		Unit: chartUnits[panelview.Or(d.Unit, "")], FromZero: panelview.Or(d.Min, "") != model.BlockChartMinAuto,
		Kind: map[model.BlockChartKind]core.Kind{model.BlockChartKindArea: core.Area, model.BlockChartKindStackedArea: core.Stacked, model.BlockChartKindBar: core.Bar}[panelview.Or(d.Kind, "")],
	}
	auto := panelview.Or(d.Unit, model.BlockChartUnitAuto) == model.BlockChartUnitAuto
	var names []string
	for _, s := range d.Series {
		if s.State != nil {
			continue
		}
		label, unit := panelview.Plain(s.Label), chartUnits[model.BlockChartUnit(panelview.Or(s.Unit, ""))]
		one := core.Series{Name: label}
		if s.Usage != nil {
			if u == nil {
				continue
			}
			ofCPU := *s.Usage == model.BlockChartSeriesElemUsageCpu
			if unit = core.Bytes; ofCPU {
				unit = core.Cores
			}
			one = u.feed.Total(label, ofCPU)
		}
		for _, p := range s.Points {
			one.Points = append(one.Points, core.Point{T: float64(p.T.UnixMilli()) / 1000, V: p.V})
		}
		if auto && data.Unit == "" {
			data.Unit = unit // there is one axis
		}
		data.Series = append(data.Series, one)
		names = append(names, label)
	}
	data.Title = strings.Join(names, ", ")
	for _, m := range d.Markers {
		data.Limits = append(data.Limits, core.Limit{Label: panelview.Plain(m.Label), Tone: toneOf(string(panelview.Or(m.Tone, ""))), Points: []core.Point{{V: m.Value}}})
	}
	ch.of, ch.view.Height = d, map[model.BlockChartHeight]float32{model.BlockChartHeightS: 120, model.BlockChartHeightL: 320}[panelview.Or(d.Height, "")]
	if ch.view.Height == 0 {
		ch.view.Height = 200
	}
	ch.extent, ch.shows = core.New(data).Extent()
	ch.view.Set(data)
	if u != nil {
		ch.turn = u.turn
	}
	all, any := ch.extent, ch.shows
	for _, other := range at.Panel.charts {
		if other.view.Span == ch.view.Span && other.shows {
			if !any {
				all, any = other.extent, true
			}
			all = core.Range{From: min(all.From, other.extent.From), To: max(all.To, other.extent.To)}
		}
	}
	if any {
		ch.view.Span.SetAll(all)
	}
}

// ranges are those that the user can choose, as klados has the past.
func (at Place) ranges(id string, u *used) gui.View {
	var content []gui.View
	for _, r := range usage.Ranges {
		content = append(content, look.Button{ID: id + ":range-" + r.Label, Label: r.Label, Says: "Show the last " + r.Label, On: r.Minutes == u.feed.Minutes(), Do: func(w *gui.Window) {
			u.span.Reset()
			u.feed.SetRange(r.Minutes)
			w.InvalidateLayout()
		}}.View(at.Colors))
	}
	return at.wrap(6, content...)
}
