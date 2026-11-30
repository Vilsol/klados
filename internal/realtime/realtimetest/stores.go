package realtimetest

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/Vilsol/klados/internal/realtime"
)

// StoresDeps is what a Stores implementation is built from in the
// conformance suite.
type StoresDeps struct {
	Info      realtime.ClusterInfo
	Projector realtime.Projector
	Sources   realtime.SourceFactory
	// Grace before an unreferenced Source stops.
	Grace time.Duration
}

// RefStores is the reference realtime.Stores: correct by the contract and
// simple, not fast (synchronous projection on the Source goroutine, a full
// scan per backfill). Views and Objects tests run against it.
type RefStores struct {
	deps StoresDeps

	mu        sync.Mutex
	stores    map[realtime.SourceKey]*refStore
	denied    map[string]bool
	coverages map[*refCoverage]struct{}
	cancels   []func()
}

func NewRefStores(deps StoresDeps) *RefStores {
	s := &RefStores{
		deps:      deps,
		stores:    map[realtime.SourceKey]*refStore{},
		denied:    map[string]bool{},
		coverages: map[*refCoverage]struct{}{},
	}
	s.cancels = append(s.cancels,
		deps.Projector.OnColumnsChanged(func(gvr string) { go s.backfill("", gvr, nil) }),
		deps.Projector.OnReproject(func(contextName, gvr string, keys []realtime.ObjectKey) {
			go s.backfill(contextName, gvr, keys)
		}),
		deps.Info.OnChange(func(ctx string) { go s.reresolve(func(c *refCoverage) bool { return c.scope.Context == ctx }) }),
	)
	return s
}

var _ realtime.Stores = (*RefStores)(nil)

func (s *RefStores) Close() {
	for _, c := range s.cancels {
		c()
	}
}

// validGVR accepts the one spelling of a resource: group ("core" for the
// empty group), version and resource in lowercase DNS syntax.
func validGVR(gvr string) bool {
	i := strings.LastIndexByte(gvr, '.')
	if i < 0 {
		return false
	}
	j := strings.LastIndexByte(gvr[:i], '.')
	return j >= 0 && len(validation.IsDNS1123Subdomain(gvr[:j])) == 0 &&
		len(validation.IsDNS1123Label(gvr[j+1:i])) == 0 && len(validation.IsDNS1123Label(gvr[i+1:])) == 0
}

func (s *RefStores) Acquire(_ context.Context, key realtime.SourceKey) (realtime.Store, func(), error) {
	if !validGVR(key.GVR) {
		return nil, nil, realtime.Errorf(realtime.CodeInvalidArgument, "malformed GVR %q", key.GVR)
	}
	st := s.acquire(key)
	var once sync.Once
	return st, func() { once.Do(func() { s.release(st) }) }, nil
}

func (s *RefStores) acquire(key realtime.SourceKey) *refStore {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stores[key]
	if st == nil {
		st = newRefStore(s, key)
		s.stores[key] = st
		st.start()
	}
	st.refs++
	if st.grace != nil {
		st.grace.Stop()
		st.grace = nil
	}
	return st
}

func (s *RefStores) release(st *refStore) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st.refs--
	if st.refs > 0 {
		return
	}
	if st.key.IsSingleObject() {
		delete(s.stores, st.key)
		st.stop()
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(s.deps.Grace, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if st.grace != timer || st.refs > 0 {
			return
		}
		st.grace = nil
		delete(s.stores, st.key)
		st.stop()
	})
	st.grace = timer
}

func (s *RefStores) AcquireExisting(_ context.Context, key realtime.SourceKey) (realtime.Store, func(), bool) {
	s.mu.Lock()
	st := s.stores[key]
	if st == nil {
		s.mu.Unlock()
		return nil, nil, false
	}
	st.refs++
	if st.grace != nil {
		st.grace.Stop()
		st.grace = nil
	}
	s.mu.Unlock()
	var once sync.Once
	return st, func() { once.Do(func() { s.release(st) }) }, true
}

func (s *RefStores) Lookup(key realtime.SourceKey) realtime.Store {
	s.mu.Lock()
	st := s.stores[key]
	s.mu.Unlock()
	if st == nil || st.Status().State != realtime.StateLive {
		return nil
	}
	return st
}

