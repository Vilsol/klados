package app

import (
	"cmp"
	"context"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/podshell"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/prefs"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/volume"
)

const (
	browser = "Volume browser"
	// browseWith is the item of a menu that asks for the options.
	browseWith = "browse-volume-with"
	// leftoversFor is how long a toast tells of leftovers. The palette has them
	// after that.
	leftoversFor = time.Minute
)

// volumeTab is a tab of the bottom panel with the shell of a helper pod, and what
// there is to say until it runs. The pod goes with the tab.
type volumeTab struct {
	noTab
	id    string
	width float32
	v     *volume.Browser
	// Once the pod runs: what it is, and its shells until end is called.
	pod    realtime.ObjectRef
	shells *podshell.Tab
	end    context.CancelFunc
	mount  string
	again  func()
	close  func()
}

// browse opens the volume of a claim in the bottom panel, if there is none yet. It
// asks for the options first if the settings say so.
func (a *App) browse(w *gui.Window, claim realtime.ObjectRef) {
	if ask := a.b.Settings(cluster.ContextID(claim.Context)).VolumeBrowser.PromptBeforeSpawn; ask != nil && *ask {
		a.browseWith(w, claim)
		return
	}
	if t := a.belowOf(browser, claim); t != nil {
		a.goBelow(w, t)
		return
	}
	a.openVolume(w, claim, config.VolumeBrowserConfig{})
}

// browseWith asks what the helper pod is to be, which begins with what the settings
// say, and opens the volume.
func (a *App) browseWith(w *gui.Window, claim realtime.ObjectRef) {
	if t := a.belowOf(browser, claim); t != nil {
		a.goBelow(w, t)
		return
	}
	m := prefs.ForOnePod(a.b, cluster.ContextID(claim.Context), w.InvalidateLayout)
	submit := func() func(*gui.Window) {
		if !m.Settled() {
			return nil
		}
		return func(w *gui.Window) {
			with, err := m.Browser()
			if err != nil {
				a.sh.Say(err.Error())
				return
			}
			a.closeSheet(w)
			a.openVolume(w, claim, with)
		}
	}
	had, first := "", setID+"field-"+m.Lines(prefs.Volumes)[0].ID()
	a.openSheet(w, &sheet{title: "Browse the volume of " + claim.Name + "?", submit: submit, view: func(w *gui.Window, c *look.Colors) []gui.View {
		if id := w.FocusID(); id != had {
			had, a.prefs.show = id, id
		}
		out := []gui.View{wrapped("A helper pod is made in the namespace "+claim.Namespace+", with the volume mounted. It is deleted when its tab is closed. What you change here is for this pod alone.", c.Muted, look.TextSmall.Set())}
		for _, l := range m.Lines(prefs.Volumes) {
			out = append(out, a.optionView(c, a.settingLine(w, c, m.Model, l)))
		}
		return out
	}, foot: func(c *look.Colors) gui.View {
		do := submit()
		return buttons(look.Button{ID: sheetID + "cancel", Label: "Cancel", Do: a.closeSheet}.View(c), look.Button{ID: sheetID + "browse", Label: "Browse", On: true, Disabled: do == nil, Do: do}.View(c))
	}}, first)
}

// optionView is a line of the settings in a dialog.
func (a *App) optionView(c *look.Colors, l setLine) gui.View {
	name := l.title
	if l.help != "" {
		name += ". " + l.help
	}
	content := []gui.View{wrapped(name, c.Muted, look.TextSmall.Set()), choices(l.content...)}
	if l.wrong != "" {
		content = append(content, live(setID+"wrong-"+l.id, l.wrong, c.Bad))
	}
	if l.locked != "" {
		content = append(content, live(setID+"locked-"+l.id, l.locked, c.Warn))
	}
	return gui.Column(gui.ContainerCfg{ID: sheetID + "line-" + l.id, AmendLayout: comesIntoView(&a.prefs.show), Sizing: gui.FillFit, Padding: gui.NewPadding(0, look.SpaceL.Px(), 0, 0), Spacing: look.FormLabelGap.Gap(), SizeBorder: gui.NoBorder, Content: content})
}

