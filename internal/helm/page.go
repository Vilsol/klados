package helm

import (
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
	if whole, err := ReassembleContinuation(secrets); err == nil {
		secrets = whole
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
	refs := parseManifest(manifest, namespace)
	if len(refs) == 0 {
		return OwnedRef{}, false
	}
	return refs[0], true
}

// document is one object of a manifest.
type document struct {
	OwnedRef
	object map[string]any
}

func (d document) key() string { return d.Kind + "|" + d.Namespace + "|" + d.Name }

func documents(rel *release.Release) []document {
	var out []document
	for _, text := range splitYAMLDocs(rel.Manifest) {
		for _, ref := range parseManifest(text, rel.Namespace) {
			d := document{OwnedRef: ref}
			_ = yaml.Unmarshal([]byte(text), &d.object)
			out = append(out, d)
		}
	}
	return out
}

// Change is what an action of Helm does to one object of a release: Create, Change,
// Same, Delete or Keep.
type Change struct {
	OwnedRef
	What string
}

// RollbackChanges are what a rollback from one revision to another does, by their
// manifests: Helm creates and changes what the target has, and deletes the rest, but
// what its policy keeps.
func RollbackChanges(from, to *release.Release) []Change {
	was := map[string]document{}
	for _, d := range documents(from) {
		was[d.key()] = d
	}
	var out []Change
	for _, d := range documents(to) {
		old, both := was[d.key()]
		delete(was, d.key())
		switch {
		case !both:
			out = append(out, Change{d.OwnedRef, "Create"})
		case reflect.DeepEqual(old.object, d.object):
			out = append(out, Change{d.OwnedRef, "Same"})
		default:
			out = append(out, Change{d.OwnedRef, "Change"})
		}
	}
	for _, d := range documents(from) {
		if _, left := was[d.key()]; left {
			out = append(out, Change{d.OwnedRef, goes(d)})
		}
	}
	return out
}

// UninstallChanges are what an uninstall does.
func UninstallChanges(rel *release.Release) []Change {
	var out []Change
	for _, d := range documents(rel) {
		out = append(out, Change{d.OwnedRef, goes(d)})
	}
	return out
}

func goes(d document) string {
	if strings.EqualFold(strings.TrimSpace(d.ResourcePolicy), "keep") {
		return "Keep"
	}
	return "Delete"
}

// HooksOf are the hooks of rel that run on one of the events, in Helm's order.
func HooksOf(rel *release.Release, events ...release.HookEvent) []*release.Hook {
	var out []*release.Hook
	for _, h := range rel.Hooks {
		if h != nil && slices.ContainsFunc(h.Events, func(e release.HookEvent) bool { return slices.Contains(events, e) }) {
			out = append(out, h)
		}
	}
	slices.SortStableFunc(out, func(a, b *release.Hook) int {
		if a.Weight != b.Weight {
			return a.Weight - b.Weight
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}
