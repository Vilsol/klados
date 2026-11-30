// Package realtime holds the contracts between the parts of the realtime
// list engine (docs/REALTIME_REDESIGN.md, sections 5 to 7 and 19):
//
//	Source --(Sink)--> Store --(StoreListener)--> View --------> Session --> client
//	                   |   \------------------------> ObjectWatch --/
//	                   Projector (cells, per object at ingest and backfill)
//
// Ownership: Stores, Coverage (scope resolution), Store, Sink, Sources and
// Objects belong to the store side (internal/realtime/store, task 3);
// Projector, Views and View to the projection side (internal/realtime/projection
// and internal/realtime/view, task 4); the Session (internal/realtime/session)
// reaches everything through Backend. internal/realtime/realtimetest holds
// reference implementations, scripted fakes and the conformance suites every
// implementation must pass (RunStoresConformance, RunViewsConformance,
// RunObjectsConformance).
//
// Rules every implementation follows. The conformance suites check them.
//
//  1. A *Record is immutable once published. An update publishes a new
//     *Record; holders of the old one keep a consistent value.
//  2. Callbacks (StoreListener, and the fn passed to any Subscribe or On*
//     method) run on the publisher's goroutine and must return promptly. A
//     callback may take only a private lock of its own that is never held
//     across slow work (append to a pending set, signal, return). It must
//     not wait for another goroutine, and it must not take a lock that is
//     held while calling into the publisher. A View's OnChanges therefore
//     never takes its index lock; it queues the changes for the View's own
//     goroutine.
//  3. Publishers call callbacks without holding any lock their own methods
//     take, so a callback may call the publisher's read methods (Store.Get,
//     GetByName, Status; View.Version, Status; Coverage.Current;
//     ObjectWatch.Current) and its own cancel function.
//  4. For one publisher, callbacks run one at a time, in publish order.
//     Different publishers may call concurrently.
//  5. A cancel function is idempotent, never waits for a running callback,
//     and may be called from inside one. A delivery that began before
//     cancel returned may still call the callback once afterwards (it had
//     already picked its subscribers); no delivery that begins after cancel
//     returns calls it. Consumers tolerate that one late call, for example
//     by checking a flag of their own before using state they free.
//  6. The ctx passed to Acquire, AcquireScope and Watch carries the logger
//     and nothing else: cancelling it releases nothing, and shared Sources
//     never run on it. release ends the reference and is idempotent.
//  7. Nothing a Session calls waits for the API server. Sessions call
//     Views.Acquire and Objects.Watch on their own goroutine; failures that
//     depend on the cluster surface later, as Status.
//  8. Failures are Status, not errors, unless retrying the same call can
//     never succeed. Acquire-style calls return an *Error only with
//     CodeInvalidArgument (malformed GVR, a field selector that is not
//     allowed). Permissions, budget, missing kinds, API errors and queries
//     that do not compile are states (StateForbidden, StateTooLarge,
//     StateUnsupported, StateError, StateInvalidQuery): the subscription
//     stays open with zero rows and recovers by itself or on the next query
//     change. See SourceState.
//
// # Load plans
//
// A Store loads its key by a LoadPlan (section 22, plan.go): steps, each a
// list-and-watch with its own Source and Sink, and optionally a first sweep
// of metadata run before them. RunLoadPlanStoresConformance,
// RunLoadPlanViewsConformance, RunPartialProjectorConformance and the
// load-plan case of RunObjectsConformance check the rules below. Terms:
//
//   - An entry is the Record one step built for one UID. A Store keeps one
//     entry per step that holds the UID (normally one).
//   - The visible Record of a UID is the one Get, GetByName, Subscribe and
//     listeners see: the entry Visible chooses. Every other entry is
//     internal. When the visible Record changes (another entry wins, or the
//     winning entry changes), listeners get an ordinary Change, and its New
//     always has a Version above every Version published for that UID
//     before: an entry that becomes visible again is republished as a copy
//     with a fresh NextVersion. No visible entry left is a delete.
//   - Pending and Loaded are Details (plan.go). A pending cell is
//     CellPending: its value waits for a later step. Unavailable is
//     CellUnavailable: no step will compute it. Details are the full
//     sweep's progress while a first sweep (or retiring steps) holds rows.
//   - A step is done when StepDone holds for its last status. Retired: the
//     first sweep's (or a replaced plan's) Sources are stopped and their
//     entries dropped.
//   - A View has settled once it applied its sort (Settles; it never
//     returns to arrival order).
//
// Which Stores have a plan. A Store whose key has a field selector
// (single-object Stores, the events tab) always uses DefaultPlan and never
// calls LoadPlans; so does a Store whose Stores implementation has no
// LoadPlans. Every other Store asks LoadPlans.Plan when it starts and after
// LoadPlans.OnChange for its context, and validates the answer
// (ValidatePlan; DefaultPlan when it fails). A Store with DefaultPlan
// behaves exactly as before plans: one Source from SourceFactory(key,
// DefaultPlan().Steps[0]), Details always zero.
//
// Sink rules hold per step. BeginReplace, EndReplace, the unchanged
// resourceVersion shortcut, the progress of Status.Loaded and the ordering
// rules of Sink concern that step's entries only: a step's EndReplace
// deletes only that step's entries the snapshot did not deliver; its Delete
// removes only its own entry; an Upsert whose resourceVersion equals that
// step's entry is skipped, so a full object with the resourceVersion of
// another step's metadata entry is always committed (an upgrade). A
// status a step sets is reported once that step's earlier calls are
// committed.
//
// Deletes. Sink.Delete(uid, rv) with a resourceVersion that parses records
// a tombstone of the UID at the highest such rv. While it exists, every
// entry of the UID whose resourceVersion is below it is hidden, also one
// committed later (a lagging step delivering an older state of a deleted
// object). A tombstone is dropped once no entry of its UID remains and
// either the Store has a single step (no first sweep, no retiring steps) or
// every other running step's watermark (the highest resourceVersion it has
// delivered: list resourceVersions of EndReplace, objects' and deletes';
// steps not started yet do not count) has reached it; and when the Store
// stops. EndReplace's diff and a Delete
// with an empty or unparsable rv record none.
//
// Names. An object whose (namespace, name) belongs to another visible UID
// replaces it (Sink.Upsert) when both come from the same step, or when the
// two winning entries' resourceVersions do not both parse. Across steps the
// newer resourceVersion wins: every entry of the losing UID is dropped in
// the same commit and a tombstone at the winner's resourceVersion is
// recorded for it.
//
// Order of steps. Without First, every step of Steps starts when the Store
// starts. With First, First starts alone; when it is done, the metadata
// steps of Steps start, and the full steps start too unless the plan waits
// for demand (FullSweepOnDemand, or FullSweepAuto with more than
// AutoFullSweepLimit visible Records at that moment). Waiting full steps
// start on the first Store.Upgrade after First is done (an earlier Upgrade
// is remembered), once; the two sweeps never list at the same time. A
// started step runs until the Store stops, is re-planned without it, or
// retires it.
//
// Retirement. When every step of Steps is done (also the waiting ones: an
// on-demand plan never retires before demand), the Store stops First's
// Source and the retiring steps' Sources and drops their entries in one
// commit, except entries of a UID no step of Steps holds whose
// resourceVersion is above some step's watermark (created after that
// step's list, its watch about to deliver it). Those are kept, frozen, until
// a step delivers the UID, every step's watermark reaches them, or
// RetireTimeout passes, then dropped. Entries whose resourceVersion does
// not parse are never kept. After retirement Details are zero.
//
// Re-planning. After LoadPlans.OnChange, a Store whose new plan differs
// keeps each running step of Steps that the new plan also has (LoadStep.Equal:
// same Source, entries and state) and keeps First when both plans have one.
// Every other running step, and First when the new plan has none, becomes
// RoleRetiring: still running, its entries still shown by the Visible
// order, retired by the rule above against the new Steps. A re-plan never
// starts a first sweep (a Store that has loaded gains nothing from one), and
// a started full step is never stopped for FullSweepOnDemand. Steps of the
// new plan start by the order of steps above. No row disappears because a
// setting changed.
//
// A refused step. A step whose Source reports StateInvalidQuery (the API
// server answered 400: a field it cannot select on) is stopped and the
// Store re-plans with DefaultPlan().Steps in place of the plan's Steps,
// First and FullSweep kept; it keeps that fallback until it stops, whatever
// OnChange brings. A refused First is dropped (FullSweep with it). With
// DefaultPlan the status passes through as any other.
//
// Status. With First, a Store reports First's status (State, Message,
// Synced, Loaded, Expected), so LIVE means every row is there, possibly as a
// metadata Record, and Lookup, LoadComplete and the syncing progress keep
// their meaning. Without First but with retiring steps, it reports
// CombineSteps over the retiring steps. Otherwise CombineSteps over Steps.
// Details are computed at every commit (Status() is exact). A status
// delivered to listeners never overtakes the changes it describes, and when
// the Store's committer is idle the last status delivered equals Status():
// a Store may coalesce Details-only changes over several batches, but a
// change of Details.OnDemand, and Pending reaching 0, are delivered after
// the batch that caused them.
//
// Projection. A Record built by a metadata step has MetadataOnly set and
// its cells come from Project with that step's Partial (PartialFor, Upgrades
// for First only); Go enrichers run on it as on any object. Backfills and
// reprojection use the Partial of the step that built the entry. Rows-only
// mode keeps no object bytes for either fidelity; MetadataOnly stays set.
//
// Eviction, relists and reconnects need nothing new: a Store stops all its
// steps when it stops and starts from LoadPlans.Plan when it starts again;
// each step is an ordinary Source with its own resourceVersion, relists and
// 410 handling, reconciling only its own entries.
package realtime

import "sync/atomic"

// MaxClientMessageBytes is the largest ClientMessage a Session accepts
// (section 7.7). The transport enforces it; Welcome advertises it.
const MaxClientMessageBytes = 1 << 20

var version atomic.Uint64

// NextVersion returns a process-wide, strictly increasing Record version.
// Stores take every Record.Version from it, so a version identifies one
// committed state of one object across Stores, evictions and relists.
func NextVersion() uint64 { return version.Add(1) }

// Backend is everything a Session serves. A nil member makes the Session
// refuse that subscription kind with CodeUnimplemented.
type Backend struct {
	Views   Views
	Objects Objects
	Topics  Topics
	// Optional; Welcome lists "object_stream" when set.
	ObjectStreams ObjectStreams
}
