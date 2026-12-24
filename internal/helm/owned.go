package helm

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/Vilsol/slox"
	"sigs.k8s.io/yaml"
)

// resourceGetter abstracts the cluster lookups that owned-resource discovery
// needs. Task 3 wires the real implementation.
type resourceGetter interface {
	// Exists checks whether (gvr, ns, name) currently exists in the cluster.
	Exists(ctx context.Context, contextName, gvr, namespace, name string) (bool, error)

	// ListByLabel lists objects of the given GVR in the given namespace
	// matching the label selector and returns each as an unstructured map.
	ListByLabel(ctx context.Context, contextName, gvr, namespace, labelSelector string) ([]map[string]any, error)

	// Kinds are those that the cluster serves, none if it cannot be asked.
	Kinds(contextName string) []Kind
}

// Kind is a kind that a cluster serves.
type Kind struct {
	GVR, Kind  string
	Namespaced bool
}

// eachOf runs fn for all of items, a few at a time.
func eachOf[T any](items []T, fn func(*T)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i := range items {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			fn(&items[i])
		})
	}
	wg.Wait()
}

// OwnedRef is a single resource owned by a Helm release.
type OwnedRef struct {
	APIVersion     string
	Kind           string
	GVR            string
	Namespace      string
	Name           string
	ResourcePolicy string
	Exists         bool
	// Unknown: the cluster did not say whether it exists.
	Unknown bool
}

// defaultLabelScanGVRs is the bounded set walked by the label-fallback pass.
// Keep this list short — broader scans require scanAll=true.
var defaultLabelScanGVRs = []string{
	"apps.v1.deployments",
	"apps.v1.statefulsets",
	"apps.v1.daemonsets",
	"apps.v1.replicasets",
	"core.v1.services",
	"core.v1.configmaps",
	"core.v1.secrets",
	"core.v1.serviceaccounts",
	"core.v1.persistentvolumeclaims",
	"networking.k8s.io.v1.ingresses",
	"networking.k8s.io.v1.networkpolicies",
	"batch.v1.jobs",
	"batch.v1.cronjobs",
	"rbac.authorization.k8s.io.v1.roles",
	"rbac.authorization.k8s.io.v1.rolebindings",
	"autoscaling.v2.horizontalpodautoscalers",
}

// ManagedBySelector selects what Helm manages. Helm names the owning release
// in annotations, which no selector reaches: OwnedBy checks them.
const ManagedBySelector = "app.kubernetes.io/managed-by=Helm"

// OwnedBy reports whether Helm's ownership annotations on obj name the
// release (releaseNamespace/releaseName).
func OwnedBy(obj map[string]any, releaseNamespace, releaseName string) bool {
	meta, _ := obj["metadata"].(map[string]any)
	annotations, _ := meta["annotations"].(map[string]any)
	name, _ := annotations["meta.helm.sh/release-name"].(string)
	ns, hasNS := annotations["meta.helm.sh/release-namespace"].(string)
	return name == releaseName && (!hasNS || ns == releaseNamespace)
}

// GetOwnedResources returns the union of (a) the resources declared in the
// release's manifest and (b) anything in the cluster bearing the standard
// Helm management labels for this release. Existence is filled in via the
// injected resourceGetter.
//
// If scanAll is true, the label-fallback pass walks every namespaced GVR
// the cluster serves instead of the bounded default set.
func (b *Backend) GetOwnedResources(
	ctx context.Context,
	contextName, namespace, releaseName string,
	scanAll bool,
	getter resourceGetter,
) ([]OwnedRef, error) {
	rel, err := b.releaseAtRevision(ctx, contextName, namespace, releaseName, 0)
	if err != nil {
		return nil, err
	}
	refs := parseManifest(rel.Manifest, namespace)

	kinds := getter.Kinds(contextName)
	served := make(map[string]Kind, len(kinds))
	for _, k := range kinds {
		served[k.GVR[:max(strings.LastIndex(k.GVR, "."), 0)]+"|"+k.Kind] = k
	}
	for i := range refs {
		gvr := refs[i].GVR
		if k, ok := served[gvr[:strings.LastIndex(gvr, ".")]+"|"+refs[i].Kind]; ok {
			refs[i].GVR = k.GVR
			if !k.Namespaced {
				refs[i].Namespace = ""
			}
		}
	}

	eachOf(refs, func(ref *OwnedRef) {
		ok, err := getter.Exists(ctx, contextName, ref.GVR, ref.Namespace, ref.Name)
		if err != nil {
			slox.Warn(ctx, "helm owned: existence check failed", "gvr", ref.GVR, "name", ref.Name, "err", err)
		}
		ref.Exists, ref.Unknown = ok, err != nil
	})

	// Label-fallback pass.
	scanGVRs := defaultLabelScanGVRs
	if scanAll {
		scanGVRs = nil
		for _, k := range kinds {
			if k.Namespaced {
				scanGVRs = append(scanGVRs, k.GVR)
			}
		}
	}
	seen := map[string]bool{}
	for _, r := range refs {
		seen[r.GVR+"|"+r.Namespace+"|"+r.Name] = true
	}
	type scan struct {
		gvr   string
		items []map[string]any
	}
	scans := make([]scan, len(scanGVRs))
	for i, gvr := range scanGVRs {
		scans[i].gvr = gvr
	}
	eachOf(scans, func(s *scan) {
		var err error
		if s.items, err = getter.ListByLabel(ctx, contextName, s.gvr, namespace, ManagedBySelector); err != nil {
			slox.Warn(ctx, "helm owned: label scan failed", "gvr", s.gvr, "err", err)
		}
	})
	for _, s := range scans {
		gvr := s.gvr
		for _, obj := range s.items {
			if !OwnedBy(obj, namespace, releaseName) {
				continue
			}
			meta, _ := obj["metadata"].(map[string]any)
			name, _ := meta["name"].(string)
			ns, _ := meta["namespace"].(string)
			if ns == "" {
				ns = namespace
			}
			key := gvr + "|" + ns + "|" + name
			if seen[key] {
				continue
			}
			seen[key] = true
			apiVersion, _ := obj["apiVersion"].(string)
			kind, _ := obj["kind"].(string)
			refs = append(refs, OwnedRef{
				APIVersion: apiVersion,
				Kind:       kind,
				GVR:        gvr,
				Namespace:  ns,
				Name:       name,
				Exists:     true,
			})
		}
	}

	sort.Slice(refs, func(i, j int) bool {
		if refs[i].GVR != refs[j].GVR {
			return refs[i].GVR < refs[j].GVR
		}
		if refs[i].Namespace != refs[j].Namespace {
			return refs[i].Namespace < refs[j].Namespace
		}
		return refs[i].Name < refs[j].Name
	})
	return refs, nil
}

