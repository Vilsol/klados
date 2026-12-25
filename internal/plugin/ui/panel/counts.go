package panel

import (
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
)

const (
	// maxViews bounds the views one panel counts (docs/PLUGIN_UI.md 7.5).
	maxViews = 16
	// maxFacetValues are the values of a facet a template sees, the most
	// frequent ones, and those with a sum, the largest (docs/PLUGIN_UI.md 4.6.1).
	maxFacetValues = 50
)

// counts are the views whose sizes a panel shows, for all of its evaluations: those its expressions read
// (views.<name>) and those of tables whose title says how many rows there are.
type counts struct {
	views map[string]*counted // by query
}

type counted struct {
	view  realtime.View
	stop  func()
	total int
	state realtime.SourceState
	// The cells whose values are counted, and those that are added up, with
	// what came of it.
	facetIDs []string
	sumCells []ui.SumCells
	facets   []realtime.FacetResult
	sums     []realtime.SumResult
}

func (c *counted) look() bool {
	was := *c
	c.total, c.state = c.view.Window(realtime.WindowRequest{}).Total, c.view.Status().State
	if len(c.facetIDs) > 0 {
		reqs := make([]realtime.FacetRequest, len(c.facetIDs))
		for i, id := range c.facetIDs {
			reqs[i] = realtime.FacetRequest{Kind: realtime.FacetItems, Key: id, Limit: maxFacetValues}
		}
		c.facets = c.view.Facets(reqs)
	}
	if len(c.sumCells) > 0 {
		reqs := make([]realtime.SumRequest, len(c.sumCells))
		for i, s := range c.sumCells {
			reqs[i] = realtime.SumRequest{Key: s.Of, By: s.By, Limit: maxFacetValues}
		}
		c.sums = c.view.Sums(reqs)
	}
	return c.total != was.total || c.state != was.state || !reflect.DeepEqual(c.facets, was.facets) || !reflect.DeepEqual(c.sums, was.sums)
}

// tally also counts and adds up the cells of t.
func (c *counted) tally(t ui.Tallies) {
	n := len(c.facetIDs) + len(c.sumCells)
	c.facetIDs, c.sumCells = withMore(c.facetIDs, t.Facets), withMore(c.sumCells, t.Sums)
	if len(c.facetIDs)+len(c.sumCells) > n {
		c.look()
	}
}

func withMore[T comparable](have []T, more map[string]T) []T {
	for _, name := range slices.Sorted(maps.Keys(more)) {
		if !slices.Contains(have, more[name]) {
			have = append(have, more[name])
		}
	}
	return have
}

// summary is c as a template sees it that calls its cells by t's names. Those of
// klados' own templates are computed since they were asked for (ownCells): what
// has them not yet will.
func (c *counted) summary(t ui.Tallies, own bool) ui.ViewSummary {
	out := ui.ViewSummary{Count: c.total, State: strings.ToLower(realtime.StateName(c.state)),
		Facets: map[string]map[string]int{}, Sums: map[string]any{}, Missing: map[string]int{}}
	left := func(kind, name string, rows, missing int, rest realtime.FacetRest) {
		pending := rest.Pending
		if own {
			pending += rest.Unavailable
		}
		out.Missing[name] = max(out.Missing[name], missing)
		if pending > 0 && pending == rows {
			out.Pending = append(out.Pending, kind+"."+name)
		}
	}
	for name, id := range t.Facets {
		f := c.facets[slices.Index(c.facetIDs, id)]
		values, missing := map[string]int{}, f.Rest.Pending+f.Rest.Unavailable+f.Rest.Error+f.Rest.Other+f.Counted
		for _, v := range f.Values {
			values[v.Value] = v.Count
			missing -= v.Count
		}
		out.Facets[name] = values
		left("facets", name, f.Rows, missing, f.Rest)
	}
	for name, cells := range t.Sums {
		s := c.sums[slices.Index(c.sumCells, cells)]
		if cells.By == "" {
			out.Sums[name] = number(s.Value)
		} else {
			groups := map[string]any{}
			for _, g := range s.Groups {
				groups[g.Value] = number(g.Sum)
			}
			out.Sums[name] = groups
		}
		left("sums", name, s.Rows, s.Rest.Pending+s.Rest.Unavailable+s.Rest.Error+s.Rest.Other, s.Rest)
	}
	return out
}

func number(c realtime.Cell) any {
	switch c.Kind() {
	case realtime.CellInt:
		return c.Int()
	case realtime.CellDouble:
		return c.Double()
	}
	return c.Str()
}

func (c *counts) look() (differs bool) {
	for _, v := range c.views {
		differs = v.look() || differs
	}
	return differs
}

// open counts what query selects, and returns its key; "" when it cannot. now
// are the views this evaluation shows: only they count against maxViews, not
// those of the last one, which keep then lets go.
func (c *counts) open(ctx context.Context, views realtime.Views, query map[string]any, now map[string]bool, changed func()) (key string) {
	if query == nil {
		return ""
	}
	q := viewQuery(query)
	id, _ := json.Marshal(q)
	key = string(id)
	if !now[key] && len(now) >= maxViews {
		return ""
	}
	if c.views[key] != nil {
		now[key] = true
		return key
	}
	v, release, err := views.Acquire(ctx, q)
	if err != nil {
		return ""
	}
	cancel := v.Subscribe(changed)
	n := &counted{view: v, stop: func() { cancel(); release() }}
	n.look()
	if c.views == nil {
		c.views = map[string]*counted{}
	}
	c.views[key], now[key] = n, true
	return key
}

