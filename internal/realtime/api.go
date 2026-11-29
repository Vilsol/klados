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
