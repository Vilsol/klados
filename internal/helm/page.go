package helm

import (
	"cmp"
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"

	release "helm.sh/helm/v4/pkg/release/v1"
	"sigs.k8s.io/yaml"
)

// What the page of a release reads (internal/services/pluginaction_helm.go).

// Damaged is a release Secret that holds no release.
type Damaged struct {
	Secret   string `json:"secret"`
	Revision int    `json:"revision"`
	Why      string `json:"why"`
}

// Revisions are those of a release, the newest first, and the Secrets that hold
// none. With revision > 0 only that one is asked for.
func (b *Backend) Revisions(ctx context.Context, contextName, namespace, name string, revision int) ([]*release.Release, []Damaged, error) {
	selector := "owner=helm,name=" + name
	if revision > 0 {
		selector += ",version=" + strconv.Itoa(revision)
	}
	secrets, _, err := b.secretLister.ListSecrets(ctx, contextName, namespace, "", selector)
	if err != nil {
		return nil, nil, err
	}
	var revs []*release.Release
	var damaged []Damaged
	for i := range secrets {
		s := &secrets[i]
		rel, err := DecodeRelease(s)
		if err != nil {
			n, _ := strconv.Atoi(s.Labels["version"])
			damaged = append(damaged, Damaged{Secret: s.Name, Revision: n, Why: err.Error()})
			continue
		}
		revs = append(revs, rel)
	}
	slices.SortFunc(revs, func(a, b *release.Release) int { return b.Version - a.Version })
	slices.SortFunc(damaged, func(a, b Damaged) int { return b.Revision - a.Revision })
	return revs, damaged, nil
}

// HumanStatus is Helm's word for a status as the list shows it.
func HumanStatus(status string) string { return humanStatus(status) }

// Mask is what stands in place of a value that may be secret, nil for the value.
type Mask func(any) string

// Masked is the same for all, and MaskedApart another one for each other value, so
// that texts with the same mask can be compared.
var Masked Mask = maskedValue

func MaskedApart() Mask { return tagged() }

// ValuesText is the values that somebody gave the release, computed with the
// chart's defaults under them, as YAML; "" for none.
func ValuesText(rel *release.Release, computed bool, mask Mask) string {
	values := rel.Config
	if computed {
		values = mergedValues(rel)
	}
	if len(values) == 0 {
		return ""
	}
	var v any = values
	if mask != nil {
		v = maskAll(values, mask)
	}
	out, _ := yaml.Marshal(v)
	return string(out)
}

// ManifestText is a manifest with a mask for the values of its Secrets.
func ManifestText(manifest string, mask Mask) string {
	if mask != nil {
		manifest = maskSecrets(manifest, mask)
	}
	return strings.TrimSpace(manifest)
}

// ObjectOf is the object that a manifest begins with, false for none.
func ObjectOf(manifest, namespace string) (OwnedRef, bool) {
	docs := documents(manifest, namespace)
	if len(docs) == 0 {
		return OwnedRef{}, false
	}
	return docs[0].OwnedRef, true
}

// Change is what an action of Helm does to one object of a release: Create, Change,
// Same for one that is in both revisions alike, Delete, Keep, or Missing for one that
// is to go and is not there.
type Change struct {
	OwnedRef
	What string
}

// RollbackChanges are what a rollback from one revision to another does, by their
// manifests and what the cluster has of them: Helm creates and changes what the
// target has, and deletes the rest, but what its policy keeps.
func RollbackChanges(ctx context.Context, contextName string, from, to *release.Release, g Getter) []Change {
	before := documents(from.Manifest, from.Namespace)
	was := map[string]document{}
	for _, d := range before {
		was[d.key()] = d
	}
	docs := documents(to.Manifest, to.Namespace)
	stay := len(docs)
	stays := map[string]bool{}
	for _, d := range docs {
		stays[d.key()] = true
	}
	for _, d := range before {
		if !stays[d.key()] {
			docs = append(docs, d)
		}
	}
	refs := refsOf(docs)
	lookUp(ctx, contextName, refs, g)
	out := make([]Change, len(docs))
	for i, ref := range refs {
		old, both := was[docs[i].key()]
		out[i] = Change{ref, "Change"}
		switch {
		case i < stay && ref.Live == nil && (ref.Err == nil || !both):
			out[i].What = "Create"
		case i < stay && both && reflect.DeepEqual(old.object, docs[i].object):
			out[i].What = "Same"
		case i < stay:
		// Here Helm asks the object and not the manifest, and is strict about the word.
		case ref.Live != nil && policyOf(ref.Live) == "keep", ref.Err != nil && docs[i].ResourcePolicy == "keep":
			out[i].What = "Keep"
		default:
			out[i].What = goes(ref)
		}
	}
	return out
}

// UninstallChanges are what an uninstall does.
func UninstallChanges(ctx context.Context, contextName string, rel *release.Release, g Getter) []Change {
	docs := documents(rel.Manifest, rel.Namespace)
	refs := refsOf(docs)
	lookUp(ctx, contextName, refs, g)
	out := make([]Change, len(docs))
	for i, ref := range refs {
		out[i] = Change{ref, goes(ref)}
		if docs[i].keep && out[i].What == "Delete" {
			out[i].What = "Keep"
		}
	}
	return out
}

func goes(ref OwnedRef) string {
	if ref.Live == nil && ref.Err == nil {
		return "Missing"
	}
	return "Delete"
}

// HooksOf are the hooks of rel that run on one of the events, in Helm's order: that of
// the events, and for each by weight and name.
func HooksOf(rel *release.Release, events ...release.HookEvent) []*release.Hook {
	var out []*release.Hook
	for _, event := range events {
		first := len(out)
		for _, h := range rel.Hooks {
			if h != nil && slices.Contains(h.Events, event) && !slices.Contains(out, h) {
				out = append(out, h)
			}
		}
		slices.SortStableFunc(out[first:], func(a, b *release.Hook) int {
			return cmp.Or(a.Weight-b.Weight, strings.Compare(a.Name, b.Name))
		})
	}
	return out
}