// keep lets go of the views but those with these keys.
func (c *counts) keep(now map[string]bool) {
	for key, v := range c.views {
		if !now[key] {
			v.stop()
			delete(c.views, key)
		}
	}
}

// summaries are the declared views' as far as they are known; keys says which
// view each name is, and lacks those that cannot be opened.
func (c *counts) summaries(names []string, keys map[string]string, tallies map[string]ui.Tallies, own bool) map[string]ui.ViewSummary {
	out := make(map[string]ui.ViewSummary, len(names))
	for _, name := range names {
		v := c.views[keys[name]]
		switch {
		case v == nil:
			out[name] = ui.ViewSummary{State: "error"}
		case v.total > 0 || !loadingFirst(v.state):
			out[name] = v.summary(tallies[name], own)
		}
	}
	return out
}

// totals are the sizes of tables that are known.
func (c *counts) totals(tables map[string]string) map[string]ui.TableState {
	var out map[string]ui.TableState
	for table, key := range tables {
		if v := c.views[key]; v != nil && !loadingFirst(v.state) {
			if out == nil {
				out = map[string]ui.TableState{}
			}
			total := v.total
			out[table] = ui.TableState{Total: &total}
		}
	}
	return out
}

func loadingFirst(s realtime.SourceState) bool {
	return s == realtime.StateUnspecified || s == realtime.StateSyncing
}

// viewQuery reads a query as the evaluator writes it (ui.ViewRequest.Query).
func viewQuery(m map[string]any) realtime.Query {
	str := func(m map[string]any, key string) string { s, _ := m[key].(string); return s }
	var q realtime.Query
	q.Context, q.GVR, q.FieldSelector = str(m, "context"), str(m, "gvr"), str(m, "fieldSelector")
	q.Namespaces, _ = m["namespaces"].([]string)
	filter, _ := m["filter"].(map[string]any)
	q.Filter.CEL = str(filter, "cel")
	terms, _ := filter["terms"].([]any)
	for _, t := range terms {
		term, _ := t.(map[string]any)
		field := map[string]realtime.FilterField{"FIELD_LABEL": realtime.FilterLabel, "FIELD_OWNER_UID": realtime.FilterOwnerUID, "FIELD_CELL": realtime.FilterCell}[str(term, "field")]
		values, _ := term["values"].([]string)
		q.Filter.Terms = append(q.Filter.Terms, realtime.FilterTerm{Field: field, Value: str(term, "value"), Key: str(term, "key"), Values: values, Negated: term["negated"] == true})
	}
	return q
}

// askedKinds is the cluster's discovery, noting what the template asked of it:
// a new discovery matters only if one of the answers is another.
type askedKinds struct {
	ui.Kinds
	resolved map[[2]string]string
	served   map[string]bool
	kinds    map[string]string
}

func askKinds(k ui.Kinds) *askedKinds {
	if k == nil {
		return nil
	}
	return &askedKinds{Kinds: k, resolved: map[[2]string]string{}, served: map[string]bool{}, kinds: map[string]string{}}
}

func (k *askedKinds) Resolve(group, kind string) (string, bool) {
	gvr, ok := k.Kinds.Resolve(group, kind)
	k.resolved[[2]string{group, kind}] = gvr
	return gvr, ok
}

func (k *askedKinds) Served(gvr string) bool {
	ok := k.Kinds.Served(gvr)
	k.served[gvr] = ok
	return ok
}

func (k *askedKinds) Kind(gvr string) string {
	k.kinds[gvr] = k.Kinds.Kind(gvr)
	return k.kinds[gvr]
}

// maxRights is of how many things a template is told whether the user may do
// them. A table with an action in each row could ask the cluster about each.
const maxRights = 32

// askedRights is what the user may do, noting what the template asked.
type askedRights struct {
	ui.Rights
	said map[[4]string]string
}

func (r *askedRights) Refused(action, gvr, namespace, name string) string {
	q := [4]string{action, gvr, namespace, name}
	if _, ok := r.said[q]; !ok {
		if len(r.said) == maxRights {
			return ""
		}
		r.said[q] = r.Rights.Refused(action, gvr, namespace, name)
	}
	return r.said[q]
}

func (r *askedRights) changed() bool {
	if r == nil {
		return false
	}
	for q, was := range r.said {
		if r.Rights.Refused(q[0], q[1], q[2], q[3]) != was {
			return true
		}
	}
	return false
}

// changed tells whether now answers what was asked differently.
func (k *askedKinds) changed(now ui.Kinds) bool {
	if k == nil || now == nil {
		return (k == nil) != (now == nil)
	}
	for q, was := range k.resolved {
		if gvr, _ := now.Resolve(q[0], q[1]); gvr != was {
			return true
		}
	}
	for gvr, was := range k.kinds {
		if now.Kind(gvr) != was {
			return true
		}
	}
	for gvr, was := range k.served {
		if now.Served(gvr) != was {
			return true
		}
	}
	return false
}
