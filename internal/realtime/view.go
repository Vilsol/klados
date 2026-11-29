package realtime

import (
	"context"
	"time"
)

// Status is the health of a Source, and of a View or ObjectWatch built on
// Sources.
type Status struct {
	State SourceState
	// Human-readable detail.
	Message string
	// Objects received so far while syncing.
	Synced int
	// Progress of a Store's open snapshot (a first load or a relist), set
	// by the Store on every status it publishes while one is open: Loaded is
	// how many distinct objects the snapshot has delivered so far, all of
	// them committed when the status arrives; Expected is how many the
	// server announced in all, 0 when not known, and never below Loaded when
	// known. Both are 0 when no snapshot is open. A Source sets Expected and
	// leaves Loaded to the Store (see Sink.SetStatus).
	Loaded   int64
	Expected int64
	// When State was entered.
	Since time.Time
}

// SourceState mirrors klados.v1.SourceState; the values are equal (checked by
// a test). Which states recover on their own:
//   - Syncing, Relisting, Polling, Disconnected: the Source works towards
//     Live; Disconnected recovers when the cluster reconnects.
//   - Forbidden: retried when permissions refresh (ClusterInfo.OnChange) or
//     the cluster reconnects; a cluster-wide 403 also re-resolves Coverage.
//   - TooLarge: retried when the cache budget frees memory.
//   - Unsupported: re-resolved when discovery changes.
//   - Error: the Source retries with backoff.
//   - InvalidQuery: only a new query (UpdateView) can fix it.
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
	StateInvalidQuery
)

var stateRank = map[SourceState]int{
	StateLive:         0,
	StatePartial:      1,
	StatePolling:      2,
	StateSyncing:      3,
	StateRelisting:    4,
	StateError:        5,
	StateTooLarge:     6,
	StateUnsupported:  7,
	StateForbidden:    8,
	StateDisconnected: 9,
	StateInvalidQuery: 10,
	StateUnspecified:  11,
}

// Worst returns the state a View over several Sources reports (section 7.6).
func Worst(a, b SourceState) SourceState {
	if stateRank[b] > stateRank[a] {
		return b
	}
	return a
}

// Query is what a View indexes. Column ids are not part of it: Rows read
// cells straight from Records, so Sessions showing different columns share a
// View.
type Query struct {
	Scope
	Filter Filter
	Sort   Sort
}

// Filter semantics are those of klados.v1.Filter.
type Filter struct {
	Terms []FilterTerm
	// Evaluated as the derived cell CELCellID(CEL), required from the
	// Projector; never by decoding stored objects per query.
	CEL string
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

// Sort orders a View; ordering rules are those of klados.v1.Sort, applied to
// the cell SortCellID(ColumnID). An empty ColumnID means namespace, then
// name, then UID.
type Sort struct {
	ColumnID   string
	Descending bool
}

// Views hands out shared Views with reference counts.
type Views interface {
	// Acquire returns the View for q, creating it if none exists. Views are
	// shared by (Stores.Normalize(q.Scope), Filter, Sort). release drops this
	// reference. Errors only with CodeInvalidArgument (package rule 8): a
	// CEL filter that does not compile, a forbidden scope, a kind the budget
	// refuses all give a View whose Status says so, with zero rows.
	Acquire(ctx context.Context, q Query) (view View, release func(), err error)
}

// View is one Query's ordered index over the Stores of its Coverage (section
// 6.8). Safe for concurrent use; every method reads one consistent version.
// A View applies Store changes on its own goroutine (package rule 2), so a
// full re-sort never delays ingest, and costs O(changed rows × log n) per
// batch, not O(n), except on a query or Coverage change or a burst past
// about 2% of its rows.
//
// It requires SortCellID(Sort.ColumnID) and, with a CEL filter,
// CELCellID(Filter.CEL) from the Projector for its lifetime. For a declared
// column the sort cell already exists (see Projector), so a sort change
// costs one re-sort and no backfill. While those
// cells are CellPending (a backfill is running), the Record counts as not
// matching the filter and sorts last, and the View reports StateSyncing with
// a message until none are pending. Filter terms run on Record fields; the
// filter's namespaces include Coverage.Filter.
type View interface {
	// Version increases only when the View's result changes: the order, the
	// total, or any matching Record. Batches that touch no matching Record
	// (another namespace of a shared cluster-wide Store) leave it alone.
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
	// Facets counts over the View's Coverage (including Coverage.Filter),
	// ignoring its own filter. Results follow klados.v1.FacetResult
	// ordering, one per request.
	Facets(reqs []FacetRequest) []FacetResult
	// Subscribe calls fn after Version or Status changes, and only then.
	// Calls may be coalesced.
	Subscribe(fn func()) (cancel func())
}

// WindowRequest asks for rows [Offset, Offset+Limit) of the order, or, when
// anchored, for the window that keeps an anchor row in place.
//
// Anchors are tried in order; the first one whose UID is in the order at
// index a positions the window at max(0, a-Pos). Pos is the row's position
// relative to the window start (negative or beyond Limit for neighbours).
// Sessions pass the requested anchor first, then its neighbours from the
// last window they sent by increasing distance (next, previous, second
// next, ...), so a deleted anchor falls back to the nearest survivor. With
// no anchor present the window starts at Offset. The window is not clamped
// to the end: a window past the end returns fewer rows.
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
