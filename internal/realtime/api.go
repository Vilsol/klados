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
// RunLoadPlanViewsConformance, RunPartialProjectorConformance and
// RunLoadPlanObjectsConformance check the rules below. Terms:
//
//   - An entry is the Record one step built for one UID. A Store keeps one
//     entry per step that holds the UID (normally one). The first sweep
//     keeps none for a UID a step of Steps holds with an entry no tombstone
//     hides: such a step entry, once committed, removes the first sweep's,
//     and the first sweep's later commits of that UID are dropped. Its entry
//     could not be shown while the step holds the UID, and when the step
//     lets the UID go (a delete, or a relist without it) the object is gone
//     or moved, so its older metadata must not be shown again. This keeps
//     the two sweeps' overlap no larger than the steady state.
//   - The visible Record of a UID is the one Get, GetByName, Subscribe and
//     listeners see: the entry Visible chooses. Every other entry is
//     internal. When the visible Record changes (another entry wins, or the
//     winning entry changes), listeners get an ordinary Change, and its New
//     always has a Version above every Version published for that UID
//     before: an entry that becomes visible again is republished as a copy
//     with a fresh NextVersion. No visible entry left is a delete.
//   - Pending and Loaded are Details (plan.go): the full sweep's progress
//     while a first sweep holds rows. A pending cell is CellPending: its
//     value waits for a later step. Unavailable is CellUnavailable: no step
//     will compute it.
//   - A step is done when StepDone holds for its last status; it has loaded
//     when its last status is LIVE, POLLING or RELISTING. Retired: the first
//     sweep's Source is stopped and its entries dropped.
//   - Restart: the Store stops every step, drops every entry and tombstone in
//     one commit, and starts again by the given plan, SYNCING, as if it had
//     just been acquired: its budget mode (rows-only, TOO_LARGE) is decided
//     again, since the entries it was counted for are gone. Only a demand
//     (Upgrade) survives a restart. Every listener sees each visible Record
//     deleted, also of objects that still exist, and added again by the
//     relist: object watches served from the Store and plugin k8s.watch
//     streams included. Restarts are rare (a change of a started Store's
//     steps, a refused step, an unparsable resourceVersion).
//   - A View has settled once it applied its sort (Settles; it never
//     returns to arrival order).
//
// The cross-object comparisons below (tombstones against other steps'
// entries and watermarks, names across steps, retirement) compare
// resourceVersions of different objects, which is valid only for etcd
// revisions (core kinds and CRDs). A Store with more than one step (a first
// sweep, or several Steps) that is handed an object whose resourceVersion
// does not parse as an unsigned integer restarts by DefaultPlan instead of
// committing it, and keeps that plan until it stops.
//
// Which Stores have a plan. A Store whose key has a field selector
// (single-object Stores, the events tab) always uses DefaultPlan and never
// calls LoadPlans; so does a Store whose Stores implementation has no
// LoadPlans. Every other Store asks LoadPlans.Plan when it starts, and
// validates the answer (ValidatePlan; DefaultPlan when it fails). A Store
// with DefaultPlan behaves exactly as before plans: one Source from
// SourceFactory(key, DefaultPlan().Steps[0]), Details always zero. A plan
// whose only step is a metadata step (no First) is valid: the whole kind as
// metadata Records.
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
// either the Store has a single step (no first sweep, no entries kept from
// it), every other running step's watermark has reached it, or it was
// recorded RetireTimeout ago or longer and no running step whose watermark
// is below it has a snapshot open (a watching step lags another by less,
// the assumption retirement makes too; a list delivers states from its
// start however long it runs; a snapshot is open from BeginReplace to
// EndReplace or to a status other than SYNCING or RELISTING, since a list
// that failed is retried from after the delete), and when the Store stops
// or restarts. A
// step's watermark is the highest resourceVersion
// it has delivered: list resourceVersions of EndReplace, objects' and
// deletes' (there is no bookmark path; steps not started yet do not count).
// So with several steps a tombstone waits until every other step has
// delivered something newer, or for RetireTimeout and the end of the lists
// below it: at most one per UID deleted within the last RetireTimeout (or
// during a list still running), also while a step is quiet for good (the
// Helm step of the Secrets plan). EndReplace's diff
// and a Delete with an empty or unparsable rv record none.
//
// Names. An object whose (namespace, name) belongs to another visible UID
// replaces it (Sink.Upsert) when both winning entries come from the same
// step. Across steps the newer resourceVersion wins. Either way every entry
// of the losing UID is dropped in the same commit and a tombstone at the
// winner's resourceVersion is recorded for it (with one step it is dropped
// at once, as above).
//
// Order of steps. Without First, every step of Steps starts when the Store
// starts. With First, First starts alone; once it has loaded, the metadata
// steps of Steps start, and the full steps start too unless the plan waits
// for demand (FullSweepOnDemand, or FullSweepAuto with more than
// AutoFullSweepLimit visible Records at that moment). A First that cannot
// load (FORBIDDEN, UNSUPPORTED) starts nothing: it is the Store's status and
// recovers like any Source. Waiting full steps start on the first
// Store.Upgrade after First has loaded (an earlier Upgrade is remembered),
// once; the two sweeps never list at the same time. A started step runs
// until the Store stops or restarts.
//
// Retirement. When every step of Steps is done (also the waiting ones: an
// on-demand plan never retires before demand), the Store stops First's
// Source and drops its entries in one commit, except entries of a UID no
// step of Steps holds whose resourceVersion is above some step's watermark
// (created after that step's list, its watch about to deliver it). Those
// are kept, frozen, until a step delivers the UID, every step's watermark
// reaches them, or RetireTimeout passes, then dropped. After retirement
// Details are zero; a kept entry's cells stay as they are (PENDING) until
// it goes.
//
// Plan changes. A Store keeps the plan it started with. After
// LoadPlans.OnChange for its context it asks Plan again: when the new
// plan's Steps differ (LoadStep.Equal, in order; a descriptor change), it
// restarts by the new plan, one relist; otherwise, when its full steps wait
// for demand and the new plan has no First or FullSweepAlways (metadata
// first turned off, or "always" chosen), it upgrades itself. Nothing else
// changes for a started Store: settings apply to Stores started afterwards.
//
// A refused step. A step whose Source reports StateInvalidQuery (the API
// server answered 400: a field it cannot select on) makes a Store whose
// plan is not DefaultPlan restart by DefaultPlan, and keep it until it
// stops, whatever OnChange brings; a step that had loaded and is refused on
// a relist does the same, its rows relisted. With DefaultPlan the status
// passes through as any other. A fallback is not remembered past the
// Store's life: after it stops (grace, eviction) each cold load repeats the
// refused request, or the first unparsable object, once before falling
// back.
//
// Status. With First, a Store reports First's status (State, Message,
// Synced, Loaded, Expected), so LIVE means every row is there, possibly as a
// metadata Record, and Lookup, LoadComplete and the syncing progress keep
// their meaning; how the steps of Steps fare is Details.State and Message.
// Otherwise CombineSteps over Steps. Details are computed at every commit
// (Status() is exact). A status delivered to listeners never overtakes the
// changes it describes (every change it counts was delivered before it), and
// when the Store's committer is idle the last status delivered equals
// Status(): a Store may coalesce Details-only changes over several batches,
// but changes of Details.OnDemand or Details.State, and Pending reaching 0,
// are delivered after the batch that caused them.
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
	// Optional; Welcome lists "panels" and Panels.Versions when set.
	Panels Panels
}
