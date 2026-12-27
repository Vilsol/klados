package app

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/shell"
)

const (
	fwdID   = "forwards:"
	fwdRows = fwdID + "rows"
)

func (a *App) onForwards() bool { return a.sh.Place().Page == shell.Forwards }

func contextID(id string) cluster.ContextID { return cluster.ContextID(id) }

// forwardTo shows the page, at one of them.
func (a *App) forwardTo(id string) {
	a.sh.OpenPage(shell.Forwards)
	if i := slices.IndexFunc(a.sh.Forwards(), func(f backend.Forward) bool { return f.ID == id }); i >= 0 {
		a.forwardAt.At = i
		reveal(a.w, fwdID+"list", i)
	}
}

// forwardEnded says that one ended by itself, wherever the user is.
func (a *App) forwardEnded(w *gui.Window, f backend.Forward) {
	kc, _ := a.sh.Snapshot().Context(a.sh.Place().Context)
	text := "The port-forward of " + shell.ForwardName(f) + " ended"
	if string(kc.ID) != f.ContextName {
		if other, ok := a.sh.Snapshot().Context(contextID(f.ContextName)); ok {
			text += " in " + other.DisplayName
		}
	}
	a.toasts.Tell(w, panelview.Toast{Tone: "error", Text: text, Details: f.Error, For: failedFor})
}

// forward opens the dialog for the ports of an object. remote is one of them, 0 for
// the first.
func (a *App) forward(w *gui.Window, of realtime.ObjectRef, remote int) {
	if why := a.sh.NoForwards(); why != "" {
		a.tell(w, "warn", why, "")
		return
	}
	a.openForward(w, a.sh.DraftForward(of, remote))
}

func (a *App) openForward(w *gui.Window, d *shell.ForwardDraft) {
	title, focus := "Forward a port", "name"
	if !d.Free {
		title, focus = "Forward a port of "+a.sh.KindOf(d.Of.GVR)+" "+d.Of.Name, "remote"
	}
	start := func(w *gui.Window) {
		d.Start(func() { a.closeSheet(w) })
		if d.Asks {
			w.SetFocus(sheetID + "back")
		}
	}
	a.openSheet(w, &sheet{title: title, submit: func() func(*gui.Window) {
		if !d.Ready() || d.Asks {
			return nil
		}
		return start
	}, view: func(w *gui.Window, c *look.Colors) []gui.View { return a.forwardView(w, c, d, start) }}, sheetID+focus)
}

func (a *App) forwardView(w *gui.Window, c *look.Colors, d *shell.ForwardDraft, start func(*gui.Window)) []gui.View {
	kc, _ := a.sh.Snapshot().Context(contextID(d.Of.Context))
	if d.Asks {
		return []gui.View{live(sheetID+"reach", d.Reach(), c.Warn), buttons(
			look.Button{ID: sheetID + "back", Label: "Back", Do: func(w *gui.Window) {
				d.Asks = false
				w.SetFocus(sheetID + "address")
			}}.View(c),
			look.Button{ID: sheetID + "let", Label: "Listen on " + strings.TrimSpace(d.Address), Danger: true, Do: start}.View(c),
		)}
	}
	remote, local, address := d.Wrong()
	where := "Cluster " + kc.DisplayName
	if !d.Free {
		where += "  ·  namespace " + d.Of.Namespace
	}
	out := []gui.View{wrapped(where, c.Muted, look.TextSmall.Set())}
	if d.Free {
		var kinds []gui.View
		for _, k := range shell.ForwardKinds {
			kinds = append(kinds, look.Button{ID: sheetID + "kind-" + k[1], Label: k[1], Says: "Kind: " + k[1], On: d.Of.GVR == k[0], Do: func(*gui.Window) { d.Of.GVR = k[0] }}.View(c))
		}
		out = append(out, choices(kinds...),
			a.fieldOf(w, "name", "Name", "Its name", d.Of.Name, "", func(t string) { d.Of.Name = strings.TrimSpace(t) }),
			a.fieldOf(w, "namespace", "Namespace", "Its namespace", d.Of.Namespace, "", func(t string) { d.Of.Namespace = strings.TrimSpace(t) }))
	}
	if d.Of.GVR == "core.v1.pods" {
		out = append(out, wrapped("Ends with the pod, unless that is of a StatefulSet. That of a Service or a workload goes on with another pod.", c.Muted, look.TextSmall.Set()))
	}
	var ports []gui.View
	for i, p := range d.Ports {
		label := strconv.Itoa(p.Port)
		if name := strings.TrimSpace(p.Name + " " + p.Container); name != "" {
			label += " " + name
		}
		ports = append(ports, look.Button{ID: sheetID + "port-" + strconv.Itoa(i), Label: label, Says: "Port " + label, On: d.Port() == strconv.Itoa(p.Port), Do: func(*gui.Window) { d.Remote = strconv.Itoa(p.Port) }}.View(c))
	}
	switch {
	case d.Trouble != "":
		out = append(out, live(sheetID+"trouble", d.Trouble, c.Warn))
	case !d.Free && !d.Known:
		out = append(out, wrapped("Reading its ports…", c.Muted, look.TextSmall.Set()))
	case !d.Free && len(ports) == 0:
		out = append(out, wrapped("It names no TCP port. It may listen on one all the same.", c.Muted, look.TextSmall.Set()))
	case len(ports) > 0:
		out = append(out, choices(ports...))
	}
	out = append(out,
		a.fieldOf(w, "remote", "Its port", cmp.Or(d.Port(), "80"), d.Remote, remote, func(t string) { d.Remote = strings.TrimSpace(t) }),
		a.fieldOf(w, "local", "Port on this computer", "Any that is free", d.Local, local, func(t string) { d.Local = t }),
		a.fieldOf(w, "address", "Listens on", "localhost: only this computer reaches it", d.Address, address, func(t string) { d.Address = t }),
	)
	opens := "Open it in the browser"
	out = append(out, choices(look.Button{ID: sheetID + "open", Icon: map[bool]string{true: gui.IconCheck}[d.Open], Label: opens, Says: opens, On: d.Open, Do: func(*gui.Window) { d.Open = !d.Open }}.View(c)))
	if d.Failed != "" {
		out = append(out, live(sheetID+"failed", d.Failed, c.Bad))
	}
	label := "Start"
	if d.Starting {
		label = "Starting…"
	}
	return append(out, buttons(
		look.Button{ID: sheetID + "cancel", Label: "Cancel", Do: a.closeSheet}.View(c),
		look.Button{ID: sheetID + "start", Label: label, On: true, Disabled: !d.Ready(), Do: start}.View(c),
	))
}