func (s *RefStores) Normalize(sc realtime.Scope) realtime.Scope {
	ns := slices.Clone(sc.Namespaces)
	slices.Sort(ns)
	sc.Namespaces = slices.Compact(ns)
	if namespaced, known := s.deps.Info.Namespaced(sc.Context, sc.GVR); known && !namespaced {
		sc.Namespaces = nil
	}
	if len(sc.Namespaces) == 0 {
		sc.Namespaces = nil
	}
	return sc
}

func (s *RefStores) AcquireScope(_ context.Context, sc realtime.Scope) (realtime.Coverage, func(), error) {
	if !validGVR(sc.GVR) {
		return nil, nil, realtime.Errorf(realtime.CodeInvalidArgument, "malformed GVR %q", sc.GVR)
	}
	if sc.FieldSelector != "" && !strings.Contains(sc.FieldSelector, "=") {
		return nil, nil, realtime.Errorf(realtime.CodeInvalidArgument, "malformed field selector %q", sc.FieldSelector)
	}
	c := &refCoverage{parent: s, scope: s.Normalize(sc)}
	c.resolve()
	s.mu.Lock()
	s.coverages[c] = struct{}{}
	s.mu.Unlock()
	var once sync.Once
	return c, func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.coverages, c)
			s.mu.Unlock()
			c.close()
		})
	}, nil
}

func (s *RefStores) reresolve(match func(*refCoverage) bool) {
	s.mu.Lock()
	list := slices.Collect(maps.Keys(s.coverages))
	s.mu.Unlock()
	for _, c := range list {
		if match(c) {
			c.resolve()
		}
	}
}

func (s *RefStores) clusterForbidden(key realtime.SourceKey) {
	s.mu.Lock()
	s.denied[key.Context+"/"+key.GVR] = true
	s.mu.Unlock()
	go s.reresolve(func(c *refCoverage) bool { return c.uses(key) })
}

func (s *RefStores) backfill(contextName, gvr string, keys []realtime.ObjectKey) {
	s.mu.Lock()
	var list []*refStore
	for k, st := range s.stores {
		if k.GVR == gvr && (contextName == "" || k.Context == contextName) {
			list = append(list, st)
		}
	}
	s.mu.Unlock()
	for _, st := range list {
		st.reproject(keys)
	}
}

// resolve applies the policy documented on realtime.Stores.AcquireScope.
func (s *RefStores) resolveScope(sc realtime.Scope) (keys []realtime.SourceKey, filter []string, partial string, status realtime.Status) {
	key := func(ns string) realtime.SourceKey {
		return realtime.SourceKey{Context: sc.Context, GVR: sc.GVR, Namespace: ns, FieldSelector: sc.FieldSelector}
	}
	namespaced, known := s.deps.Info.Namespaced(sc.Context, sc.GVR)
	if !known {
		if !s.deps.Info.Discovered(sc.Context, sc.GVR) {
			return nil, nil, "", realtime.Status{State: realtime.StateSyncing, Message: "Waiting for API discovery"}
		}
		return nil, nil, "", realtime.Status{State: realtime.StateUnsupported, Message: "unknown resource " + sc.GVR}
	}
	if !namespaced {
		return []realtime.SourceKey{key("")}, nil, "", realtime.Status{}
	}
	access := s.deps.Info.ListAccess(sc.Context, sc.GVR)
	s.mu.Lock()
	if s.denied[sc.Context+"/"+sc.GVR] || access.ClusterWideDenied {
		access.Known, access.ClusterWide = true, false
	}
	s.mu.Unlock()
	clusterWide := !access.Known || access.ClusterWide
	if len(sc.Namespaces) > 0 && sc.FieldSelector == "" && clusterWide && s.Lookup(key("")) != nil {
		return []realtime.SourceKey{key("")}, sc.Namespaces, "", realtime.Status{}
	}
	if len(sc.Namespaces) == 0 {
		if clusterWide {
			return []realtime.SourceKey{key("")}, nil, "", realtime.Status{}
		}
		allowed := slices.Compact(slices.Sorted(slices.Values(access.Namespaces)))
		for _, ns := range allowed[:min(len(allowed), realtime.MaxNamespacedStores)] {
			keys = append(keys, key(ns))
		}
		if len(keys) == 0 {
			return nil, nil, "", realtime.Status{State: realtime.StateForbidden, Message: "no namespace may be listed"}
		}
		return keys, nil, "Showing the namespaces you may list (no cluster-wide list permission)", realtime.Status{}
	}
	allowed := sc.Namespaces
	if !clusterWide {
		allowed = nil
		for _, ns := range sc.Namespaces {
			if slices.Contains(access.Namespaces, ns) {
				allowed = append(allowed, ns)
			}
		}
		if len(allowed) < len(sc.Namespaces) {
			partial = "Some selected namespaces may not be listed"
		}
		if len(allowed) == 0 {
			return nil, nil, "", realtime.Status{State: realtime.StateForbidden, Message: "none of the selected namespaces may be listed"}
		}
	}
	if len(allowed) > realtime.NamespacedSourceLimit && clusterWide {
		return []realtime.SourceKey{key("")}, allowed, partial, realtime.Status{}
	}
	if len(allowed) > realtime.MaxNamespacedStores {
		allowed, partial = allowed[:realtime.MaxNamespacedStores], "Some selected namespaces are not listed (at most MaxNamespacedStores without cluster-wide list permission)"
	}
	for _, ns := range allowed {
		keys = append(keys, key(ns))
	}
	return keys, nil, partial, realtime.Status{}
}

