package realtimetest

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/Vilsol/klados/internal/celenv"
	"github.com/Vilsol/klados/internal/realtime"
)

// ViewsDeps is what a Views implementation is built from in the conformance
// suite.
type ViewsDeps struct {
	Stores    realtime.Stores
	Projector realtime.Projector
}

// RefViews is the reference realtime.Views: it re-filters and re-sorts every
// matching Record on every batch. Correct by the contract, O(n log n) per
// change; the conformance suite compares real Views against the same rules.
type RefViews struct {
	deps  ViewsDeps
	mu    sync.Mutex
	views map[string]*refView
}

func NewRefViews(deps ViewsDeps) *RefViews {
	return &RefViews{deps: deps, views: map[string]*refView{}}
}

var _ realtime.Views = (*RefViews)(nil)

// QueryKey is the sharing key of a normalised query.
func QueryKey(scope realtime.Scope, q realtime.Query) string {
	return fmt.Sprintf("%#v|%#v|%#v", scope, q.Filter, q.Sort)
}

func (r *RefViews) Acquire(ctx context.Context, q realtime.Query) (realtime.View, func(), error) {
	cov, releaseCov, err := r.deps.Stores.AcquireScope(ctx, q.Scope)
	if err != nil {
		return nil, nil, err
	}
	scope := cov.Current().Scope
	key := QueryKey(scope, q)
	r.mu.Lock()
	v := r.views[key]
	if v != nil {
		v.refs++
		r.mu.Unlock()
		releaseCov()
	} else {
		q.Scope = scope
		v = newRefView(r.deps.Projector, q, cov, releaseCov)
		v.refs = 1
		r.views[key] = v
		r.mu.Unlock()
	}
	var once sync.Once
	return v, func() {
		once.Do(func() {
			r.mu.Lock()
			v.refs--
			last := v.refs == 0
			if last {
				delete(r.views, key)
			}
			r.mu.Unlock()
			if last {
				v.close()
			}
		})
	}, nil
}

type pendingChange struct {
	gen     int
	store   int
	changes []realtime.Change
	// A status the Store delivered after the changes before it.
	status *realtime.Status
}

type refView struct {
	q          realtime.Query
	cov        realtime.Coverage
	releaseCov func()
	releaseReq func()
	reqErr     error
	refs       int
	subs       fanout[struct{}]

	pendMu  sync.Mutex
	pending []pendingChange
	rebind  bool
	upgrade bool
	wake    chan struct{}
	done    chan struct{}

	// Owned by the view goroutine.
	gen      int
	stores   []realtime.Store
	cancels  []func()
	recs     []map[string]*realtime.Record
	covState realtime.CoverageState
	// The Stores' statuses as delivered with their batches.
	stStatus []realtime.Status
	stLast   []realtime.Status
	// Arrival numbers while the first load runs; nil once Sort applies.
	seq     map[string]uint64
	nextSeq uint64
	settled bool
	// Upgrade every bound Store (View.Upgrade, or demand from a cell pending
	// for details); upgraded marks the Stores of this binding already asked.
	demanded bool
	upgraded map[int]bool

	mu      sync.RWMutex
	version uint64
	order   []*realtime.Record
	index   map[string]int
	scoped  []*realtime.Record
	status  realtime.Status
	provis  bool
}

func newRefView(p realtime.Projector, q realtime.Query, cov realtime.Coverage, releaseCov func()) *refView {
	v := &refView{q: q, cov: cov, releaseCov: releaseCov, wake: make(chan struct{}, 1), done: make(chan struct{}), rebind: true, index: map[string]int{},
		seq: map[string]uint64{}}
	var ids []string
	if q.Sort.ColumnID != "" {
		ids = append(ids, realtime.SortCellID(q.Sort.ColumnID))
	}
	if q.Filter.CEL != "" {
		ids = append(ids, realtime.CELCellID(q.Filter.CEL))
	}
	if len(ids) > 0 {
		v.releaseReq, v.reqErr = p.Require(q.GVR, ids)
	}
	cancelCov := cov.Subscribe(func() {
		v.pendMu.Lock()
		v.rebind = true
		v.pendMu.Unlock()
		v.poke()
	})
	go func() {
		defer cancelCov()
		v.run()
	}()
	v.poke()
	return v
}

func (v *refView) poke() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

func (v *refView) close() {
	close(v.done)
	if v.releaseReq != nil {
		v.releaseReq()
	}
	v.releaseCov()
}

type viewListener struct {
	v     *refView
	gen   int
	store int
}

