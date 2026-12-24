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

const (
	clusterRow = 48
	// clusterGap is between the cells, and clusterSide what is beside the columns: the
	// dot, the buttons and the gaps.
	clusterGap  = 10
	clusterSide = 40
	clusterDot  = 9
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
		look.Button{ID: "clusters:columns", Label: "Columns", Says: "Choose columns", Do: a.openColumns}.View(c),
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
func (a *App) note(id, text string, t look.Tone, c *look.Colors, do ...gui.View) gui.View {
	style := gui.CurrentTheme().TextStyleBody
	style.Color, style.Size = t.Text, look.Size(12)
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.NewPadding(8, 12, 0, 12), SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Column(gui.ContainerCfg{
			ID: id, Spacing: gui.SpacingPx(6), Sizing: gui.FillFit, Color: look.Over(t.Fill, c.Bg), ColorBorder: t.Line, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(4),
			Padding: gui.NewPadding(6, 10, 6, 10), A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: text},
			Content: append([]gui.View{gui.Text(gui.TextCfg{Text: text, TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})}, do...),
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
	return message("clusters:none", title+". "+text, false, c, look.Strong(title, c.Fg, 16), para(text, c.Muted),
		look.Button{ID: clusterFirst, Label: "Add a kubeconfig…", On: true, Do: a.addKubeconfig}.View(c))
}

func (a *App) clusterRows(w *gui.Window, c *look.Colors, list []cluster.KubeContext) gui.View {
	focused := w.IsFocus(clusterID) || w.IsFocus(clusterBox)
	width, _ := w.WindowSize()
	at := &a.clusters.at
	larger := look.Room(100) / 100 // the text, and so the columns
	cols, widths, without := shell.ClusterCells(a.clusterTable(), (float32(width)-clusterSide-look.Room(clusterButtons))/larger, clusterGap/larger)
	for i := range widths {
		widths[i] *= larger
	}
	var body gui.View
	if len(list) == 0 {
		body = message("clusters:nomatch", "No cluster matches this filter", false, c, look.Text("No cluster matches this filter", c.Fg, 14))
	} else {
		body = rows("clusters:list", len(list), look.Room(clusterRow), gui.VirtualListCfg{
			Color: c.Bg, A11YCfg: gui.A11YCfg{A11YLabel: "Clusters"},
			ItemKey: func(i int) string { return string(list[i].ID) },
			ItemView: func(i int, _ float32) gui.View {
				return a.clusterRow(w, c, list[i], cols, widths, without, focused && i == at.At)
			},
		})
	}
	return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Content: []gui.View{a.clusterTitles(w, c, cols, widths), look.Rule(c), gui.Column(gui.ContainerCfg{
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
	})}})
}

// clusterButtons is the room of those at the end of a row.
const clusterButtons = 175

// clusterRow is a context with the columns that have a place; what those without one
// would say of its cluster and user is under its name.
func (a *App) clusterRow(w *gui.Window, c *look.Colors, kc cluster.KubeContext, cols []core.Column, widths []float32, without []string, cursor bool) gui.View {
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
	content := []gui.View{look.Dot(dotOf(c, conn.Tone), clusterDot)}
	for i, col := range cols {
		room, lines := widths[i]-8, []gui.View{}
		switch text := shell.ClusterCell(kc, col.ID); {
		case col.ID == core.NameID:
			if unverified == "" {
				lines = append(lines, look.Strong(look.CutMiddle(w, text, 14, true, room), c.Fg, 14))
			} else {
				const sign = "unverified"
				lines = append(lines, gui.Row(gui.ContainerCfg{
					Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(6), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle,
					Content: []gui.View{look.Strong(look.CutMiddle(w, text, 14, true, room-look.Width(w, sign)-22), c.Fg, 14), look.Badge(sign, c.Tones[core.Warn])},
				}))
			}
			if len(under) > 0 {
				lines = append(lines, look.Text(look.Cut(w, strings.Join(under, " · "), 11, false, room), c.Muted, 11))
			}
		case col.ID == "Status":
			lines = append(lines, look.Badge(conn.Label, c.Tones[conn.Tone]))
			if conn.Message != "" {
				lines = append(lines, look.Text(look.Cut(w, conn.Message, 11, false, room), c.Muted, 11))
			}
		case text != "":
			lines = append(lines, look.Text(look.Cut(w, text, 13, false, room), c.Fg, 13))
		}
		content = append(content, gui.Column(gui.ContainerCfg{
			Sizing: gui.FixedFit, Width: widths[i], Padding: gui.PaddingNone, Spacing: gui.SpacingPx(2), SizeBorder: gui.NoBorder, Clip: true, Content: lines,
		}))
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
		Padding: gui.NewPadding(0, 11, 0, 11), Spacing: gui.SpacingPx(clusterGap), VAlign: gui.VAlignMiddle, Clip: true,
		Hover:    gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorPointingHand},
		A11YRole: gui.AccessRoleListItem, A11YState: access, A11YCfg: gui.A11YCfg{A11YLabel: kc.DisplayName, A11YDescription: strings.TrimSpace(conn.Label+" "+conn.Message) + "  ·  " + about},
		Content: content,
		OnClick: func(ctx gui.EventCtx) {
			a.sh.OpenCluster(kc.ID)
			ctx.Consume()
		},
	})
}