// parseManifest splits a multi-document YAML manifest and returns OwnedRef
// entries for each meaningful document. defaultNS is used when a document
// omits metadata.namespace.
func parseManifest(manifest, defaultNS string) []OwnedRef {
	if strings.TrimSpace(manifest) == "" {
		return nil
	}
	docs := splitYAMLDocs(manifest)
	seen := map[string]bool{}
	out := make([]OwnedRef, 0, len(docs))
	for _, doc := range docs {
		if strings.TrimSpace(doc) == "" {
			continue
		}
		var m map[string]any
		if err := yaml.Unmarshal([]byte(doc), &m); err != nil || m == nil {
			continue
		}
		apiVersion, _ := m["apiVersion"].(string)
		kind, _ := m["kind"].(string)
		meta, _ := m["metadata"].(map[string]any)
		if meta == nil {
			continue
		}
		name, _ := meta["name"].(string)
		ns, _ := meta["namespace"].(string)
		if ns == "" {
			ns = defaultNS
		}
		if name == "" || apiVersion == "" || kind == "" {
			continue
		}
		policy := ""
		if anns, ok := meta["annotations"].(map[string]any); ok {
			if p, ok := anns["helm.sh/resource-policy"].(string); ok {
				policy = p
			}
		}
		gvr := apiVersionKindToGVR(apiVersion, kind)
		key := gvr + "|" + ns + "|" + name
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, OwnedRef{
			APIVersion:     apiVersion,
			Kind:           kind,
			GVR:            gvr,
			Namespace:      ns,
			Name:           name,
			ResourcePolicy: policy,
		})
	}
	return out
}

// splitYAMLDocs splits a manifest at its "---". One that is indented is in a text
// of a document. It strips empty and comment-only documents.
func splitYAMLDocs(manifest string) []string {
	lines := strings.Split(manifest, "\n")
	var docs []string
	var cur []string
	flush := func() {
		text := strings.Join(cur, "\n")
		cur = cur[:0]
		// Strip pure-comment / empty docs.
		hasContent := false
		for _, l := range strings.Split(text, "\n") {
			t := strings.TrimSpace(l)
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			hasContent = true
			break
		}
		if hasContent {
			docs = append(docs, text)
		}
	}
	for _, l := range lines {
		if rest, ok := strings.CutPrefix(l, "---"); ok && (rest == "" || strings.ContainsRune(" \t\r", rune(rest[0]))) {
			flush()
			l = rest // a comment, or the document itself
		}
		cur = append(cur, l)
	}
	flush()
	return docs
}

// apiVersionKindToGVR maps (apiVersion, kind) into the klados dot-separated
// GVR, guessing the plural: GetOwnedResources corrects it for what the cluster
// serves.
func apiVersionKindToGVR(apiVersion, kind string) string {
	group := ""
	version := apiVersion
	if i := strings.Index(apiVersion, "/"); i >= 0 {
		group = apiVersion[:i]
		version = apiVersion[i+1:]
	}
	if group == "" {
		group = "core"
	}
	return fmt.Sprintf("%s.%s.%s", group, version, pluralise(strings.ToLower(kind)))
}

func pluralise(s string) string {
	switch {
	case strings.HasSuffix(s, "s"), strings.HasSuffix(s, "x"), strings.HasSuffix(s, "ch"), strings.HasSuffix(s, "sh"):
		return s + "es"
	case strings.HasSuffix(s, "y") && len(s) > 1 && !isVowel(s[len(s)-2]):
		return s[:len(s)-1] + "ies"
	default:
		return s + "s"
	}
}

func isVowel(b byte) bool {
	switch b {
	case 'a', 'e', 'i', 'o', 'u':
		return true
	}
	return false
}
