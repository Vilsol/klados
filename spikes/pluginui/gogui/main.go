// Command gogui is the plugin UI gallery on go-gui: every resolved plugin
// view (spikes/pluginui/plugins) drawn by package render inside mock chrome
// of its slot. n/p or Down/Up switch entries.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/spikes/pluginui/gogui/render"
	"github.com/Vilsol/klados/spikes/pluginui/plugins"
	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

// Entry is one item of the gallery. View is called every frame, so a live
// entry can return a view model that changes; Now is its clock (nil is
// time.Now). OnCommand runs confirmed command actions.
type Entry struct {
	Name      string
	Title     string
	View      func() tmpl.View
	Now       func() time.Time
	OnCommand func(tmpl.VAction) error
	// Subject names the object in the slot chrome's mock rows.
	Subject string
}

// extraEntries is where live entries plug in (a view over a cluster): set
// it from another file of this package, in an init func. Its entries are
// appended after the gallery's; a live entry calls wake when its view
// model changes, from any goroutine, to redraw.
var extraEntries func(wake func()) ([]Entry, error)

type App struct {
	entries []Entry
	sel     int
	status  string
}

func main() {
	shots := flag.String("screenshot-dir", "", "render every entry with go-gui's CPU renderer into DIR/gogui-offscreen-<name>.png and exit; no window")
	start := flag.String("entry", "", "name of the entry shown first")
	list := flag.Bool("list", false, "print the entry names and exit")
	flag.Parse()

	gui.SetTheme(gui.ThemeDark)
	app := &App{}
	w := gui.NewWindow(gui.WindowCfg{
		State:   app,
		Title:   "klados pluginui demo: go-gui",
		Width:   1600,
		Height:  1000,
		BgColor: render.ColBg,
		OnInit:  func(w *gui.Window) { w.SetView(mainView) },
		OnEvent: onEvent,
	})
	wake := func() { w.QueueCommand(func(w *gui.Window) { w.UpdateWindow() }) }
	entries, err := galleryEntries()
	if err != nil {
		log.Fatal(err)
	}
	if extraEntries != nil {
		more, err := extraEntries(wake)
		if err != nil {
			log.Fatal(err)
		}
		entries = append(entries, more...)
	}
	app.entries = entries
	if *list {
		for _, e := range entries {
			fmt.Println(e.Name)
		}
		return
	}
	if *start != "" {
		app.sel = -1
		for i, e := range entries {
			if e.Name == *start {
				app.sel = i
			}
		}
		if app.sel < 0 {
			log.Fatalf("no entry %q", *start)
		}
	}

	if *shots != "" {
		for i, e := range entries {
			app.sel = i
			path := filepath.Join(*shots, "gogui-offscreen-"+e.Name+".png")
			if err := soft.RenderToPNG(w, 1, path); err != nil {
				log.Fatal(err)
			}
			fmt.Println("saved", path)
		}
		return
	}
	backend.Run(w)
	os.Exit(0)
}

func galleryEntries() ([]Entry, error) {
	rs, err := plugins.ResolveAll()
	if err != nil {
		return nil, err
	}
	out := make([]Entry, len(rs))
	for i, r := range rs {
		v := r.View
		t := r.Title
		if r.Variant != "" {
			t += " (" + r.Variant + ")"
		}
		for _, d := range r.Diags {
			log.Printf("%s: %s: %s", r.Name, d.Expr, d.Err)
		}
		out[i] = Entry{
			Name:  r.Name,
			Title: t,
			View:  func() tmpl.View { return v },
			Now:   func() time.Time { return plugins.Now },
			OnCommand: func(a tmpl.VAction) error {
				return fmt.Errorf("the gallery has no cluster: command %q not sent", a.Command)
			},
			Subject: "worker-b",
		}
	}
	return out, nil
}

