package app

import (
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
)

// sheet is a small dialog with fields to fill in.
type sheet struct {
	title string
	view  func(*gui.Window, *look.Colors) []gui.View
	// foot stays where it is while the rest scrolls, nil for none.
	foot func(*look.Colors) gui.View
	// submit is what its first button does, nil while it cannot.
	submit func() func(*gui.Window)
}

const sheetID, sheetWidth = "sheet:", 520

func (a *App) openSheet(w *gui.Window, s *sheet, focus string) {
	a.sheet = s
	c := look.Current()
	width, _ := w.WindowSize()
	w.Dialog(gui.DialogCfg{
		DialogType: gui.DialogCustom, A11YCfg: gui.A11YCfg{A11YLabel: s.title}, FocusID: focus, CustomView: a.sheetView, EscapeDisabled: true,
		Width: min(look.Room(sheetWidth), float32(width)-24), Padding: gui.PadAll(18), Color: c.Surface, ColorBorder: c.Border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(8),
	})
}

func (a *App) closeSheet(w *gui.Window) {
	if a.sheet != nil {
		a.sheet = nil
		w.DialogDismiss()
		w.InvalidateLayout()
	}
}

func (a *App) sheetView(w *gui.Window) gui.View {
	c := look.Current()
	if a.sheet == nil {
		return box(gui.FitFit, c.Surface)
	}
	_, height := w.WindowSize()
	most := float32(height) - 80
	if a.sheet.foot != nil {
		most -= look.Room(48)
	}
	body := gui.Column(gui.ContainerCfg{
		ID: sheetID + "body", Sizing: gui.FillFit, MaxHeight: most, Scrollable: true, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(10), SizeBorder: gui.NoBorder,
		Content: append([]gui.View{wrappedStrong(a.sheet.title, c.Fg, 15)}, a.sheet.view(w, c)...),
	})
	if a.sheet.foot == nil {
		return body
	}
	return gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(10), SizeBorder: gui.NoBorder, Content: []gui.View{body, a.sheet.foot(c)}})
}

// fieldOf is a field of a sheet with its name over it, and what is wrong with it
// under it.
func (a *App) fieldOf(w *gui.Window, id, name, hint, value, wrong string, typed func(string)) gui.View {
	c := look.Current()
	content := []gui.View{look.Small(name, c.Muted), a.named(sheetID+id, name, hint, value, wrong, typed, func(w *gui.Window) {
		if do := a.sheet.submit(); do != nil {
			do(w)
		}
	}, func(gui.KeyCode, *gui.Window) bool { return false })}
	if wrong != "" {
		content = append(content, live(sheetID+id+":wrong", wrong, c.Bad))
	}
	return gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(3), SizeBorder: gui.NoBorder, Content: content})
}

func choices(content ...gui.View) gui.View {
	return gui.Wrap(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(6), SizeBorder: gui.NoBorder, Content: content})
}

// buttons are those at the end of a sheet.
func buttons(content ...gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.NewPadding(6, 0, 0, 0), Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder, Content: append([]gui.View{look.Gap()}, content...)})
}
