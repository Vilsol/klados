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
// store side implements it. Watch serves from a warm Store covering the
// object (Stores.Lookup of the cluster-wide key, then of the namespace key,
// both without field selector) and otherwise acquires a single-object Store
// keyed with the field selector "metadata.name=<name>". It holds a reference
// to whichever Store it uses, and requires cellIDs from the Projector for
// the watch's lifetime so the Record carries them. cellIDs come from the
// client and never make Watch fail: when Require refuses them (a cel: id
// that does not compile), Watch requires the ids one by one and leaves the
// refused ones out, so their cells are UNAVAILABLE.
type Objects interface {
	// Watch never waits for the API server (package rule 7). Errors only
	// with CodeInvalidArgument.
	Watch(ctx context.Context, ref ObjectRef, cellIDs []string) (watch ObjectWatch, release func(), err error)
}

type ObjectWatch interface {
	// Current returns the object's Record (nil while syncing or when it does
	// not exist) and the health of the Store serving it.
	Current() (*Record, Status)
	// Subscribe calls fn after Current changes, and only then. Calls may be
	// coalesced.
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
