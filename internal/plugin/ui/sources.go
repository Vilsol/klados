package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/resource"
)

// Data sources (sections 3.4 and 6.1). The evaluator reads their results;
// it never fetches them.

// DataState is what is known of a data source's result.
type DataState uint8

const (
	// DataPending: no result yet.
	DataPending DataState = iota
	// DataReady: Value is the result. A result kept while it is computed
	// again carries Since.
	DataReady
	// DataError: the source failed; Error says why.
	DataError
	// DataUnavailable: the source cannot run here (plugin degraded, kind not
	// served); Error says why.
	DataUnavailable
)

// DataResult is one data source's result, as data.<name> reads it.
type DataResult struct {
	State DataState
	Value any
	Error string
	// Since, for a ready result that is being computed again, is when it
	// became outdated; values that read it are stale once that is StaleAfter
	// old.
	Since time.Time
	// Incomplete, for a ready list, is why it may lack some of what it was
	// asked for; "" when all of it was read.
	Incomplete string
	// Fault, for an error of a metric source: its query is wrong.
	Fault bool
}

// sourceFields are what sources.<name> tells of a data source, whatever became
// of it: its state (pending, ready, error, unavailable, or off when its when is
// false), whether nothing is missing in what data.<name> gives, and why it is
// not so. failed is whether it is error or unavailable, which is not known before
// there is an answer: what reads it waits as long.
var sourceFields = []string{"state", "complete", "problem", "failed"}

// bindData binds data.<name>: each declared source's result, null for a
// source whose when is false; a source without a result is pending.
func (ev *ev) bindData(root *pnode, s *bind) {
	ev.data, ev.sources = map[string]any{}, map[string]any{}
	decl := root.child("data")
	if decl == nil {
		return
	}
	// Those that others read come first: a when may read data.<name>, too.
	ev.dataOrder = ev.t.sources
	for _, name := range ev.dataOrder {
		src := decl.child(name)
		if w := src.get("when"); w != nil && w.expr != nil {
			r := ev.eval(w.expr, s)
			if !r.ok() {
				ev.blockSource(name, r)
				continue
			}
			if r.v != true {
				ev.data[name] = nil
				ev.about(name, "off", "")
				continue
			}
		}
		ev.bindSource(name, src, s)
	}
}

func (ev *ev) about(name, state, problem string) {
	ev.sources[name] = map[string]any{"state": state, "complete": state == "ready" && problem == "", "problem": problem, "failed": state == "error" || state == "unavailable"}
}

func (ev *ev) bindSource(name string, src *pnode, s *bind) {
	if c := src.get("const"); c != nil {
		ev.data[name] = normalise(c.raw)
		ev.about(name, "ready", "")
		return
	}
	r, ok := ev.given(name, src)
	if !ok {
		ev.blockSource(name, res{st: stPending})
		return
	}
	switch r.State {
	case DataReady:
		ev.data[name] = normalise(r.Value)
		ev.about(name, "ready", r.Incomplete)
		if r.Incomplete != "" {
			ev.notice(r.Incomplete)
		}
		if !r.Since.IsZero() && ev.in.Host.Now.Sub(r.Since) >= StaleAfter {
			if ev.dataStale == nil {
				ev.dataStale = map[string]bool{}
			}
			ev.dataStale[name] = true
		}
	case DataError:
		if q := src.child("metric").get("query"); r.Fault && q != nil {
			ev.blockSource(name, ev.wrongQuery(q.query, r.Error))
			return
		}
		ev.blockSource(name, r.res(name))
	default:
		ev.blockSource(name, r.res(name))
	}
}

// blockSource records a source that did not resolve: expressions that read it
// take its state.
func (ev *ev) blockSource(name string, r res) {
	if ev.dataSt == nil {
		ev.dataSt = map[string]res{}
	}
	ev.dataSt[name] = r
	state := map[status]string{stPending: "pending", stUnavailable: "unavailable"}[r.st]
	ev.about(name, orText(state, "error"), r.msg)
}

