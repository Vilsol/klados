package panel

import (
	"context"
	"maps"
	"slices"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
)

// CountOnce gives the views that t reads for b as a panel would have them, once
// they have loaded or ctx is over: for whoever draws a panel that nobody watches
// (klados plugin preview).
func CountOnce(ctx context.Context, views realtime.Views, columns realtime.Projector, t *ui.Template, b *ui.Bindings) map[string]ui.ViewSummary {
	var c counts
	defer func() { c.keep(nil) }()
	names, tallies := t.Deps().Views, t.Tallies()
	keys, now := map[string]string{}, map[string]bool{}
	changed := make(chan struct{}, 1)
	requests := ui.Views(ctx, t, b, names)
	for _, v := range requests {
		// Before the views read the objects: a cell that nobody asked for yet is not
		// pending, but absent.
		ids := slices.Concat(slices.Collect(maps.Values(tallies[v.Name].Facets)), slices.Collect(maps.Values(tallies[v.Name].Sums)))
		gvr, _ := v.Query["gvr"].(string)
		if release, err := columns.Require(gvr, ids); err == nil {
			defer release()
		}
	}
	for _, v := range requests {
		if key := c.open(ctx, views, v.Query, now, func() { poke(changed) }); key != "" {
			keys[v.Name] = key
			c.views[key].tally(tallies[v.Name])
		}
	}
	for c.waits() {
		select {
		case <-ctx.Done():
			return c.summaries(names, keys, tallies, false)
		case <-changed:
			c.look()
		}
	}
	return c.summaries(names, keys, tallies, false)
}

func poke(changed chan struct{}) {
	select {
	case changed <- struct{}{}:
	default:
	}
}

// waits tells whether something is not counted yet.
func (c *counts) waits() bool {
	for _, v := range c.views {
		if loadingFirst(v.state) {
			return true
		}
		for _, f := range v.facets {
			if f.Rest.Pending > 0 {
				return true
			}
		}
		for _, s := range v.sums {
			if s.Rest.Pending > 0 {
				return true
			}
		}
	}
	return false
}

// OnceRow is a row of RowsOnce, with the cells that were asked for.
type OnceRow struct {
	*realtime.Record
	Cells []realtime.Cell
}

// RowsOnce gives the first rows of a view table with that query (ui.ViewTable),
// once they and their cells ids have loaded.
func RowsOnce(ctx context.Context, views realtime.Views, columns realtime.Projector, query map[string]any, ids []string) ([]OnceRow, error) {
	q := viewQuery(query)
	release, err := columns.Require(q.GVR, ids)
	if err != nil {
		return nil, err
	}
	defer release()
	v, done, err := views.Acquire(ctx, q)
	if err != nil {
		return nil, err
	}
	defer done()
	changed := make(chan struct{}, 1)
	defer v.Subscribe(func() { poke(changed) })()
	for {
		rows, pending := cellsOf(v.Window(realtime.WindowRequest{Limit: maxRowsOnce}).Records, ids)
		if !loadingFirst(v.Status().State) && !pending {
			return rows, nil
		}
		select {
		case <-ctx.Done():
			return rows, ctx.Err()
		case <-changed:
		}
	}
}

const maxRowsOnce = 1_000

func cellsOf(records []*realtime.Record, ids []string) (rows []OnceRow, pending bool) {
	for _, r := range records {
		row := OnceRow{r, make([]realtime.Cell, len(ids))}
		for i, id := range ids {
			c, ok := r.Cell(id)
			pending = pending || !ok || c.Kind() == realtime.CellPending
			row.Cells[i] = c
		}
		rows = append(rows, row)
	}
	return rows, pending
}
