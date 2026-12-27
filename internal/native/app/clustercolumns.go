package app

import (
	"fmt"
	"slices"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// clusterTitle is before the ID of a column of the list of clusters.
const clusterTitle = "clusters:col-"

// columnsTable has the columns that the picker is about, nil for none.
func (a *App) columnsTable() *list.Table {
	if a.onClusters() {
		return a.clusterTable()
	}
	if l := a.sh.List(); l != nil {
		return l.Table
	}
	return nil
}

// clusterTable has the columns of the list of clusters, and no rows.
func (a *App) clusterTable() *list.Table {
	if a.clusters.table == nil {
		prefs := a.b.Settings("").ColumnPrefs[shell.ClusterList]
		if prefs != nil && prefs.KnownColumns == nil { // the web app's: what it does not show is hidden
			own := *prefs
			for _, c := range shell.ClusterKind.Columns {
				own.KnownColumns = append(own.KnownColumns, c.Name)
			}
			prefs = &own
		}
		a.clusters.table = list.New(list.Options{
			Layout: list.Columns(shell.ClusterKind, prefs), RowHeight: look.ClusterRow.Default,
			Save: func(p *config.GVRColumnPrefs) { a.b.SaveColumns("", shell.ClusterList, p) },
		})
	}
	return a.clusters.table
}

func (a *App) setClusterOrder(order string) {
	a.clusters.order = order
	a.svc.Session.Update(func(s *session.Session) { s.ContextOrder = order })
}

// clusterTitles are over the rows: a click sorts, a drag of the right edge makes a
// column wider, and the keys are those of the titles of the other lists.
func (a *App) clusterTitles(w *gui.Window, c *look.Colors, cols []list.Column, widths []float32) gui.View {
	grip := look.Px(gripWidth)
	before := float32(int(grip-1) / 2)
	t := a.clusterTable()
	sort := t.Sort()
	if a.clusters.order != shell.ByColumn {
		sort.ColumnID = ""
	}
	stop := max(slices.IndexFunc(cols, func(col list.Column) bool { return w.IsFocus(clusterTitle + col.ID) }), 0)
	content := []gui.View{gui.Row(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: look.DotSize.Px(), Height: 1, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder})}
	for i, col := range cols {
		id, mark, says := clusterTitle+col.ID, "", "not sorted"
		if sort.ColumnID == col.ID {
			if mark, says = "  ▴", "sorted upwards"; sort.Descending {
				mark, says = "  ▾", "sorted downwards"
			}
		}
		border, ink := c.Bg, c.Muted
		if mark != "" {
			ink = c.Fg
		}
		if w.IsFocus(id) {
			border = c.Accent
		}
		content = append(content, gui.Row(gui.ContainerCfg{
			Sizing: gui.FixedFill, Width: widths[i], Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true, Content: []gui.View{
				gui.Row(gui.ContainerCfg{
					ID: id, Sizing: gui.FillFill, Color: c.Bg, ColorBorder: border, SizeBorder: gui.BorderPx(1), Radius: look.ButtonRadius.Radius(), Padding: gui.NewPadding(0, 0, 0, look.SpaceXS.Px()), VAlign: gui.VAlignMiddle, Clip: true,
					Focusable: true, FocusSkip: i != stop, Hover: gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorPointingHand},
					A11YRole: gui.AccessRoleButton, A11YCfg: gui.A11YCfg{A11YLabel: col.Title, A11YDescription: fmt.Sprintf("%s, column %d of %d", says, i+1, len(cols))},
					Content: []gui.View{look.Text(look.Cut(w, col.Title, look.ListHeadText.Set(), false, widths[i]-grip-look.Width(w, "  ▴")-look.SpaceXS.Px()-2)+mark, ink, look.ListHeadText.Set())},
					OnClick: func(ctx gui.EventCtx) {
						a.sortClusters(col.ID)
						ctx.Consume()
					},
					OnKeyDown: func(ctx gui.EventCtx) { a.onClusterTitle(ctx, cols, i, widths[i]) },
				}),
				gui.Row(gui.ContainerCfg{
					ID: id + ":grip", Sizing: gui.FixedFill, Width: grip, Color: c.Bg, Padding: gui.NewPadding(look.SpaceM.Px(), grip-1-before, look.SpaceM.Px(), before), SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
					Hover: gui.HoverStyle{Color: c.Accent, Cursor: gui.CursorResizeEW}, Content: []gui.View{box(gui.FillFill, c.Border)},
					OnMouseDown: func(ctx gui.EventCtx) {
						from := ctx.Event.MouseX
						a.drags(id, func(e *gui.Event) { a.sizeClusters(col.ID, widths[i]+e.MouseX-from) })(ctx)
					},
				}),
			},
		}))
	}
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFixed, Height: look.ListHead.Px(), Color: c.Bg, Padding: gui.PadVH(0, look.ClusterPadX.Px()+1), Spacing: look.ClusterGap.Gap(), SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true, Content: content,
	})
}

func (a *App) sortClusters(column string) {
	if a.clusters.order != shell.ByColumn {
		a.setClusterOrder(shell.ByColumn)
		a.clusterTable().SortBy(column, false)
		return
	}
	a.clusterTable().ToggleSort(column)
}

func (a *App) sizeClusters(column string, width float32) {
	a.clusterTable().Resize(column, width/look.Scale())
}

func (a *App) onClusterTitle(ctx gui.EventCtx, cols []list.Column, i int, width float32) {
	e, w, t, id := ctx.Event, ctx.Window, a.clusterTable(), cols[i].ID
	by := map[gui.KeyCode]int{gui.KeyLeft: -1, gui.KeyRight: 1}[e.KeyCode]
	at := slices.IndexFunc(t.Columns(), func(c list.Column) bool { return c.ID == id }) - t.Layout().Pinned()
	switch {
	case by != 0 && e.Modifiers == gui.ModCtrl:
		t.MoveColumn(id, at+by)
	case by != 0 && e.Modifiers == gui.ModShift:
		a.sizeClusters(id, width+look.Px(float32(by*gripStep)))
	case e.Modifiers != 0:
		return
	case by != 0:
		w.SetFocus(clusterTitle + cols[min(max(i+by, 0), len(cols)-1)].ID)
	case e.KeyCode == gui.KeyEnter, e.KeyCode == gui.KeyKPEnter, e.KeyCode == gui.KeySpace:
		a.sortClusters(id)
	case e.KeyCode == gui.KeyDown, e.KeyCode == gui.KeyEscape:
		w.SetFocus(clusterID)
	default:
		return
	}
	ctx.Consume()
	w.InvalidateLayout()
}