type refCoverage struct {
	parent *RefStores
	scope  realtime.Scope
	subs   fanout[struct{}]

	mu       sync.Mutex
	closed   bool
	state    realtime.CoverageState
	keys     []realtime.SourceKey
	releases []func()
}

func (c *refCoverage) resolve() {
	keys, filter, partial, status := c.parent.resolveScope(c.scope)
	c.mu.Lock()
	if c.closed || (c.state.Scope.GVR != "" && slices.Equal(keys, c.keys) && slices.Equal(filter, c.state.Filter) &&
		partial == c.state.Partial && status == c.state.Status) {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	var stores []realtime.Store
	var releases []func()
	for _, k := range keys {
		st, release, _ := c.parent.Acquire(context.Background(), k)
		stores = append(stores, st)
		releases = append(releases, release)
	}
	c.mu.Lock()
	old := c.releases
	if c.closed {
		c.mu.Unlock()
		for _, r := range releases {
			r()
		}
		return
	}
	first := c.state.Scope.GVR == ""
	c.keys, c.releases = keys, releases
	c.state = realtime.CoverageState{Scope: c.scope, Stores: stores, Filter: filter, Partial: partial, Status: status}
	c.mu.Unlock()
	for _, r := range old {
		r()
	}
	if !first {
		c.subs.Publish(struct{}{})
	}
}

func (c *refCoverage) uses(key realtime.SourceKey) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Contains(c.keys, key)
}

func (c *refCoverage) close() {
	c.mu.Lock()
	c.closed = true
	releases := c.releases
	c.releases = nil
	c.mu.Unlock()
	for _, r := range releases {
		r()
	}
}

func (c *refCoverage) Current() realtime.CoverageState {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.state
	st.Stores = slices.Clone(st.Stores)
	st.Filter = slices.Clone(st.Filter)
	return st
}

func (c *refCoverage) Subscribe(fn func()) func() {
	return c.subs.Subscribe(func(struct{}) { fn() })
}

type nsName struct{ ns, name string }

type storeEvent struct {
	seq     uint64
	changes []realtime.Change
	status  *realtime.Status
}

type refStore struct {
	parent *RefStores
	key    realtime.SourceKey
	refs   int
	grace  *time.Timer
	cancel context.CancelFunc

	commitMu sync.Mutex // the single committer

	mu        sync.Mutex
	records   map[string]*realtime.Record
	byName    map[nsName]string
	status    realtime.Status
	seen      map[string]struct{}
	replacing bool
	seq       uint64
	events    fanout[storeEvent]
}

