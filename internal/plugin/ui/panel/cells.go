package panel

import (
	"sync"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
)

// ownCells are the cells that klados' own templates count, add up and list. Those of
// plugins are offered to the engine with their load, and computed for every
// object of the kind; klados' own only once a template wants them. They are kept
// then, or each look at it would project the whole kind anew.
type ownCells struct {
	mu   sync.Mutex
	held map[string]func() // by kind and cell
}

func (o *ownCells) release() {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, release := range o.held {
		release()
	}
	o.held = nil
}

// hold has the engine compute a cell from now on. The template says it of one that
// cannot be.
func (o *ownCells) hold(d Descriptors, gvr, id string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	key := gvr + " " + id
	if o.held[key] != nil {
		return
	}
	if release, err := d.Require(gvr, []string{id}); err == nil {
		if o.held == nil {
			o.held = map[string]func(){}
		}
		o.held[key] = release
	}
}

// offerTable has it compute what a table over a view shows and compares, if it is
// one of klados' own.
func (in *inputs) offerTable(query map[string]any) {
	d := in.m.cfg.Descriptors
	if in.req.Plugin != ui.App || d == nil {
		return
	}
	gvr, _ := query["gvr"].(string)
	ids, _ := query["columnIds"].([]string)
	for _, id := range ids {
		in.m.own.hold(d, gvr, id)
	}
	filter, _ := query["filter"].(map[string]any)
	terms, _ := filter["terms"].([]any)
	for _, term := range terms {
		if t, _ := term.(map[string]any); t["field"] == "FIELD_CELL" {
			id, _ := t["key"].(string)
			in.m.own.hold(d, gvr, id)
		}
	}
}

// offer has the engine compute what the panel counts in view v, if it is one of
// klados' own: the cell of a column that has the same expression, or one more.
func (in *inputs) offer(v ui.ViewRequest) {
	d := in.m.cfg.Descriptors
	if in.req.Plugin != ui.App || d == nil || in.offered[v.Name] {
		return
	}
	gvr, _ := v.Query["gvr"].(string)
	desc := d.Descriptor(gvr)
	cell := func(id string) string {
		if desc != nil {
			for _, c := range desc.Columns {
				if realtime.CELCellID(c.Expr) == id && c.TemplateOf == "" {
					return c.ColumnID()
				}
			}
		}
		in.m.own.hold(d, gvr, id)
		return id
	}
	was, now := in.tallies[v.Name], ui.Tallies{Facets: map[string]string{}, Sums: map[string]ui.SumCells{}}
	for name, id := range was.Facets {
		now.Facets[name] = cell(id)
	}
	for name, s := range was.Sums {
		if s.Of = cell(s.Of); s.By != "" {
			s.By = cell(s.By)
		}
		now.Sums[name] = s
	}
	in.tallies[v.Name] = now
	if in.offered == nil {
		in.offered = map[string]bool{}
	}
	in.offered[v.Name] = true
}
