package projection

import (
	"sync"
	"sync/atomic"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
)

// What plugin template cells may cost per object of a kind, on average, in
// cost units of about 40 ns: cel-go's, and the work of an expression's calls
// (celenv.Usage.Total). The cells of a plugin over TemplateCellBudget, or the
// costliest plugin while all of them together are over
// TemplateCellTotalBudget, are switched off for that kind until the plugin
// loads again: they leave the column set, so they read CELL_STATE_UNAVAILABLE
// and cost nothing. Measured over windows of governorWindow objects; a window
// ends early once what is spent is over the budget of a whole one, so the
// most cells cost before they are switched off is that, some 80 ms of CPU,
// however much one object may cost.
const (
	TemplateCellBudget      = 1_000
	TemplateCellTotalBudget = 2_000
	governorWindow          = 1024
	// A plugin is judged once its cells ran for this many objects of a window.
	governorMinObjects = 256
)

// The budgets in force (tests lower them).
var cellBudget, totalBudget = budgetOf(TemplateCellBudget), budgetOf(TemplateCellTotalBudget)

func budgetOf(v int64) *atomic.Int64 {
	var a atomic.Int64
	a.Store(v)
	return &a
}

// governor measures the cost of a GVR's template cells.
type governor struct {
	// Projections that evaluated template cells.
	calls atomic.Int64
	// owners by plugin, created under Projector.mu.
	owners map[string]*ownerCost
	// spent is the cost of all owners in the window.
	spent atomic.Int64
	// mu guards the window starts (TryLock: one judge at a time).
	mu     sync.Mutex
	calls0 int64
}

type ownerCost struct {
	plugin          string
	cost, objects   atomic.Int64
	cost0, objects0 int64
	// spent is the cost in the window.
	spent atomic.Int64
}

// cost returns plugin's counters; Projector.mu held.
func (g *governor) cost(plugin string) *ownerCost {
	if g.owners == nil {
		g.owners = map[string]*ownerCost{}
	}
	c := g.owners[plugin]
	if c == nil {
		c = &ownerCost{plugin: plugin}
		g.owners[plugin] = c
	}
	return c
}

// maxOwnersOnStack bounds the plugins whose costs one projection sums
// without allocating.
const maxOwnersOnStack = 8

// projectTemplates evaluates cols for a set that holds template cells,
// charging each plugin what its cells cost.
func (p *Projector) projectTemplates(gvr string, e *gvrEntry, st *state, cols *realtime.ColumnSet, obj map[string]any, cells []realtime.Cell, l *evalLog) {
	var stack [maxOwnersOnStack]int64
	spent := stack[:0]
	if len(st.costs) <= maxOwnersOnStack {
		spent = stack[:len(st.costs)]
	} else {
		spent = make([]int64, len(st.costs))
	}
	ran := false
	eval := func(i int, ev *evaluator, owner int) {
		if owner < 0 {
			cells[i] = ev.eval(obj, l)
			return
		}
		var cost int64
		cells[i], cost = ev.evalCost(obj, l)
		spent[owner] += cost + 1
		ran = true
	}
	if st.set == cols {
		for i, ev := range st.evals {
			eval(i, ev, st.owner[i])
		}
	} else {
		for i, id := range cols.IDs {
			ev := evaluatorAt(e, st, cols, i)
			if ev == nil {
				cells[i] = realtime.StateCell(realtime.CellUnavailable)
				continue
			}
			owner, ok := st.ownerOf[id]
			if !ok {
				owner = -1
			}
			eval(i, ev, owner)
		}
	}
	if !ran {
		return
	}
	// crossed reports the one Add that takes a counter over limit.
	crossed := func(n *atomic.Int64, c, limit int64) bool {
		now := n.Add(c)
		return now > limit && now-c <= limit
	}
	over := false
	for o, c := range spent {
		if c > 0 {
			st.costs[o].cost.Add(c)
			st.costs[o].objects.Add(1)
			over = crossed(&st.costs[o].spent, c, cellBudget.Load()*governorWindow) || over
			over = crossed(&e.gov.spent, c, totalBudget.Load()*governorWindow) || over
		}
	}
	if e.gov.calls.Add(1)%governorWindow == 0 || over {
		p.judge(gvr, e, st)
	}
}

// judge closes a window, full or over budget already: a plugin over budget, or the costliest one while
// all are, is switched off for gvr.
func (p *Projector) judge(gvr string, e *gvrEntry, st *state) {
	g := &e.gov
	if !g.mu.TryLock() {
		return
	}
	calls := g.calls.Load()
	window := calls - g.calls0
	g.calls0 = calls
	g.spent.Store(0)
	var total int64
	var worst *ownerCost
	var worstCost int64
	over := map[string]int64{}
	for _, c := range st.costs {
		cost, objects := c.cost.Load(), c.objects.Load()
		dc, do := cost-c.cost0, objects-c.objects0
		c.cost0, c.objects0 = cost, objects
		c.spent.Store(0)
		total += dc
		if dc > worstCost {
			worst, worstCost = c, dc
		}
		if do >= governorMinObjects && dc/do > cellBudget.Load() || dc > cellBudget.Load()*governorWindow {
			over[c.plugin] = dc / max(do, 1)
		}
	}
	g.mu.Unlock()
	if len(over) == 0 && window > 0 && (window >= governorMinObjects && total/window > totalBudget.Load() || total > totalBudget.Load()*governorWindow) && worst != nil {
		over[worst.plugin] = total / window
	}
	for plugin, avg := range over {
		go func() {
			defer caught.Panic(p.ctx, "switching off the columns of a plugin", nil)
			p.switchOff(gvr, plugin, avg)
		}()
	}
}

// switchOff removes plugin's template cells from gvr's set until the
// plugin's next load.
func (p *Projector) switchOff(gvr, plugin string, avg int64) {
	p.mu.Lock()
	if p.off[gvr] == nil {
		p.off[gvr] = map[string]bool{}
	}
	already := p.off[gvr][plugin]
	p.off[gvr][plugin] = true
	p.mu.Unlock()
	if already {
		return
	}
	slox.Warn(p.ctx, "plugin template cells switched off: they cost too much per object", "plugin", plugin, "gvr", gvr,
		"average_cost", avg, "budget", cellBudget.Load(), "total_budget", totalBudget.Load())
	p.Invalidate(gvr)
}

// SwitchedOff reports whether the governor switched plugin's template cells
// off for gvr.
func (p *Projector) SwitchedOff(gvr, plugin string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.off[gvr][plugin]
}
