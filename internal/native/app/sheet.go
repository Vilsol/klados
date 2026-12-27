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

const sheetID = "sheet:"

func (a *App) openSheet(w *gui.Window, s *sheet, focus string) {
	a.sheet = s
	popup{name: func() string { return s.title }, focus: focus, width: dialogWidth, view: a.sheetView}.show(w)
}

const popupID = "popup:frame"

// popup is what the window shows over the rest of it. go-gui keeps the frame that a
// dialog was opened with, whatever becomes of the window and of the theme: this one's
// is a part of what is drawn anew.
type popup struct {
	name  func() string
	focus string
	width func(*gui.Window) float32
	// plain has the colour of a page, not of a box, and is for the panel of a template,
	// which leaves ringRoom around itself. What is in a bare one has its own space around it.
	plain, bare bool
	view        func(*gui.Window) gui.View
	// part is what the net has it as, "this dialog" without it.
	part *part
}

// ringRoom is for the line around what has the keyboard.
const ringRoom = 3

// within is width, or as much of it as the window has room for.
func within(w *gui.Window, width float32) float32 {
	has, _ := w.WindowSize()
	return min(width, float32(has)-look.SpaceXXL.Px())
}

func dialogWidth(w *gui.Window) float32 { return within(w, look.DialogWidth.Px()) }

// insideDialog is the room that the content of a dialog of that width has.
func insideDialog(w *gui.Window) float32 { return insideOf(dialogWidth(w)) }

func insideOf(dialog float32) float32 {
	return dialog - 2*look.DialogPad.Px() - 2*look.DialogBorder.Set()
}

func (p popup) show(w *gui.Window) {
	if p.part == nil {
		p.part = &part{}
	}
	p.part.of, p.part.name = p.part, "this dialog"
	w.Dialog(gui.DialogCfg{
		DialogType: gui.DialogCustom, A11YName: p.name, FocusID: p.focus, EscapeDisabled: true, CustomView: p.framed,
		MinWidth: gui.SomeF(0), MaxWidth: gui.SomeF(0), Padding: gui.PaddingNone, Color: gui.ColorTransparent, SizeBorder: gui.NoBorder, Radius: look.DialogRadius.Radius(),
	})
	w.InvalidateLayout()
}

func (p popup) framed(w *gui.Window) gui.View {
	c := look.Current()
	cfg := dialogBox(c, p.plain)
	if p.bare {
		cfg.Padding = gui.PaddingNone
	}
	cfg.ID, cfg.Width = popupID, p.width(w)
	cfg.Content = []gui.View{gui.State[safety](w).part(p.part, func() gui.View { return p.view(w) })}
	return gui.Column(cfg)
}

// dialogBox is the frame of a dialog.
func dialogBox(c *look.Colors, plain bool) gui.ContainerCfg {
	fill, pad := c.Surface, look.DialogPad.Px()
	if plain {
		fill, pad = c.Bg, max(pad-ringRoom, 0)
	}
	return gui.ContainerCfg{Sizing: gui.FixedFit, Padding: gui.PadAll(pad), Color: fill, ColorBorder: c.Border, SizeBorder: look.DialogBorder.Border(), Radius: look.DialogRadius.Radius()}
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
	most := float32(height) - 2*look.DialogPad.Px() - look.Px(40)
	if a.sheet.foot != nil {
		most -= look.Px(36) + look.DialogGap.Px()
	}
	body := gui.Column(gui.ContainerCfg{
		ID: sheetID + "body", Sizing: gui.FillFit, MaxHeight: most, Scrollable: true, Padding: gui.PaddingNone, Spacing: look.DialogGap.Gap(), SizeBorder: gui.NoBorder,
		Content: append([]gui.View{wrappedStrong(a.sheet.title, c.Fg, look.TextTitle.Set())}, a.sheet.view(w, c)...),
	})
	if a.sheet.foot == nil {
		return body
	}
	return gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.DialogGap.Gap(), SizeBorder: gui.NoBorder, Content: []gui.View{body, a.sheet.foot(c)}})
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
	return gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.FormLabelGap.Gap(), SizeBorder: gui.NoBorder, Content: content})
}

func choices(content ...gui.View) gui.View {
	return gui.Wrap(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, Content: content})
}

// buttons are those at the end of a sheet.
func buttons(content ...gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.NewPadding(look.SpaceS.Px(), 0, 0, 0), Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, Content: append([]gui.View{look.Gap()}, content...)})
}
