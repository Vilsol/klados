package helm

import (
	"context"
	"errors"
	"fmt"

	chartutil "helm.sh/helm/v4/pkg/chart/common/util"
	release "helm.sh/helm/v4/pkg/release/v1"
)

// ErrReleaseNotFound is returned when no Secret of the release is there.
var ErrReleaseNotFound = errors.New("helm: release not found")

// Get returns the latest-revision virtual unstructured object for the named
// release in (contextName, namespace). Implements resource.VirtualBackend.Get.
func (b *Backend) Get(ctx context.Context, contextName, namespace, name string) (map[string]any, error) {
	items, _, err := b.list(ctx, contextName, namespace, "name="+name)
	if err != nil {
		return nil, err
	}
	for _, obj := range items {
		meta, _ := obj["metadata"].(map[string]any)
		n, _ := meta["name"].(string)
		if n == name {
			return obj, nil
		}
	}
	return nil, fmt.Errorf("%w: %s/%s", ErrReleaseNotFound, namespace, name)
}

// mergedValues are the chart's defaults under the values of the release, or only
// these if they do not go together.
func mergedValues(rel *release.Release) map[string]any {
	if rel.Chart == nil {
		return rel.Config
	}
	merged, err := chartutil.CoalesceValues(rel.Chart, rel.Config)
	if err != nil {
		return rel.Config
	}
	return merged
}