func newRefStore(parent *RefStores, key realtime.SourceKey) *refStore {
	return &refStore{
		parent:  parent,
		key:     key,
		records: map[string]*realtime.Record{},
		byName:  map[nsName]string{},
		status:  realtime.Status{State: realtime.StateSyncing, Since: time.Now()},
	}
}

func (st *refStore) start() {
	ctx, cancel := context.WithCancel(context.Background())
	st.cancel = cancel
	src, err := st.parent.deps.Sources(st.key)
	if err != nil {
		st.status = realtime.Status{State: realtime.StateError, Message: err.Error(), Since: time.Now()}
		return
	}
	if st.key.Namespace == "" && st.key.FieldSelector == "" {
		st.Subscribe(forbiddenWatch{st})
	}
	go src.Run(ctx, sinkOf{st})
}

func (st *refStore) stop() { st.cancel() }

type forbiddenWatch struct{ st *refStore }

func (forbiddenWatch) OnChanges([]realtime.Change) {}
func (f forbiddenWatch) OnStatus(s realtime.Status) {
	if s.State == realtime.StateForbidden {
		f.st.parent.clusterForbidden(f.st.key)
	}
}

func (st *refStore) Key() realtime.SourceKey { return st.key }

func (st *refStore) Status() realtime.Status {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.status
}

func (st *refStore) Get(uid string) *realtime.Record {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.records[uid]
}

func (st *refStore) GetByName(namespace, name string) *realtime.Record {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.records[st.byName[nsName{namespace, name}]]
}

func (st *refStore) Subscribe(l realtime.StoreListener) ([]*realtime.Record, func()) {
	st.mu.Lock()
	defer st.mu.Unlock()
	snap := slices.Collect(maps.Values(st.records))
	after := st.seq
	cancel := st.events.Subscribe(func(e storeEvent) {
		if e.seq <= after {
			return
		}
		if e.status != nil {
			l.OnStatus(*e.status)
			return
		}
		l.OnChanges(e.changes)
	})
	return snap, cancel
}

// event numbers a batch; it runs under mu in the same critical section as the
// mutation, so Subscribe's snapshot and its "after" agree.
func (st *refStore) event(changes []realtime.Change, status *realtime.Status) storeEvent {
	st.seq++
	return storeEvent{seq: st.seq, changes: changes, status: status}
}

func stripped(obj *unstructured.Unstructured) []byte {
	cp := obj.DeepCopy()
	unstructured.RemoveNestedField(cp.Object, "metadata", "managedFields")
	ann := cp.GetAnnotations()
	if _, ok := ann["kubectl.kubernetes.io/last-applied-configuration"]; ok {
		delete(ann, "kubectl.kubernetes.io/last-applied-configuration")
		cp.SetAnnotations(ann)
	}
	raw, _ := json.Marshal(cp.Object)
	return raw
}

// project builds a Record from stored bytes against the newest column set.
func (st *refStore) project(raw []byte) *realtime.Record {
	var obj unstructured.Unstructured
	if err := obj.UnmarshalJSON(raw); err != nil {
		_ = json.Unmarshal(raw, &obj.Object)
	}
	cols := st.parent.deps.Projector.Columns(st.key.GVR)
	rec := &realtime.Record{
		UID:             string(obj.GetUID()),
		Namespace:       obj.GetNamespace(),
		Name:            obj.GetName(),
		ResourceVersion: obj.GetResourceVersion(),
		Labels:          obj.GetLabels(),
		Annotations:     obj.GetAnnotations(),
		Columns:         cols,
		Object:          raw,
	}
	for _, ref := range obj.GetOwnerReferences() {
		rec.OwnerUIDs = append(rec.OwnerUIDs, string(ref.UID))
	}
	rec.Cells = st.parent.deps.Projector.Project(st.key.Context, st.key.GVR, cols, &obj)
	return rec
}

