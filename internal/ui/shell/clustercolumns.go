package shell

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/list"
)

// ClusterList is where the columns of the list of clusters are kept, between those
// of kinds, as by the web app, and ClusterKind has the same ones.
const ClusterList = "_clusterList"

var ClusterKind = &resource.Descriptor{Kind: "Cluster", Columns: []resource.Column{
	{Name: list.NameID, Width: 250}, {Name: "Cluster", Width: 150}, {Name: "User", Width: 140}, {Name: "Namespace", Width: 120, Hidden: true},
	{Name: "Version", Width: 120}, {Name: "Provider", Width: 100}, {Name: "Status", Width: 240},
}}

// ClusterCell is what a column says of a context.
func ClusterCell(kc cluster.KubeContext, column string) string {
	switch column {
	case list.NameID:
		return kc.DisplayName
	case "Cluster":
		return kc.Cluster
	case "User":
		return kc.User
	case "Namespace":
		return kc.Namespace
	case "Version":
		return kc.ServerVersion
	case "Provider":
		return kc.Provider
	case "Status":
		return ConnectionOf(kc).Label
	}
	return ""
}

// SortClusters orders what Clusters found by a column, the favourites first all the
// same.
func SortClusters(found []cluster.KubeContext, by realtime.Sort, favorites []string) {
	n := 0
	for n < len(found) && slices.Contains(favorites, string(found[n].ID)) {
		n++
	}
	for _, part := range [][]cluster.KubeContext{found[:n], found[n:]} {
		slices.SortStableFunc(part, func(a, b cluster.KubeContext) int {
			c := cmp.Compare(strings.ToLower(ClusterCell(a, by.ColumnID)), strings.ToLower(ClusterCell(b, by.ColumnID)))
			if by.Descending {
				return -c
			}
			return c
		})
	}
}

// clusterDrops are the columns that go first where there is no room for all.
var clusterDrops = []string{"Namespace", "User", "Cluster", "Provider", "Version"}

// ClusterCells are the columns that have a place in that room, with a gap behind
// each, their widths, and those that have none.
func ClusterCells(t *list.Table, room, gap float32) (cols []list.Column, widths []float32, without []string) {
	cols = slices.Clone(t.Columns())
	total := func(width func(list.Column) float32) (sum float32) {
		for _, c := range cols {
			sum += width(c)
		}
		return sum
	}
	least := func(c list.Column) float32 {
		return min(c.Width, max(map[string]float32{list.NameID: 200, "Status": 170}[c.ID], 100))
	}
	for _, id := range clusterDrops {
		if total(least) <= room-float32(len(cols))*gap {
			break
		}
		if i := slices.IndexFunc(cols, func(c list.Column) bool { return c.ID == id }); i >= 0 {
			cols, without = slices.Delete(cols, i, i+1), append(without, id)
		}
	}
	room -= float32(len(cols)) * gap
	wanted := total(func(c list.Column) float32 { return c.Width })
	if len(without) == 0 && wanted <= room {
		t.Frame(room, 0)
		for _, s := range t.Spans() {
			widths = append(widths, s.W)
		}
		return cols, widths, nil
	}
	for _, c := range cols {
		widths = append(widths, c.Width*room/wanted)
	}
	slices.Sort(without)
	return cols, widths, without
}
