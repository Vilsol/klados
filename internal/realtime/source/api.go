// Package source implements realtime.Source against the Kubernetes API: a
// client-go Reflector whose ListerWatcher streams every object straight into
// the Store's Sink (docs/REALTIME_REDESIGN.md, section 5.1).
package source

import (
	"context"
	"errors"
	"fmt"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/tools/cache"

	"github.com/Vilsol/klados/internal/realtime"
)

// ErrDisconnected is returned by a Connector while the cluster is not
// connected. The Source reports StateDisconnected and waits for Changed.
var ErrDisconnected = errors.New("cluster is not connected")

// UserMessager is an error with a message for the user of its own, which a
// Source shows instead of what client-go wrapped around it.
type UserMessager interface {
	error
	UserMessage() string
}

// API is the part of the Kubernetes API one Source reads. List streams the
// items of one page to each, in order, without holding the page: each call
// owns its object.
type API interface {
	List(ctx context.Context, opts metav1.ListOptions, each func(*unstructured.Unstructured)) (metav1.ListMeta, error)
	Watch(ctx context.Context, opts metav1.ListOptions) (watch.Interface, error)
}

// Connector resolves the API of a key on the cluster's current connection.
type Connector interface {
	// API returns ErrDisconnected while the context is not connected. It is
	// called for every list and watch, so a reconnect takes effect at once.
	API(key realtime.SourceKey) (API, error)
	// Changed returns a channel closed at the next connect, disconnect or
	// recovery of context.
	Changed(context string) <-chan struct{}
}

// FromListerWatcher adapts a client-go ListerWatcher. Its List holds whole
// pages, so it is for tests and small collections; the cluster Connector
// streams.
func FromListerWatcher(lw cache.ListerWatcher) API {
	return lwAPI{cache.ToListerWatcherWithContext(lw)}
}

type lwAPI struct {
	lw cache.ListerWatcherWithContext
}

func (a lwAPI) List(ctx context.Context, opts metav1.ListOptions, each func(*unstructured.Unstructured)) (metav1.ListMeta, error) {
	list, err := a.lw.ListWithContext(ctx, opts)
	if err != nil {
		return metav1.ListMeta{}, err
	}
	lm, err := meta.ListAccessor(list)
	if err != nil {
		return metav1.ListMeta{}, err
	}
	out := metav1.ListMeta{ResourceVersion: lm.GetResourceVersion(), Continue: lm.GetContinue(), RemainingItemCount: lm.GetRemainingItemCount()}
	err = meta.EachListItem(list, func(obj runtime.Object) error {
		u, ok := obj.(*unstructured.Unstructured)
		if !ok {
			m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
			if err != nil {
				return fmt.Errorf("list item %T: %w", obj, err)
			}
			u = &unstructured.Unstructured{Object: m}
		}
		each(u)
		return nil
	})
	return out, err
}

func (a lwAPI) Watch(ctx context.Context, opts metav1.ListOptions) (watch.Interface, error) {
	return a.lw.WatchWithContext(ctx, opts)
}
