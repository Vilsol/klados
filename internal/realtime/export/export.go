// Package export writes all the objects that a query of the realtime engine
// finds, from the server-side cache: the stored, stripped ones, without the
// fields that klados injects. The values of Secrets and the binary ones of
// ConfigMaps are not among what is stored, so they are never written.
package export

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/realtime"
)

// chunk is how many objects are written at once.
const chunk = 1000

// Export opens Views to be written.
type Export struct {
	Views realtime.Views
	// The wait for a View to finish syncing and loading details ends after
	// Timeout without progress (rows or details), and after MaxWait in all.
	Timeout, MaxWait time.Duration
}

// ErrNotLoaded: the rows or their details did not come in time.
var ErrNotLoaded = errors.New("not loaded")

type notLoaded struct{ text string }

func (e notLoaded) Error() string        { return e.text }
func (e notLoaded) Is(target error) bool { return target == ErrNotLoaded }

// FileName is what the file of an export is called, if the user does not say.
func FileName(gvr, format string) string {
	return fmt.Sprintf("%s-%s.%s", gvr, time.Now().UTC().Format("2006-01-02T15-04-05"), format)
}

// Open has the View of q once it has loaded, with its details, or without them
// if they cannot be loaded: Status.Details.State says why. held is how long
// the View may live, ctx how long to wait for it. There is a status with an
// error too, unless there was no View; its State says what refused the rows.
func (e Export) Open(ctx, held context.Context, q realtime.Query) (realtime.View, func(), realtime.Status, error) {
	view, release, err := e.Views.Acquire(held, q)
	if err != nil {
		return nil, nil, realtime.Status{}, err
	}
	// An export is demand for details (REALTIME_REDESIGN.md 22.9).
	view.Upgrade()
	st, err := e.settle(ctx, view)
	switch {
	case err != nil && loading(st.State):
		err = notLoaded{"view did not finish syncing: " + st.Message}
	case err != nil:
		err = notLoaded{fmt.Sprintf("the list's details are still loading (%d of %d objects of this kind pending)", st.Details.Pending, st.Details.Pending+st.Details.Loaded)}
	default:
		switch st.State {
		case realtime.StateForbidden, realtime.StateUnsupported, realtime.StateInvalidQuery, realtime.StateTooLarge, realtime.StateError:
			err = errors.New(st.Message)
		}
	}
	if err != nil {
		release()
		return nil, nil, st, err
	}
	return view, release, st, nil
}

func loading(s realtime.SourceState) bool {
	return s == realtime.StateSyncing || s == realtime.StateRelisting || s == realtime.StateUnspecified
}

// settle waits until the View has loaded and, when its rows are complete,
// its details are no longer pending or have stopped loading (Details.State:
// the export then holds metadata objects, counted).
func (e Export) settle(ctx context.Context, view realtime.View) (realtime.Status, error) {
	changed := make(chan struct{}, 1)
	cancel := view.Subscribe(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	defer cancel()
	idle := time.NewTimer(e.Timeout)
	defer idle.Stop()
	capped := time.NewTimer(e.MaxWait)
	defer capped.Stop()
	best := view.Status()
	for {
		st := view.Status()
		complete := st.State == realtime.StateLive || st.State == realtime.StatePartial || st.State == realtime.StatePolling
		detailsLoading := st.Details.Pending > 0 && st.Details.State == realtime.StateUnspecified
		if !loading(st.State) && !(complete && detailsLoading) {
			return st, nil
		}
		var moved bool
		if best, moved = advance(best, st); moved {
			idle.Reset(e.Timeout)
		}
		select {
		case <-changed:
		case <-idle.C:
			return st, context.DeadlineExceeded
		case <-capped.C:
			return st, context.DeadlineExceeded
		case <-ctx.Done():
			return st, ctx.Err()
		}
	}
}

// advance folds st into best, the marks of progress so far, and reports
// whether st is progress: another state, or a count past its mark (more
// synced, loaded or details loaded, fewer details pending). Counts going
// back and forth are not progress.
func advance(best, st realtime.Status) (realtime.Status, bool) {
	moved := st.State != best.State || st.Synced > best.Synced || st.Loaded > best.Loaded ||
		st.Details.Loaded > best.Details.Loaded || st.Details.Pending < best.Details.Pending
	best.State = st.State
	best.Synced = max(best.Synced, st.Synced)
	best.Loaded = max(best.Loaded, st.Loaded)
	best.Details.Loaded = max(best.Details.Loaded, st.Details.Loaded)
	best.Details.Pending = min(best.Details.Pending, st.Details.Pending)
	return best, moved
}

// Counts says of what Write wrote that it is not all of the objects.
type Counts struct {
	// Skipped are Records without a stored object (rows-only Stores), left out.
	Skipped int
	// Partial are metadata-only Records, written as their metadata object.
	Partial int
	// Redacted are objects written with a non-empty redacted field (its values blanked).
	Redacted int
}

// hasRedactedValues reports whether object holds a key in one of the
// top-level fields whose values the Stores blank.
func hasRedactedValues(object []byte, fields []string) bool {
	var top map[string]json.RawMessage
	if json.Unmarshal(object, &top) != nil {
		return false
	}
	for _, f := range fields {
		var values map[string]json.RawMessage
		if raw, ok := top[f]; ok && json.Unmarshal(raw, &values) == nil && len(values) > 0 {
			return true
		}
	}
	return false
}

// Write writes view's objects in order, chunk keys per write.
// Records gone since Keys are dropped. The fields of gvr that are blanked
// (realtime.Redacted) are counted.
func Write(w io.Writer, view realtime.View, format, gvr string) (n Counts, err error) {
	redacted := realtime.Redacted(gvr)
	keys, _, _ := view.Keys(0, 0)
	var buf bytes.Buffer
	written := 0
	if format == "json" {
		buf.WriteString("[")
	}
	for i, k := range keys {
		rec := view.Get(k.UID)
		var raw []byte
		if rec != nil && !rec.Object.None() {
			raw = rec.Object.JSON()
			if rec.MetadataOnly {
				n.Partial++
			} else if len(redacted) > 0 && hasRedactedValues(raw, redacted) {
				n.Redacted++
			}
		}
		switch {
		case rec == nil:
		case raw == nil:
			n.Skipped++
		case format == "json":
			if written > 0 {
				buf.WriteString(",")
			}
			buf.WriteString("\n  ")
			if err := json.Indent(&buf, raw, "  ", "  "); err != nil {
				return n, fmt.Errorf("object %s/%s: %w", k.Namespace, k.Name, err)
			}
			written++
		default:
			y, err := yaml.JSONToYAML(raw)
			if err != nil {
				return n, fmt.Errorf("object %s/%s: %w", k.Namespace, k.Name, err)
			}
			if written > 0 {
				buf.WriteString("---\n")
			}
			buf.Write(y)
			written++
		}
		if (i+1)%chunk == 0 {
			if _, err := w.Write(buf.Bytes()); err != nil {
				return n, err
			}
			buf.Reset()
		}
	}
	if format == "json" {
		if written > 0 {
			buf.WriteString("\n")
		}
		buf.WriteString("]\n")
	}
	_, err = w.Write(buf.Bytes())
	return n, err
}