func (l viewListener) OnChanges(changes []realtime.Change) {
	l.v.pendMu.Lock()
	l.v.pending = append(l.v.pending, pendingChange{gen: l.gen, store: l.store, changes: slices.Clone(changes)})
	l.v.pendMu.Unlock()
	l.v.poke()
}

func (l viewListener) OnStatus(s realtime.Status) {
	l.v.pendMu.Lock()
	l.v.pending = append(l.v.pending, pendingChange{gen: l.gen, store: l.store, status: &s})
	l.v.pendMu.Unlock()
	l.v.poke()
}

func (v *refView) run() {
	for {
		select {
		case <-v.done:
			for _, c := range v.cancels {
				c()
			}
			return
		case <-v.wake:
		}
		v.step()
	}
}

// step applies what the listeners queued and recomputes. Only the View's
// goroutine runs it.
func (v *refView) step() {
	v.pendMu.Lock()
	pending, rebind, upgrade := v.pending, v.rebind, v.upgrade
	v.pending, v.rebind, v.upgrade = nil, false, false
	v.pendMu.Unlock()
	if rebind {
		v.bind()
	}
	if upgrade {
		v.demand()
	}
	for _, p := range pending {
		if p.gen != v.gen {
			continue
		}
		if p.status != nil {
			v.stStatus[p.store] = *p.status
			realtime.KeepProgress(&v.stLast[p.store], *p.status)
			continue
		}
		for _, ch := range p.changes {
			if ch.Old != nil {
				delete(v.recs[p.store], ch.Old.UID)
				if ch.New == nil && !v.held(ch.Old.UID) {
					delete(v.seq, ch.Old.UID)
				}
			}
			if ch.New != nil {
				v.recs[p.store][ch.New.UID] = ch.New
				v.arrived(ch.New.UID)
			}
		}
	}
	v.recompute()
}

// demand upgrades every bound Store, now and after every rebind. Only the
// View's goroutine runs it.
func (v *refView) demand() {
	v.demanded = true
	for i, st := range v.stores {
		if !v.upgraded[i] {
			v.upgraded[i] = true
			st.Upgrade()
		}
	}
}

func (v *refView) Upgrade() {
	v.pendMu.Lock()
	v.upgrade = true
	v.pendMu.Unlock()
	v.poke()
}

func (v *refView) held(uid string) bool {
	for _, m := range v.recs {
		if m[uid] != nil {
			return true
		}
	}
	return false
}

func (v *refView) arrived(uid string) {
	if _, ok := v.seq[uid]; !ok && v.seq != nil {
		v.nextSeq++
		v.seq[uid] = v.nextSeq
	}
}

func (v *refView) bind() {
	for _, c := range v.cancels {
		c()
	}
	v.gen++
	v.covState = v.cov.Current()
	v.stores = v.covState.Stores
	v.cancels = nil
	v.recs = nil
	v.stStatus = nil
	v.stLast = nil
	v.upgraded = map[int]bool{}
	var fresh []*realtime.Record
	for i, st := range v.stores {
		snap, cancel := st.Subscribe(viewListener{v: v, gen: v.gen, store: i})
		m := make(map[string]*realtime.Record, len(snap))
		for _, r := range snap {
			m[r.UID] = r
			if _, ok := v.seq[r.UID]; !ok {
				fresh = append(fresh, r)
			}
		}
		v.recs = append(v.recs, m)
		v.cancels = append(v.cancels, cancel)
		v.stStatus = append(v.stStatus, st.Status())
		v.stLast = append(v.stLast, realtime.Status{})
		realtime.KeepProgress(&v.stLast[i], v.stStatus[i])
	}
	// Records the View did not see arrive go after the ones it has, in the
	// order they were committed.
	slices.SortFunc(fresh, func(a, b *realtime.Record) int { return cmp.Compare(a.Version, b.Version) })
	for _, r := range fresh {
		v.arrived(r.UID)
	}
	if v.demanded {
		v.demand()
	}
}

// matches applies the filter; pending is set when the CEL cell is
// CellPending.
func (v *refView) matches(r *realtime.Record) (match, pending bool) {
	for _, t := range v.q.Filter.Terms {
		if !t.Matches(r) {
			return false, false
		}
	}
	if v.q.Filter.CEL != "" {
		c, _ := r.OwnCell(realtime.CELCellID(v.q.Filter.CEL))
		if c.Kind() == realtime.CellPending {
			return false, true
		}
		return c.Kind() == realtime.CellBool && c.Bool(), false
	}
	return true, false
}

// pendingCounts are the cells a recompute found CellPending: for a backfill,
// and for details (Record.MetadataOnly), by sort and CEL filter.
type pendingCounts struct {
	backfill, sortDetails, celDetails int
}

