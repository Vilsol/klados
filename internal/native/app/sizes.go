package app

import (
	"encoding/json"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
)

// sizesPath is before the ids of the sizes that the user changed.
const sizesPath = "native/sizes"

// ownSizes are the sizes that the user changed, by their ids: those of look, and what
// another klados or a hand wrote there.
func (a *App) ownSizes() map[string]float64 {
	own := map[string]float64{}
	for _, path := range a.b.SettingPaths("", sizesPath) {
		var px float64
		if now := a.b.Setting("", path).Now; now != nil && json.Unmarshal(now, &px) == nil {
			own[strings.TrimPrefix(path, sizesPath+"/")] = px
		}
	}
	return own
}

// setSize has a component drawn with another size from now on, or says why not. px is as
// at the usual text size.
func (a *App) setSize(w *gui.Window, l *look.Length, px float64) error {
	if err := l.Fits(px); err != nil {
		return err
	}
	path := sizesPath + "/" + l.ID
	if float32(px) == l.Default && a.b.Setting("", path).File == nil {
		a.b.ResetSetting("", path)
	} else if err := a.b.SaveSetting("", path, px); err != nil {
		return err
	}
	a.dress(w)
	return nil
}

// resetSizes goes back to klados' own sizes, those that config.json has too.
func (a *App) resetSizes(w *gui.Window, sizes ...*look.Length) {
	for _, l := range sizes {
		a.unsize(sizesPath + "/" + l.ID)
	}
	a.dress(w)
}

// resetAllSizes does it with whatever is set, also what this klados does not know.
func (a *App) resetAllSizes(w *gui.Window) {
	for _, path := range a.b.SettingPaths("", sizesPath) {
		a.unsize(path)
	}
	a.dress(w)
}

// putSizes has own be all the sizes that the user changed.
func (a *App) putSizes(w *gui.Window, own map[string]float64) {
	now := a.ownSizes()
	for id := range now {
		if _, stays := own[id]; !stays {
			a.unsize(sizesPath + "/" + id)
		}
	}
	for id, px := range own {
		if was, has := now[id]; !has || was != px {
			_ = a.b.SaveSetting("", sizesPath+"/"+id, px)
		}
	}
	a.dress(w)
}

func (a *App) unsize(path string) {
	if a.b.Setting("", path).File == nil {
		a.b.ResetSetting("", path)
	} else {
		_ = a.b.SaveSetting("", path, nil)
	}
}
