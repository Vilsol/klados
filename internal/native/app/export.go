package app

import (
	"context"
	"errors"

	"github.com/adrg/xdg"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/desktop/portal"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/shell"
)

func (a *App) canExport() bool {
	return a.stream() == nil && a.listShown() && a.sh.List().Table.Total() > 0
}

func (a *App) exportAs(format string) func(*gui.Window) {
	return func(w *gui.Window) {
		a.sh.Export(format, chooseFile("Export the list"), func(err error) { a.tell(w, "error", "The export failed", err.Error()) })
	}
}

// chooseFile has the user say where to save, with the portal of the desktop,
// or takes the downloads folder where there is none.
func chooseFile(title string) func(ctx context.Context, name string) (string, error) {
	return func(ctx context.Context, name string) (string, error) {
		path, err := portal.SaveFile(ctx, title, name)
		if errors.Is(err, portal.ErrUnavailable) {
			return portal.ReserveDownload(xdg.UserDirs.Download, name)
		}
		return path, err
	}
}

// saveYAML saves the YAML of an object in a file.
func (a *App) saveYAML(name string) func(*gui.Window, string) {
	return func(w *gui.Window, text string) {
		a.sh.SaveText(name+".yaml", text, chooseFile("Save the YAML"), func(err error) { a.tell(w, "error", "The YAML was not saved", err.Error()) })
	}
}

func (a *App) openExport(w *gui.Window) {
	var formats []shell.Command
	for _, f := range [][2]string{{"YAML", "yaml"}, {"JSON", "json"}} {
		formats = append(formats, shell.Command{Title: f[0], Detail: "all that the filter finds", Kind: "File", Do: func() { a.exportAs(f[1])(w) }})
	}
	p := a.sh.OpenChoice(formats)
	p.Says = "Export the list as"
	a.openOverlay(w, overlay{kind: overPalette, palette: p})
}

func (a *App) exportButton() look.Button {
	return look.Button{ID: "list:export", Icon: gui.IconDownload, Says: "Export", Disabled: !a.canExport(), Do: a.openExport}
}
