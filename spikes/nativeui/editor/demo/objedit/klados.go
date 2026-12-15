package objedit

import (
	"fmt"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/services"
)

// Klados is the Backend over klados' resource service, in process: the
// same calls the GetResourceRaw and UpdateResourceRaw RPCs make, without
// the transport.
type Klados struct {
	Resources *services.ResourceService
	Schemas   *services.SchemaService
	Context   string
}

// GetRaw reads from the API server (never the realtime cache).
func (k Klados) GetRaw(gvr, namespace, name string) (map[string]any, error) {
	return k.Resources.GetResourceRaw(k.Context, gvr, namespace, name)
}

// UpdateRaw replaces the object.
func (k Klados) UpdateRaw(gvr, namespace string, obj map[string]any) (map[string]any, error) {
	return k.Resources.UpdateResourceRaw(k.Context, gvr, namespace, obj)
}

// Schema is the JSON Schema klados builds for the kind from the cluster's
// OpenAPI v3 document (services.SchemaService.GetSchema, the function
// behind the GetSchema RPC).
func (k Klados) Schema(gvr, kind string) (map[string]any, error) {
	return k.Schemas.GetSchema(k.Context, gvr, kind)
}

// Bump changes an object at the source, as another client would, so the
// next save of an edit that started earlier conflicts (the demo's "Change
// at source" button; the synthetic cluster only).
func Bump(c *synthetic.Cluster, gvr, namespace, name string) error {
	n := c.Config().Count[gvr]
	for i := range n {
		if c.Name(gvr, i) == name && c.Namespace(gvr, i) == namespace {
			return c.Update(gvr, i)
		}
	}
	return fmt.Errorf("%s/%s not found in the synthetic cluster", namespace, name)
}
