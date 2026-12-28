package realtime

import (
	"context"
	"time"
)

// Status is the health of a Source, and of a View or ObjectWatch built on
// Sources.
type Status struct {
	State SourceState
	// Human-readable detail. Of a live Store, that objects are missing in it.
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
	// Progress of the full sweep under a first sweep (load plans): a Store's
	// own, a View's DetailsProgress over its Stores. Zero without a plan.
	Details Details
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

// LoadComplete reports whether the first load of a View over cov, whose
// Stores last reported stores (one per cov.Stores entry), has completed:
// the Coverage has Stores and no state of its own, every Store has loaded
// (Live, Polling, Relisting) or cannot load until something changes
// (Forbidden, Unsupported, TooLarge), and at least one has loaded. Syncing,
// Error and Disconnected Stores are still loading: they retry.
func LoadComplete(cov CoverageState, stores []Status) bool {
	if cov.Status.State != StateUnspecified || len(stores) == 0 {
		return false
	}
	loaded := false
	for _, s := range stores {
		switch s.State {
		case StateLive, StatePolling, StateRelisting:
			loaded = true
		case StateForbidden, StateUnsupported, StateTooLarge:
		default:
			return false
		}
	}
	return loaded
}

// LoadProgress sums the progress of a View's Stores: Expected is 0 when a
// Store that is still loading does not know its own. A Store reports no
// progress once its snapshot closed (Status.Loaded); last, when not nil,
// holds per Store the last status that had progress (see KeepProgress), and
// such a Store counts as complete at that size.
func LoadProgress(stores, last []Status) (loaded, expected int64) {
	known := true
	for i, s := range stores {
		loading := s.State == StateSyncing || s.State == StateUnspecified || s.State == StateError || s.State == StateDisconnected
		if s.Loaded == 0 && s.Expected == 0 && !loading && i < len(last) {
			loaded += last[i].Loaded
			expected += last[i].Loaded
			continue
		}
		loaded += s.Loaded
		expected += s.Expected
		if s.Expected == 0 && loading {
			known = false
		}
	}
	if !known {
		expected = 0
	}
	return loaded, expected
}

// KeepProgress updates *last with s when s carries progress.
func KeepProgress(last *Status, s Status) {
	if s.Loaded > 0 || s.Expected > 0 {
		*last = s
	}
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
	// FilterCell: a cell id, and the values (Cell.FacetValue) of which the
	// cell is one.
	Key    string
	Values []string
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
	FilterCell
)

// Sort orders a View; ordering rules are those of klados.v1.Sort, applied to
// the cell SortCellID(ColumnID). An empty ColumnID means namespace, then
// name, then UID. So does a column of Outside where the values are equal, or
// none is known: those come last in both directions.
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
// CELCellID(Filter.CEL), and the cells of that kind which FilterCell terms name,
// from the Projector for its lifetime. For a declared
// column the sort cell already exists (see Projector), so a sort change
// costs one re-sort and no backfill. While those
// cells are CellPending (a backfill is running), the Record counts as not
// matching the filter and sorts last, and the View reports StateSyncing with
// a message until none are pending. Filter terms run on Record fields; the
// filter's namespaces include Coverage.Filter.
//
// Status follows each Store's statuses in the order the Store delivered them
// with its batches (StoreListener): the View reports a Store's state only
// once it has applied every batch that Store committed before it, so a Live
// View already holds the rows that made its Stores Live. Loaded and Expected
// are LoadProgress over the Stores.
//
// Provisional order (section 6.8): until the first load completes
// (LoadComplete over the Coverage and its Stores' statuses), rows are in
// arrival order, whatever Sort says. The Records the View holds when it
// binds come first, in commit order (Record.Version, see Store.Subscribe),
// which is the order a View that saw them arrive shows while none of them
// has changed since; every Record the View
// sees for the first time after that goes after all of them, in the order
// its Stores delivered them (interleaved as delivered when several Stores
// feed it). A Record keeps its place while it changes; one that leaves
// closes its gap. New rows therefore only ever land below every row already
// in the order. When the first load completes, Sort is applied once, in the
// same Version that clears WindowResult.Provisional, and the View never
// returns to arrival order: later relists, Coverage changes and Store
// restarts move rows by Sort. A View whose Stores have all loaded when it is
// created (a second window on a warm list, a new sort or filter over warm
// Stores) is in Sort order from its first Version. A sort or filter change
// during the load is a View of its own and follows the same rules.
//
// Load plans (section 22.7). "The first load completes" above means Settles
// over the Coverage, the Stores' delivered statuses and the number of
// matching Records whose sort cell is CellPending while Record.MetadataOnly
// (pending for details), maintained incrementally. So a sort on a column
// metadata provides (the default, Age) applies when the metadata sweep
// ends, and full Records then fill cells in place; a sort on a detail column
// stays in arrival order until the Stores' details end, then applies once.
// A metadata Record replaced by a full one is a change, not an arrival: it
// keeps its place in arrival order. A View created while details load binds
// in arrival order when Settles is false for it, by the same rule. Under
// FullSweepOnDemand a detail sort demands the details (below) and waits for
// them like any other. After the sort is applied, Records whose sort cell is
// still pending (entries a retirement kept, rows that arrive later) sort
// last.
//
// Cells pending for details are not a backfill: a sort cell pending for
// details leaves the state alone (LIVE stays LIVE, only Provisional says the
// order waits); a CEL filter cell pending for details makes the Record not
// match and the View report StateSyncing, with a message saying the filter
// waits for details and Details progress, until none are pending. Status
// Details is DetailsProgress over the Stores' delivered statuses.
//
// Demand (section 22.9): while a sort or CEL cell is pending for details and
// a Store reports Details.OnDemand, the View calls that Store's Upgrade (at
// least once; Upgrade is idempotent). After View.Upgrade, or after such
// demand, the View also upgrades every Store a later Coverage change binds.
// A FilterCell term is as a CEL filter here and above; counting a cell
// (Facets, Sums) is no demand: what waits for details is counted as pending.
// Columns of any kind count, plugin columns too: "not demand" in section
// 22.9 means rendering them, not sorting or filtering by them. The View
// logs why it upgraded (rt.view.upgrade reason=sort|filter|button|export);
// Stores do not know the reason.
//
// A sort by a column of Outside (section 23) waits for the first Reading as
// one by a detail column waits for details: arrival order until then, but only
// once, and an error ends the wait, too. From then on the order changes with
// each Reading, and between two of them only as objects come and go. The View
// asks while somebody holds it, and once the last Reading was looked at
// (Window).
type View interface {
	// Version increases only when the View's result changes: the order, the
	// total, or any matching Record. Batches that touch no matching Record
	// (another namespace of a shared cluster-wide Store) leave it alone.
	// A change of the kind's column set increases it too: the same Records
	// may show other cells (Record.Cell).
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
	// ignoring its own filter; FacetCell over the rows that pass the filter,
	// its FilterCell terms on that cell apart. What is counted of rows that
	// the View has not may change without a new Version. Results follow
	// klados.v1.FacetResult ordering, one per request.
	//
	// The first request of a facet or a sum scans the rows once. From then on
	// the View keeps it current at a cost per change, until nobody has asked
	// for it for a while; what nobody asked for costs nothing. Cells count as
	// Record.OwnCell has them, those the Store is about to compute again as
	// pending.
	Facets(reqs []FacetRequest) []FacetResult
	// Sums adds up cells over the View's rows, one result per request.
	Sums(reqs []SumRequest) []SumResult
	// Subscribe calls fn after Version or Status changes, and only then.
	// Calls may be coalesced.
	Subscribe(fn func()) (cancel func())
	// Upgrade calls Store.Upgrade on every Store of the View's Coverage, now
	// and on every Store a later Coverage change binds, for the View's
	// lifetime ("Load details", an export). Never blocks; idempotent.
	Upgrade()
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
	// Provisional is set while the order is arrival order and may differ
	// from Sort (see View). False means Records are in Sort order: arrival
	// order that happens to equal Sort (already sorted arrivals, such as the
	// default sort over one Store) is not provisional. A sort cell pending
	// for details is not a value yet, so while the View waits for details
	// (Settles false with such cells) it is provisional whatever the order;
	// so it is before the first Reading of a sort by a column of Outside.
	Provisional bool
	// Reading is what the rows are sorted by, for a column of Outside, nil
	// for any other. Trouble is why the last question got none; the rows are
	// sorted by the Reading before it then, or by name if there was none.
	Reading *Reading
	Trouble string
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
	FacetCell

	// FacetItems is FacetCell over the View's rows, all of its filter included,
	// where a list counts under each of its items, as often as it has it: for
	// the host's own templates, and no part of the protocol.
	FacetItems FacetKind = -1
)

type FacetRequest struct {
	Kind FacetKind
	// Label or annotation key, for the *Value kinds; the cell id, for
	// FacetCell.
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
	// FacetCell and FacetItems: the rows counted, and those of them in no
	// value's count, but for empty lists. Counted is the sum of the counts of
	// all values, also of those past Limit.
	Rows    int
	Rest    FacetRest
	Counted int
}

// FacetRest is klados.v1.FacetRest.
type FacetRest struct {
	Pending, Unavailable, Error, Other int
}

// MaxFacetValues is how many distinct values of a cell a View counts; past
// it the rows with a value are FacetRest.Other.
const MaxFacetValues = 10_000

// SumRequest asks for the sum of the cell with the id Key; with By, the id of
// another cell, for one of the rows of each of its values, the largest Limit.
type SumRequest struct {
	Key, By string
	Limit   int
}

// SumResult is the sum of a cell over the rows of a View. It is exact: it
// depends on the rows alone and not on how they came to be, and only a sum
// of doubles is rounded, once, at the end.
type SumResult struct {
	// Nothing with By. CellInt; CellString, a quantity ("1500m", "3Gi"), when one of the
	// cells was one, or for whole numbers past int64; CellDouble when one of
	// them was a double.
	Value Cell
	Rows  int
	// The rows left out. Other: the cell is no number. A null or empty cell
	// is nothing to add, and not left out. With By also when that has no value
	// to group by, or MaxFacetValues of them are there.
	Rest FacetRest
	// With By: the largest first, then by Value.
	Groups    []SumGroup
	Truncated bool
}

type SumGroup struct {
	Value string
	Sum   Cell
}

type FacetValue struct {
	Value string
	Count int
}
