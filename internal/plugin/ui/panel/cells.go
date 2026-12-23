package panel

import (
	"sync"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
)

// ownCells are the cells that klados' own templates count and add up. Those of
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
		o := &in.m.own
		o.mu.Lock()
		defer o.mu.Unlock()
		if key := gvr + " " + id; o.held[key] == nil {
			release, err := d.Require(gvr, []string{id})
			if err != nil {
				return id // the template says that it is not known
			}
			if o.held == nil {
				o.held = map[string]func(){}
			}
			o.held[key] = release
		}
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
