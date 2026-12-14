// Command wasmsize measures what a browser build of a Gio UI like the spike
// costs: the same widgets and fonts as ../main.go, klados' realtime types
// and the generated protobuf messages a Session client would decode, over
// 100,000 synthetic rows (the browser cannot run the engine in process).
// Build with GOOS=js GOARCH=wasm; verify/wasmsize.sh prints its sizes.
package main

import (
	"fmt"
	"image"
	"image/color"

	"gioui.org/app"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"google.golang.org/protobuf/proto"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
)

func main() {
	go func() {
		w := new(app.Window)
		th := material.NewTheme()
		th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
		var list widget.List
		list.Axis = layout.Vertical
		var filter widget.Editor
		filter.SingleLine = true
		// A Session message round trip, so the protobuf runtime is linked.
		msg, _ := proto.Marshal(&kladosv1.ViewQuery{Gvr: "core.v1.pods"})
		row := func(i int) *realtime.Record {
			return &realtime.Record{Name: fmt.Sprintf("pod-%07d", i), Namespace: fmt.Sprintf("ns-%03d", i%40)}
		}
		var ops op.Ops
		for {
			switch e := w.Event().(type) {
			case app.DestroyEvent:
				return
			case app.FrameEvent:
				gtx := app.NewContext(&ops, e)
				paint.Fill(gtx.Ops, color.NRGBA{R: 0x0f, G: 0x17, B: 0x2a, A: 0xff})
				layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(material.Editor(th, &filter, fmt.Sprintf("filter (%d bytes)", len(msg))).Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return material.List(th, &list).Layout(gtx, 100000, func(gtx layout.Context, i int) layout.Dimensions {
							r := row(i)
							defer clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, gtx.Dp(26))}.Push(gtx.Ops).Pop()
							return layout.Flex{}.Layout(gtx,
								layout.Flexed(1, material.Label(th, unit.Sp(13), r.Name).Layout),
								layout.Flexed(1, material.Label(th, unit.Sp(13), r.Namespace).Layout))
						})
					}))
				e.Frame(gtx.Ops)
			}
		}
	}()
	app.Main()
}