// normalise turns JSON numbers (and Go ints) into int64 or float64, as
// Kubernetes objects decode, all the way down. A value that has none is
// returned as it is, not copied.
func normalise(v any) any {
	if !needsNormalise(v, 0) {
		return v
	}
	return normalised(v, 0)
}

func needsNormalise(v any, depth int) bool {
	if depth > 64 {
		return false
	}
	switch t := v.(type) {
	case json.Number, int, int32, float32:
		return true
	case map[string]any:
		for _, x := range t {
			if needsNormalise(x, depth+1) {
				return true
			}
		}
	case []any:
		for _, x := range t {
			if needsNormalise(x, depth+1) {
				return true
			}
		}
	}
	return false
}

func normalised(v any, depth int) any {
	if depth > 64 {
		return nil
	}
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		f, _ := t.Float64()
		return f
	case int:
		return int64(t)
	case int32:
		return int64(t)
	case float32:
		return float64(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = normalised(x, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = normalised(x, depth+1)
		}
		return out
	}
	return v
}

func sortStrings(s []string) { sort.Strings(s) }

// Lookups (sections 3.4 and 7.5). The panel manager asks Sources what a
// template's lookup and lookupAll sources need for the panel's object,
// fetches them through a Resolver (ResolveSources) and passes the results
// to Evaluate as Bindings.Data. Each request has a Key: equal keys are one
// fetch, and one watch, however many panels and windows ask, and a change
// to the object a lookup names, or to the objects a lookupAll lists,
// reaches the evaluator as a new result for that key. A request whose
// arguments read the panel's object (ReadsObject) may get another key when
// the object changes; the panel manager then asks Sources again.

// Limits of data sources (sections 3.4 and 7.5).
const (
	// MaxLookups bounds the lookups of one panel.
	MaxLookups = 32
	// MaxLookupAll bounds the objects of one lookupAll (its max).
	MaxLookupAll = 500
	// MaxFnArgs bounds the arguments of a data function, as JSON.
	MaxFnArgs = 64 << 10
)

// ObjectRef names one object of one context (an id, never a name).
type ObjectRef struct {
	Context, GVR, Namespace, Name string
}

// ListQuery names objects of a kind in one context: the scope of a View,
// with no column ids, so no column is required of the kind.
type ListQuery struct {
	Context, GVR  string
	Namespace     string
	OwnerUID      string
	LabelSelector string
	// Filter wants only some of them; Max is of those.
	Filter *Filter
	Max    int
}

// SourceRequest is what one data source needs now.
type SourceRequest struct {
	Name string
	// Kind is const, fn, metric, lookup or lookupAll.
	Kind string
	// Skip: the source's when is false; data.<name> is null, nothing is
	// fetched.
	Skip bool
	// Key identifies what is fetched: equal keys share one result.
	Key string
	// Lookup and List are what a lookup and a lookupAll read. A lookup with
	// an empty name reads nothing; data.<name> is null.
	Lookup ObjectRef
	List   ListQuery
	// Beside is, with a Lookup whose health is asked for, how many of its kind and
	// namespace are.
	Beside int
	// Fn is the data function, Args its arguments: a JSON object with sorted
	// keys.
	Fn   string
	Args json.RawMessage
	// Metric is what a metric source asks.
	Metric MetricQuery
	// ReadsObject: the arguments read the panel's object, so a change of the
	// object may change Key.
	ReadsObject bool
	// Failed: the arguments did not resolve; this is the source's result.
	Failed *DataResult
}