func (v *refView) recompute() {
	seen := map[string]struct{}{}
	var scoped, order []*realtime.Record
	var pending pendingCounts
	for _, m := range v.recs {
		for _, r := range m {
			if _, dup := seen[r.UID]; dup {
				continue
			}
			seen[r.UID] = struct{}{}
			if v.covState.Filter != nil && !slices.Contains(v.covState.Filter, r.Namespace) {
				continue
			}
			if len(v.q.Namespaces) > 0 && !slices.Contains(v.q.Namespaces, r.Namespace) {
				continue
			}
			scoped = append(scoped, r)
			if v.reqErr != nil {
				continue
			}
			ok, pend := v.matches(r)
			switch {
			case pend && r.MetadataOnly:
				pending.celDetails++
			case pend:
				pending.backfill++
			}
			if v.q.Sort.ColumnID != "" {
				if c, _ := r.OwnCell(realtime.SortCellID(v.q.Sort.ColumnID)); c.Kind() == realtime.CellPending {
					switch {
					case !r.MetadataOnly:
						pending.backfill++
					case ok:
						pending.sortDetails++
					}
				}
			}
			if ok {
				order = append(order, r)
			}
		}
	}
	if !v.settled && realtime.Settles(v.covState, v.stStatus, pending.sortDetails) {
		v.settled, v.seq = true, nil
	}
	if pending.sortDetails > 0 || pending.celDetails > 0 {
		for _, s := range v.stStatus {
			if s.Details.OnDemand {
				v.demand()
				break
			}
		}
	}
	sortBy := func(a, b *realtime.Record) int { return realtime.CompareRecords(a, b, v.q.Sort) }
	provis := false
	if !v.settled {
		slices.SortFunc(order, func(a, b *realtime.Record) int { return cmp.Compare(v.seq[a.UID], v.seq[b.UID]) })
		provis = pending.sortDetails > 0 || !slices.IsSortedFunc(order, sortBy)
	} else {
		slices.SortFunc(order, sortBy)
	}
	status := v.computeStatus(pending)

	v.mu.Lock()
	changed := !slices.Equal(order, v.order) || provis != v.provis
	v.provis = provis
	statusChanged := status.State != v.status.State || status.Message != v.status.Message || status.Synced != v.status.Synced ||
		status.Loaded != v.status.Loaded || status.Expected != v.status.Expected || status.Details != v.status.Details
	if statusChanged {
		if status.State != v.status.State || v.status.Since.IsZero() {
			status.Since = time.Now()
		} else {
			status.Since = v.status.Since
		}
		v.status = status
	}
	if changed {
		v.version++
		v.order = order
		v.index = make(map[string]int, len(order))
		for i, r := range order {
			v.index[r.UID] = i
		}
	}
	v.scoped = scoped
	v.mu.Unlock()
	if changed || statusChanged {
		v.subs.Publish(struct{}{})
	}
}

func (v *refView) computeStatus(pending pendingCounts) realtime.Status {
	if v.reqErr != nil {
		return realtime.Status{State: realtime.StateInvalidQuery, Message: v.reqErr.Error()}
	}
	if v.covState.Status.State != realtime.StateUnspecified {
		return v.covState.Status
	}
	st := realtime.Status{State: realtime.StateLive}
	for _, ss := range v.stStatus {
		if realtime.Worst(st.State, ss.State) != st.State {
			st = ss
		}
	}
	st.Loaded, st.Expected = realtime.LoadProgress(v.stStatus, v.stLast)
	details := realtime.DetailsProgress(v.stStatus)
	st.Details = details
	if st.State == realtime.StateLive && v.covState.Partial != "" {
		st = realtime.Status{State: realtime.StatePartial, Message: v.covState.Partial, Details: details}
	}
	if pending.backfill > 0 && (st.State == realtime.StateLive || st.State == realtime.StatePartial) {
		st = realtime.Status{State: realtime.StateSyncing, Message: fmt.Sprintf("computing %d rows", pending.backfill), Details: details}
	}
	if pending.celDetails > 0 && (st.State == realtime.StateLive || st.State == realtime.StatePartial) {
		st = realtime.Status{State: realtime.StateSyncing, Details: details,
			Message: fmt.Sprintf("Filter waits for details: %d of %d", details.Loaded, details.Loaded+details.Pending)}
	}
	return st
}

func (v *refView) Version() uint64 {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.version
}

func (v *refView) Status() realtime.Status {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.status
}

