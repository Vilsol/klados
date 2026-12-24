package app

import (
	"os"
	"slices"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/shell"
)

const clusterRow = 48

func (a *App) onClusters() bool { return a.sh.Place() == shell.Place{} }

// clusterPage lists the contexts of the kubeconfigs.
func (a *App) clusterPage(w *gui.Window, c *look.Colors) gui.View {
	snap := a.sh.Snapshot()
	a.readClusterList()
	list := shell.Clusters(snap.Contexts, a.clusters.filter, a.clusters.order, a.clusters.favorites)
	at := &a.clusters.at
	at.Move(0, len(list))
	a.clusters.on = ""
	if at.At < len(list) {
		a.clusters.on = "clusters:row-" + string(list[at.At].ID)
	}
	width, _ := w.WindowSize()
	head := []gui.View{look.Strong("Clusters", c.Fg, 15)}
	if width >= narrowWindow {
		head = append(head, look.Small(counted(len(snap.Contexts), "context")+" in your kubeconfigs", c.Muted))
	}
	if n := a.issueCount(); n > 0 {
		shown := a.problemsShown()
		head = append(head, look.Button{ID: "clusters:show-problems", Icon: gui.IconWarning, Label: counted(n, "problem"), Says: counted(n, "problem") + " with the kubeconfigs", On: shown, Do: func(*gui.Window) {
			a.clusters.problems, a.clusters.said = !shown, true
		}}.View(c))
	}
	head = append(head, look.Gap(), look.Button{ID: "clusters:order", Label: "Order…", Says: "Order of the clusters", Do: a.orderClusters}.View(c),
		look.Button{ID: "clusters:add", Icon: gui.IconPlus, Label: "Add…", Says: "Add a kubeconfig", Do: a.addKubeconfig}.View(c))
	content := []gui.View{gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFixed, Height: look.Room(38), Padding: gui.NewPadding(8, 12, 2, 12), Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Clip: true, Content: head,
	})}
	if n := a.sh.Notice(); n != "" {
		content = append(content, a.note("clusters:notice", n, c.Tones[4], c))
	}
	if a.problemsShown() && a.issueCount() > 0 {
		content = append(content, a.issues(w, c))
	}
	if len(snap.Contexts) == 0 {
		content = append(content, a.noClusters(c))
	} else {
		content = append(content, gui.Row(gui.ContainerCfg{
			Sizing: gui.FillFit, Padding: gui.NewPadding(8, 12, 8, 12), SizeBorder: gui.NoBorder,
			Content: []gui.View{gui.Row(gui.ContainerCfg{
				Sizing: gui.FixedFit, Width: 380, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
				Content: []gui.View{a.input(clusterBox, "Filter: name, cluster, user or file", a.clusters.filter, func(t string) {
					a.clusters.filter, at.At = t, 0
				}, func(*gui.Window) { a.openAt(list) }, func(k gui.KeyCode, w *gui.Window) bool {
					switch {
					case k == gui.KeyEscape && a.clusters.filter != "":
						a.clusters.filter = ""
					case k == gui.KeyEscape, k == gui.KeyTab:
						w.SetFocus(clusterID)
					default:
						return a.moveCluster(k, list, w)
					}
					return true
				})},
			})},
		}), look.Rule(c), a.clusterRows(w, c, list))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Clip: true, Content: content,
	})
}

func (a *App) openAt(list []cluster.KubeContext) {
	if a.clusters.at.At < len(list) {
		a.sh.OpenCluster(list[a.clusters.at.At].ID)
	}
}

func (a *App) moveCluster(k gui.KeyCode, list []cluster.KubeContext, w *gui.Window) bool {
	by, ok := map[gui.KeyCode]int{gui.KeyUp: -1, gui.KeyDown: 1, gui.KeyPageUp: -10, gui.KeyPageDown: 10}[k]
	if ok {
		a.clusters.at.Move(by, len(list))
		reveal(w, "clusters:list", a.clusters.at.At)
	}
	return ok
}

