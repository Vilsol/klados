// Command wasmsize measures what a browser build of a go-gui UI like the
// spike costs: the same widgets as ../main.go, klados' realtime types and
// the generated protobuf messages a Session client would decode, over
// 100,000 synthetic rows. Build with GOOS=js GOARCH=wasm; see
// verify/wasmsize.sh.
package main

import (
	"fmt"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend"
	"google.golang.org/protobuf/proto"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
)

type App struct{ Filter string }

func main() {
	msg, _ := proto.Marshal(&kladosv1.ViewQuery{Gvr: "core.v1.pods"})
	row := func(i int) *realtime.Record {
		return &realtime.Record{Name: fmt.Sprintf("pod-%07d", i), Namespace: fmt.Sprintf("ns-%03d", i%40)}
	}
	gui.SetTheme(gui.ThemeDark)
	w := gui.NewWindow(gui.WindowCfg{State: &App{}, Title: "wasmsize", Width: 1600, Height: 1000,
		OnInit: func(w *gui.Window) {
			w.SetView(func(w *gui.Window) gui.View {
				return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Content: []gui.View{
					gui.Input(gui.InputCfg{ID: "filter", Placeholder: fmt.Sprintf("filter (%d bytes)", len(msg)), Width: 360}),
					gui.VirtualList(gui.VirtualListCfg{ID: "rows", ItemCount: 100000, Sizing: gui.FillFill,
						ItemHeight: func(int, float32) float32 { return 26 },
						ItemView: func(i int, _ float32) gui.View {
							r := row(i)
							return gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 26, Content: []gui.View{
								gui.Text(gui.TextCfg{Text: r.Name}), gui.Text(gui.TextCfg{Text: r.Namespace}),
							}})
						}}),
				}})
			})
		}})
	backend.Run(w)
}