func (v *refView) Window(req realtime.WindowRequest) realtime.WindowResult {
	v.mu.RLock()
	defer v.mu.RUnlock()
	res := WindowOf(v.order, v.index, v.version, req)
	res.Provisional = v.provis
	return res
}

// WindowOf applies realtime.WindowRequest's rules to an ordered slice.
func WindowOf(order []*realtime.Record, index map[string]int, version uint64, req realtime.WindowRequest) realtime.WindowResult {
	res := realtime.WindowResult{Version: version, Total: len(order), Offset: req.Offset}
	for _, a := range req.Anchors {
		if i, ok := index[a.UID]; ok {
			res.Offset = max(0, i-a.Pos)
			res.AnchorUID = a.UID
			break
		}
	}
	if res.Offset < len(order) {
		res.Records = slices.Clone(order[res.Offset:min(len(order), res.Offset+req.Limit)])
	}
	return res
}

func (v *refView) Keys(offset, limit int) ([]realtime.ObjectKey, int, uint64) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	end := len(v.order)
	if limit > 0 {
		end = min(end, offset+limit)
	}
	var keys []realtime.ObjectKey
	for _, r := range v.order[min(offset, end):end] {
		keys = append(keys, realtime.ObjectKey{UID: r.UID, Namespace: r.Namespace, Name: r.Name})
	}
	return keys, len(v.order), v.version
}

func (v *refView) Get(uid string) *realtime.Record {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if i, ok := v.index[uid]; ok {
		return v.order[i]
	}
	return nil
}

func (v *refView) Facets(reqs []realtime.FacetRequest) []realtime.FacetResult {
	v.mu.RLock()
	defer v.mu.RUnlock()
	out := FacetsOf(v.scoped, reqs)
	for i, req := range reqs {
		switch req.Kind {
		case realtime.FacetCell:
			out[i] = FacetsOf(slices.DeleteFunc(slices.Clone(v.scoped), func(r *realtime.Record) bool { return !PassesBut(v.q.Filter, r, req.Key) }), reqs[i:i+1])[0]
		case realtime.FacetItems:
			out[i] = FacetsOf(v.order, reqs[i:i+1])[0]
		}
	}
	return out
}

func (v *refView) Sums(reqs []realtime.SumRequest) []realtime.SumResult {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return SumsOf(v.order, reqs)
}

// PassesBut reports whether r passes f, the FilterCell terms on the cell but
// apart ("" for none).
func PassesBut(f realtime.Filter, r *realtime.Record, but string) bool {
	for _, t := range f.Terms {
		if (t.Field != realtime.FilterCell || t.Key != but || but == "") && !t.Matches(r) {
			return false
		}
	}
	if f.CEL == "" {
		return true
	}
	c, _ := r.OwnCell(realtime.CELCellID(f.CEL))
	return c.Kind() == realtime.CellBool && c.Bool()
}

// restOf counts c among the cells without a value.
func restOf(rest *realtime.FacetRest, c realtime.Cell, ok bool) bool {
	switch {
	case !ok || c.Kind() == realtime.CellUnavailable:
		rest.Unavailable++
	case c.Kind() == realtime.CellPending:
		rest.Pending++
	case c.Kind() == realtime.CellError:
		rest.Error++
	default:
		return false
	}
	return true
}

// SumsOf adds up cells over records by realtime.SumResult's rules, with
// rational numbers.
func SumsOf(records []*realtime.Record, reqs []realtime.SumRequest) []realtime.SumResult {
	out := make([]realtime.SumResult, len(reqs))
	for i, req := range reqs {
		if req.By == "" {
			out[i], _ = sumOf(records, req.Key)
		} else {
			out[i] = groupsOf(records, req)
		}
	}
	return out
}

func sumOf(records []*realtime.Record, id string) (res realtime.SumResult, sum *big.Rat) {
	res.Rows = len(records)
	sum = new(big.Rat)
	quantity, double, format := false, false, resource.DecimalSI
	for _, r := range records {
		c, ok := r.Cell(id)
		if restOf(&res.Rest, c, ok) {
			continue
		}
		x := new(big.Rat)
		switch f := c.Double(); {
		case c.Kind() == realtime.CellNull || (c.Kind() == realtime.CellString && c.Str() == ""):
		case c.Kind() == realtime.CellInt:
			x.SetInt64(c.Int())
		case c.Kind() == realtime.CellDouble && !math.IsNaN(f) && !math.IsInf(f, 0):
			x.SetFloat64(f)
			double = true
		default:
			q, err := celenv.ParseQuantity(strings.Trim(c.Str(), `"`))
			if err != nil || (c.Kind() != realtime.CellString && c.Kind() != realtime.CellJSON) {
				res.Rest.Other++
				continue
			}
			x.SetString(q.AsDec().String())
			quantity = true
			if q.Format == resource.BinarySI {
				format = resource.BinarySI
			}
		}
		sum.Add(sum, x)
	}
	switch {
	case double:
		f, _ := sum.Float64()
		res.Value = realtime.DoubleCell(f)
	case !quantity && sum.IsInt() && sum.Num().IsInt64():
		res.Value = realtime.IntCell(sum.Num().Int64())
	default:
		q := resource.MustParse(sum.FloatString(9))
		q.Format = format
		res.Value = realtime.StringCell(q.String())
	}
	return res, sum
}

