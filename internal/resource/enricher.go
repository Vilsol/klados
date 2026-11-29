package resource

import (
	"maps"
	"sync/atomic"

	"github.com/sasha-s/go-deadlock"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type Enricher interface {
	Enrich(contextName string, obj *unstructured.Unstructured) error
}

// EnricherRegistry is copy-on-write: writers build a new map and new slices
// under mu and publish them atomically, so GetAll is lock-free and the slice
// it returns is never modified afterwards.
type EnricherRegistry struct {
	mu        deadlock.Mutex
	enrichers atomic.Pointer[map[string][]Enricher]
}

func NewEnricherRegistry() *EnricherRegistry {
	r := &EnricherRegistry{}
	r.enrichers.Store(&map[string][]Enricher{})
	return r
}

func (r *EnricherRegistry) Register(gvr string, enricher Enricher) {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := maps.Clone(*r.enrichers.Load())
	existing := next[gvr]
	updated := make([]Enricher, len(existing), len(existing)+1)
	copy(updated, existing)
	next[gvr] = append(updated, enricher)
	r.enrichers.Store(&next)
}

func (r *EnricherRegistry) GetAll(gvr string) []Enricher {
	return (*r.enrichers.Load())[gvr]
}

// ProjectionEnricher is an Enricher with extra output that only the realtime
// projection reads (structured cells such as the pod containers column). The
// list path that ships whole enriched objects to the webview never calls it.
// Its output may be pre-encoded JSON (json.RawMessage), which becomes a JSON
// cell as it is; the object is then no longer valid for DeepCopy, which is
// fine because the projection discards it.
type ProjectionEnricher interface {
	Enricher
	EnrichProjection(contextName string, obj *unstructured.Unstructured) error
}

// NamedEnricher is an Enricher that can identify its owning plugin.
type NamedEnricher interface {
	Enricher
	GetPluginName() string
}

// UnregisterPlugin removes all enrichers belonging to the named plugin.
func (r *EnricherRegistry) UnregisterPlugin(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	current := *r.enrichers.Load()
	next := make(map[string][]Enricher, len(current))
	for gvr, enrichers := range current {
		var filtered []Enricher
		for _, e := range enrichers {
			if ne, ok := e.(NamedEnricher); ok && ne.GetPluginName() == name {
				continue
			}
			filtered = append(filtered, e)
		}
		next[gvr] = filtered
	}
	r.enrichers.Store(&next)
}
