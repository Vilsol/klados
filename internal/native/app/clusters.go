package app

import (
	"os"
	"slices"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/visible"
)

func (a *App) onClusters() bool { return a.sh.Place() == shell.Place{} }

// clusterPage lists the contexts of the kubeconfigs.
func (a *App) clusterPage(w *gui.Window, c *look.Colors) gui.View {
	snap := a.sh.Snapshot()
	a.readClusterList()
	list := shell.Clusters(snap.Contexts, a.clusters.filter, a.clusters.order, a.clusters.favorites)
	if a.clusters.order == shell.ByColumn {
		shell.SortClusters(list, a.clusterTable().Sort(), a.clusters.favorites)
	}
	at := &a.clusters.at
	at.Move(0, len(list))
	a.clusters.on = ""
	if at.At < len(list) {
		a.clusters.on = "clusters:row-" + string(list[at.At].ID)
	}
	head := []gui.View{look.Strong("Clusters", c.Fg, look.TitleBarText.Set())}
	if !isNarrow(w) {
		head = append(head, look.Small(counted(len(snap.Contexts), "context")+" in your kubeconfigs", c.Muted))
	}
	if n := a.issueCount(); n > 0 {
		shown := a.problemsShown()
		head = append(head, look.Button{ID: "clusters:show-problems", Icon: gui.IconWarning, Label: counted(n, "problem"), Says: counted(n, "problem") + " with the kubeconfigs", On: shown, Do: func(*gui.Window) {
			a.clusters.problems, a.clusters.said = !shown, true
		}}.View(c))
	}
	head = append(head, look.Gap(), look.Button{ID: "clusters:order", Label: "Order…", Says: "Order of the clusters", Do: a.orderClusters}.View(c),
		look.Button{ID: "clusters:columns", Label: "Columns", Says: "Choose columns", Do: a.openColumns}.View(c),
		look.Button{ID: "clusters:add", Icon: gui.IconPlus, Label: "Add…", Says: "Add a kubeconfig", Do: a.addKubeconfig}.View(c))
	content := []gui.View{titleBar(c, head...), look.Rule(c)}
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
			Sizing: gui.FillFit, Padding: look.Pad(look.SpaceM, look.ClusterPadX), SizeBorder: gui.NoBorder,
			Content: []gui.View{gui.Row(gui.ContainerCfg{
				Sizing: gui.FillFit, MaxWidth: look.Px(420), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
				Content: []gui.View{a.input(clusterBox, "Filter: name, cluster, user or file", a.clusters.filter, func(t string) {
					a.clusters.filter, at.At = t, 0
				}, func(*gui.Window) { a.openAt(list) }, func(k gui.KeyCode, w *gui.Window) bool {
					switch {
					case k == gui.KeyEscape && a.clusters.filter != "":
						a.clusters.filter = ""
					case k == gui.KeyEscape:
						w.SetFocus(clusterID)
					default:
						return a.moveCluster(k, list, w)
					}
					return true
				})},
			})},
		}), a.clusterRows(w, c, list))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true, Content: content,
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
func (a *App) note(id, text string, t look.Tone, c *look.Colors, do ...gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.NewPadding(look.SpaceM.Px(), look.ClusterPadX.Px(), 0, look.ClusterPadX.Px()), SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Column(gui.ContainerCfg{
			ID: id, Spacing: look.CalloutGap.Gap(), Sizing: gui.FillFit, Color: look.Over(t.Fill, c.Bg), ColorBorder: t.Line, SizeBorder: look.CalloutBorder.Border(), Radius: look.CalloutRadius.Radius(),
			Padding: look.Pad(look.CalloutPadY, look.CalloutPadX), A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: text},
			Content: append([]gui.View{wrapped(text, t.Text, look.TextSmall.Set())}, do...),
		})},
	})
}