// Identity is Key for what the request reads now: the object of a lookup, the
// query of a lookupAll, the function and its arguments.
func (r SourceRequest) Identity() string {
	switch r.Kind {
	case "lookup", "health":
		return r.Kind + "|" + strings.Join([]string{r.Lookup.Context, r.Lookup.GVR, r.Lookup.Namespace, r.Lookup.Name}, "|")
	case "lookupAll":
		q := r.List
		return fmt.Sprintf("lookupAll|%s|%s|%s|%s|%s|%d|%s", q.Context, q.GVR, q.Namespace, q.OwnerUID, q.LabelSelector, q.Max, q.Filter.identity())
	case "fn":
		return "fn|" + r.Fn + "|" + string(r.Args)
	case "metric":
		return r.Metric.Identity()
	}
	return ""
}

// Sources evaluates the arguments of t's data sources for b: their when,
// a lookup's namespace and name, a lookupAll's scope, a function's args. It reads b's
// object, host and params, and adds what it costs to b.Spent. What a source reads
// of others is in b.Data; while it is not there, or not all of it, the source has
// no request, and waits (SourceLevels).
func Sources(ctx context.Context, t *Template, b *Bindings) []SourceRequest {
	if b == nil {
		b = &Bindings{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ev := newEv(ctx, t, b)
	decl := ev.p.root.child("data")
	if decl == nil {
		return nil
	}
	s := ev.sourceScope()
	ev.data, ev.sources = map[string]any{}, map[string]any{}
	out := make([]SourceRequest, 0, len(decl.f))
	var parts []SourceRequest
	for i, name := range t.sources {
		if i > 0 {
			ev.offer(out[i-1], decl, s)
		}
		src := decl.child(name)
		req := SourceRequest{Name: name, Kind: sourceKind(src)}
		if w := src.get("when"); w != nil && w.expr != nil {
			req.ReadsObject = readsObject(w.expr)
			r := ev.eval(w.expr, s)
			if !r.ok() {
				req.Failed = failedResult(r)
				out = append(out, req)
				continue
			}
			if r.v != true {
				req.Skip = true
				out = append(out, req)
				continue
			}
		}
		str := func(n *pnode, key string) string {
			f := n.get(key)
			if f == nil || f.expr == nil || req.Failed != nil {
				return ""
			}
			req.ReadsObject = req.ReadsObject || readsObject(f.expr)
			r := ev.eval(f.expr, s)
			if !r.ok() {
				req.Failed = failedResult(r)
				return ""
			}
			if r.v == nil {
				return ""
			}
			return ev.textOf(r.v)
		}
		switch req.Kind {
		case "lookup":
			l := src.child("lookup")
			req.Lookup = ObjectRef{Context: b.Host.ClusterID, GVR: l.litString("gvr"), Namespace: str(l, "namespace"), Name: str(l, "name")}
			if f := l.get("ref"); f != nil && f.expr != nil {
				req.ReadsObject = readsObject(f.expr)
				ref, r := ev.referred(f.expr, s)
				switch {
				case !r.ok():
					req.Failed = failedResult(r)
				case ref == nil:
					req.Skip = true
				default:
					req.Lookup.GVR, req.Lookup.Namespace, req.Lookup.Name = ref.GVR, ref.Namespace, ref.Name
				}
			}
			req.Key = req.Identity()
		case "lookupAll":
			l := src.child("lookupAll")
			q := ListQuery{Context: b.Host.ClusterID, GVR: l.litString("gvr"), Namespace: str(l, "namespace"), OwnerUID: str(l, "ownerUid"),
				Max: min(max(src.litInt("max", MaxLookupAll), 1), MaxLookupAll)}
			if f := l.get("labelSelector"); f != nil && f.expr != nil && req.Failed == nil {
				req.ReadsObject = req.ReadsObject || readsObject(f.expr)
				r := ev.eval(f.expr, s)
				if !r.ok() {
					req.Failed = failedResult(r)
				} else if sel, err := selectorText(r.v); err != nil {
					req.Failed = &DataResult{State: DataError, Error: fmt.Sprintf("%s:%d:%d: %v", f.expr.File, f.expr.Line, f.expr.Col, err)}
				} else {
					q.LabelSelector = sel
				}
			}
			if f := l.get("filter"); f != nil && f.expr != nil && req.Failed == nil {
				if args := ev.fnArgs(&req, src.child("args"), s); req.Failed == nil {
					q.Filter = &Filter{t: t, expr: f.expr, gvr: q.GVR, args: args, key: string(req.Args)}
				}
			}
			if kinds := l.get("kinds").strsOrNil(); kinds != nil && req.Failed == nil {
				for i, gvr := range kinds {
					part, q := req, q
					q.GVR = gvr
					if q.Filter != nil {
						q.Filter = new(*q.Filter)
						q.Filter.gvr = gvr
					}
					part.Name, part.List = partName(name, i), q
					part.Key = part.Identity()
					parts = append(parts, part)
				}
				out = append(out, req)
				continue
			}
			req.List = q
			req.Key = req.Identity()
		case "fn":
			req.Fn = src.litString("fn")
			ev.fnArgs(&req, src.child("args"), s)
			req.Key = req.Identity()
		case "metric":
			var r res
			if req.Metric, r = ev.metricSource(src, s); !r.ok() {
				req.Failed = failedResult(r)
			}
			req.Key, req.ReadsObject = req.Identity(), true
		}
		out = append(out, req)
	}
	b.Spent = ev.cost
	// A list of several kinds is read as one of each.
	out = slices.DeleteFunc(out, func(r SourceRequest) bool {
		return slices.ContainsFunc(parts, func(p SourceRequest) bool { return SourceOf(p.Name) == r.Name })
	})
	out = append(out, parts...)
	slices.SortFunc(out, func(a, b SourceRequest) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// referred is the object that a lookup's ref names, nil for none.
func (ev *ev) referred(e *Expr, s *bind) (*Ref, res) {
	r := ev.eval(e, s)
	if !r.ok() || isEmpty(r.v) {
		return nil, r
	}
	ref, err := ev.ref(e, r.v)
	switch {
	case errors.As(err, new(otherKind)):
		return nil, res{st: stUnavailable, msg: err.Error()}
	case err != nil:
		return nil, ev.fail(e, stError, err.Error(), "type")
	}
	return ref, r
}

// partName is what a source of several kinds is called for one of them; no
// source of a template has such a name.
func partName(name string, i int) string { return name + "#" + strconv.Itoa(i) }

// SourceOf is the source of a template that a request is for.
func SourceOf(name string) string { name, _, _ = strings.Cut(name, "#"); return name }

// given is what is known of a source: of one of several kinds, of all of them
// together.
func (ev *ev) given(name string, src *pnode) (all DataResult, ok bool) {
	kinds := src.child("lookupAll").get("kinds").strsOrNil()
	if all, ok = ev.in.Data[name]; ok || kinds == nil {
		return all, ok
	}
	list, most := []any{}, max(src.litInt("max", MaxLookupAll), 1)
	var lacks []string
	all = DataResult{State: DataUnavailable}
	for i, gvr := range kinds {
		part, ok := ev.in.Data[partName(name, i)]
		switch {
		case !ok || part.State == DataPending:
			return DataResult{}, false
		case part.State == DataUnavailable:
			// Of a kind that the cluster does not serve there is nothing.
			all.Error = orText(all.Error, part.Error)
			continue
		case part.State == DataError:
			part.Incomplete = resourceOf(gvr) + " are missing: " + part.Error
		}
		if part.Incomplete != "" && !slices.Contains(lacks, part.Incomplete) {
			lacks = append(lacks, part.Incomplete)
		}
		if !part.Since.IsZero() && (all.Since.IsZero() || part.Since.Before(all.Since)) {
			all.Since = part.Since
		}
		all.State = DataReady
		some, _ := part.Value.([]any)
		list = append(list, some...)
	}
	if all.State != DataReady {
		return all, true
	}
	if len(list) > most {
		only := "Only"
		if len(lacks) > 0 {
			only = "only"
		}
		list, lacks = list[:most], append(lacks, fmt.Sprintf("%s the first %d are shown", only, most))
	}
	if all.Incomplete = strings.Join(lacks, "; "); slices.Contains(lacks, NotReadYet) {
		all.Incomplete = NotReadYet
	}
	all.Value, all.Error = list, ""
	return all, true
}

// offer binds what is known of the source of req for those that read it.
func (ev *ev) offer(req SourceRequest, decl *pnode, s *bind) {
	r, ok := ev.given(req.Name, decl.child(req.Name))
	switch {
	case ev.t.levels < 2:
	case req.Skip:
		ev.data[req.Name] = nil
		ev.about(req.Name, "off", "")
	case req.Failed != nil && !ok:
		ev.blockSource(req.Name, req.Failed.res(req.Name))
	case r.State == DataReady && r.Incomplete == NotReadYet:
		ev.blockSource(req.Name, res{st: stPending})
	default:
		ev.bindSource(req.Name, decl.child(req.Name), s)
	}
}

// res is a result without a value as the expressions that read it take it.
func (r DataResult) res(name string) res {
	switch r.State {
	case DataError:
		return res{st: stError, msg: "data source " + name + " failed: " + orText(r.Error, "unknown error"), source: true}
	case DataUnavailable:
		return res{st: stUnavailable, msg: "data source " + name + " is unavailable: " + orText(r.Error, "unknown reason"), source: true}
	}
	return res{st: stPending}
}

// fnArgs evaluates the arguments of a data function or a filter, and gives them
// as they are, too.
func (ev *ev) fnArgs(req *SourceRequest, args *pnode, s *bind) map[string]any {
	vals := map[string]any{}
	for _, k := range args.keys() {
		f := args.f[k]
		if f.expr == nil {
			vals[k] = normalise(f.raw)
			continue
		}
		req.ReadsObject = req.ReadsObject || readsObject(f.expr)
		r := ev.eval(f.expr, s)
		if !r.ok() {
			req.Failed = failedResult(r)
			return nil
		}
		v, err := exactJSON(r.v)
		if err != nil {
			req.Failed = &DataResult{State: DataError, Error: fmt.Sprintf("%s:%d:%d: args.%s: %v", f.expr.File, f.expr.Line, f.expr.Col, k, err)}
			return nil
		}
		vals[k] = v
	}
	b, err := json.Marshal(vals)
	if err == nil && len(b) > MaxFnArgs {
		err = fmt.Errorf("the arguments are larger than %d KiB", MaxFnArgs>>10)
	}
	if err != nil {
		req.Failed = &DataResult{State: DataError, Error: err.Error()}
		return nil
	}
	req.Args = b
	return vals
}

// sourceScope is what the arguments of data sources and views read: the
// object, host and params.
func (ev *ev) sourceScope() *bind {
	s := &bind{ev: ev, self: ev.self}
	if ev.in.Params != nil || ev.t.Slot == "page" || ev.p.root.child("dialogs") != nil {
		s.params, s.has = ev.in.Params, s.has|hasParams
		if s.params == nil {
			s.params = map[string]any{}
		}
	}
	return s
}

// ViewRequest is a declared view that expressions read (views.<name>): the
// panel manager opens it and gives its summary back as Bindings.Views.
type ViewRequest struct {
	Name string
	// Query is a realtime ViewQuery in protobuf JSON, as a view table's; nil
	// when its arguments did not resolve.
	Query map[string]any
}

// Views evaluates the scope of the declared views that t's expressions read,
// for b's object, host and params. It adds what that costs to b.Spent.
func Views(ctx context.Context, t *Template, b *Bindings, names []string) []ViewRequest {
	if len(names) == 0 {
		return nil
	}
	ev := newEv(ctx, t, b)
	s := ev.sourceScope()
	out := make([]ViewRequest, 0, len(names))
	for _, name := range names {
		req := ViewRequest{Name: name}
		if vn := ev.p.root.child("views").child(name); vn != nil {
			req.Query, _ = ev.viewQuery(vn, s, &el{})
		}
		out = append(out, req)
	}
	b.Spent = ev.cost
	return out
}

func sourceKind(n *pnode) string {
	for _, k := range []string{"const", "fn", "metric", "lookupAll", "lookup"} {
		if n.has(k) {
			return k
		}
	}
	return ""
}

// readsObject reports whether an expression reads the panel's object.
func readsObject(e *Expr) bool {
	for _, r := range e.Reads {
		if r != nHost && r != nParams {
			return true
		}
	}
	return false
}

func failedResult(r res) *DataResult {
	switch r.st {
	case stPending:
		return &DataResult{State: DataPending}
	case stUnavailable:
		return &DataResult{State: DataUnavailable, Error: r.msg}
	}
	return &DataResult{State: DataError, Error: r.msg}
}

// selectorText turns a label selector (a string or a map) into its text.
func selectorText(v any) (string, error) {
	switch t := v.(type) {
	case nil:
		return "", nil
	case string:
		return t, nil
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			v, err := labelValue(k, t[k])
			if err != nil {
				return "", err
			}
			parts = append(parts, k+"="+v)
		}
		return strings.Join(parts, ","), nil
	}
	return "", fmt.Errorf("a label selector is a string or a map, not %s", describeValue(v))
}

// Resolver reads objects for lookups, with the user's credentials through
// the host's cache: Get through an object watch, List through a View whose
// scope is the query and which requires no column (section 14.2.1: a
// column requirement costs a pass over the kind).
type Resolver interface {
	// Get reads one object; nil and no error when it does not exist.
	Get(ctx context.Context, ref ObjectRef) (map[string]any, error)
	// List reads at most q.Max objects, in the engine's order. incomplete says
	// for the user why there may be others; "" when there are none.
	List(ctx context.Context, q ListQuery) (objs []map[string]any, incomplete string, err error)
}

var (
	// ErrForbidden is what a Resolver returns when the user may not read a
	// kind (a Kubernetes Forbidden status works too).
	ErrForbidden = errors.New("forbidden")
	// ErrPending is its answer while it has not read what was asked, and
	// ErrUnserved for a kind the cluster does not serve.
	ErrPending  = errors.New("not read yet")
	ErrUnserved = errors.New("the cluster does not serve this kind")
)

// Permissions reports whether the plugin declared verb on gvr (decision 5).
type Permissions func(gvr, verb string) bool

// ManifestPermissions reads a plugin's declared verbs from its manifest.
func ManifestPermissions(m *types.ManifestV1Json) Permissions {
	return func(gvr, verb string) bool {
		g, err := resource.ParseGVR(gvr)
		if err != nil {
			return false
		}
		for _, v := range manifestVerbs(m, g) {
			if v == verb {
				return true
			}
		}
		return false
	}
}

// ResolveSources fetches the lookups and lookupAlls of reqs through r, at
// most MaxLookups lookups, each key once. Kinds the plugin did not declare
// are refused here as at load, whatever the resolver could read. Results
// are stripped as the cache strips objects: no managedFields, no
// last-applied annotation, no Secret values. Other kinds of source are
// left out: the evaluator binds const sources itself, and fn and metric
// results come from their own caches (plugin.DataFunctions, T25).
func ResolveSources(ctx context.Context, reqs []SourceRequest, r Resolver, perms Permissions) map[string]DataResult {
	out := map[string]DataResult{}
	byKey := map[string]DataResult{}
	lookups := 0
	for _, req := range reqs {
		if req.Kind != "lookup" && req.Kind != "lookupAll" {
			continue
		}
		switch {
		case req.Failed != nil:
			if req.Failed.State != DataPending {
				out[req.Name] = *req.Failed
			}
			continue
		case req.Skip:
			out[req.Name] = DataResult{State: DataReady}
			continue
		}
		if res, ok := byKey[req.Key]; ok {
			out[req.Name] = res
			continue
		}
		if req.Kind == "lookup" {
			lookups++
		}
		var res DataResult
		if req.Kind == "lookup" && lookups > MaxLookups {
			res = DataResult{State: DataError, Error: fmt.Sprintf("a panel reads at most %d objects by lookup", MaxLookups)}
		} else {
			res = Resolve(ctx, req, r, perms)
		}
		byKey[req.Key] = res
		out[req.Name] = res
	}
	return out
}

// Resolve is ResolveSources for one request, a lookup or a lookupAll that has
// what it needs.
func Resolve(ctx context.Context, req SourceRequest, r Resolver, perms Permissions) DataResult {
	switch req.Kind {
	case "lookup":
		return resolveLookup(ctx, req.Lookup, r, perms)
	case "health":
		return resolveHealth(ctx, req, r)
	}
	return resolveList(ctx, req.List, r, perms)
}

func resolveLookup(ctx context.Context, ref ObjectRef, r Resolver, perms Permissions) DataResult {
	switch {
	case perms == nil || !perms(ref.GVR, "get"):
		return DataResult{State: DataError, Error: fmt.Sprintf("%s is not declared by the plugin (a lookup needs get)", ref.GVR)}
	case ref.Name == "":
		return DataResult{State: DataReady}
	case r == nil:
		return DataResult{State: DataUnavailable, Error: "lookups are not available here"}
	}
	obj, err := r.Get(ctx, ref)
	if err != nil {
		return failedRead(err, "get", ref.GVR)
	}
	if obj == nil {
		return DataResult{State: DataReady}
	}
	return DataResult{State: DataReady, Value: strip(ref.GVR, obj)}
}

func resolveList(ctx context.Context, q ListQuery, r Resolver, perms Permissions) DataResult {
	switch {
	case perms == nil || !perms(q.GVR, "list") || !perms(q.GVR, "watch"):
		return DataResult{State: DataError, Error: fmt.Sprintf("%s is not declared by the plugin (a lookupAll needs list and watch)", q.GVR)}
	case r == nil:
		return DataResult{State: DataUnavailable, Error: "lookups are not available here"}
	}
	objs, incomplete, err := r.List(ctx, q)
	if err != nil {
		return failedRead(err, "list", q.GVR)
	}
	if len(objs) > q.Max {
		objs = objs[:q.Max]
	}
	list := make([]any, len(objs))
	for i, o := range objs {
		list[i] = strip(q.GVR, o)
	}
	return DataResult{State: DataReady, Value: list, Incomplete: incomplete}
}

func failedRead(err error, verb, gvr string) DataResult {
	switch {
	case apierrors.IsNotFound(err):
		if verb == "get" {
			return DataResult{State: DataReady}
		}
	case errors.Is(err, ErrForbidden) || apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err):
		return DataResult{State: DataError, Error: fmt.Sprintf("Not permitted: %s on %s", verb, gvr)}
	case errors.Is(err, ErrPending) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		return DataResult{State: DataPending}
	case errors.Is(err, ErrUnserved):
		return DataResult{State: DataUnavailable, Error: err.Error()}
	}
	return DataResult{State: DataError, Error: err.Error()}
}

// StripObject is an object read from the API server as a template may see it.
func StripObject(gvr string, obj map[string]any) map[string]any { return strip(gvr, obj) }

// strip removes from an object read as gvr what the cache never keeps
// (REALTIME_REDESIGN.md 5.3): an object read another way must not show a
// template more. What is secret goes by the kind that was asked for: an item
// of a list, and what a Resolver made of it, may name no kind.
func strip(gvr string, obj map[string]any) map[string]any {
	out := make(map[string]any, len(obj))
	for k, v := range obj {
		// Another plugin's output is not in what a template may read.
		if k != nPlugins {
			out[k] = v
		}
	}
	if meta, ok := obj["metadata"].(map[string]any); ok {
		m := make(map[string]any, len(meta))
		for k, v := range meta {
			if k != "managedFields" {
				m[k] = v
			}
		}
		if ann, ok := meta["annotations"].(map[string]any); ok {
			if _, has := ann["kubectl.kubernetes.io/last-applied-configuration"]; has {
				a := make(map[string]any, len(ann))
				for k, v := range ann {
					if k != "kubectl.kubernetes.io/last-applied-configuration" {
						a[k] = v
					}
				}
				m["annotations"] = a
			}
		}
		out["metadata"] = m
	}
	fields := Blanked(gvr)
	if kind, _ := obj["kind"].(string); obj["apiVersion"] == "v1" {
		fields = append(fields, Blanked("core.v1."+strings.ToLower(kind)+"s")...)
	}
	for _, field := range fields {
		if vals, ok := obj[field].(map[string]any); ok {
			b := make(map[string]any, len(vals))
			for k := range vals {
				b[k] = ""
			}
			out[field] = b
		}
	}
	return out
}

// Blanked names the fields of a kind, in any version, whose values a template
// sees as "".
func Blanked(gvr string) []string {
	g, err := resource.ParseGVR(gvr)
	if err != nil {
		return nil
	}
	switch g.GroupResource() {
	case schema.GroupResource{Resource: "secrets"}:
		return []string{"data", "stringData"}
	case schema.GroupResource{Resource: "configmaps"}:
		return []string{"binaryData"}
	}
	return nil
}

// Deps is what a template reads besides its object, for the panel manager
// (T11): which changes must evaluate it again.
type Deps struct {
	// Output: an expression reads plugins.<own>; watch the plugin's output
	// for the object.
	Output bool
	// Tick: the template reads host.now or time(); evaluate it again this often while
	// it is visible (section 3.7). Zero for none.
	Tick time.Duration
	// Input: an expression reads input (a form's values).
	Input bool
	// Overview: it shows the overview fields of the object (Bindings.Overview).
	Overview bool
	// Data and Views name the sources and declared views it reads.
	Data, Views []string
	// Host names the fields of host it reads (Expr.Host). Whatever it reads,
	// an evaluation depends on ReadOnly too (Model.ReadOnly, its actions).
	Host []string
}

// ReadsHost tells whether the template reads field ("cluster.name",
// "settings") of host, or a part of it.
func (d Deps) ReadsHost(field string) bool {
	group, _, _ := strings.Cut(field, ".")
	for _, h := range d.Host {
		if h == "" || h == field || h == group || strings.HasPrefix(h, field+".") {
			return true
		}
	}
	return false
}

// Deps lists what t reads.
func (t *Template) Deps() Deps {
	d := Deps{Overview: t.overview}
	data, views, host, now := map[string]bool{}, map[string]bool{}, map[string]bool{}, false
	for _, e := range t.Exprs {
		for _, r := range e.Reads {
			switch r {
			case nPlugins:
				d.Output = true
			case nInput:
				d.Input = true
			case nTime:
				now = true
			}
		}
		for _, n := range slices.Concat(e.Data, e.Sources) {
			data[n] = true
		}
		for _, n := range e.Views {
			views[n] = true
		}
		for _, n := range e.Host {
			host[n] = true
		}
	}
	if tick, ok := t.Raw["tick"].(string); ok {
		d.Tick, _ = time.ParseDuration(tick)
	}
	if now && (d.Tick == 0 || d.Tick > time.Minute) {
		d.Tick = time.Minute
	}
	for kind, names := range map[string]map[string]bool{"data": data, "views": views} {
		if decl, ok := t.Raw[kind].(map[string]any); ok && names[""] {
			for n := range decl {
				names[n] = true
			}
		}
	}
	delete(data, "")
	delete(views, "")
	for n := range data {
		d.Data = append(d.Data, n)
	}
	for n := range views {
		d.Views = append(d.Views, n)
	}
	for n := range host {
		d.Host = append(d.Host, n)
	}
	sort.Strings(d.Data)
	sort.Strings(d.Views)
	sort.Strings(d.Host)
	return d
}
