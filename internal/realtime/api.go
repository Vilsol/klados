// Package realtime holds the contracts between the parts of the realtime
// list engine (docs/REALTIME_REDESIGN.md):
//
//	Source --(Sink)--> Store --(StoreListener)--> View --------> Session --> client
//	                   |   \------------------------> ObjectWatch --/
//	                   Projector (cells, per object at ingest)
//
// Sources and Stores are built in internal/realtime/source and
// internal/realtime/store, projection and Views in internal/realtime/projection
// and internal/realtime/view, and the Session that serves them to a window in
// internal/realtime/session. The Session reaches everything through Backend.
//
// Concurrency rules that every implementation relies on:
//   - A *Record is immutable once a Store has published it. An update
//     publishes a new *Record; holders of the old one keep a consistent value.
//   - Callbacks handed to Subscribe methods (StoreListener, View and
//     ObjectWatch change callbacks, topic callbacks) run on the publisher's
//     goroutine. They must not block and must not call back into the object
//     they are subscribed to; they record what changed and return.
//   - The release functions returned by Acquire and Watch are idempotent.
package realtime

import (
	"context"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// MaxClientMessageBytes is the largest ClientMessage a Session accepts
// (section 7.7). The transport enforces it; Welcome advertises it.
const MaxClientMessageBytes = 1 << 20

// SourceKey identifies one Source and the Store it fills (section 5.2).
// Every window and internal consumer asking for an equal key shares it.
type SourceKey struct {
	Context string
	// Dot-separated GVR as in ParseGVR: "core.v1.pods".
	GVR string
	// Empty for all namespaces, and always empty for cluster-scoped kinds.
	Namespace string
	// Kubernetes field selector; empty for none. Internal consumers only.
	FieldSelector string
}

// Source keeps a set of objects current by writing them into a Sink: a
// reflector against the API server, or a virtual producer (Helm releases,
// port-forwards, the synthetic load generator).
type Source interface {
	// Run fills sink until ctx is cancelled. It reports health through
	// sink.SetStatus rather than returning errors; it returns only after ctx
	// is done, and never calls sink after returning.
	Run(ctx context.Context, sink Sink)
}

// SourceFactory builds the Source for a key. Stores call it on the first
// Acquire of a key; virtual and synthetic Sources are registered as factories.
type SourceFactory func(key SourceKey) (Source, error)

// Sink is the write side of a Store, used by Sources. Calls are made from one
// goroutine at a time per Store. Objects passed in are owned by the Store
// from then on (it strips and enriches them in place).
type Sink interface {
	// Replace sets the Store's contents to exactly objs: everything else is
	// deleted. The first Replace ends SYNCING. resourceVersion is the list's
	// version, opaque.
	Replace(objs []*unstructured.Unstructured, resourceVersion string)
	// Upsert adds or updates one object, keyed by UID.
	Upsert(obj *unstructured.Unstructured)
	// Delete removes one object by UID; unknown UIDs are ignored.
	Delete(uid string)
	// SetStatus publishes the Source's health.
	SetStatus(Status)
}

// Stores hands out shared Stores with reference counts (section 5.4).
type Stores interface {
	// Acquire returns the Store for key, starting its Source if it is not
	// running. release drops this reference; when none remain the Source
	// stops after the grace period unless the key is acquired again.
	// Acquire never waits for the API server: the Store may still be
	// SYNCING when it returns, and Source failures arrive as Status.
	Acquire(ctx context.Context, key SourceKey) (store Store, release func(), err error)
}

// Store is the server-side cache one Source fills: one Record per object.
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
	// slice.
	Subscribe(l StoreListener) (snapshot []*Record, cancel func())
	// Reproject recomputes the cells of uids from their stored objects, for
	// enrichers that read state outside the object (section 6.3). Unknown
	// UIDs are ignored; a rows-only Store recomputes on the next update.
	Reproject(uids []string)
}

// Projector turns objects into cells (section 6): Go enrichers, then CEL.
// The projection package implements it; Stores call it from their ingest
// workers, concurrently, for different objects.
type Projector interface {
	// Columns returns gvr's current column set. Every call returns the same
	// *ColumnSet until the set changes.
	Columns(gvr string) *ColumnSet
	// Project returns one Cell per cols.IDs entry, in order. It may mutate
	// obj (enrichers write into it), so a Store serialises the stored bytes
	// before calling it; those bytes stay free of enricher output.
	Project(gvr string, cols *ColumnSet, obj *unstructured.Unstructured) []Cell
	// OnColumnsChanged calls fn with the GVR whose column set changed; the
	// Store for it then backfills (section 6.3). fn must not block.
	OnColumnsChanged(fn func(gvr string)) (cancel func())
}