func (a *App) openVolume(w *gui.Window, claim realtime.ObjectRef, with config.VolumeBrowserConfig) {
	set := a.b.Settings(cluster.ContextID(claim.Context)).VolumeBrowser
	mount := cmp.Or(with.MountPath, set.MountPath, "/mnt/volume")
	if only := cmp.Or(with.ReadOnly, set.ReadOnly); only != nil && *only {
		mount += ", read-only"
	}
	t := a.newTab(gui.IconFolder, browser, claim)
	v := &volumeTab{id: t.id, mount: mount}
	v.close = func() {
		if p := a.windowOf(v); p != nil {
			p.close()
		} else {
			a.closeBelow(w, t)
		}
	}
	// enter gives it the keyboard, as what had that is gone.
	enter := func() {
		if p := a.windowOf(v); p != nil {
			p.entering = true
		} else {
			a.enterBelow(w)
		}
	}
	drop := func() {
		if v.shells != nil {
			v.shells.Close()
			v.end()
			v.shells = nil
		}
	}
	v.again = func() {
		drop()
		v.v.Again()
		enter()
	}
	t.tab, t.container = v, func() string { return "" }
	t.end = func() {
		drop()
		v.v.Close()
	}
	t.loses = func() string {
		if v.shells == nil || running(v.shells) == 0 {
			return ""
		}
		return "The shell in it ends, and the helper pod is deleted. What is in the volume stays."
	}
	v.v = volume.Open(a.ctx, a.b, claim, volume.Options{
		With:    with,
		Changed: a.redraw,
		Ready: func(pod realtime.ObjectRef, container string) {
			ctx, end := context.WithCancel(a.ctx)
			v.pod, v.end, v.shells = pod, end, a.term.shells.Docked(ctx, pod, t.id)
			v.shells.Open("sh", container)
			if a.windowOf(v) != nil || a.inBottom() && a.belowTab() == tab(v) {
				enter()
			}
		},
		Lost: func(pod string, err error) {
			a.toasts.Tell(w, panelview.Toast{
				Tone: "error", Text: "The helper pod " + pod + " could not be deleted", For: failedFor,
				Details: cluster.Cause(err) + "\nKlados tries it again when it ends.",
			})
		},
	})
	a.goBelow(w, t)
}

func (v *volumeTab) HasText() bool { return true }

func (v *volumeTab) FocusID() string {
	if v.shells != nil && v.shells.HasText() {
		return v.shells.FocusID()
	}
	return v.id + ":cancel"
}

func (v *volumeTab) Focus(w *gui.Window)      { w.SetFocus(v.FocusID()) }
func (v *volumeTab) Grabs(w *gui.Window) bool { return v.shells != nil && v.shells.Grabs(w) }
func (v *volumeTab) Types(w *gui.Window) bool { return v.shells != nil && v.shells.Types(w) }

func (v *volumeTab) View(w *gui.Window) gui.View {
	c := look.Current()
	says, tone := v.v.Says()
	retry := look.Button{ID: v.id + ":again", Label: "Try again", Says: "Try again with another helper pod", On: true, Do: func(*gui.Window) { v.again() }}
	if v.shells == nil {
		cancel := look.Button{ID: v.id + ":cancel", Label: "Cancel", Says: "Cancel, and delete the helper pod", Do: func(*gui.Window) { v.close() }}
		buttons := []gui.View{cancel.View(c)}
		if tone == list.Bad {
			buttons = append(buttons, retry.View(c))
		}
		content := []gui.View{para(says, toneInk(c, tone))}
		if tone != list.Bad {
			content = append(content, para("The volume of "+v.v.Claim.Name+" will be at "+v.mount+".", c.Muted))
		}
		return gui.Column(gui.ContainerCfg{
			ID: v.id + ":says", Sizing: gui.FillFill, Padding: look.PadAll(look.PagePad), Spacing: look.SpaceL.Gap(), SizeBorder: gui.NoBorder, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle, Clip: true,
			A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: says},
			Content: append(content, gui.Row(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, Content: buttons})),
		})
	}
	var line gui.View
	if says != "" {
		line = note(v.id+":says", says, tone, c, retry.View(c))
	} else {
		says = "The volume is at " + v.mount
		line = gui.Row(gui.ContainerCfg{
			ID: v.id + ":says", Sizing: gui.FillFit, Color: c.Surface, Padding: look.Pad(look.StripPadY, look.StripPadX), SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true,
			A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{look.Small(says+", in the helper pod "+v.pod.Name, c.Muted)},
		})
	}
	v.shells.Width = v.width
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true,
		Content: []gui.View{line, look.Rule(c), v.shells.View(w)},
	})
}

func toneInk(c *look.Colors, tone list.Tone) gui.Color {
	switch tone {
	case list.Bad:
		return c.Bad
	case list.Warn:
		return c.Warn
	}
	return c.Fg
}

// tellLeftovers asks whether helper pods that another klados left may go.
func (a *App) tellLeftovers(w *gui.Window, l *shell.Leftovers) {
	a.toasts.Tell(w, panelview.Toast{Tone: "warn", Text: l.Title, Details: l.Text, For: leftoversFor, Button: l.Verb, Do: func() { a.cleanUp(w, l) }})
}

func (a *App) cleanUp(w *gui.Window, l *shell.Leftovers) {
	a.sh.CleanUp(l, func(err error) {
		a.toasts.Tell(w, panelview.Toast{Tone: "error", Text: "Not deleted: " + l.Title, Details: cluster.Cause(err), For: failedFor})
	})
}
