package shell

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/ui/list"
)

func TestClusterCells(t *testing.T) {
	table := list.New(list.Options{Layout: list.Columns(ClusterKind, nil), RowHeight: 10})
	shown := func(room float32) (names, without []string) {
		cols, widths, without := ClusterCells(table, room, 10)
		var total float32
		for i, c := range cols {
			names, total = append(names, c.ID), total+widths[i]
		}
		testza.AssertInRange(t, total, room-float32(11*len(cols)), room-float32(10*len(cols))+1)
		return names, without
	}
	all, without := shown(1060)
	testza.AssertEqual(t, []string{"Name", "Cluster", "User", "Version", "Provider", "Status"}, all)
	testza.AssertLen(t, without, 0)
	all, _ = shown(860)
	testza.AssertLen(t, all, 6, "narrower ones")
	all, without = shown(640)
	testza.AssertEqual(t, []string{"Name", "Version", "Provider", "Status"}, all)
	testza.AssertEqual(t, []string{"Cluster", "User"}, without)
	all, _ = shown(200)
	testza.AssertEqual(t, []string{"Name", "Status"}, all)
}