// commit installs rec, reprojecting while its column set is stale, and
// publishes the batch. Callers hold commitMu.
func (st *refStore) commit(rec *realtime.Record) {
	for rec.Columns != st.parent.deps.Projector.Columns(st.key.GVR) {
		rec = st.project(rec.Object)
	}
	rec.Version = realtime.NextVersion()
	st.mu.Lock()
	var changes []realtime.Change
	if prevUID, ok := st.byName[nsName{rec.Namespace, rec.Name}]; ok && prevUID != rec.UID {
		changes = append(changes, realtime.Change{Old: st.records[prevUID]})
		delete(st.records, prevUID)
	}
	old := st.records[rec.UID]
	if old != nil && (old.Namespace != rec.Namespace || old.Name != rec.Name) {
		delete(st.byName, nsName{old.Namespace, old.Name})
	}
	st.records[rec.UID] = rec
	st.byName[nsName{rec.Namespace, rec.Name}] = rec.UID
	e := st.event(append(changes, realtime.Change{Old: old, New: rec}), nil)
	st.mu.Unlock()
	st.events.Publish(e)
}

func (st *refStore) reproject(keys []realtime.ObjectKey) {
	st.mu.Lock()
	var targets []*realtime.Record
	for _, rec := range st.records {
		if keys == nil || slices.ContainsFunc(keys, func(k realtime.ObjectKey) bool {
			return k.UID == rec.UID || (k.UID == "" && k.Namespace == rec.Namespace && k.Name == rec.Name)
		}) {
			targets = append(targets, rec)
		}
	}
	st.mu.Unlock()
	for _, old := range targets {
		rec := st.project(old.Object)
		st.commitMu.Lock()
		if st.Get(old.UID) == old {
			st.commit(rec)
		}
		st.commitMu.Unlock()
	}
}

type sinkOf struct{ st *refStore }

func (s sinkOf) BeginReplace() {
	s.st.mu.Lock()
	s.st.replacing = true
	s.st.seen = map[string]struct{}{}
	s.st.mu.Unlock()
}

func (s sinkOf) Upsert(obj *unstructured.Unstructured) {
	st := s.st
	uid := string(obj.GetUID())
	if uid == "" {
		return
	}
	st.mu.Lock()
	if st.replacing {
		st.seen[uid] = struct{}{}
	}
	old := st.records[uid]
	st.mu.Unlock()
	if old != nil && obj.GetResourceVersion() != "" && old.ResourceVersion == obj.GetResourceVersion() {
		return
	}
	rec := st.project(stripped(obj))
	st.commitMu.Lock()
	st.commit(rec)
	st.commitMu.Unlock()
}

func (s sinkOf) Delete(uid string) {
	st := s.st
	st.commitMu.Lock()
	defer st.commitMu.Unlock()
	st.mu.Lock()
	old := st.records[uid]
	if old == nil {
		st.mu.Unlock()
		return
	}
	delete(st.records, uid)
	if st.byName[nsName{old.Namespace, old.Name}] == uid {
		delete(st.byName, nsName{old.Namespace, old.Name})
	}
	e := st.event([]realtime.Change{{Old: old}}, nil)
	st.mu.Unlock()
	st.events.Publish(e)
}

func (s sinkOf) EndReplace(string) {
	st := s.st
	st.commitMu.Lock()
	defer st.commitMu.Unlock()
	st.mu.Lock()
	if !st.replacing {
		st.mu.Unlock()
		return
	}
	st.replacing = false
	var changes []realtime.Change
	for uid, rec := range st.records {
		if _, ok := st.seen[uid]; !ok {
			changes = append(changes, realtime.Change{Old: rec})
			delete(st.records, uid)
			delete(st.byName, nsName{rec.Namespace, rec.Name})
		}
	}
	st.seen = nil
	if len(changes) == 0 {
		st.mu.Unlock()
		return
	}
	e := st.event(changes, nil)
	st.mu.Unlock()
	st.events.Publish(e)
}

func (s sinkOf) SetStatus(status realtime.Status) {
	st := s.st
	if status.Since.IsZero() {
		status.Since = time.Now()
	}
	st.commitMu.Lock()
	defer st.commitMu.Unlock()
	st.mu.Lock()
	expected := status.Expected
	status.Loaded, status.Expected = 0, 0
	if st.replacing {
		status.Loaded = int64(len(st.seen))
		if expected > 0 {
			status.Expected = max(expected, status.Loaded)
		}
	}
	st.status = status
	e := st.event(nil, &status)
	st.mu.Unlock()
	st.events.Publish(e)
}
