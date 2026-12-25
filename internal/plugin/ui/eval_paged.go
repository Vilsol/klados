package ui

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/Vilsol/klados/internal/celenv"
)

// A paged table (4.6.1) shows a window of its rows, which stay on the host with
// their order and what a search reads. Finding that out evaluates cells of every
// row, so it is kept for all evaluations over the same inputs (Kept), and done in
// as many goes as the time of one evaluation asks for.

const (
	// maxPagedCost and maxPagedBytes are what going through the rows of one table
	// may cost and keep: for a search, and for the order by a column.
	maxPagedCost  = 2 * celenv.PanelCostBudget
	maxPagedBytes = 16 << 20
	// searchFrom: a paged table of more rows can be searched if the template does
	// not say.
	searchFrom = 20
	// maxFound is how many searches of a table are kept.
	maxFound = 8
)

// Kept is what the paged tables of one template know of their rows, for the
// evaluations over one state of the inputs and of the forms.
type Kept struct {
	mu     sync.Mutex
	tables map[string]*pagedRows
	rows   int
	bytes  int
}

// Progress grows with every row gone through: an evaluation that ran out of
// time, but did some, is worth another one at once.
func (k *Kept) Progress() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.rows
}

// Size is about how much memory it takes.
func (k *Kept) Size() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.bytes
}

// pagedRows are the rows of a table. The lists by row have those that were
// gone through, from the first one on.
type pagedRows struct {
	rows []any
	// all is how many the expression gave.
	all     int
	texts   []string
	names   []string
	sorting map[string][]SortKey // by column, until orders has it
	orders  map[string][]int32   // by column, "-" before it for descending
	found   map[string][]int32   // by order and words
	// What finding them out took.
	spent map[string]*spent
	// Rows from limit on would cost too much to go through.
	limit int
}

type spent struct {
	cost  uint64
	bytes int
}

// paged gives the rows of table k in the order that its window asks for, nil for
// their own, and how many there are.
func (ev *ev) paged(t *pnode, s *bind, k string, columns []TableColumn, e *el) (p *pagedRows, order []int32, from int) {
	kept := ev.in.Kept
	if kept == nil {
		kept = &Kept{}
	}
	kept.mu.Lock()
	defer kept.mu.Unlock()
	if p = kept.tables[k]; p == nil {
		list, ok := ev.rowList(t, s, e)
		if !ok {
			return nil, nil, 0
		}
		p = &pagedRows{rows: list[:min(len(list), MaxPagedRows)], all: len(list), sorting: map[string][]SortKey{}, orders: map[string][]int32{}, found: map[string][]int32{}, spent: map[string]*spent{}}
		p.limit = len(p.rows)
		if kept.tables == nil {
			kept.tables = map[string]*pagedRows{}
		}
		kept.tables[k] = p
		kept.bytes += int(celenv.SizeOf(p.rows, maxPagedBytes))
	}
	if p.all > MaxPagedRows {
		ev.notice(fmt.Sprintf("Rows past %d are not shown.", MaxPagedRows))
	}
	st := ev.in.Tables[k]
	sort := st.Sort
	if ds := t.child("defaultSort"); ds != nil && sort == "" {
		if sort = ds.litString("column"); ds.litBool("desc", false) {
			sort = "-" + sort
		}
	}
	g := goes{ev: ev, kept: kept, p: p, let: t.child("let"), s: s}
	order = g.order(t, k, columns, sort, SearchWords(st.Search))
	n := len(p.rows)
	if order != nil {
		n = len(order)
		if p.limit < len(p.rows) {
			ev.notice(fmt.Sprintf("Only the first %d rows of a table are sorted and searched: going through more is too expensive.", p.limit))
		}
	}
	from = max(st.Offset, 0)
	if kf := t.get("rowKey"); kf != nil && kf.expr != nil && from > 0 && len(st.Keys) > 0 {
		from = g.follow(kf.expr, order, from, st.Keys)
	}
	if from >= n {
		count := st.window()
		from = max(n-1, 0) / count * count
	}
	return p, order, from
}

func (st *TableState) window() int {
	if st.Count <= 0 {
		return DefaultWindow
	}
	return min(st.Count, MaxRows)
}

// rowList evaluates the rows of a table.
func (ev *ev) rowList(t *pnode, s *bind, e *el) ([]any, bool) {
	f := t.get("rows")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return nil, false
	}
	list, ok := r.v.([]any)
	if !ok && r.v != nil {
		e.take(ev.fail(f.expr, stError, fmt.Sprintf("rows needs a list, not %s", describeValue(r.v)), "type"))
		return nil, false
	}
	return list, true
}

// goes goes through the rows of a paged table.
type goes struct {
	ev   *ev
	kept *Kept
	p    *pagedRows
	let  *pnode
	s    *bind
}

