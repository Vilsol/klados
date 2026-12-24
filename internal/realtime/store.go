package realtime

import (
	"context"
	"strings"
	"sync/atomic"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// SourceKey identifies one Source and the Store it fills (section 5.2).
// Every window and internal consumer asking for an equal key shares it.
type SourceKey struct {
	Context string
	// Dot-separated GVR as in ParseGVR: "core.v1.pods". Only the spelling
	// discovery uses is well-formed: group ("core" for the empty group),
	// version and resource in lowercase DNS syntax, so one resource has one
	// key. Stores refuse any other with CodeInvalidArgument.
	GVR string
	// Empty for all namespaces, and always empty for cluster-scoped kinds.
	Namespace string
	// Kubernetes field selector; empty for none. Internal consumers only.
	FieldSelector string
}

// SingleObjectKey is the key of the Store that holds only ref, the one
// Objects uses when no Store covers it.
func SingleObjectKey(ref ObjectRef) SourceKey {
	return SourceKey{Context: ref.Context, GVR: ref.GVR, Namespace: ref.Namespace, FieldSelector: "metadata.name=" + ref.Name}
}

// IsSingleObject reports whether k selects one object by name.
func (k SourceKey) IsSingleObject() bool { return strings.HasPrefix(k.FieldSelector, "metadata.name=") }

// Source keeps a set of objects current by writing them into a Sink: a
// reflector against the API server, or a virtual producer (Helm releases,
// port-forwards, the synthetic load generator).
type Source interface {
	// Run fills sink until ctx is cancelled. It reports health through
	// sink.SetStatus rather than returning errors; it returns only after ctx
	// is done, and never calls sink after returning. All Sink calls come from
	// the goroutine running Run, in the order the data arrived: a list's
	// items and a watch's events reach Upsert and Delete in the order the
	// server sent them, however many goroutines decode them.
	Run(ctx context.Context, sink Sink)
}

// SourceFactory builds the Source of one step of a key's plan (package
// comment, "Load plans"). Stores call it when they start a step: for a
// Store with DefaultPlan once, on the first Acquire of the key, with
// DefaultPlan().Steps[0]. key is the Store's key, unchanged; the Source
// lists and watches key.FieldSelector ANDed with step.FieldSelector, and for
// a FidelityMetadata step requests metadata only (section 22.5) and yields
// objects holding apiVersion and kind (the kind's own, never
// PartialObjectMetadata), metadata, and the top-level fields
// SelectorFills(step.FieldSelector) fixes, whatever the server sent. Virtual
// and synthetic Sources are registered as factories; they serve only the
// default step (LoadPlans gives virtual GVRs DefaultPlan) and may fail any
// other with an error, which the Store reports as StateError for that step.
// It must not wait for the API server and must not call into the Stores or
// a Store: Stores call it from their committer, holding their locks.
type SourceFactory func(key SourceKey, step LoadStep) (Source, error)

// Sink is the write side of a Store, used by its Source from one goroutine.
// Objects passed in are owned by the Store from then on (it strips and
// enriches them in place).
//
// A snapshot streams: BeginReplace, any number of Upserts, EndReplace. The
// Store never needs the whole list in memory, and Records upserted during an
// open snapshot are visible at once (progressive first paint, section 5.1).
//
// Order: the Store commits Upserts and Deletes in the order they were called
// (across objects too, not only per object), and listeners see the changes
// in that order, batch after batch and within a batch. Together with the
// Source rule this is arrival order end to end: the first load of a kind
// appears in the order the server lists it.
//
// A Store with a plan gives each step its own Sink, and every rule here
// holds per step (package comment, "Load plans"): a snapshot, an unchanged
// resourceVersion and Loaded concern that step's entries only. Commits of
// different steps are ordered among themselves only by the Store's single
// committer: what one step's calls produce is in that step's call order.
type Sink interface {
	// BeginReplace opens a snapshot. A BeginReplace while one is open
	// restarts it.
	BeginReplace()
	// Upsert adds or updates one object, keyed by its UID. It may block while
	// the Store's ingest queue is full: that is the backpressure that slows
	// the reflector (section 5.1). An object without a UID is dropped
	// (Sources synthesise stable UIDs where there are none). An object whose
	// (namespace, name) belongs to a different live UID replaces that UID in
	// the same commit. An object whose non-empty resourceVersion equals the
	// stored one is not recommitted and keeps its Record and Version.
	Upsert(obj *unstructured.Unstructured)
	// Delete removes one object by UID; unknown UIDs are ignored.
	// resourceVersion is the deletion's (a watch DELETED event's object), ""
	// when not known (the reflector's own snapshot diff, internal callers);
	// with several steps it hides older entries of other steps (package
	// comment, "Deletes"), with one step it changes nothing.
	Delete(uid, resourceVersion string)
	// EndReplace closes the snapshot: every object not upserted since
	// BeginReplace is deleted. resourceVersion is the list's, opaque. An
	// EndReplace with no open snapshot is ignored.
	EndReplace(resourceVersion string)
	// SetStatus publishes the Source's health. The Store reports the last
	// status set, except StateTooLarge, which the Store sets itself, and
	// reports it only once every Sink call made before it is committed: a
	// LIVE after a snapshot means the snapshot is visible. While a snapshot
	// is open, the Store sets Loaded to the distinct objects upserted since
	// BeginReplace and keeps the Source's Expected (raised to Loaded if
	// below it); otherwise it sets both to 0.
	SetStatus(Status)
}

// NamespacedSourceLimit is how many namespace-scoped Sources a multi-namespace
// scope may use before it switches to one cluster-wide Source (section 5.2).
const NamespacedSourceLimit = 5

// MaxNamespacedStores is the most namespace-scoped Stores one scope uses when
// it cannot switch to a cluster-wide Store, because the user may not list
// cluster-wide. It bounds the API watches a single query can start.
const MaxNamespacedStores = 32

// Scope is what a list covers, before scope resolution.
type Scope struct {
	Context    string
	GVR        string
	Namespaces []string
	// Field selectors always get dedicated Stores, never shared with
	// unselected ones.
	FieldSelector string
}

// ClusterInfo answers from caches only, never the network. The store side
// implements it over cluster.Manager (discovery and the permissions klados
// already fetches, cluster:{ctx}:permissions).
type ClusterInfo interface {
	// Namespaced reports whether gvr is namespaced; known is false when
	// discovery has no entry for it (yet).
	Namespaced(context, gvr string) (namespaced, known bool)
	// Discovered reports whether discovery of context has finished for
	// gvr's group and version, so that a gvr Namespaced does not know is
	// not served. False until the first discovery of the context completes,
	// and while discovery of that group and version keeps failing.
	Discovered(context, gvr string) bool
	// ListAccess reports where the user may list gvr.
	ListAccess(context, gvr string) ListAccess
	// OnChange calls fn after discovery or permissions of context change.
	OnChange(fn func(context string)) (cancel func())
}

// AccessRechecker is a ClusterInfo that can ask again what the user may do,
// since they may have been granted it meanwhile; OnChange follows. Stores call it
// when a scope is opened that they take for forbidden.
type AccessRechecker interface{ RecheckAccess(context string) }

type ListAccess struct {
	// False when permissions are not known; callers then assume a
	// cluster-wide list is allowed and learn otherwise from a 403.
	Known       bool
	ClusterWide bool
	// Namespaces the user may list in when ClusterWide is false; with Known
	// false, where a namespace fallback starts.
	Namespaces []string
	// ClusterWideDenied is set with Known false when permissions prove there
	// is no cluster-wide list permission but do not name every permitted
	// namespace. Stores then start where a cluster-wide 403 would have left
	// them, without making the request.
	ClusterWideDenied bool
}

// Stores hands out shared Stores with reference counts (section 5.4) and owns
// scope resolution (section 5.2): the projection side never builds a
// SourceKey for a list.
type Stores interface {
	// Acquire returns the Store for exactly key, starting its Source if it is
	// not running. release drops this reference; when none remain the Source
	// stops after the grace period unless the key is acquired again. An
	// implementation may stop an unreferenced Store earlier (a bound on warm
	// Stores, the memory budget), never a referenced one. A single-object
	// Store (IsSingleObject) has no grace period: it stops as soon as its
	// last reference goes, so object watches cannot pile them up.
	// Acquire never waits for the API server.
	Acquire(ctx context.Context, key SourceKey) (store Store, release func(), err error)
	// AcquireExisting is Acquire for a key whose Store exists (referenced or
	// in its grace period), in any state; ok is false, and nothing is
	// started, when none does.
	AcquireExisting(ctx context.Context, key SourceKey) (store Store, release func(), ok bool)
	// Lookup returns the Store for key if it exists (referenced or in its
	// grace period) and is LIVE, without starting anything or taking a
	// reference; nil otherwise. Callers that keep using it Acquire the key.
	// Under a first sweep LIVE means every row is there; some may still be
	// metadata Records (Status.Details).
	Lookup(key SourceKey) Store
	// Normalize returns s in canonical form: namespaces sorted and
	// de-duplicated, and dropped for cluster-scoped kinds. Views share by
	// the normalised Scope.
	Normalize(s Scope) Scope
	// AcquireScope resolves s to the Stores that cover it and keeps that
	// answer current (Coverage). The policy, all from ClusterInfo and the
	// set of warm Stores:
	//   - Unknown GVR: no Stores; StateSyncing while ClusterInfo.Discovered
	//     is false, StateUnsupported once it is true; re-resolved when
	//     ClusterInfo changes.
	//   - Cluster-scoped kind: the one cluster-wide Store.
	//   - Any namespace selection, no field selector: a warm (Lookup)
	//     cluster-wide Store is reused, filtered to the selection.
	//   - All namespaces: the cluster-wide Store if the user may list
	//     cluster-wide (or access is unknown); otherwise one Store per
	//     permitted namespace, reported PARTIAL.
	//   - 1 to NamespacedSourceLimit namespaces: one Store each.
	//   - More: the cluster-wide Store, filtered.
	//   - Selected namespaces the user may not list are left out and the
	//     Coverage reports PARTIAL.
	//   - Without a cluster-wide Store to switch to (no cluster-wide list
	//     permission), at most MaxNamespacedStores namespaces get Stores,
	//     whether selected or all permitted; the rest are left out and the
	//     Coverage reports PARTIAL.
	//   - When a cluster-wide Store reports StateForbidden, the Stores mark
	//     that (context, gvr) as namespace-only and re-resolve every
	//     Coverage using it.
	// Errors only with CodeInvalidArgument (malformed GVR or field
	// selector). release drops every Store reference the Coverage holds.
	AcquireScope(ctx context.Context, s Scope) (coverage Coverage, release func(), err error)
}

// Coverage is the live answer to which Stores cover a Scope.
type Coverage interface {
	Current() CoverageState
	// Subscribe calls fn after Current changes (re-resolution after a 403,
	// a permissions or discovery refresh). A View then rebinds to the new
	// Stores and recomputes from their snapshots.
	Subscribe(fn func()) (cancel func())
}

type CoverageState struct {
	// The normalised Scope.
	Scope  Scope
	Stores []Store
	// Namespaces the consumer must still filter Records to; nil when the
	// Stores match the Scope exactly.
	Filter []string
	// Non-empty when part of the Scope is not covered, e.g. "Showing 3 of 40
	// namespaces (no cluster-wide list permission)". The consumer reports
	// StatePartial with this message while its Stores are otherwise LIVE.
	Partial string
	// Set when the Coverage itself has a state (StateSyncing for a GVR
	// discovery has not reached yet, StateUnsupported for one it finished
	// without); zero otherwise, and consumers take the worst state of the
	// Stores.
	Status Status
}

// Store is the server-side cache of one key: one visible Record per object,
// filled by one Source per step of its plan (package comment, "Load
// plans"; one Source without a plan).
type Store interface {
	Key() SourceKey
	Status() Status
	// Get returns the current Record for uid, or nil.
	Get(uid string) *Record
	// GetByName returns the current Record with that namespace and name, or
	// nil.
	GetByName(namespace, name string) *Record
	// Subscribe registers l and returns the Store's contents at that instant,
	// atomically: every commit after the snapshot reaches l, none before it
	// does. The snapshot is in no particular order; the caller owns the
	// slice. Versions are taken at commit, so sorting it by Record.Version
	// gives the order of each Record's commit.
	Subscribe(l StoreListener) (snapshot []*Record, cancel func())
	// Upgrade asks for the full steps that wait for demand (Details.OnDemand)
	// to start; see the package comment, "Order of steps". Idempotent, never
	// blocks and never waits for the API server, and may be called from any
	// goroutine, also from inside a callback of this Store: the effect (steps
	// starting, Details.OnDemand clearing) is asynchronous and reaches
	// listeners as a status. A no-op without waiting full steps. Callers log
	// their reason; the Store's rt.store.upgrade line has none.
	Upgrade()
}

// StoreListener receives a Store's commits. A Store has one committer: its
// ingest workers (sharded by key, section 5.1) hand finished Records to it,
// and it publishes batches to listeners in commit order, one call at a
// time, outside its locks (package rules 2 to 5). A listener that falls
// behind keeps a bounded set of changed UIDs and, past a threshold,
// discards it and re-reads the Store (section 7.5); the Store never waits
// for it.
type StoreListener interface {
	// OnChanges is called once per committed batch. The slice is only valid
	// during the call.
	OnChanges(changes []Change)
	OnStatus(Status)
}

// Change is one object's transition within a committed batch. Old is nil for
// an add, New is nil for a delete.
type Change struct {
	Old *Record
	New *Record
}

// Record is what a Store keeps per object (section 5.3). Immutable once
// published.
type Record struct {
	UID       string
	Namespace string
	Name      string
	// Opaque; ordering of updates to one object is the Store's business.
	ResourceVersion string
	// From NextVersion at commit: differs for every committed state of an
	// object, in any Store, and is kept when a relist delivers the object
	// unchanged. Sessions and clients skip what they already have by it.
	Version     uint64
	Labels      map[string]string
	Annotations map[string]string
	OwnerUIDs   []string
	// Columns names the entries of Cells, by index.
	Columns *ColumnSet
	Cells   []Cell
	// Stripped object JSON (section 5.3), without klados enricher output.
	// None when the Store is in rows-only mode.
	Object Packed
	// MetadataOnly is set when a metadata step built the Record: Object
	// holds apiVersion, kind, metadata and the fields the step's selector
	// fixes, and Cells follow the step's Partial. Also set in rows-only mode
	// (Object nil). Views tell cells pending for details from cells pending
	// for a backfill by it.
	MetadataOnly bool
	// The Store's own: which change of the state outside the objects the
	// cells follow (store/backfill.go). Kept with MetadataOnly, where it
	// costs no memory.
	Epoch uint32
}

// Cell returns the cell for id. ok is false when there is no such cell;
// callers send that as CellUnavailable.
//
// A Record computed against a set that is no longer its GVR's newest
// (ColumnSet.Latest) answers by the newest set, until the Store reprojects
// it: an id the newest set dropped is absent; an id it added, or whose
// definition it changed, is CellPending, because the Store's backfill is
// computing it (Projector, column-set protocol).
func (r *Record) Cell(id string) (Cell, bool) { return r.CellIn(r.Columns.Latest(), id) }

// CellIn is Cell with latest as the newest set. It depends on r and latest
// only, so what a client was sent for r can be told from latest alone.
func (r *Record) CellIn(latest *ColumnSet, id string) (Cell, bool) {
	cols := r.Columns
	i, ok := cols.Index(id)
	if latest != cols {
		j, has := latest.Index(id)
		if !has {
			return Cell{}, false
		}
		if !ok || !latest.agrees(j, cols, i) {
			return StateCell(CellPending), true
		}
	}
	if !ok || i >= len(r.Cells) {
		return Cell{}, false
	}
	return r.Cells[i], true
}

// OwnCell is Cell as r's own set has it, whatever the GVR's newest set
// says: stable for the Record's lifetime, so Views key their indexes by it.
func (r *Record) OwnCell(id string) (Cell, bool) {
	i, ok := r.Columns.Index(id)
	if !ok || i >= len(r.Cells) {
		return Cell{}, false
	}
	return r.Cells[i], true
}

// ColumnSet is the ordered list of cell ids a Store computes for its GVR
// (section 6.3). Shared by every Record computed against it. Cell id syntax
// is documented on klados.v1.Cell; SortCellID and CELCellID build the two
// derived forms. Aliases name an existing cell under a second id, so
// sort:<column> costs nothing for a column without a sortExpr.
type ColumnSet struct {
	// Differs between sets of different content; a GVR whose set returns to
	// an earlier content may get the earlier set back.
	Version uint64
	// The computed cells, in Record.Cells order.
	IDs     []string
	index   map[string]int
	aliases map[string]string
	// gens[i] identifies the definition of IDs[i]; nil when the set does
	// not say (every definition agrees).
	gens   []uint64
	latest *LatestColumns
}

// LatestColumns holds the newest ColumnSet of one GVR. A Projector shares
// one among all the sets it builds for a GVR (ColumnSetSpec.Latest), so a
// Record computed against an older set can tell which of its cells are out
// of date (Record.Cell).
type LatestColumns struct{ p atomic.Pointer[ColumnSet] }

func (l *LatestColumns) Load() *ColumnSet   { return l.p.Load() }
func (l *LatestColumns) Store(c *ColumnSet) { l.p.Store(c) }

// ColumnSetSpec describes a set for BuildColumnSet.
type ColumnSetSpec struct {
	Version uint64
	IDs     []string
	// Alias id -> id in IDs; an alias whose target is not in IDs is dropped.
	Aliases map[string]string
	// Gens, when set, has one entry per ID: the generation of that id's
	// definition (its expression and how it is evaluated). Cells of one id
	// computed against two sets are interchangeable only when both give it
	// the same generation; a set without Gens agrees with every set.
	Gens []uint64
	// Latest is the GVR's newest set, shared by every set of the GVR; nil
	// when the builder does not track it.
	Latest *LatestColumns
}

func NewColumnSet(version uint64, ids []string) *ColumnSet {
	return NewAliasedColumnSet(version, ids, nil)
}

// NewAliasedColumnSet is NewColumnSet plus aliases (alias id -> id in ids).
// An alias whose target is not in ids is dropped.
func NewAliasedColumnSet(version uint64, ids []string, aliases map[string]string) *ColumnSet {
	return BuildColumnSet(ColumnSetSpec{Version: version, IDs: ids, Aliases: aliases})
}

func BuildColumnSet(s ColumnSetSpec) *ColumnSet {
	index := make(map[string]int, len(s.IDs))
	for i, id := range s.IDs {
		index[id] = i
	}
	kept := map[string]string{}
	for alias, target := range s.Aliases {
		if _, ok := index[target]; ok {
			kept[alias] = target
		}
	}
	gens := s.Gens
	if len(gens) != len(s.IDs) {
		gens = nil
	}
	return &ColumnSet{Version: s.Version, IDs: s.IDs, index: index, aliases: kept, gens: gens, latest: s.Latest}
}

// Latest returns the newest set of c's GVR, or c itself when c does not
// know it.
func (c *ColumnSet) Latest() *ColumnSet {
	if c == nil || c.latest == nil {
		return c
	}
	if l := c.latest.Load(); l != nil {
		return l
	}
	return c
}

// Carry reports where the cell of c.IDs[i] can be taken from in a Record
// computed against from: from computes the same id (not only as an alias)
// with the same definition. j is its index in from.
func (c *ColumnSet) Carry(i int, from *ColumnSet) (j int, ok bool) {
	if from == nil {
		return 0, false
	}
	j, ok = from.index[c.IDs[i]]
	return j, ok && c.agrees(i, from, j)
}

// Gen returns the generation of IDs[i]'s definition; ok is false when the
// set does not say.
func (c *ColumnSet) Gen(i int) (gen uint64, ok bool) {
	if c == nil || i < 0 || i >= len(c.gens) {
		return 0, false
	}
	return c.gens[i], true
}

// agrees reports whether c's cell i and other's cell j, reached by one id,
// have the same definition.
func (c *ColumnSet) agrees(i int, other *ColumnSet, j int) bool {
	if c == other || c.gens == nil || other == nil || other.gens == nil {
		return true
	}
	return i < len(c.gens) && j < len(other.gens) && c.gens[i] == other.gens[j]
}

// Index resolves id, or an alias of one, to its position in Record.Cells.
func (c *ColumnSet) Index(id string) (int, bool) {
	if c == nil {
		return 0, false
	}
	if i, ok := c.index[id]; ok {
		return i, true
	}
	if target, ok := c.aliases[id]; ok {
		return c.index[target], true
	}
	return 0, false
}

// Has reports whether id (or an alias) is in the set.
func (c *ColumnSet) Has(id string) bool {
	_, ok := c.Index(id)
	return ok
}

// SortCellID is the derived cell a View sorts by for a column: the column's
// sortExpr, or its expr when the descriptor declares none.
func SortCellID(columnID string) string { return "sort:" + columnID }

// CELCellID is the derived cell holding a CEL expression's value, evaluated
// against the enriched object (the filter predicate of Filter.CEL).
func CELCellID(expr string) string { return "cel:" + expr }

func IsCELCellID(id string) bool { return strings.HasPrefix(id, "cel:") }

// IsDerivedCellID reports whether id is a derived cell, one that exists only
// while some View requires it.
func IsDerivedCellID(id string) bool {
	return strings.HasPrefix(id, "sort:") || strings.HasPrefix(id, "cel:")
}

// Projector turns objects into cells (section 6): Go enrichers, then CEL.
// The projection side implements it; Stores call it from their ingest
// workers, concurrently for different objects. RunProjectorConformance
// checks every rule below.
//
// What is computed at ingest, so that no click costs a backfill: every
// descriptor, plugin and user-defined column of the GVR, and sort:<id> for
// each of them (an alias of <id> when the column has no sortExpr); and the
// cel:<expr> cells of plugin templates (view-table columns, view filters and
// facets) from the moment the plugin loads, each with sort:cel:<expr> as an
// alias. Only other cel:<expr> ids, sort:cel:<expr> for them, and ids a
// descriptor offers but does not list as a column (overview:, action:,
// <column>:<input> when nothing displays them), are added on demand through
// Require and cost a backfill when first required.
//
// Column-set protocol, which keeps every Record's cells current:
//   - A Store never commits a Record computed against a ColumnSet older
//     than the newest Columns(gvr) it has observed; such a Record is
//     reprojected from its stored object first. The check runs in the
//     single committer, so a worker that raced a set change cannot win.
//   - After OnColumnsChanged(gvr) the Store eventually reprojects every
//     Record whose ColumnSet lacks an id of Columns(gvr), or holds one
//     whose definition differs (ColumnSet.Carry). It computes only those
//     ids, from the stored object, by calling Project with a set it builds
//     itself over them (NewColumnSet), and carries every other cell over.
//     Until then Record.Cell reports those cells CellPending. A Record whose
//     set only has ids Columns(gvr) dropped is remapped later, or not at
//     all if the set grows back first; Record.Cell hides the dropped ids at
//     once. A rows-only Store has no stored objects and relists instead.
//   - After OnReproject(context, gvr, keys) the Stores of that context
//     (every context when it is empty) reproject those Records (all of them
//     when keys is nil) from their stored objects. A key with an empty UID
//     matches by namespace and name.
//   - Both hold whatever interleaves: a Record projected before the change
//     and committed after it counts too, and so do changes during a relist.
//     Once the Store has settled no Record is behind, and each one brought up
//     to date has a new Version.
type Projector interface {
	// Columns returns gvr's current column set: descriptor, plugin and
	// user-defined columns (configured server-side), plus every derived id
	// currently required. It returns the same *ColumnSet until the set
	// changes.
	Columns(gvr string) *ColumnSet
	// Project returns one Cell per cols.IDs entry, in order, for any set
	// Columns ever returned, and for a set whose IDs are some of the
	// computed ids of one (an incremental backfill); ids it can no longer
	// evaluate (a plugin unloaded) yield CellUnavailable. contextName is the Store's context,
	// for enrichers that read state outside the object (node drain state).
	// It may mutate obj (enrichers write into it), so a Store serialises the
	// stored bytes before calling it. Untrusted expressions are
	// cost-limited; a failure is a CellError cell, never a panic or a stall.
	//
	// partial is nil for a full object, which keeps every rule above. For a
	// metadata object (a metadata step's, see Partial) each id is, in this
	// order:
	//  1. partial.Cells[C] when the id is C or SortCellID(C);
	//  2. evaluated as for a full object when every free identifier its
	//     expression reads is metadata, apiVersion, kind or one of
	//     partial.Fields, and it is no plugin column (plugin output lives in
	//     the plugins identifier, which a metadata object never has; plugin
	//     enrichers are never called for it). A plain path's identifier is
	//     its first segment; identifiers a CEL macro or comprehension binds
	//     are not free. Enrichers run on the object as usual. An id that
	//     reads nothing from the object (a constant) counts as computable;
	//  3. otherwise CellPending when partial.Upgrades, else CellUnavailable,
	//     never a value computed from fields the object lacks: a missing
	//     field of a metadata object is unknown, not null.
	// An id the Projector cannot compute at all is CellUnavailable as for a
	// full object.
	Project(contextName, gvr string, cols *ColumnSet, obj *unstructured.Unstructured, partial *Partial) []Cell
	// Require keeps ids in gvr's set until release, accepting any cell id:
	//   - an id already in the set (every column and its sort: id) changes
	//     nothing;
	//   - an id the Projector can compute but does not keep (cel:, an
	//     overview:, action: or input id of the GVR's descriptor) is added
	//     on first require and removed on last release; requirements are
	//     reference counted; sort:cel:<expr> requires cel:<expr> and is its
	//     alias;
	//   - an id it cannot compute at all (an unknown column, a plugin that
	//     is gone) is not added and is not an error: its cells stay absent,
	//     which clients see as CELL_STATE_UNAVAILABLE.
	// The only error is a cel: id that does not compile (CodeInvalidArgument,
	// nothing added), which Views report as StateInvalidQuery.
	Require(gvr string, ids []string) (release func(), err error)
	// OnColumnsChanged calls fn with a GVR whose column set changed. When fn
	// runs, Columns(gvr) already returns the new set, so a Store that
	// backfills from inside or after the callback sees it.
	OnColumnsChanged(fn func(gvr string)) (cancel func())
	// OnReproject calls fn when cells of existing objects are out of date
	// for a reason outside the objects: an enricher's external input changed
	// (node drain state, section 6.3) or a plugin's output must be redone.
	// Services that own such state tell the Projector, never a Store.
	// contextName is empty when the change concerns every context.
	OnReproject(fn func(contextName, gvr string, keys []ObjectKey)) (cancel func())
}

// BackfillFocus is implemented by Stores whose backfills take some objects
// first. Views call it with the UIDs of the rows they serve in a window
// whose Records are not on their GVR's newest set, and of the rows they last
// served when the set changes, so what a user looks at is computed first.
// It never blocks, may be called from any goroutine, ignores UIDs the Store
// does not hold, and is a no-op while no backfill runs.
type BackfillFocus interface {
	FocusBackfill(uids []string)
}