// StoreListener receives a Store's commits in commit order. Both methods run
// on the Store's writer goroutine and must return promptly without blocking.
// A listener that falls behind keeps a bounded set of changed UIDs and, past
// a threshold, discards it and re-reads the Store (section 7.5); the Store
// never waits for it.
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
	// Assigned by the Store: strictly increases each time this UID is
	// committed with any change visible to clients (cells, labels, object).
	// Sessions skip resending a row whose Version they already sent.
	Version     uint64
	Labels      map[string]string
	Annotations map[string]string
	OwnerUIDs   []string
	// Columns names the entries of Cells, by index.
	Columns *ColumnSet
	Cells   []Cell
	// Stripped object JSON (section 5.3), without klados enricher output.
	// Nil when the Store is in rows-only mode.
	Object []byte
}

// Cell returns the cell for id. ok is false when the Record's column set has
// no such id; callers send that as CellUnavailable.
func (r *Record) Cell(id string) (Cell, bool) {
	i, ok := r.Columns.Index(id)
	if !ok || i >= len(r.Cells) {
		return Cell{}, false
	}
	return r.Cells[i], true
}

// ColumnSet is the ordered list of cell ids a Store computes for its GVR
// (section 6.3). Shared by every Record computed against it; a change to the
// set (a plugin loads, a user column is added) makes a new ColumnSet with a
// higher Version and starts a backfill. Cell id syntax is documented on
// klados.v1.Cell.
type ColumnSet struct {
	Version uint64
	IDs     []string
	index   map[string]int
}

func NewColumnSet(version uint64, ids []string) *ColumnSet {
	index := make(map[string]int, len(ids))
	for i, id := range ids {
		index[id] = i
	}
	return &ColumnSet{Version: version, IDs: ids, index: index}
}

func (c *ColumnSet) Index(id string) (int, bool) {
	if c == nil {
		return 0, false
	}
	i, ok := c.index[id]
	return i, ok
}

// Status is the health of a Source, and of a View or ObjectWatch built on
// Sources (the worst of theirs, PARTIAL when some namespaces are forbidden).
type Status struct {
	State SourceState
	// Human-readable detail.
	Message string
	// Objects received so far while syncing.
	Synced int
	// When State was entered.
	Since time.Time
}

// SourceState mirrors klados.v1.SourceState; the values are equal.
type SourceState int32

const (
	StateUnspecified SourceState = iota
	StateSyncing
	StateLive
	StateRelisting
	StatePartial
	StateForbidden
	StateUnsupported
	StatePolling
	StateDisconnected
	StateTooLarge
	StateError
)

// Query is what a View indexes. Two Views are shared when their normalised
// Queries are equal; column ids are not part of a Query because Rows read
// cells straight from Records.
type Query struct {
	Context string
	GVR     string
	// Sorted and de-duplicated by Normalize; empty for all namespaces.
	Namespaces    []string
	FieldSelector string
	Filter        Filter
	Sort          Sort
}

// Normalize returns q with Namespaces sorted and de-duplicated, the form in
// which Views are shared.
func (q Query) Normalize() Query {
	ns := slices.Clone(q.Namespaces)
	slices.Sort(ns)
	q.Namespaces = slices.Compact(ns)
	return q
}

// Filter semantics are those of klados.v1.Filter.
type Filter struct {
	Terms []FilterTerm
	CEL   string
}

type FilterTerm struct {
	Field   FilterField
	Value   string
	Negated bool
}

// FilterField mirrors klados.v1.FilterTerm.Field; the values are equal.
type FilterField int32

const (
	FilterUnspecified FilterField = iota
	FilterName
	FilterNamespace
	FilterLabel
	FilterAnnotation
	FilterOwnerUID
)

// Sort orders a View; ordering rules are those of klados.v1.Sort. An empty
// ColumnID means namespace, then name, then UID.
type Sort struct {
	ColumnID   string
	Descending bool
}

