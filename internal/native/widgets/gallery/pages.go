package gallery

import (
	"context"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/chart"
	"github.com/Vilsol/klados/internal/native/widgets/editor"
	"github.com/Vilsol/klados/internal/native/widgets/podshell"
	"github.com/Vilsol/klados/internal/native/widgets/tmpl"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/services"
	charts "github.com/Vilsol/klados/internal/ui/chart"
	text "github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// idle has everything on a page be there, and do nothing.
var idle = tmpl.Handlers{
	Open: func(*gui.Window, *model.Ref) {}, External: func(*gui.Window, string) {}, Copy: func(*gui.Window, string) {}, Filter: func(*gui.Window, string, string, string) {}, Action: func(*gui.Window, *model.Action) {},
}

// page is what a template has klados draw, as high as it is, in so much width of what there
// is: as at the usual text size, 0 for all.
func page(at Stand, name string, width float32, blocks string) gui.View {
	p := keep(at, name, func() (*tmpl.Panel, func()) {
		p := tmpl.New(context.Background(), tmpl.Options{ID: id + name, Handlers: idle})
		if err := p.Set(at.Window, []byte(`{"model":"model/1.0","slot":"detailTab","template":"gallery","blocks":[`+blocks+`]}`)); err != nil {
			panic(err)
		}
		return p, p.Close
	})
	if p.Width = at.Width; width > 0 {
		p.Width = min(p.Width, look.Px(width))
	}
	return wide(p.Width, p.View(at.Window))
}

// actions are the JSON of buttons, each "intent icon label", with "-" for no icon.
func actions(k string, of ...string) string {
	var out []string
	for _, s := range of {
		part := strings.SplitN(s, " ", 3)
		icon := ""
		if part[1] != "-" {
			icon = `"icon":"` + part[1] + `",`
		}
		out = append(out, `{"t":"action","k":"`+k+`:`+part[2]+`","id":"`+part[2]+`","label":"`+part[2]+`","intent":"`+part[0]+`",`+icon+`"kind":"navigate","mutates":false,"navigate":{"to":"tab","tab":"events"}}`)
	}
	return "[" + strings.Join(out, ",") + "]"
}

const manifest = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: cart
spec:
  replicas: 3 # one for each zone
  paused: false`

// states is a component that a template draws, in its states: name, width and blocks.
func states(component string, of ...[3]any) {
	Register(component, func(at Stand) (out []Demo) {
		for _, s := range of {
			out = append(out, Demo{s[0].(string), page(at, component+":"+s[0].(string), float32(s[1].(int)), s[2].(string))})
		}
		return out
	})
}

func init() {
	states("icon",
		[3]any{"Small, after a link", 150, `{"t":"fields","k":"0","layout":"stack","items":[{"label":"Docs","value":{"t":"link","text":"Runbook","url":"https://klados.example"}}]}`},
		[3]any{"Medium, on a button", 150, `{"t":"actions","k":"0","actions":` + actions("0", "default box Open") + `}`},
		[3]any{"Large, before a notice", 260, `{"t":"callout","k":"0","body":"No node has room for it.","tone":"warn"}`},
		[3]any{"Of an empty page", 260, `{"t":"emptyState","k":"0","icon":"box","title":"No pods","body":"Nothing runs in this namespace."}`},
	)
	states("dot",
		[3]any{"The health of an object", 220, `{"t":"fields","k":"0","layout":"stack","items":[
			{"label":"Pod","value":{"t":"badge","text":"cart-6d5f8","tone":"ok","variant":"dot"}},{"label":"Service","value":{"t":"badge","text":"payment","tone":"error","variant":"dot"}}]}`},
		[3]any{"Small, in a tree", 220, `{"t":"tree","k":"0","nodes":[{"k":"a","label":"cart","tone":"ok"},{"k":"b","label":"checkout","tone":"warn"}]}`},
	)
	Register("check", func(at Stand) []Demo {
		on := keep(at, "on", func() (*bool, func()) { return new(bool), nil })
		return []Demo{
			{"In a form", page(at, "form", 220, `{"t":"form","k":"0","id":"check","inputs":[
				{"t":"input","k":"0:force","id":"force","type":"toggle","style":"checkbox","label":"Force"},{"t":"input","k":"0:wait","id":"wait","type":"toggle","style":"checkbox","label":"Wait for it","value":true}]}`)},
			{"In a bar", look.Tick(id+"tick", "Previous container", "Previous container", look.Current().Fg, *on, func(w *gui.Window, now bool) {
				*on = now
				w.InvalidateLayout()
			})},
		}
	})
	states("gauge", [3]any{"", 0, `{"t":"fields","k":"0","layout":"stack","items":[
		{"label":"CPU","value":{"t":"progress","fraction":0.35,"tone":"ok","label":"35%"}},{"label":"Memory","value":{"t":"progress","fraction":0.8,"tone":"warn","label":"80%"}},
		{"label":"Disk","value":{"t":"meter","value":188,"max":200,"fraction":0.94,"tone":"error","label":"94%","thresholds":[{"at":0.7,"tone":"warn"},{"at":0.9,"tone":"error"}]}}]}`})
	states("button-large", [3]any{"", 0, `{"t":"actions","k":"0","actions":` + actions("0", "primary - Apply", "default refresh-cw Restart", "danger - Delete") + `}`})
	states("button-row", [3]any{"In an entry of a list", 0, `{"t":"list","k":"0","items":[{"k":"a","title":"cart","subtitle":"Revision 4","actions":` + actions("a", "default refresh-cw Restart", "default - Compare") + `}]}`})
	states("section", [3]any{"", 0, `{"t":"section","k":"0","title":"Strategy","blocks":[{"t":"text","k":"0.0","text":"Pods are replaced one by one."},{"t":"text","k":"0.1","text":"At most one is missing meanwhile."}]},
		{"t":"section","k":"1","title":"Selector","blocks":[{"t":"text","k":"1.0","text":"app=cart"}]}`})
	const oneCard = `{"t":"card","k":"0.%","title":"%","icon":"box","badge":{"t":"badge","text":"Running","tone":"ok"},"blocks":[{"t":"text","k":"0.%.0","text":"nginx:1.29"},{"t":"text","k":"0.%.1","text":"No restarts"}]}`
	states("card", [3]any{"", 0, `{"t":"grid","k":"0","minWidth":"s","blocks":[` + strings.ReplaceAll(oneCard, "%", "web") + `,` + strings.ReplaceAll(oneCard, "%", "proxy") + `]}`})
	states("tile", [3]any{"", 0, `{"t":"stats","k":"0","items":[{"label":"Ready","value":{"t":"number","value":3,"text":"3"},"sub":"of 4","tone":"ok"},{"label":"Failed","value":{"t":"number","value":1,"text":"1"},"tone":"error"},{"label":"Restarts","value":{"t":"number","value":12,"text":"12"}}]}`})
	states("callout", [3]any{"", 0, `{"t":"callout","k":"0","title":"Rolling out","body":"2 of 3 pods are new.","tone":"info"},{"t":"callout","k":"1","title":"Paused","body":"Nothing changes until it goes on.","tone":"warn"},{"t":"callout","k":"2","title":"Not ready","body":"The secret cart-tls was not found.","tone":"error"}`})
	const someFields = `{"label":"Status","value":{"t":"badge","text":"Running","tone":"ok"}},{"label":"Node","value":{"t":"text","text":"worker-1"}},{"label":"Pod IP","value":{"t":"text","text":"10.0.0.12","mono":true}},{"label":"QoS","value":{"t":"text","text":"Burstable"}},{"label":"Service account","value":{"t":"text","text":"cart"}},{"label":"Priority","value":{"t":"text","text":"0"}}`
	states("fields", [3]any{"Beside each other", 0, `{"t":"fields","k":"0","layout":"grid","items":[` + someFields + `]}`}, [3]any{"Name and value beside each other", 0, `{"t":"fields","k":"0","layout":"stack","items":[` + someFields + `]}`})
	const oneTab = `{"id":"%","label":"%","blocks":[{"t":"text","k":"0/%.0","text":"The routes of %"}]}`
	states("tab-inner", [3]any{"", 0, `{"t":"tabs","k":"0","tabs":[` + strings.ReplaceAll(oneTab, "%", "HTTP") + `,` + strings.ReplaceAll(oneTab, "%", "TCP") + `,` + strings.ReplaceAll(oneTab, "%", "TLS") + `]}`})
	row := func(name, phase, tone, restarts, ports string) string {
		return `{"k":"` + name + `","cells":[{"t":"text","text":"` + name + `","sort":"` + name + `"},{"t":"badge","text":"` + phase + `","tone":"` + tone + `","sort":"` + phase + `"},{"t":"number","text":"` + restarts + `","value":` + restarts + `,"sort":` + restarts + `},{"t":"chips","items":[` + ports + `]}]}`
	}
	const port, ports = `{"text":"80/TCP"}`, `{"text":"80/TCP"},{"text":"443/TCP"},{"text":"9090/TCP"}`
	states("table", [3]any{"", 0, `{"t":"table","k":"0","source":"rows","select":"multi","total":3,"columns":[{"id":"name","label":"Name"},{"id":"phase","label":"Phase"},{"id":"restarts","label":"Restarts","align":"end"},{"id":"ports","label":"Ports","width":"s"}],"rows":[` +
		row("cart-6d5f8", "Running", "ok", "0", port) + `,` + row("checkout-9b2c", "Pending", "info", "0", port) + `,` + row("payment-7f4d", "Failed", "error", "12", ports) + `]}`})
	states("entry", [3]any{"", 340, `{"t":"list","k":"0","items":[{"k":"a","title":"cart-tls","subtitle":"Renewed 3 times so far. The next one is due in 30 days, for the cart and for the shop, as it was the last time","icon":"box","accessories":[{"t":"badge","text":"Ready","tone":"ok"}]},{"k":"b","title":"payment-tls","subtitle":"Expired yesterday","icon":"box","accessories":[{"t":"badge","text":"Expired","tone":"error"}]}]}`})
	states("branch", [3]any{"", 0, `{"t":"tree","k":"0","expandDepth":3,"nodes":[{"k":"d","label":"Deployment cart","tone":"ok","children":[{"k":"r","label":"ReplicaSet cart-6d5f8","tone":"ok","children":[{"k":"p","label":"Pod cart-6d5f8-x2x9p","tone":"ok"}]}]},{"k":"s","label":"Service cart","tone":"ok"}]}`})
	states("label", [3]any{"", 0, `{"t":"fields","k":"0","layout":"stack","items":[{"label":"Labels","value":{"t":"labels","gvr":"core.v1.pods","items":[{"key":"app","value":"cart"},{"key":"tier","value":"front"},{"key":"version","value":"v2"},{"key":"track","value":"stable"}]}}]}`})
	states("listing",
		[3]any{"YAML", 0, `{"t":"code","k":"0","language":"yaml","text":"kind: ConfigMap\nmetadata:\n  name: cart # of the shop\ndata:\n  replicas: 3"}`},
		[3]any{"A command", 0, `{"t":"code","k":"0","language":"shell","text":"kubectl rollout status deployment/cart"}`},
	)
	states("form", [3]any{"", 360, `{"t":"form","k":"0","id":"form","inputs":[
		{"t":"input","k":"0:name","id":"name","type":"text","label":"Name","value":"cart","help":"As it is in the cluster"},{"t":"input","k":"0:replicas","id":"replicas","type":"number","label":"Replicas","value":3},
		{"t":"input","k":"0:pool","id":"pool","type":"select","label":"Node pool","value":"gpu","options":[{"value":"big","label":"Big nodes"},{"value":"spot","label":"Spot nodes"}]},{"t":"input","k":"0:wait","id":"wait","type":"toggle","label":"Wait until it is ready","value":true}]}`})
	states("switch", [3]any{"", 260, `{"t":"form","k":"0","id":"switch","inputs":[
		{"t":"input","k":"0:scale","id":"scale","type":"toggle","label":"Scale by itself","value":true},{"t":"input","k":"0:pause","id":"pause","type":"toggle","label":"Pause the rollout"},
		{"t":"input","k":"0:off","id":"off","type":"toggle","label":"Keep the history","disabled":true,"disabledReason":"Set by the chart"}]}`})

	Register("dialog", func(at Stand) []Demo {
		question := keep(at, "question", func() (*panelview.Question, func()) {
			ref := &ui.Ref{GVR: "apps.v1.deployments", Kind: "Deployment", Namespace: "shop", Name: "cart"}
			return &panelview.Question{Read: true, ActionConfirmation: services.ActionConfirmation{
				Plugin: "scaler", Cluster: "prod-eu", Target: ref, Danger: true, Effect: services.ConfirmEffect{Kind: "delete", Text: "Deletes the object"}, PluginTexts: services.PluginTexts{Title: "Remove the old version?", Body: "Nothing uses it any more."},
			}}, nil
		})
		p := keep(at, "dialog", func() (*tmpl.Panel, func()) {
			p := tmpl.New(context.Background(), tmpl.Options{ID: id + "dialog", Handlers: idle})
			return p, p.Close
		})
		return []Demo{{"", p.Asked(at.Window, question)}}
	})
	Register("toast", func(at Stand) []Demo {
		t := keep(at, "toasts", func() (*tmpl.Toasts, func()) {
			then := time.Now() // which it stays, so they do not go by themselves
			t := &tmpl.Toasts{ID: id + "toasts", Now: func() time.Time { return then }}
			return t, t.Close
		})
		if t.None() {
			t.Tell(at.Window, panelview.Toast{Tone: "ok", Text: "Restarted cart", For: time.Hour})
			t.Tell(at.Window, panelview.Toast{Tone: "error", Text: "The cluster refused it", Details: "The quota of shop allows 10 pods at most.", Button: "Try again", Do: func() {}, For: time.Hour})
		}
		var out []Demo
		for _, view := range t.Views(at.Window) {
			out = append(out, Demo{"", look.InPage(view)})
		}
		return out
	})
	Register("chip", func(at Stand) []Demo {
		on := keep(at, "on", func() (*int, func()) { return new(int), nil })
		c := look.Current()
		var chips []gui.View
		for i, s := range []struct {
			title string
			dot   gui.Color
		}{{"web: bash", c.Healthy}, {"proxy: sh", c.Creating}, {"web: sh", c.Thumb}} {
			chips = append(chips, podshell.Chip(at.Window, id+"chip-"+s.title, s.title, s.title, s.dot, i == *on, func(w *gui.Window) {
				*on = i
				w.InvalidateLayout()
			}, nothing))
		}
		return []Demo{{"The first one is open, the last one has ended", wide(at.Width, gui.Wrap(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceXS.Gap(), SizeBorder: gui.NoBorder, Content: chips}))}}
	})
	Register("chart", func(at Stand) []Demo {
		v := keep(at, "chart", func() (*chart.View, func()) {
			const minutes = 60
			from := float64(time.Date(2026, 12, 28, 9, 0, 0, 0, time.Local).Unix())
			var used, asked charts.Series
			used.Name, asked.Name = "used", "requested"
			for i := range minutes + 1 {
				t := from + float64(i)*60
				used.Points = append(used.Points, charts.Point{T: t, V: 0.2 + 0.1*float64((i*7)%13)/13 + 0.15*float64(i)/minutes})
				asked.Points = append(asked.Points, charts.Point{T: t, V: 0.25})
			}
			span := new(charts.Span)
			span.SetAll(charts.Range{From: from, To: from + minutes*60})
			v := chart.New(id+"chart", span)
			v.Set(charts.Data{Title: "CPU", Unit: charts.Cores, FromZero: true, Series: []charts.Series{used, asked}, Limits: []charts.Limit{{Label: "Limit", Tone: list.Bad, Points: []charts.Point{{V: 0.5}}}}})
			return v, nil
		})
		return []Demo{{"", v.View(at.Window, at.Width)}}
	})
	Register("code", func(at Stand) []Demo {
		code := func(name, label string, edited bool) gui.View {
			e := keep(at, name, func() (*editor.Editor, func()) {
				s := text.NewSession(manifest)
				e := editor.New(s, editor.Options{ID: id + name, Label: label})
				if edited {
					e.SetEditable(at.Window, true)
					wrong := strings.Index(manifest, "false")
					s.Refused = []text.Diagnostic{{From: wrong, To: wrong + len("false"), Severity: text.SevWarning, Message: "It was changed in the cluster meanwhile"}}
				}
				return e, nil
			})
			view, height := e.View(at.Window), e.Height()+4 // the line around it, and some room
			if edited {
				height += look.CodeFoot.Px()
			}
			return gui.Column(gui.ContainerCfg{
				Sizing: gui.FixedFixed, Width: at.Width, Height: height, Padding: gui.PaddingNone, SizeBorder: gui.BorderPx(1), ColorBorder: look.Current().Border, Radius: gui.NoRadius, Content: []gui.View{view},
			})
		}
		return []Demo{{"To read", code("read", "The YAML of cart", false)}, {"To change, with the line below", code("change", "The YAML of cart, to change", true)}}
	})
}