func (a *App) noClusters(c *look.Colors) gui.View {
	where := "~/.kube/config"
	if env := os.Getenv("KUBECONFIG"); env != "" {
		where = strings.Join(strings.FieldsFunc(env, func(r rune) bool { return r == os.PathListSeparator }), ", ") + " ($KUBECONFIG)"
	}
	title := "No clusters"
	text := "Klados reads the contexts of " + where + " and of the files added in the desktop app or here. A new one shows here by itself; if it does not, because its folder is new too, start Klados again."
	return message("clusters:none", title+". "+text, false, c, look.Strong(title, c.Fg, look.TextTitle.Set()), para(text, c.Muted),
		look.Button{ID: clusterFirst, Label: "Add a kubeconfig…", On: true, Do: a.addKubeconfig}.View(c))
}

func (a *App) clusterRows(w *gui.Window, c *look.Colors, list []cluster.KubeContext) gui.View {
	focused := w.IsFocus(clusterID) || w.IsFocus(clusterBox)
	width, _ := w.WindowSize()
	at := &a.clusters.at
	larger, gap := look.Scale(), look.ClusterGap.Px() // the columns grow with the text
	taken := 2*(look.ClusterPadX.Px()+1) + look.DotSize.Px() + clusterButtonsWidth(w) + 2*gap
	cols, widths, without := shell.ClusterCells(a.clusterTable(), (float32(width)-taken)/larger, gap/larger)
	for i := range widths {
		widths[i] *= larger
	}
	var body gui.View
	if len(list) == 0 {
		body = message("clusters:nomatch", "No cluster matches this filter", false, c, look.Text("No cluster matches this filter", c.Fg, look.TextBody.Set()))
	} else {
		body = rows("clusters:list", len(list), look.ClusterRow.Px(), gui.VirtualListCfg{
			Color: c.Bg, A11YCfg: gui.A11YCfg{A11YLabel: "Clusters"},
			ItemKey: func(i int) string { return string(list[i].ID) },
			ItemView: func(i int, _ float32) gui.View {
				kc := list[i]
				return clusterRow(w, c, kc, cols, widths, without, focused && i == at.At, slices.Contains(a.clusters.favorites, string(kc.ID)), clusterDoes{
					open: func() { a.sh.OpenCluster(kc.ID) }, connect: func() { a.sh.Store.Connect(kc.ID) }, disconnect: func() { a.sh.Store.Disconnect(kc.ID) },
					star: func() { a.toggleCluster(kc.ID) }, menu: func(w *gui.Window) { a.clusterMenu(w, kc) },
				})
			},
		})
	}
	return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Content: []gui.View{a.clusterTitles(w, c, cols, widths), look.Rule(c), gui.Column(gui.ContainerCfg{
		ID: clusterID, Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true,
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
	})}})
}

// clusterDoes is what can be done in a clusterRow.
type clusterDoes struct {
	open, connect, disconnect, star func()
	menu                            func(*gui.Window)
}

// clusterButtons are those at the end of a clusterRow.
func clusterButtons(kc cluster.KubeContext, up, favorite bool, does clusterDoes) []look.Button {
	id := string(kc.ID)
	star, says := gui.IconStarO, "Make "+kc.DisplayName+" a favourite"
	if favorite {
		star, says = gui.IconStar, kc.DisplayName+" is no longer a favourite"
	}
	button := look.Button{ID: "clusters:connect-" + id, Label: "Connect", Says: "Connect " + kc.DisplayName, MinWidth: 96, Do: func(*gui.Window) { does.connect() }}
	if up {
		button = look.Button{ID: "clusters:disconnect-" + id, Label: "Disconnect", Says: "Disconnect " + kc.DisplayName, MinWidth: button.MinWidth, Do: func(*gui.Window) { does.disconnect() }}
	}
	return []look.Button{{ID: "clusters:star-" + id, Icon: star, Says: says, Bare: true, Do: func(*gui.Window) { does.star() }}, button,
		{ID: "clusters:menu-" + id, Label: "…", Says: "What to do with " + kc.DisplayName, Bare: true, Do: does.menu}}
}

func clusterButtonsWidth(w *gui.Window) float32 {
	return max(together(w, clusterButtons(cluster.KubeContext{}, true, false, clusterDoes{})...), together(w, clusterButtons(cluster.KubeContext{}, false, false, clusterDoes{})...))
}