// note is a line over the clusters.
func (a *App) note(id, text string, t look.Tone, c *look.Colors) gui.View {
	style := gui.CurrentTheme().TextStyleBody
	style.Color, style.Size = t.Text, look.Size(12)
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.NewPadding(8, 12, 0, 12), SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Row(gui.ContainerCfg{
			ID: id, Sizing: gui.FillFit, Color: look.Over(t.Fill, c.Bg), ColorBorder: t.Line, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(4),
			Padding: gui.NewPadding(6, 10, 6, 10), A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: text},
			Content: []gui.View{gui.Text(gui.TextCfg{Text: text, TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})},
		})},
	})
}

func (a *App) noClusters(c *look.Colors) gui.View {
	where := "~/.kube/config"
	if env := os.Getenv("KUBECONFIG"); env != "" {
		where = strings.Join(strings.FieldsFunc(env, func(r rune) bool { return r == os.PathListSeparator }), ", ") + " ($KUBECONFIG)"
	}
	title := "No clusters"
	text := "Klados reads the contexts of " + where + " and of the files added in the desktop app, or here with “Add…”. A new one shows here by itself; if it does not, because its folder is new too, start Klados again."
	return message("clusters:none", title+". "+text, false, c, look.Strong(title, c.Fg, 16), para(text, c.Muted))
}

func (a *App) clusterRows(w *gui.Window, c *look.Colors, list []cluster.KubeContext) gui.View {
	focused := w.IsFocus(clusterID) || w.IsFocus(clusterBox)
	width, _ := w.WindowSize()
	at := &a.clusters.at
	var body gui.View
	if len(list) == 0 {
		body = message("clusters:nomatch", "No cluster matches this filter", false, c, look.Text("No cluster matches this filter", c.Fg, 14))
	} else {
		body = rows("clusters:list", len(list), look.Room(clusterRow), gui.VirtualListCfg{
			Color: c.Bg, A11YCfg: gui.A11YCfg{A11YLabel: "Clusters"},
			ItemKey: func(i int) string { return string(list[i].ID) },
			ItemView: func(i int, _ float32) gui.View {
				return a.clusterRow(w, c, list[i], float32(width), focused && i == at.At)
			},
		})
	}
	return gui.Column(gui.ContainerCfg{
		ID: clusterID, Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Clip: true,
		Focusable: true, A11YRole: gui.AccessRoleList, A11YCfg: gui.A11YCfg{A11YLabel: "Clusters"}, A11YActive: a.clusters.on,
		OnKeyDown: func(ctx gui.EventCtx) {
			if ctx.Event.Modifiers != 0 {
				return
			}
			switch k := ctx.Event.KeyCode; k {
			case gui.KeyHome:
				at.Move(-len(list), len(list))
			case gui.KeyEnd:
				at.Move(len(list), len(list))
			case gui.KeyEnter, gui.KeyKPEnter:
				a.openAt(list)
			case gui.KeyBackspace:
				if r := []rune(a.clusters.filter); len(r) > 0 {
					a.clusters.filter, at.At = string(r[:len(r)-1]), 0
				}
			case gui.KeyMenu:
				if at.At < len(list) {
					a.clusterMenu(ctx.Window, list[at.At])
				}
			case gui.KeyDelete:
				if at.At < len(list) && shell.ConnectionOf(list[at.At]).Up {
					a.sh.Store.Disconnect(list[at.At].ID)
				}
			default:
				if !a.moveCluster(k, list, ctx.Window) {
					return
				}
			}
			ctx.Consume()
			reveal(ctx.Window, "clusters:list", at.At)
		},
		// Typing filters, and the rows keep the keyboard: the caret of an input
		// that gets it stays where it was, before what was typed here.
		OnChar: func(ctx gui.EventCtx) {
			if r := ctx.Event.CharCode; r > ' ' && r != '?' && r != 0x7f && ctx.Event.Modifiers&(gui.ModCtrl|gui.ModAlt|gui.ModSuper) == 0 {
				if r == '/' {
					ctx.Window.SetFocus(clusterBox)
				} else {
					a.clusters.filter, at.At = a.clusters.filter+string(rune(r)), 0
				}
				ctx.Window.InvalidateLayout()
				ctx.Consume()
			}
		},
		Content: []gui.View{body},
	})
}