func onEvent(e *gui.Event, w *gui.Window) {
	if e.Type != gui.EventKeyDown || e.Modifiers&(gui.ModCtrl|gui.ModAlt|gui.ModSuper) != 0 || w.DialogIsVisible() {
		return
	}
	app := gui.State[App](w)
	step := 0
	switch e.KeyCode {
	case gui.KeyN, gui.KeyDown:
		step = 1
	case gui.KeyP, gui.KeyUp:
		step = -1
	default:
		return
	}
	app.sel = (app.sel + step + len(app.entries)) % len(app.entries)
	app.status = ""
	e.IsHandled = true
	w.UpdateWindow()
}

func text(s string, c gui.Color, size float32) gui.View {
	st := gui.CurrentTheme().TextStyleBody
	st.Color = c
	st.Size = size
	return gui.Text(gui.TextCfg{Text: s, TextStyle: st})
}

func mainView(w *gui.Window) gui.View {
	app := gui.State[App](w)
	e := app.entries[app.sel]
	now := e.Now
	if now == nil {
		now = time.Now
	}
	opt := render.Options{
		Now:       now,
		OnCommand: e.OnCommand,
		Subject:   e.Subject,
		OnOpen: func(ref tmpl.VRef) {
			app.status = "open " + render.RefString(ref)
			w.Toast(gui.ToastCfg{Title: "Open", Body: render.RefString(ref), Severity: gui.ToastInfo})
		},
	}
	v := e.View()
	status := fmt.Sprintf("%d/%d  %s  slot %s  ·  n/p or Down/Up switch", app.sel+1, len(app.entries), e.Name, v.Slot)
	if app.status != "" {
		status += "  ·  " + app.status
	}
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Color:   render.ColBg,
		Padding: gui.PaddingNone,
		Spacing: gui.NoSpacing,
		Content: []gui.View{
			sidebar(app),
			gui.Row(gui.ContainerCfg{Sizing: gui.FixedFill, Width: 1, Color: render.ColBorder, Padding: gui.PaddingNone}),
			gui.Column(gui.ContainerCfg{
				Sizing:  gui.FillFill,
				Padding: gui.PaddingNone,
				Spacing: gui.NoSpacing,
				Content: []gui.View{
					gui.Column(gui.ContainerCfg{
						Sizing:  gui.FillFit,
						Padding: gui.NewPadding(10, 16, 10, 16),
						Spacing: gui.SpacingPx(2),
						Content: []gui.View{
							text(e.Title, render.ColFg, 15),
							text(status, render.ColMuted, 12),
						},
					}),
					gui.Column(gui.ContainerCfg{
						Sizing:      gui.FillFill,
						Padding:     gui.PaddingNone,
						ColorBorder: render.ColSurfaceHover,
						SizeBorder:  gui.BorderPx(1),
						Content:     []gui.View{render.View(w, v, opt)},
					}),
				},
			}),
		},
	})
}

func sidebar(app *App) gui.View {
	items := make([]gui.View, len(app.entries))
	for i, e := range app.entries {
		c, bg := render.ColMuted, gui.Color{}
		if i == app.sel {
			c, bg = render.ColFg, render.ColSurfaceHover
		}
		items[i] = gui.Row(gui.ContainerCfg{
			Sizing:  gui.FillFixed,
			Height:  30,
			Color:   bg,
			Radius:  gui.RadiusPx(4),
			Padding: gui.NewPadding(0, 10, 0, 10),
			VAlign:  gui.VAlignMiddle,
			Clip:    true,
			Hover:   gui.HoverStyle{Color: render.ColSurface},
			OnClick: func(ctx gui.EventCtx) {
				a := gui.State[App](ctx.Window)
				a.sel, a.status = i, ""
				ctx.Consume()
			},
			Content: []gui.View{text(e.Name, c, 13)},
		})
	}
	return gui.Column(gui.ContainerCfg{
		ID:         "entries",
		Scrollable: true,
		ScrollMode: gui.ScrollVerticalOnly,
		Sizing:     gui.FixedFill,
		Width:      340,
		Padding:    gui.PadAll(8),
		Spacing:    gui.SpacingPx(2),
		Content:    append([]gui.View{text("Plugin views", render.ColMuted, 12)}, items...),
	})
}