// forwardActs are what can be done with one.
func (a *App) forwardActs(f backend.Forward) []shell.Command {
	var out []shell.Command
	add := func(title string, do func(*gui.Window)) {
		out = append(out, shell.Command{Title: title, Do: func() { do(a.w) }})
	}
	change := func(to backend.ForwardChange) func(*gui.Window) {
		return func(*gui.Window) { a.sh.ChangeForward(f, to) }
	}
	state, _ := shell.ForwardState(f)
	url := shell.ForwardURL(f)
	if state == "active" {
		add("Open in the browser", func(w *gui.Window) { a.openLink(w, url) })
		add("Copy the address", func(w *gui.Window) {
			w.SetClipboard(url)
			a.sh.Say("Copied " + url)
		})
	}
	switch {
	case !f.Own:
		if a.sh.NoForwards() == "" {
			add("Make one here…", func(w *gui.Window) { a.openForward(w, a.sh.CopyForward(f)) })
		}
		return out
	case !f.Enabled:
		add("Start", change(backend.RunForward))
	case state == "failed" || state == "target gone" || state == "tries again":
		add("Try again now", change(backend.RunForward))
		add("Stop", change(backend.StopForward))
	default:
		add("Stop", change(backend.StopForward))
	}
	add("Remove", change(backend.RemoveForward))
	return out
}

// forwardsPage has the port-forwards of the cluster.
func (a *App) forwardsPage(w *gui.Window, c *look.Colors) gui.View {
	all := a.sh.Forwards()
	a.forwardAt.Move(0, len(all))
	why := a.sh.NoForwards()
	head := []gui.View{look.Strong("Port Forwards", c.Fg, look.TextBody.Set()), look.Gap(), look.Button{ID: fwdID + "new", Icon: gui.IconPlus, Label: "New…", Says: "Forward a port", On: true, Off: why, Do: func(w *gui.Window) {
		a.forward(w, realtime.ObjectRef{Context: string(a.sh.Place().Context), GVR: "core.v1.services", Namespace: a.namespaceNow()}, 0)
	}}.View(c)}
	content := []gui.View{titleBar(look.PagePad, head...), look.Rule(c)}
	if why != "" {
		content = append(content, a.note(fwdID+"why", why, c.Tones[4], c))
	}
	if len(all) == 0 {
		text := "Those that you start here run until you stop them, disconnect the cluster or quit. The toolbar of a pod, a Service or a workload has “Forward Port” too."
		content = append(content, message(fwdRows, "No port-forwards. "+text, false, c, look.Strong("No port-forwards", c.Fg, look.TextTitle.Set()), para(text, c.Muted)))
	} else {
		content = append(content, a.forwardRows(w, c, all))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true, Content: content,
	})
}

// chooseForwardAct has the user choose what to do with one, with the keyboard.
func (a *App) chooseForwardAct(w *gui.Window, f backend.Forward) {
	if acts := a.forwardActs(f); len(acts) > 0 {
		p := a.sh.OpenChoice(acts)
		p.Says = "What to do with " + shell.ForwardName(f)
		p.Text = f.Error
		a.openOverlay(w, overlay{kind: overPalette, palette: p})
	}
}

