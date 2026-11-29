package services

import (
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/watcher"
)

type stampEnricher struct{}

func (stampEnricher) Enrich(_ string, obj *unstructured.Unstructured) error {
	obj.Object["stamped"] = "yes"
	return nil
}

// A late old-path output goes out as a MODIFIED event on the watch topics
// of every namespace scope the object is in, enriched by the whole chain.
func TestLatePluginOutputIsPushedOnTheOldWatchTopics(t *testing.T) {
	svc, _ := newTestPluginService(t)
	var mu sync.Mutex
	got := map[string]watcher.WatchEvent{}
	svc.appService.emit = func(name string, data any) {
		mu.Lock()
		defer mu.Unlock()
		got[name] = data.(watcher.WatchEvent)
	}
	svc.resourceSvc.EnricherRegistry().Register("core.v1.pods", stampEnricher{})
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{"name": "web-1", "namespace": "prod", "uid": "u1", "resourceVersion": "7", "managedFields": []any{"x"}},
		"plugins":  map[string]any{"late": map[string]any{"a": int64(1)}},
	}}
	svc.pushLate("core.v1.pods")("kind-a", obj)

	testza.AssertEqual(t, 2, len(got))
	for _, topic := range []string{"watch:kind-a:core.v1.pods:", "watch:kind-a:core.v1.pods:prod"} {
		ev := got[topic]
		testza.AssertEqual(t, "MODIFIED", ev.Type, topic)
		testza.AssertEqual(t, map[string]any{"a": int64(1)}, ev.Object["plugins"].(map[string]any)["late"])
		testza.AssertEqual(t, "yes", ev.Object["stamped"])
		_, hasMF := ev.Object["metadata"].(map[string]any)["managedFields"]
		testza.AssertFalse(t, hasMF)
	}
}
