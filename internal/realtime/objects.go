package realtime

import "context"

// ObjectRef names one object by name (section 9). A watch follows the name:
// if the object is deleted and recreated, the Record's UID changes.
type ObjectRef struct {
	Context   string
	GVR       string
	Namespace string
	Name      string
}

// Objects serves single-object watches (drawer, detail page, terminal); the
// store side implements it. Which Store serves a watch (section 9.2):
//
//   - The covering Store is the cluster-wide Store of the object's kind, else
//     the Store of its namespace, both without field selector, if one exists
//     (referenced or in its grace period: Stores.AcquireExisting), in any
//     state but FORBIDDEN and TOO_LARGE. Watch never starts one. It holds a
//     reference to it for the watch's lifetime, and lets it go for good when
//     it turns FORBIDDEN or TOO_LARGE (it then holds nothing).
//   - The covering Store serves the object whenever it holds a Record of it
//     at the fidelity the watch needs, also while its first load or a relist
//     is still running, and the watch keeps following the object there.
//   - A dedicated single-object Store (SingleObjectKey: field selector
//     "metadata.name=<name>") is held, besides the covering one or instead
//     of it, only while it can tell more: (a) there is no covering Store (a
//     detail page opened from a link); (b) the covering Store is loading
//     (SYNCING, RELISTING) and holds no Record of the object yet: the object
//     may still arrive in that load, but the dedicated Store answers sooner
//     for an object that is missing or late in the load; (c) the covering
//     Store holds the object below need (rows-only, a metadata-only Store);
//     (d) the dedicated Store holds a better state than the covering one
//     (higher fidelity, or a newer resourceVersion): it stays until the
//     covering Store catches up. It is released as soon as none holds, so
//     once the covering Store holds the object at need and at least as new,
//     or is past loading without it while the dedicated Store does not have
//     it either.
//   - Current returns the best Record of the Stores held: higher fidelity
//     first, then the newer resourceVersion of one object (parsed as an
//     unsigned integer; unparsable compares equal), the covering Store on a
//     tie, with that Store's Status. With no Record, the Status says whose
//     answer counts: the covering Store's once it is past loading (the object
//     is missing, or its state), else the dedicated Store's once that one is
//     past loading (missing without waiting for the covering load), else the
//     covering Store's (SYNCING, with its progress).
//
// So a watch over an object that a list already shows (from a Store that
// keeps objects) never starts a Source, and the single-object Stores in
// existence are at most the open watches that need one: Stores stop them
// when the last reference goes (Stores.Acquire).
//
// Watch requires cellIDs from the Projector for the watch's lifetime so the
// Record carries them. cellIDs come from the client and never make Watch
// fail: when Require refuses them (a cel: id that does not compile), Watch
// requires the ids one by one and leaves the refused ones out, so their
// cells are UNAVAILABLE.
type Objects interface {
	// Watch never waits for the API server (package rule 7). need is the
	// fidelity the client wants (FidelityFull for the object, FidelityNone
	// for cells only). Errors only with CodeInvalidArgument.
	Watch(ctx context.Context, ref ObjectRef, need Fidelity, cellIDs []string) (watch ObjectWatch, release func(), err error)
}

// Fidelity says how much of an object a Record's Object holds. Higher is
// more.
type Fidelity uint8

const (
	// No object bytes (rows-only Store): cells only.
	FidelityNone Fidelity = iota
	// apiVersion, kind, metadata and the fields a metadata step's selector
	// fixes (Record.MetadataOnly, load plans).
	FidelityMetadata
	// The object as stored (section 5.3): what every Store strips is gone,
	// and the fields Redacted names hold blanked values.
	FidelityFull
)

// Fidelity of r.Object: none when it is nil (rows-only), metadata for a
// Record a metadata step built, else full.
func (r *Record) Fidelity() Fidelity {
	switch {
	case r == nil || r.Object == nil:
		return FidelityNone
	case r.MetadataOnly:
		return FidelityMetadata
	}
	return FidelityFull
}

// Redacted names the top-level fields whose values every Store blanks in a
// stored object of gvr, keys kept (section 5.3): Secret data and stringData,
// ConfigMap binaryData. A client that needs those values reads the object
// from the API server (GetResource); no watch carries them.
func Redacted(gvr string) []string {
	switch gvr {
	case "core.v1.secrets":
		return []string{"data", "stringData"}
	case "core.v1.configmaps":
		return []string{"binaryData"}
	}
	return nil
}

type ObjectWatch interface {
	// Current returns the object's Record (nil while syncing or when it does
	// not exist) and the health of the Store serving it, by the rules on
	// Objects.
	Current() (*Record, Status)
	// Subscribe calls fn after Current changes, or the column set of the
	// object's kind does (Record.Cell may then answer otherwise), and only
	// then. Calls may be coalesced.
	Subscribe(fn func()) (cancel func())
}

// ObjectStreams serves frontend plugins' ctx.k8s.watch (feature
// "object_stream", section 9). The implementation checks that plugin may
// watch key.GVR (CodePermissionDenied otherwise) and caps the objects one
// stream covers.
type ObjectStreams interface {
	// Open never waits for the API server (package rule 7). notify is called
	// whenever Next has more; it follows the callback rules.
	Open(ctx context.Context, plugin string, key SourceKey, notify func()) (ObjectStream, error)
}

type ObjectStream interface {
	// Next returns up to max events, the snapshot first; snapshotEnd is true
	// on the call that hands out the snapshot's last event (also when it is
	// empty). An error ends the stream: CodeResourceExhausted past the cap.
	Next(max int) (events []ObjectEvent, snapshotEnd bool, err error)
	// Close is idempotent.
	Close()
}

// ObjectEvent.Type values.
const (
	ObjectAdded    = "ADDED"
	ObjectModified = "MODIFIED"
	ObjectDeleted  = "DELETED"
)

type ObjectEvent struct {
	Type      string
	UID       string
	Namespace string
	Name      string
	// Stripped object JSON; nil for deletions and rows-only Stores.
	Object []byte
	// What Object holds: the Record's Fidelity() (FidelityNone for
	// deletions and rows-only Stores). A metadata event is followed by an
	// ordinary MODIFIED with FidelityFull once a full step delivers the
	// object; consumers that need whole objects skip metadata events.
	Fidelity Fidelity
}

// Topics is the in-process bus for small UI events (section 9).
type Topics interface {
	// Subscribe delivers every event published on one of names after
	// Subscribe returns, in publish order, to fn.
	Subscribe(names []string, fn func(TopicEvent)) (cancel func())
}

type TopicEvent struct {
	Name string
	// The payload marshalled as JSON; nil for nil payloads.
	Payload []byte
}