func (a *App) clusterRow(w *gui.Window, c *look.Colors, kc cluster.KubeContext, width float32, cursor bool) gui.View {
	conn := shell.ConnectionOf(kc)
	id := string(kc.ID)
	const (
		buttons  = 160
		versions = 210
	)
	room := width - 88 - look.Room(buttons)
	nameWidth, states := room*0.42, room*0.58
	wide := width >= 900
	if wide {
		states -= versions
	}
	cell := func(width float32, content ...gui.View) gui.View {
		return gui.Column(gui.ContainerCfg{
			Sizing: gui.FixedFit, Width: width, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(2), SizeBorder: gui.NoBorder, Clip: true, Content: content,
		})
	}
	about := "cluster " + kc.Cluster + " · user " + kc.User
	if kc.SourceLabel != "" { // another one has its name
		about = home(kc.SourcePath) + " · " + about
	}
	state := []gui.View{look.Badge(conn.Label, c.Tones[conn.Tone])}
	if conn.Message != "" {
		state = append(state, look.Text(look.Cut(w, conn.Message, 11, false, states-12), c.Muted, 11))
	}
	content := []gui.View{
		look.Dot(dotOf(c, conn.Tone), 9),
		cell(nameWidth, look.Strong(look.CutMiddle(w, kc.DisplayName, 14, true, nameWidth-12), c.Fg, 14), look.Text(look.Cut(w, about, 11, false, nameWidth-12), c.Muted, 11)),
		cell(states, state...),
	}
	if wide {
		version := []gui.View{}
		if kc.ServerVersion != "" {
			version = append(version, look.Small(look.Cut(w, kc.ServerVersion, 12, false, versions-12), c.Fg))
		}
		if kc.Provider != "" {
			version = append(version, look.Text(look.Cut(w, kc.Provider, 11, false, versions-12), c.Muted, 11))
		}
		content = append(content, cell(versions, version...))
	}
	button := look.Button{ID: "clusters:connect-" + id, Label: "Connect", Says: "Connect " + kc.DisplayName, MinWidth: 90, Do: func(*gui.Window) { a.sh.Store.Connect(kc.ID) }}
	if conn.Up {
		button = look.Button{ID: "clusters:disconnect-" + id, Label: "Disconnect", Says: "Disconnect " + kc.DisplayName, MinWidth: 90, Do: func(*gui.Window) { a.sh.Store.Disconnect(kc.ID) }}
	}
	star, does := gui.IconStarO, "Make "+kc.DisplayName+" a favourite"
	if slices.Contains(a.clusters.favorites, id) {
		star, does = gui.IconStar, kc.DisplayName+" is no longer a favourite"
	}
	content = append(content, look.Gap(), look.Button{ID: "clusters:star-" + id, Icon: star, Says: does, Bare: true, Do: func(*gui.Window) { a.toggleCluster(kc.ID) }}.View(c), button.View(c),
		look.Button{ID: "clusters:menu-" + id, Label: "…", Says: "What to do with " + kc.DisplayName, Bare: true, Do: func(w *gui.Window) { a.clusterMenu(w, kc) }}.View(c))
	border := c.Bg
	if cursor {
		border = c.Accent
	}
	access := gui.AccessStateNone
	if cursor {
		access = gui.AccessStateSelected
	}
	return gui.Row(gui.ContainerCfg{
		ID: "clusters:row-" + id, Sizing: gui.FillFixed, Height: look.Room(clusterRow), Color: c.Bg, ColorBorder: border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(0),
		Padding: gui.NewPadding(0, 11, 0, 11), Spacing: gui.SpacingPx(10), VAlign: gui.VAlignMiddle, Clip: true,
		Hover:    gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorPointingHand},
		A11YRole: gui.AccessRoleListItem, A11YState: access, A11YCfg: gui.A11YCfg{A11YLabel: kc.DisplayName, A11YDescription: strings.TrimSpace(conn.Label+" "+conn.Message) + "  ·  " + about},
		Content: content,
		OnClick: func(ctx gui.EventCtx) {
			a.sh.OpenCluster(kc.ID)
			ctx.Consume()
		},
	})
}
