package plugin

import (
	"encoding/json"
	"fmt"
	"strconv"
	"sync"

	"github.com/Vilsol/klados/internal/realtime"
)

// pluginWatch is one Wasm k8s.watch: a Store subscription whose deliveries
// are latest-wins jobs on the plugin's executor (docs/REALTIME_REDESIGN.md,
// section 9). The Store calls OnChanges on its publisher goroutine; that
// only queues keys. A delivery can still arrive once after cancel (package
// rule 5 of internal/realtime), so every callback and job checks closed and
// the subscription generation first.
type pluginWatch struct {
	id      int64
	context string // the watched cluster's id
	// command is the cluster of the command that started the watch, if one
	// did: its handlers write only there (writeBinding), or nowhere when
	// readOnly says why.
	command, readOnly string
	rt                *WasmRuntime
	store             realtime.Store
	release           func()

	mu     sync.Mutex
	gen    uint64
	cancel func()
	closed bool
	// Until the snapshot that subscribe takes is queued: what changes after it,
	// which goes behind it.
	opening bool
	early   []realtime.Change
}

func (h *hostAPI) watch(contextName, gvr, namespace string) (int64, error) {
	if h.deps.Stores == nil {
		return 0, fmt.Errorf("k8s.watch requires the realtime list engine")
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return 0, ErrClosed
	}
	if len(h.watches) >= maxWatches {
		h.mu.Unlock()
		return 0, fmt.Errorf("at most %d watches per plugin", maxWatches)
	}
	h.nextID++
	id := h.nextID
	h.mu.Unlock()

	st, release, err := h.deps.Stores.Acquire(h.ctx, realtime.SourceKey{Context: contextName, GVR: gvr, Namespace: namespace})
	if err != nil {
		return 0, err
	}
	w := &pluginWatch{id: id, context: contextName, command: h.bound.command, readOnly: h.bound.readOnly, rt: h.rt, store: st, release: release}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		release()
		return 0, ErrClosed
	}
	h.watches[id] = w
	h.mu.Unlock()
	w.subscribe()
	return id, nil
}

func (h *hostAPI) unwatch(id int64) {
	h.mu.Lock()
	w := h.watches[id]
	delete(h.watches, id)
	h.mu.Unlock()
	if w != nil {
		w.close()
	}
}

// subscribe (re)subscribes and queues a bracketed snapshot.
func (w *pluginWatch) subscribe() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	prev := w.cancel
	w.cancel = nil
	w.gen++
	gen := w.gen
	w.opening = true
	w.mu.Unlock()
	if prev != nil {
		prev()
	}

	snapshot, cancel := w.store.Subscribe(watchListener{w: w, gen: gen})
	w.mu.Lock()
	if w.closed || w.gen != gen {
		w.mu.Unlock()
		cancel()
		return
	}
	w.cancel = cancel
	w.mu.Unlock()

	// Under keys of their own, so that a change does not take the place of an
	// ADDED that still waits, but comes after SNAPSHOT_END.
	ok := w.queue(gen, "#begin", "SNAPSHOT_BEGIN", nil, "")
	for _, rec := range snapshot {
		ok = ok && w.queue(gen, "#added/"+rec.UID, "ADDED", rec, "")
	}
	ok = ok && w.queue(gen, "#end", "SNAPSHOT_END", nil, "")
	w.mu.Lock()
	ok = ok && w.queueChanges(gen, w.early)
	w.opening, w.early = false, nil
	w.mu.Unlock()
	if !ok {
		w.overflow(gen)
	}
}

// overflow drops the subscription and asks for a fresh snapshot once the
// executor's queue has room.
func (w *pluginWatch) overflow(gen uint64) {
	w.mu.Lock()
	if w.closed || w.gen != gen {
		w.mu.Unlock()
		return
	}
	w.gen++
	prev := w.cancel
	w.cancel = nil
	w.mu.Unlock()
	if prev != nil {
		prev()
	}
	w.rt.Resync(w.subscribe)
}

func (w *pluginWatch) queue(gen uint64, key, typ string, rec *realtime.Record, deletedUID string) bool {
	return w.rt.Enqueue("w"+strconv.FormatInt(w.id, 10)+"/"+key, func() {
		w.mu.Lock()
		live := !w.closed && w.gen == gen
		w.mu.Unlock()
		if live {
			w.rt.deliverEvent(eventPayload{Name: "k8s.watch", Data: watchPayload(w.id, w.context, typ, rec, deletedUID), Context: w.context, Command: w.command, ReadOnly: w.readOnly})
		}
	})
}

func (w *pluginWatch) close() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	cancel := w.cancel
	w.cancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	w.release()
}

type watchListener struct {
	w   *pluginWatch
	gen uint64
}

func (l watchListener) OnChanges(changes []realtime.Change) {
	w := l.w
	ok := true
	w.mu.Lock()
	switch {
	case w.closed || w.gen != l.gen:
	case w.opening:
		w.early = append(w.early, changes...)
	default:
		ok = w.queueChanges(l.gen, changes)
	}
	w.mu.Unlock()
	if !ok {
		w.overflow(l.gen)
	}
}

// queueChanges reports whether all of changes fit. Callers hold mu, so that no
// change of an ended subscription takes the place of one of the next.
func (w *pluginWatch) queueChanges(gen uint64, changes []realtime.Change) bool {
	for _, c := range changes {
		var ok bool
		switch {
		case c.New == nil:
			ok = w.queue(gen, c.Old.UID, "DELETED", c.Old, c.Old.UID)
		case c.Old == nil:
			ok = w.queue(gen, c.New.UID, "ADDED", c.New, "")
		default:
			ok = w.queue(gen, c.New.UID, "MODIFIED", c.New, "")
		}
		if !ok {
			return false
		}
	}
	return true
}

func (watchListener) OnStatus(realtime.Status) {}

// watchPayload builds the k8s.watch event payload around the stored object
// bytes without decoding them, with the watched cluster's id: a call the
// callback makes without naming a cluster acts on it. A metadata object
// (load plans) is marked partial on the envelope; its upgrade to the full
// object is a MODIFIED.
func watchPayload(id int64, contextID, typ string, rec *realtime.Record, deletedUID string) []byte {
	head := map[string]any{"watchId": id, "context": contextID, "type": typ}
	if rec != nil {
		head["uid"], head["namespace"], head["name"] = rec.UID, rec.Namespace, rec.Name
	}
	withObject := rec != nil && deletedUID == "" && !rec.Object.None()
	if withObject && rec.Fidelity() == realtime.FidelityMetadata {
		head["partial"] = true
	}
	b, _ := json.Marshal(head)
	if !withObject {
		return b
	}
	raw := rec.Object.JSON()
	out := make([]byte, 0, len(b)+len(raw)+12)
	out = append(out, b[:len(b)-1]...)
	out = append(out, `,"object":`...)
	out = append(out, raw...)
	return append(out, '}')
}