// Views hands out shared Views with reference counts.
type Views interface {
	// Acquire returns the View for q (normalised), creating it and acquiring
	// its Stores if no View for q exists. release drops this reference.
	// Errors are *Error with CodeInvalidArgument for a bad query (GVR, CEL,
	// field selector), CodePermissionDenied, or CodeResourceExhausted.
	// Sessions call it on their own goroutine, so it must not wait for the
	// API server; a View that cannot sync reports it through Status.
	Acquire(ctx context.Context, q Query) (view View, release func(), err error)
}

// View is one Query's ordered index over its Stores (section 6.8). Safe for
// concurrent use; every method reads one consistent version.
type View interface {
	// Version strictly increases whenever the View applies a Store batch or
	// recomputes; equal versions mean identical results.
	Version() uint64
	Status() Status
	// Window returns a slice of the current order. See WindowRequest.
	Window(req WindowRequest) WindowResult
	// Keys returns the identities of rows [offset, offset+limit) in order
	// (limit 0 means to the end), all from one version.
	Keys(offset, limit int) (keys []ObjectKey, total int, version uint64)
	// Get returns the Record for uid if it currently matches the View, or
	// nil.
	Get(uid string) *Record
	// Facets counts over the View's scope, ignoring its filter. Results
	// follow klados.v1.FacetResult ordering, one per request.
	Facets(reqs []FacetRequest) []FacetResult
	// Subscribe calls fn after Version or Status changes. Calls may be
	// coalesced; fn must not block.
	Subscribe(fn func()) (cancel func())
}

// WindowRequest asks for rows [Offset, Offset+Limit) of the order, or, when
// anchored, for the window that keeps an anchor row in place.
//
// Anchors are tried in order; the first one whose UID is in the order at
// index a positions the window at max(0, a-Pos). Pos is the row's position
// relative to the window start (it can be negative or beyond Limit for
// neighbours). Sessions pass the requested anchor first, then its neighbours
// from the last window they sent, so a deleted anchor falls back to the
// nearest survivor. With no anchor present the window starts at Offset.
// The window is not clamped to the end: a window past the end returns fewer
// rows.
type WindowRequest struct {
	Offset  int
	Limit   int
	Anchors []Anchor
}

type Anchor struct {
	UID string
	Pos int
}

type WindowResult struct {
	Version uint64
	Total   int
	Offset  int
	// Records in order, at most Limit.
	Records []*Record
	// The anchor actually used; empty when unanchored.
	AnchorUID string
}

type ObjectKey struct {
	UID       string
	Namespace string
	Name      string
}

// FacetKind mirrors klados.v1.FacetRequest.Kind; the values are equal.
type FacetKind int32

const (
	FacetUnspecified FacetKind = iota
	FacetLabelKey
	FacetLabelValue
	FacetAnnotationKey
	FacetAnnotationValue
	FacetNamespace
)

type FacetRequest struct {
	Kind FacetKind
	// Label or annotation key, for the *Value kinds.
	Key string
	// Case-insensitive prefix of the value.
	Prefix string
	// Values to return; always > 0 (Sessions apply the default).
	Limit int
}

type FacetResult struct {
	Kind      FacetKind
	Key       string
	Values    []FacetValue
	Truncated bool
}

type FacetValue struct {
	Value string
	Count int
}

// ObjectRef names one object by name (section 9). A watch follows the name:
// if the object is deleted and recreated, the Record's UID changes.
type ObjectRef struct {
	Context   string
	GVR       string
	Namespace string
	Name      string
}

// Objects serves single-object watches from Stores, starting a
// single-object Source when no warm Store covers the object.
type Objects interface {
	// Watch must not wait for the API server, like Views.Acquire.
	Watch(ctx context.Context, ref ObjectRef) (watch ObjectWatch, release func(), err error)
}

type ObjectWatch interface {
	// Current returns the object's Record (nil while syncing or when it does
	// not exist) and the health of the Source serving it.
	Current() (*Record, Status)
	// Subscribe calls fn after Current changes. Calls may be coalesced; fn
	// must not block.
	Subscribe(fn func()) (cancel func())
}

// Topics is the in-process bus for small UI events (section 9).
type Topics interface {
	// Subscribe delivers every event published on one of names after
	// Subscribe returns, in publish order, to fn. fn must not block.
	Subscribe(names []string, fn func(TopicEvent)) (cancel func())
}

type TopicEvent struct {
	Name string
	// The payload marshalled as JSON; nil for nil payloads.
	Payload []byte
}

// Backend is everything a Session serves. A nil member makes the Session
// refuse that subscription kind with CodeUnimplemented.
type Backend struct {
	Views   Views
	Objects Objects
	Topics  Topics
}
