package app

import (
	"cmp"
	"context"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/podshell"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/volume"
)

const (
	browser = "Volume browser"
	// leftoversFor is how long a toast tells of leftovers. The palette has them
	// after that.
	leftoversFor = time.Minute
)

// volumeTab is a tab of the bottom panel with the shell of a helper pod, and what
// there is to say until it runs. The pod goes with the tab.
type volumeTab struct {
	noTab
	id string
	v  *volume.Browser
	// Once the pod runs: what it is, and its shells until end is called.
	pod    realtime.ObjectRef
	shells *podshell.Tab
	end    context.CancelFunc
	mount  string
	again  func()
	close  func(*gui.Window)
}

// browse opens the volume of a claim in the bottom panel, if there is none yet.
func (a *App) browse(w *gui.Window, claim realtime.ObjectRef) {
	if t := a.belowOf(browser, claim); t != nil {
		a.goBelow(w, t)
		return
	}
	prefs := a.b.Settings(cluster.ContextID(claim.Context)).VolumeBrowser
	image, mount := cmp.Or(prefs.Image, "alpine:edge"), cmp.Or(prefs.MountPath, "/mnt/volume")
	if prefs.ReadOnly != nil && *prefs.ReadOnly {
		mount += ", read-only"
	}
	if prefs.PromptBeforeSpawn == nil || !*prefs.PromptBeforeSpawn {
		a.openVolume(w, claim, mount)
		return
	}
	a.asks(w, &question{
		title: "Browse the volume of " + claim.Name + "?", keep: "Cancel", lose: "Browse", harmless: true,
		text: "A helper pod with the image " + image + " is made in the namespace " + claim.Namespace + ", with the volume at " + mount + ". It is deleted when its tab is closed.",
		done: func(yes bool) {
			if yes {
				a.openVolume(w, claim, mount)
			}
		},
	})
}

func (a *App) openVolume(w *gui.Window, claim realtime.ObjectRef, mount string) {
	t := a.newTab(gui.IconFolder, browser, claim)
	v := &volumeTab{id: t.id, mount: mount, close: func(w *gui.Window) { a.closeBelow(w, t) }}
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
		a.enterBelow(w) // the button is gone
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
		Changed: w.InvalidateLayout,
		Ready: func(pod realtime.ObjectRef, container string) {
			ctx, end := context.WithCancel(a.ctx)
			v.pod, v.end, v.shells = pod, end, a.term.shells.Docked(ctx, pod, t.id)
			v.shells.Open("sh", container)
			if a.inBottom() && a.belowTab() == tab(v) {
				a.enterBelow(w)
			}
		},
		Lost: func(pod string, err error) {
			a.toasts.Tell(w, panelview.Toast{
				Tone: "error", Text: "The helper pod " + pod + " could not be deleted", For: failedFor,
				Details: err.Error() + "\nKlados tries it again when it ends.",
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

func (v *volumeTab) view(w *gui.Window, c *look.Colors, width float32) gui.View {
	says, tone := v.v.Says()
	retry := look.Button{ID: v.id + ":again", Label: "Try again", Says: "Try again with another helper pod", On: true, Do: func(*gui.Window) { v.again() }}
	if v.shells == nil {
		cancel := look.Button{ID: v.id + ":cancel", Label: "Cancel", Says: "Cancel, and delete the helper pod", Do: v.close}
		buttons := []gui.View{cancel.View(c)}
		if tone == list.Bad {
			buttons = append(buttons, retry.View(c))
		}
		content := []gui.View{para(says, toneInk(c, tone))}
		if tone != list.Bad {
			content = append(content, para("The volume of "+v.v.Claim.Name+" will be at "+v.mount+".", c.Muted))
		}
		return gui.Column(gui.ContainerCfg{
			ID: v.id + ":says", Sizing: gui.FillFill, Padding: gui.PadAll(12), Spacing: gui.SpacingPx(10), SizeBorder: gui.NoBorder, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle, Clip: true,
			A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: says},
			Content: append(content, gui.Row(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder, Content: buttons})),
		})
	}
	var line gui.View
	if says != "" {
		line = note(v.id+":says", says, tone, c, retry.View(c))
	} else {
		says = "The volume is at " + v.mount
		line = gui.Row(gui.ContainerCfg{
			ID: v.id + ":says", Sizing: gui.FillFit, Color: c.Surface, Padding: gui.NewPadding(3, 10, 3, 10), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Clip: true,
			A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{look.Small(says+", in the helper pod "+v.pod.Name, c.Muted)},
		})
	}
	v.shells.Width = width
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Clip: true,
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
		a.toasts.Tell(w, panelview.Toast{Tone: "error", Text: "Not deleted: " + l.Title, Details: err.Error(), For: failedFor})
	})
}
