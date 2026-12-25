package source

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/Vilsol/slox"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/watch"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
)

// Steps of a load plan (docs/REALTIME_REDESIGN.md, sections 22.4 and 22.5):
// a Source lists and watches its key's selector ANDed with its step's, and a
// metadata step yields objects holding apiVersion and kind (the kind's own),
// metadata, and the top-level fields the step's selector fixes, whatever the
// server sent.

// The Accept headers of metadata requests. application/json last, so a
// server without metadata support answers with full objects, which the
// Source cuts down.
const (
	metadataListAccept  = "application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1, application/json"
	metadataWatchAccept = "application/json;as=PartialObjectMetadata;g=meta.k8s.io;v=v1, application/json"
)

// StepAPI is an API that serves a step of a load plan itself, as RESTAPI
// does with metadata requests. Other APIs are wrapped: the step's selector is
// ANDed into their requests and their objects are cut down to metadata on
// the client.
type StepAPI interface {
	ForStep(step realtime.LoadStep) API
}

// isDefaultStep reports whether step lists the key as it is: no selector of
// its own, full objects.
func isDefaultStep(step realtime.LoadStep) bool {
	return step.FieldSelector == "" && step.Fidelity != realtime.FidelityMetadata
}

// forStep returns the API that serves step over api.
func forStep(api API, step realtime.LoadStep) API {
	if isDefaultStep(step) {
		return api
	}
	if s, ok := api.(StepAPI); ok {
		return s.ForStep(step)
	}
	w := &stepAPI{inner: api, selector: step.FieldSelector}
	if step.Fidelity == realtime.FidelityMetadata {
		w.cut = newMetadataCut(step, false)
	}
	return w
}

func andSelector(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + "," + b
}

// stepAPI serves a step over an API that knows nothing of steps.
type stepAPI struct {
	inner    API
	selector string
	cut      *metadataCut
}

func (a *stepAPI) List(ctx context.Context, opts metav1.ListOptions, each func(*unstructured.Unstructured)) (metav1.ListMeta, error) {
	opts.FieldSelector = andSelector(opts.FieldSelector, a.selector)
	if a.cut == nil {
		return a.inner.List(ctx, opts, each)
	}
	return a.inner.List(ctx, opts, func(u *unstructured.Unstructured) {
		a.cut.apply(ctx, u.Object, "", "", reqStatsOf(ctx))
		each(u)
	})
}

func (a *stepAPI) Watch(ctx context.Context, opts metav1.ListOptions) (watch.Interface, error) {
	opts.FieldSelector = andSelector(opts.FieldSelector, a.selector)
	w, err := a.inner.Watch(ctx, opts)
	if err != nil || a.cut == nil {
		return w, err
	}
	return cutWatch(ctx, w, a.cut, "", ""), nil
}

// metadataCut turns what a server sent for a metadata step into the
// metadata object of section 22.5.
type metadataCut struct {
	fills map[string]string
	// The objects come from a server that was asked for metadata (RESTAPI),
	// not from an API that cannot be.
	server bool
	// The server sent a full object for a metadata request (logged once).
	ignored atomic.Bool
}

func newMetadataCut(step realtime.LoadStep, server bool) *metadataCut {
	return &metadataCut{fills: realtime.SelectorFills(step.FieldSelector), server: server}
}

// apply rewrites obj in place: apiVersion and kind become the kind's own
// (apiVersion and kind, from discovery, when the server sent a
// PartialObjectMetadata; the object's own when it sent the full object),
// everything outside apiVersion, kind and metadata is dropped, and the
// selector's fields are filled in. st, when set (debug logging), learns
// whether the server honoured the request.
func (c *metadataCut) apply(ctx context.Context, obj map[string]any, apiVersion, kind string, st *reqStats) {
	partial := obj["kind"] == "PartialObjectMetadata" && obj["apiVersion"] == "meta.k8s.io/v1"
	if partial {
		delete(obj, "apiVersion")
		delete(obj, "kind")
	} else if c.server && c.ignored.CompareAndSwap(false, true) {
		slox.Info(ctx, "realtime source: the API server ignores metadata requests; full objects are cut down to metadata")
	}
	if st != nil && c.server {
		v := int32(1)
		if !partial {
			v = 2
		}
		st.partial.CompareAndSwap(0, v)
	}
	for k := range obj {
		if k != "apiVersion" && k != "kind" && k != "metadata" {
			delete(obj, k)
		}
	}
	if _, ok := obj["apiVersion"]; !ok && apiVersion != "" {
		obj["apiVersion"] = apiVersion
	}
	if _, ok := obj["kind"]; !ok && kind != "" {
		obj["kind"] = kind
	}
	for field, value := range c.fills {
		obj[field] = value
	}
}

// cutWatch applies c to the objects of w's events (bookmarks included; they
// carry only a resourceVersion).
func cutWatch(ctx context.Context, w watch.Interface, c *metadataCut, apiVersion, kind string) watch.Interface {
	out := &cutWatcher{inner: w, out: make(chan watch.Event), done: make(chan struct{})}
	go func() {
		defer close(out.out)
		for {
			select {
			case <-out.done:
				return
			case e, ok := <-w.ResultChan():
				if !ok {
					return
				}
				if u, isObj := e.Object.(*unstructured.Unstructured); isObj && e.Type != watch.Error {
					_, err := caught.Do(ctx, "reading a watch of a cluster", func() (struct{}, error) {
						c.apply(ctx, u.Object, apiVersion, kind, nil)
						return struct{}{}, nil
					})
					if err != nil {
						e = errorEvent(err)
					}
				}
				select {
				case out.out <- e:
				case <-out.done:
					return
				}
			}
		}
	}()
	return out
}

type cutWatcher struct {
	inner watch.Interface
	out   chan watch.Event
	done  chan struct{}
	once  sync.Once
}

func (w *cutWatcher) Stop() {
	w.once.Do(func() {
		close(w.done)
		w.inner.Stop()
	})
}

func (w *cutWatcher) ResultChan() <-chan watch.Event { return w.out }