// groupsOf is sumOf the rows of each value of the cell req.By.
func groupsOf(records []*realtime.Record, req realtime.SumRequest) realtime.SumResult {
	res := realtime.SumResult{Rows: len(records)}
	rows, sums := map[string][]*realtime.Record{}, map[string]*big.Rat{}
	for _, r := range records {
		if c, ok := r.Cell(req.Key); restOf(&res.Rest, c, ok) {
			continue
		}
		by, ok := r.Cell(req.By)
		if restOf(&res.Rest, by, ok) {
			continue
		}
		v, ok := by.FacetValue()
		if one, _ := sumOf([]*realtime.Record{r}, req.Key); !ok || one.Rest.Other > 0 {
			res.Rest.Other++
			continue
		}
		rows[v] = append(rows[v], r)
	}
	for v, in := range rows {
		one, sum := sumOf(in, req.Key)
		if sums[v] = sum; one.Value.Kind() == realtime.CellDouble {
			sum.SetFloat64(one.Value.Double())
		}
		res.Groups = append(res.Groups, realtime.SumGroup{Value: v, Sum: one.Value})
	}
	slices.SortFunc(res.Groups, func(a, b realtime.SumGroup) int {
		return cmp.Or(sums[b.Value].Cmp(sums[a.Value]), cmp.Compare(a.Value, b.Value))
	})
	if len(res.Groups) > req.Limit {
		res.Groups, res.Truncated = res.Groups[:req.Limit], true
	}
	return res
}

// FacetsOf counts facets over records by klados.v1.FacetResult's rules. For
// FacetCell, records are the rows it is over.
func FacetsOf(records []*realtime.Record, reqs []realtime.FacetRequest) []realtime.FacetResult {
	out := make([]realtime.FacetResult, len(reqs))
	for i, req := range reqs {
		counts := map[string]int{}
		res := realtime.FacetResult{Kind: req.Kind, Key: req.Key}
		add := func(value string) {
			if strings.HasPrefix(strings.ToLower(value), strings.ToLower(req.Prefix)) {
				counts[value]++
			}
		}
		for _, r := range records {
			switch req.Kind {
			case realtime.FacetLabelKey:
				for k := range r.Labels {
					add(k)
				}
			case realtime.FacetLabelValue:
				if val, ok := r.Labels[req.Key]; ok {
					add(val)
				}
			case realtime.FacetAnnotationKey:
				for k := range r.Annotations {
					add(k)
				}
			case realtime.FacetAnnotationValue:
				if val, ok := r.Annotations[req.Key]; ok {
					add(val)
				}
			case realtime.FacetNamespace:
				add(r.Namespace)
			case realtime.FacetCell:
				res.Rows++
				if c, ok := r.Cell(req.Key); !restOf(&res.Rest, c, ok) {
					if v, ok := c.FacetValue(); ok {
						add(v)
					} else {
						res.Rest.Other++
					}
				}
			case realtime.FacetItems:
				res.Rows++
				if c, ok := r.Cell(req.Key); !restOf(&res.Rest, c, ok) {
					vs, ok := c.FacetItems()
					if !ok {
						res.Rest.Other++
						continue
					}
					for _, v := range vs {
						add(v)
					}
				}
			}
		}
		values := make([]realtime.FacetValue, 0, len(counts))
		for _, k := range slices.Sorted(maps.Keys(counts)) {
			res.Counted += counts[k]
			values = append(values, realtime.FacetValue{Value: k, Count: counts[k]})
		}
		slices.SortStableFunc(values, func(a, b realtime.FacetValue) int { return cmp.Compare(b.Count, a.Count) })
		res.Values = values
		if len(values) > req.Limit {
			res.Values, res.Truncated = values[:req.Limit], true
		}
		out[i] = res
	}
	return out
}

func (v *refView) Subscribe(fn func()) func() {
	return v.subs.Subscribe(func(struct{}) { fn() })
}