func (a *App) forwardRows(w *gui.Window, c *look.Colors, all []backend.Forward) gui.View {
	focused, at, on := w.IsFocus(fwdRows), &a.forwardAt, ""
	if at.At < len(all) {
		on = fwdID + "row-" + all[at.At].ID
	}
	return gui.Column(gui.ContainerCfg{
		ID: fwdRows, Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true,
		Focusable: true, A11YRole: gui.AccessRoleList, A11YCfg: gui.A11YCfg{A11YLabel: "Port Forwards"}, A11YActive: on,
		OnKeyDown: func(ctx gui.EventCtx) {
			if ctx.Event.Modifiers != 0 {
				return
			}
			switch ctx.Event.KeyCode {
			case gui.KeyUp:
				at.Move(-1, len(all))
			case gui.KeyDown:
				at.Move(1, len(all))
			case gui.KeyHome:
				at.Move(-len(all), len(all))
			case gui.KeyEnd:
				at.Move(len(all), len(all))
			case gui.KeyEnter, gui.KeyKPEnter, gui.KeySpace, gui.KeyMenu:
				a.chooseForwardAct(ctx.Window, all[at.At])
			case gui.KeyDelete:
				if all[at.At].Own {
					a.sh.ChangeForward(all[at.At], backend.RemoveForward)
				}
			default:
				return
			}
			ctx.Consume()
			reveal(ctx.Window, fwdID+"list", at.At)
		},
		Content: []gui.View{rows(fwdID+"list", len(all), forwardHeight(), gui.VirtualListCfg{
			Color: c.Bg, A11YCfg: gui.A11YCfg{A11YLabel: "Port Forwards"},
			ItemKey: func(i int) string { return all[i].ID },
			ItemView: func(i int, width float32) gui.View {
				return a.forwardRow(w, c, all[i], i, width, focused && i == at.At)
			},
		})},
	})
}

// forwardHeight is that of a row: two lines, the first with a badge in it.
func forwardHeight() float32 { return look.Px(44) + 2*look.EntryPadY.Px() }

func (a *App) forwardRow(w *gui.Window, c *look.Colors, f backend.Forward, i int, width float32, cursor bool) gui.View {
	state, tone := shell.ForwardState(f)
	name := shell.ForwardName(f)
	where := []string{shell.ForwardAddress(f), f.Namespace}
	if f.PodName != "" && f.PodName != f.TargetName && f.Enabled {
		where = append(where, "pod "+f.PodName)
	}
	if f.PodPort != 0 && f.PodPort != f.RemotePort && f.Enabled {
		where = append(where, "its port "+strconv.Itoa(f.PodPort))
	}
	if f.Error != "" {
		where = append(where, f.Error)
	}
	detail := strings.Join(where, "  ·  ")
	border, access := c.Bg, gui.AccessStateNone
	if cursor {
		border, access = c.Accent, gui.AccessStateSelected
	}
	var act []gui.View
	gap, body, small := look.EntryGap.Px(), look.TextBody.Set(), look.TextSmall.Set()
	room := width - 2*look.PagePad.Px() - 2 - 2*gap
	for _, cmd := range a.forwardActs(f) {
		if width < narrowContent && !slices.Contains([]string{"Stop", "Start", "Make one here…"}, cmd.Title) {
			continue
		}
		act = append(act, look.Button{ID: fwdID + cmd.Title + "-" + f.ID, Label: cmd.Title, Says: cmd.Title + ": " + name, Do: func(*gui.Window) { cmd.Do() }}.View(c))
		room -= buttonWidth(w, cmd.Title) + gap
	}
	room = max(room, look.Px(80))
	badge := look.Badge(state, c.Tones[tone])
	return gui.Row(gui.ContainerCfg{
		ID: fwdID + "row-" + f.ID, Sizing: gui.FillFixed, Height: forwardHeight(), Color: c.Bg, ColorBorder: border, SizeBorder: gui.BorderPx(1), Radius: gui.NoRadius,
		Padding: gui.PadVH(0, look.PagePad.Px()), Spacing: look.EntryGap.Gap(), VAlign: gui.VAlignMiddle, Clip: true, Hover: gui.HoverStyle{Color: c.Hover},
		A11YRole: gui.AccessRoleListItem, A11YState: access, A11YCfg: gui.A11YCfg{A11YLabel: name, A11YDescription: state + "  ·  " + detail},
		OnClick: func(ctx gui.EventCtx) {
			a.forwardAt.At = i
			ctx.Window.SetFocus(fwdRows)
			ctx.Consume()
		},
		Content: append([]gui.View{gui.Column(gui.ContainerCfg{
			Sizing: gui.FixedFit, Width: room, Padding: gui.PaddingNone, Spacing: look.SpaceXS.Gap(), SizeBorder: gui.NoBorder, Clip: true, Content: []gui.View{
				gui.Row(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: []gui.View{
					look.Strong(look.CutMiddle(w, name, body, true, max(room-badgeWidth(w, state)-look.SpaceM.Px(), look.Px(60))), c.Fg, body), badge,
				}}),
				look.Small(look.Cut(w, detail, small, false, room), c.Muted),
			},
		}), look.Gap()}, act...),
	})
}