// order is that of the rows that have the words, nil for all as they are.
func (g goes) order(t *pnode, k string, columns []TableColumn, sort string, words []string) []int32 {
	p := g.p
	column, desc := strings.CutPrefix(sort, "-")
	at := slices.IndexFunc(columns, func(c TableColumn) bool { return c.ID == column })
	if at < 0 && len(words) == 0 {
		return nil
	}
	key := sort + "\n" + strings.Join(words, "\n")
	if found, ok := p.found[key]; ok {
		return found
	}
	cols := t.list("columns")
	cell := func(c int, rs *bind) *Value {
		return g.ev.value(cols[c].get("value"), rs, valueCtx{sort: true, key: k, col: c, inRow: true})
	}
	var sorted []int32
	if at >= 0 {
		if sorted = p.orders[sort]; sorted == nil {
			sorter := NewSorter()
			keys, ok := goThrough(g, "order "+column, p.sorting[column], func(rs *bind) (SortKey, int) {
				key := sorter.Key(g.ev.sortOf(cols[at], cell(at, rs), rs))
				return key, 48 + len(key.words)
			})
			if p.sorting[column] = keys; !ok {
				return []int32{}
			}
			sorted = firstRows(len(keys))
			SortRows(sorted, keys, desc)
			back := firstRows(len(keys))
			SortRows(back, keys, !desc)
			g.kept.bytes -= p.spent["order "+column].bytes
			delete(p.sorting, column)
			p.orders[sort], p.orders[turned(sort)] = sorted, back
		}
	} else {
		sorted = firstRows(len(p.rows))
	}
	if len(words) > 0 {
		var ok bool
		p.texts, ok = goThrough(g, "texts", p.texts, func(rs *bind) (string, int) {
			parts := make([]string, len(cols))
			for c := range cols {
				parts[c] = cellText(cell(c, rs))
			}
			text := strings.ToLower(strings.Join(parts, "\n"))
			return text, 16 + len(text)
		})
		if !ok {
			return []int32{}
		}
	}
	found := make([]int32, 0, len(sorted))
	for _, i := range sorted {
		if int(i) < p.limit && (len(words) == 0 || HasWords(p.texts[i], words)) {
			found = append(found, i)
		}
	}
	if len(p.found) >= maxFound {
		clear(p.found)
	}
	p.found[key] = found
	return found
}

func turned(sort string) string {
	if column, desc := strings.CutPrefix(sort, "-"); desc {
		return column
	}
	return "-" + sort
}

func firstRows(n int) []int32 {
	out := make([]int32, n)
	for i := range out {
		out[i] = int32(i)
	}
	return out
}

// goThrough adds to done what of gives for the rows after it, with its size.
// false: the time of the evaluation was over before the last one.
func goThrough[T any](g goes, what string, done []T, of func(rs *bind) (T, int)) ([]T, bool) {
	ev, p := g.ev, g.p
	was, sum := *ev, p.spent[what]
	if sum == nil {
		sum = &spent{}
		p.spent[what] = sum
	}
	defer func() {
		late := ev.stopMsg == overTime
		if *ev = was; late {
			ev.stopMsg = overTime
		}
	}()
	// What a row out of sight says of itself is not of this view.
	ev.want, ev.diags, ev.diagSeen, ev.letFailed, ev.letTold, ev.secrets, ev.texts = nil, nil, nil, nil, nil, nil, nil
	for i := len(done); i < p.limit; i++ {
		ev.cost, ev.nodes, ev.bytes, ev.cut, ev.stopMsg, ev.notices, ev.noticeSeen = 0, 0, 0, false, "", nil, nil
		if ev.stopped() {
			return done, false
		}
		x, n := of(ev.lets(g.let, g.s.withRow(p.rows[i], i)))
		if ev.stopMsg == overTime {
			return done, false
		}
		sum.cost += ev.cost
		if sum.cost > maxPagedCost || sum.bytes+n > maxPagedBytes {
			p.limit = i
			break
		}
		done = append(done, x)
		sum.bytes += n
		g.kept.bytes += n
		g.kept.rows++
	}
	return done, true
}

// follow is where the window from a row on is now, whose rows had these keys:
// as much further as most of them are.
func (g goes) follow(key *Expr, order []int32, from int, keys []string) int {
	p := g.p
	var ok bool
	p.names, ok = goThrough(g, "names", p.names, func(rs *bind) (string, int) {
		name := g.ev.rowKey(key, rs)
		return name, 16 + len(name)
	})
	if !ok {
		return from
	}
	at := make(map[string]int, len(keys))
	for i, k := range keys {
		at[k] = i
	}
	var moved []int
	see := func(i int, row int32) {
		if int(row) < len(p.names) {
			if was, ok := at[p.names[row]]; ok {
				moved = append(moved, i-from-was)
			}
		}
	}
	if order == nil {
		for i := range p.rows {
			see(i, int32(i))
		}
	}
	for i, row := range order {
		see(i, row)
	}
	if len(moved) == 0 {
		return from
	}
	slices.Sort(moved)
	return max(from+moved[len(moved)/2], 0)
}

func (ev *ev) rowKey(key *Expr, rs *bind) string {
	if r := ev.eval(key, rs); r.ok() && !isEmpty(r.v) {
		return ev.textOf(r.v)
	}
	return ""
}

// sortOf is what a cell is sorted by.
func (ev *ev) sortOf(c *pnode, v *Value, rs *bind) any {
	if v == nil || v.State != "" && v.State != stateStale {
		return nil
	}
	if sb := c.get("sortBy"); sb != nil && sb.expr != nil && v.State == "" {
		if r := ev.eval(sb.expr, rs); r.ok() {
			return ev.sortKey(r.v)
		}
	}
	return v.Sort
}

// unsorted are the types of value that have no order.
var unsorted = map[string]bool{"icon": true, "image": true, "secret": true, "sparkline": true}