// clusterRow is a context with the columns that have a place; what those without one
// would say of its cluster and user is under its name.
func clusterRow(w *gui.Window, c *look.Colors, kc cluster.KubeContext, cols []core.Column, widths []float32, without []string, cursor, favorite bool, does clusterDoes) gui.View {
	conn := shell.ConnectionOf(kc)
	id := string(kc.ID)
	about := "cluster " + kc.Cluster + " · user " + kc.User
	var under []string
	if kc.Renamed() {
		about = "context " + visible.Name(kc.Name) + " · " + about
		under = append(under, visible.Name(kc.Name))
	}
	if kc.SourceLabel != "" { // another one has its name
		under = append(under, home(kc.SourcePath))
		about = home(kc.SourcePath) + " · " + about
	}
	for _, column := range without {
		if text := shell.ClusterCell(kc, column); text != "" && (column == "Cluster" || column == "User") {
			under = append(under, strings.ToLower(column)+" "+text)
		}
	}
	unverified := shell.Unverified(kc)
	if unverified != "" {
		about += " · " + unverified
	}
	content := []gui.View{look.Dot(dotOf(c, conn.Tone), look.DotSize.Set())}
	size, small := look.ClusterText.Set(), look.TextSmall.Set()
	for i, col := range cols {
		room, lines := widths[i]-2*look.SpaceXS.Px(), []gui.View{}
		switch text := shell.ClusterCell(kc, col.ID); {
		case col.ID == core.NameID:
			if unverified == "" {
				lines = append(lines, look.Strong(look.CutMiddle(w, text, size, true, room), c.Fg, size))
			} else {
				const sign = "unverified"
				lines = append(lines, gui.Row(gui.ContainerCfg{
					Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: look.SpaceS.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle,
					Content: []gui.View{look.Strong(look.CutMiddle(w, text, size, true, room-badgeWidth(w, sign)-look.SpaceS.Px()), c.Fg, size), look.Badge(sign, c.Tones[core.Warn])},
				}))
			}
			if len(under) > 0 {
				lines = append(lines, look.Text(look.Cut(w, strings.Join(under, " · "), small, false, room), c.Muted, small))
			}
		case col.ID == "Status":
			lines = append(lines, look.Badge(conn.Label, c.Tones[conn.Tone]))
			if conn.Message != "" {
				lines = append(lines, look.Text(look.Cut(w, conn.Message, small, false, room), c.Muted, small))
			}
		case text != "":
			lines = append(lines, look.Text(look.Cut(w, text, size, false, room), c.Fg, size))
		}
		content = append(content, gui.Column(gui.ContainerCfg{
			Sizing: gui.FixedFit, Width: widths[i], Padding: gui.NewPadding(0, 0, 0, look.SpaceXS.Px()+1), Spacing: look.ClusterLineGap.Gap(), SizeBorder: gui.NoBorder, Clip: true, Content: lines,
		}))
	}
	content = append(content, look.Gap(), beside(look.SpaceS, views(c, clusterButtons(kc, conn.Up, favorite, does)...)...))
	border := c.Bg
	if cursor {
		border = c.Accent
	}
	access := gui.AccessStateNone
	if cursor {
		access = gui.AccessStateSelected
	}
	return gui.Row(gui.ContainerCfg{
		ID: "clusters:row-" + id, Sizing: gui.FillFixed, Height: look.ClusterRow.Px(), Color: c.Bg, ColorBorder: border, SizeBorder: gui.BorderPx(1), Radius: gui.NoRadius,
		Padding: gui.PadVH(0, look.ClusterPadX.Px()), Spacing: look.ClusterGap.Gap(), VAlign: gui.VAlignMiddle, Clip: true,
		Hover:    gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorPointingHand},
		A11YRole: gui.AccessRoleListItem, A11YState: access, A11YCfg: gui.A11YCfg{A11YLabel: kc.DisplayName, A11YDescription: strings.TrimSpace(conn.Label+" "+conn.Message) + "  ·  " + about},
		Content: content,
		OnClick: func(ctx gui.EventCtx) {
			does.open()
			ctx.Consume()
		},
	})
}
