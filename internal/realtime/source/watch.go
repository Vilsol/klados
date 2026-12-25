package source

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilnet "k8s.io/apimachinery/pkg/util/net"
	"k8s.io/apimachinery/pkg/watch"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime/objectjson"
)

// decodeWatch turns a JSON watch stream into events, as client-go's watch
// decoder does but with one validating scan to split the frames and one
// decode per frame (client-go scans every event about seven times: frame,
// envelope, kind sniff, object), the decodes running on decodeWorkers
// goroutines while the events leave in stream order. Objects come out as
// *unstructured.Unstructured with int64 and float64 numbers, Error events as
// *metav1.Status. The stream ends at EOF, at a frame that does not decode
// (after an Error event saying so), or on Stop.
//
// st, when set (debug logging), collects split and decode times. fix, when
// set, rewrites each event's object in place (metadata steps).
func decodeWatch(ctx context.Context, body io.ReadCloser, st *reqStats, fix func(map[string]any)) watch.Interface {
	ctx, cancel := context.WithCancel(ctx)
	w := &streamWatch{out: make(chan watch.Event), cancel: cancel}
	type frame struct {
		raw  []byte
		done chan watch.Event
	}
	frames := make(chan frame, decodeQueue)
	ordered := make(chan chan watch.Event, decodeQueue)

	go func() {
		<-ctx.Done()
		_ = body.Close()
	}()
	var workers sync.WaitGroup
	for range decodeWorkers {
		workers.Go(func() {
			var objects objectjson.Decoder
			for f := range frames {
				t := time.Now()
				ev, err := caught.Do(ctx, "reading a watch of a cluster", func() (watch.Event, error) {
					ev := decodeEvent(&objects, f.raw)
					if st != nil {
						st.decodeNs.Add(int64(time.Since(t)))
					}
					return fixed(ev, fix), nil
				})
				if err != nil {
					ev = errorEvent(err)
				}
				f.done <- ev
			}
		})
	}
	go func() {
		defer close(ordered)
		defer close(frames)
		dec := json.NewDecoder(bufio.NewReaderSize(body, 64<<10))
		for {
			var raw json.RawMessage
			var err error
			if st != nil {
				t, read := time.Now(), st.readNs.Load()
				err = dec.Decode(&raw)
				st.splitNs.Add(int64(time.Since(t)) - (st.readNs.Load() - read))
			} else {
				err = dec.Decode(&raw)
			}
			if err != nil {
				// A connection that broke, between frames or inside one, ends
				// the stream quietly, as client-go's StreamWatcher does: the
				// reflector then resumes from the last resourceVersion
				// instead of relisting. Only a frame that arrived whole and
				// does not parse is an error.
				if !brokenStream(err) && ctx.Err() == nil {
					done := make(chan watch.Event, 1)
					done <- errorEvent(fmt.Errorf("watch stream: %w", err))
					select {
					case ordered <- done:
					case <-ctx.Done():
					}
				}
				return
			}
			done := make(chan watch.Event, 1)
			select {
			case ordered <- done:
			case <-ctx.Done():
				return
			}
			frames <- frame{raw: raw, done: done}
		}
	}()
	go func() {
		defer close(w.out)
		defer cancel()
		defer workers.Wait()
		for done := range ordered {
			var ev watch.Event
			select {
			case ev = <-done:
			case <-ctx.Done():
				continue
			}
			select {
			case w.out <- ev:
			case <-ctx.Done():
			}
			if ev.Type == watch.Error && isDecodeFailure(ev) {
				cancel()
			}
		}
	}()
	return w
}

func fixed(ev watch.Event, fix func(map[string]any)) watch.Event {
	if u, ok := ev.Object.(*unstructured.Unstructured); ok && fix != nil && ev.Type != watch.Error {
		fix(u.Object)
	}
	return ev
}

type streamWatch struct {
	out    chan watch.Event
	cancel context.CancelFunc
}

func (w *streamWatch) Stop()                          { w.cancel() }
func (w *streamWatch) ResultChan() <-chan watch.Event { return w.out }

func brokenStream(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || utilnet.IsProbableEOF(err) || utilnet.IsTimeout(err)
}

const decodeFailureReason = "KladosWatchDecode"

func errorEvent(err error) watch.Event {
	return watch.Event{Type: watch.Error, Object: &metav1.Status{
		Status: metav1.StatusFailure, Message: err.Error(), Reason: decodeFailureReason, Code: 500,
	}}
}

func isDecodeFailure(ev watch.Event) bool {
	s, ok := ev.Object.(*metav1.Status)
	return ok && s.Reason == decodeFailureReason
}

// decodeEvent decodes one {"type", "object"} frame.
func decodeEvent(objects *objectjson.Decoder, raw []byte) watch.Event {
	m, err := objects.Event(raw)
	if err != nil {
		return errorEvent(fmt.Errorf("watch event: %w", err))
	}
	t, _ := m["type"].(string)
	typ := watch.EventType(t)
	obj, ok := m["object"].(map[string]any)
	if !ok {
		return errorEvent(fmt.Errorf("watch event %q without an object", t))
	}
	if typ == watch.Error {
		status := &metav1.Status{}
		raw, err := json.Marshal(obj)
		if err == nil {
			err = json.Unmarshal(raw, status)
		}
		if err != nil {
			return errorEvent(fmt.Errorf("watch error event: %w", err))
		}
		return watch.Event{Type: watch.Error, Object: status}
	}
	return watch.Event{Type: typ, Object: &unstructured.Unstructured{Object: obj}}
}
