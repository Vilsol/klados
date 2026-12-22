package panel

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
)

// maxViews bounds the views one panel counts (docs/PLUGIN_UI.md 7.5).
const maxViews = 16

// counts are the views whose size a panel shows: those its expressions read
// (views.<name>) and those of tables whose title says how many rows there are.
type counts struct {
	views map[string]*counted // by query
	// The query of each such table, by its model key, as last evaluated.
	tables map[string]string
}

type counted struct {
	view  realtime.View
	stop  func()
	total int
	state realtime.SourceState
}

func (c *counted) look() bool {
	total, state := c.view.Window(realtime.WindowRequest{}).Total, c.view.Status().State
	same := total == c.total && state == c.state
	c.total, c.state = total, state
	return !same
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
func (c *counts) summaries(names []string, keys map[string]string) map[string]ui.ViewSummary {
	out := make(map[string]ui.ViewSummary, len(names))
	for _, name := range names {
		v := c.views[keys[name]]
		switch {
		case v == nil:
			out[name] = ui.ViewSummary{State: "error"}
		case v.total > 0 || !loadingFirst(v.state):
			out[name] = ui.ViewSummary{Count: v.total, State: strings.ToLower(realtime.StateName(v.state))}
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
		field := realtime.FilterLabel
		if str(term, "field") == "FIELD_OWNER_UID" {
			field = realtime.FilterOwnerUID
		}
		q.Filter.Terms = append(q.Filter.Terms, realtime.FilterTerm{Field: field, Value: str(term, "value")})
	}
	return q
}

// askedKinds is the cluster's discovery, noting what the template asked of it:
// a new discovery matters only if one of the answers is another.
type askedKinds struct {
	ui.Kinds
	resolved map[[2]string]string
	served   map[string]bool
}

func askKinds(k ui.Kinds) *askedKinds {
	if k == nil {
		return nil
	}
	return &askedKinds{Kinds: k, resolved: map[[2]string]string{}, served: map[string]bool{}}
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
	for gvr, was := range k.served {
		if now.Served(gvr) != was {
			return true
		}
	}
	return false
}
