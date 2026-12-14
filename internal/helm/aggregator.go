package helm

import (
	"crypto/sha1"
	"encoding/hex"
	"sort"
	"sync"
	"time"

	release "helm.sh/helm/v4/pkg/release/v1"
	corev1 "k8s.io/api/core/v1"
)

// The one name of the Helm releases kind, which no API server serves: the
// built-in descriptor, its enricher, the realtime virtual resource and Source,
// the resource engine's virtual backend, and the frontend (which opens the
// descriptor's GVR) all use it. The "helm" pseudo-group has no dot,
// so no CRD can claim it.
const (
	VirtualGroup    = "helm"
	VirtualVersion  = "v1"
	VirtualResource = "releases"
	// VirtualGVR in the klados dot-separated form (ParseGVR).
	VirtualGVR = VirtualGroup + "." + VirtualVersion + "." + VirtualResource
	// VirtualAPIVersion and VirtualKind are stamped on the virtual release
	// objects.
	VirtualAPIVersion = VirtualGroup + "/" + VirtualVersion
	VirtualKind       = "HelmRelease"
)

type revisionMeta struct {
	rel        *release.Release
	rev        int
	deployedAt time.Time
	rvSecret   string // resourceVersion of the underlying Secret
}

// Aggregator collapses per-revision Helm release Secrets into one virtual
// unstructured row per release (latest revision wins, with deployed-at as
// tiebreak).
//
// Aggregator is safe for concurrent use.
type Aggregator struct {
	mu sync.Mutex
	// releases: namespace -> name -> revision -> meta
	releases map[string]map[string]map[int]revisionMeta
}

// NewAggregator constructs an empty Aggregator.
func NewAggregator() *Aggregator {
	return &Aggregator{
		releases: map[string]map[string]map[int]revisionMeta{},
	}
}

// CollapseSnapshot replaces the aggregator's internal state with the given
// secrets (typically the result of a fresh ListSecrets call) and returns the
// virtual objects for the latest revision of every release.
func (a *Aggregator) CollapseSnapshot(secrets []corev1.Secret) ([]map[string]any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.releases = map[string]map[string]map[int]revisionMeta{}
	for i := range secrets {
		s := &secrets[i]
		rel, err := DecodeRelease(s)
		if err != nil {
			// Skip malformed individual secrets — they shouldn't poison the
			// whole snapshot. Caller logs the slice separately if it cares.
			continue
		}
		a.insertLocked(rel, s.ResourceVersion)
	}
	return a.snapshotLocked(), nil
}

func (a *Aggregator) insertLocked(rel *release.Release, rv string) {
	if a.releases[rel.Namespace] == nil {
		a.releases[rel.Namespace] = map[string]map[int]revisionMeta{}
	}
	if a.releases[rel.Namespace][rel.Name] == nil {
		a.releases[rel.Namespace][rel.Name] = map[int]revisionMeta{}
	}
	var deployedAt time.Time
	if rel.Info != nil {
		deployedAt = rel.Info.LastDeployed
	}
	a.releases[rel.Namespace][rel.Name][rel.Version] = revisionMeta{
		rel:        rel,
		rev:        rel.Version,
		deployedAt: deployedAt,
		rvSecret:   rv,
	}
}

// latestLocked returns the latest-revision metadata for (ns, name), or nil if
// no revisions exist. Latest = max revision number, with deployedAt as tiebreak.
func (a *Aggregator) latestLocked(ns, name string) (*revisionMeta, bool) {
	revs, ok := a.releases[ns][name]
	if !ok || len(revs) == 0 {
		return nil, false
	}
	var best revisionMeta
	first := true
	for _, m := range revs {
		if first {
			best = m
			first = false
			continue
		}
		if m.rev > best.rev || (m.rev == best.rev && m.deployedAt.After(best.deployedAt)) {
			best = m
		}
	}
	return &best, true
}

func (a *Aggregator) snapshotLocked() []map[string]any {
	// Stable ordering: namespace asc, name asc.
	var namespaces []string
	for ns := range a.releases {
		namespaces = append(namespaces, ns)
	}
	sort.Strings(namespaces)
	out := make([]map[string]any, 0)
	for _, ns := range namespaces {
		var names []string
		for n := range a.releases[ns] {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if m, ok := a.latestLocked(ns, n); ok {
				out = append(out, buildVirtualObject(m))
			}
		}
	}
	return out
}

// buildVirtualObject constructs the synthetic unstructured map for the latest
// revision of a release.
func buildVirtualObject(m *revisionMeta) map[string]any {
	if m == nil {
		return nil
	}
	rel := m.rel
	var status string
	var lastDeployed string
	if rel.Info != nil {
		status = string(rel.Info.Status)
		lastDeployed = rel.Info.LastDeployed.UTC().Format(time.RFC3339)
	}
	var chartName, chartVersion, appVersion string
	if rel.Chart != nil && rel.Chart.Metadata != nil {
		chartName = rel.Chart.Metadata.Name
		chartVersion = rel.Chart.Metadata.Version
		appVersion = rel.Chart.Metadata.AppVersion
	}
	return map[string]any{
		"apiVersion": VirtualAPIVersion,
		"kind":       VirtualKind,
		"metadata": map[string]any{
			"name":              rel.Name,
			"namespace":         rel.Namespace,
			"uid":               syntheticUID(rel.Namespace, rel.Name),
			"resourceVersion":   m.rvSecret,
			"creationTimestamp": lastDeployed,
		},
		"spec": map[string]any{
			"chart":        chartName,
			"chartVersion": chartVersion,
			"appVersion":   appVersion,
			"revision":     int64(rel.Version),
			"status":       status,
			"deployedAt":   lastDeployed,
		},
		"status": map[string]any{},
	}
}

// syntheticUID returns a stable hex SHA1 of "namespace/name" so the frontend's
// row-keying works even though Helm releases have no real UID.
func syntheticUID(ns, name string) string {
	h := sha1.Sum([]byte(ns + "/" + name))
	return hex.EncodeToString(h[:])
}
