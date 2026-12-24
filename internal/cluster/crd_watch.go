package cluster

import (
	"context"
	"maps"
	"time"

	"github.com/Vilsol/slox"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
)

// What says that an API server has other kinds than before: a CRD, or an API
// group that an extension API server serves.
var (
	crdGVR        = schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}
	apiServiceGVR = schema.GroupVersionResource{Group: "apiregistration.k8s.io", Version: "v1", Resource: "apiservices"}
)

// crdRediscoverDebounce coalesces bursts of CRD changes (e.g. installing a
// helm chart with 20 CRDs) into one discovery pass. Var for tests.
var crdRediscoverDebounce = 2 * time.Second

// crdWatchPause is the least time between the starts of two watches, for a
// proxy that ends each one at once. Var for tests.
var crdWatchPause = 5 * time.Second

// watchKinds keeps resource discovery current while a connection stays healthy:
// without it, what is installed at runtime only appears after a reconnect. gvr
// is what it watches, CRDs or APIServices.
func (m *Manager) watchKinds(ctx context.Context, conn *Connection, gvr schema.GroupVersionResource) {
	var debounce *time.Timer
	defer func() {
		if debounce != nil {
			debounce.Stop()
		}
	}()

	// The objects as last seen, by uid, to notice a change made between a watch
	// that ended and the list that follows it; nil before the first list.
	var seen map[string]string
	// Where the next watch goes on; "" lists first. CRDs with their schemas are
	// large, and a server ends its watches every few minutes.
	version := ""
	changed := func() {
		if debounce != nil {
			debounce.Stop()
		}
		debounce = time.AfterFunc(crdRediscoverDebounce, func() { m.emitDiscovery(ctx, conn) })
	}
	pause := func(d time.Duration) {
		select {
		case <-ctx.Done():
		case <-time.After(d):
		}
	}

	for conn.link.awaitReady(ctx) == nil {
		if version == "" {
			list, err := conn.Dynamic.Resource(gvr).List(ctx, metav1.ListOptions{})
			if err != nil {
				if k8serrors.IsForbidden(err) {
					slox.Info(m.ctx, "no permission to watch what adds kinds, they won't auto-refresh", "resource", gvr.Resource, "context", conn.Name, "id", conn.ID)
					return
				}
				if conn.link.ready() {
					pause(time.Minute)
				}
				continue
			}
			now := make(map[string]string, len(list.Items))
			for i := range list.Items {
				now[string(list.Items[i].GetUID())] = list.Items[i].GetResourceVersion()
			}
			if seen != nil && !maps.Equal(seen, now) {
				changed()
			}
			seen, version = now, list.GetResourceVersion()
		}

		began := time.Now()
		wi, err := conn.Dynamic.Resource(gvr).Watch(ctx, metav1.ListOptions{
			ResourceVersion:     version,
			AllowWatchBookmarks: true,
		})
		if err != nil {
			if k8serrors.IsForbidden(err) {
				slox.Info(m.ctx, "no permission to watch what adds kinds, they won't auto-refresh", "resource", gvr.Resource, "context", conn.Name, "id", conn.ID)
				return
			}
			version = ""
			pause(5 * time.Second)
			continue
		}

		for event := range wi.ResultChan() {
			if event.Type == watch.Error {
				version = "" // too old to go on from
				continue
			}
			obj, err := meta.Accessor(event.Object)
			if err == nil {
				version = obj.GetResourceVersion()
			}
			if event.Type == watch.Bookmark {
				continue
			}
			if err == nil {
				if event.Type == watch.Deleted {
					delete(seen, string(obj.GetUID()))
				} else {
					seen[string(obj.GetUID())] = obj.GetResourceVersion()
				}
			}
			changed()
		}
		// The channel closes on a server timeout: watch again.
		wi.Stop()
		pause(crdWatchPause - time.Since(began))
	}
}
