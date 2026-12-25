package tmpl

import (
	"cmp"
	"fmt"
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
	own    core.Span // of a chart that shares none
	of     *model.BlockChart
	extent core.Range
	shows  bool
}

// shared is what the charts have in common to which the template gave the same
// range: the time they show and the cursor.
type shared struct {
	core.Span
	frame uint64
}

var chartUnits = map[model.BlockChartUnit]core.Unit{model.BlockChartUnitCpu: core.Cores, model.BlockChartUnitBytes: core.Bytes, model.BlockChartUnitRatio: core.Ratio}

func (at Place) chart(k string, d *model.BlockChart) gui.View {
	p, id := at.Panel, at.ID(k)
	ch := p.charts[k]
	if ch == nil {
		ch = &charted{}
		ch.view = chart.New("", &ch.own)
		p.charts[k] = ch
	}
	ch.view.ID, ch.view.Span = id+":chart", &ch.own
	content := []gui.View{}
	if key := panelview.Or(d.RangeKey, ""); key != "" {
		s := p.spans[key]
		if s == nil {
			s = &shared{}
			p.spans[key] = s
		}
		ch.view.Span = &s.Span
		if s.frame != p.frame {
			content = append(content, at.ranges(id, key, s, d))
		}
		s.frame = p.frame
	}
	if ch.of != d {
		at.fill(ch, d)
	}

	var notes []string
	waits := false
	ch.view.Note = ""
	for _, s := range d.Series {
		label, why := panelview.Plain(s.Label), string(panelview.Or(s.Error, ""))
		switch panelview.Or(s.State, "") {
		case model.StatePending:
			if waits = true; len(s.Points) > 0 { // of the range before
				ch.view.Note = "As before; reading the last " + string(panelview.Or(d.Range, "")) + "…"
			}
		case model.StateStale:
			notes = append(notes, because(label+": not up to date", why))
		case model.StateError, model.StateUnavailable:
			notes = append(notes, because(label+": not available", why))
		}
	}
	switch {
	case ch.shows || !waits && len(notes) == 0:
		content = append(content, ch.view.View(at.Window, at.Width))
	case waits:
		content = append(content, at.skeleton("chart", k))
	}
	for _, n := range notes {
		content = append(content, at.Text(n, Ink{Size: small, Color: at.Colors.Muted}))
	}
	return at.group(gui.ContainerCfg{ID: id, Spacing: gui.SpacingPx(6)}, content...)
}

// fill gives the widget what the block has now.
func (at Place) fill(ch *charted, d *model.BlockChart) {
	at.Panel.Made++
	data := core.Data{
		Unit: chartUnits[panelview.Or(d.Unit, "")], FromZero: panelview.Or(d.Min, "") != model.BlockChartMinAuto,
		Kind: map[model.BlockChartKind]core.Kind{model.BlockChartKindArea: core.Area, model.BlockChartKindStackedArea: core.Stacked, model.BlockChartKindBar: core.Bar}[panelview.Or(d.Kind, "")],
	}
	auto := panelview.Or(d.Unit, model.BlockChartUnitAuto) == model.BlockChartUnitAuto
	var names []string
	for _, s := range d.Series {
		if s.State != nil && len(s.Points) == 0 {
			continue
		}
		label, unit := panelview.Plain(s.Label), chartUnits[model.BlockChartUnit(panelview.Or(s.Unit, ""))]
		one := core.Series{Name: label}
		for _, p := range s.Points {
			one.Points = append(one.Points, core.Point{T: float64(p.T.UnixMilli()) / 1000, V: p.V})
		}
		if auto && data.Unit == "" {
			data.Unit = unit // there is one axis
		}
		data.Series = append(data.Series, one)
		names = append(names, label)
	}
	data.Title = strings.Join(names[:min(len(names), 3)], ", ")
	if left := len(names) - 3; left > 0 {
		data.Title += fmt.Sprintf(" and %d more", left)
	}
	for _, m := range d.Markers {
		data.Limits = append(data.Limits, core.Limit{Label: panelview.Plain(m.Label), Tone: toneOf(string(panelview.Or(m.Tone, ""))), Points: []core.Point{{V: m.Value}}})
	}
	ch.of, ch.view.Height = d, map[model.BlockChartHeight]float32{model.BlockChartHeightS: 120, model.BlockChartHeightL: 320}[panelview.Or(d.Height, "")]
	if ch.view.Height == 0 {
		ch.view.Height = 200
	}
	ch.extent, ch.shows = core.New(data).Extent()
	ch.view.Set(data)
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

// ranges are those that the user can choose.
func (at Place) ranges(id, key string, s *shared, d *model.BlockChart) gui.View {
	drawn := string(panelview.Or(d.Range, ""))
	now := cmp.Or(at.Memory().Tab(key), drawn)
	if now == drawn {
		delete(at.Panel.asked, key)
	} else if ask := at.Handlers().SelectTab; ask != nil && at.Panel.asked[key] != now {
		at.Panel.asked[key] = now
		at.Window.QueueCommand(func(*gui.Window) { ask(key, now) })
	}
	var content []gui.View
	for _, r := range usage.Ranges {
		content = append(content, look.Button{ID: id + ":range-" + r.Label, Label: r.Label, Says: "Show the last " + r.Label, On: r.Label == now, Do: func(w *gui.Window) {
			s.Reset()
			at.Memory().SetTab(key, r.Label)
			w.InvalidateLayout()
		}}.View(at.Colors))
	}
	return at.wrap(6, content...)
}
