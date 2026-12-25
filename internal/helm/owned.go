package helm

import (
	"cmp"
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Vilsol/slox"
	release "helm.sh/helm/v4/pkg/release/v1"
	"sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/caught"
)

// Getter reads the objects of a release.
type Getter interface {
	// Get is an object, nil for none.
	Get(ctx context.Context, contextName, gvr, namespace, name string) (map[string]any, error)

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
	var wg caught.Group
	slots := make(chan struct{}, 8)
	for i := range items {
		slots <- struct{}{}
		wg.Go(context.Background(), "reading what a Helm release owns", func() {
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
	// Live is the object as the cluster has it, nil for none, and Err why it could
	// not be read.
	Live map[string]any
	Err  error
}

// defaultLabelScanGVRs is the bounded set walked by the label-fallback pass.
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

// lookUp reads the objects, with the GVR and, for one of the whole cluster, the
// namespace that the cluster knows them by.
func lookUp(ctx context.Context, contextName string, refs []OwnedRef, g Getter) {
	served := map[string]Kind{}
	for _, k := range g.Kinds(contextName) {
		served[k.GVR[:max(strings.LastIndex(k.GVR, "."), 0)]+"|"+k.Kind] = k
	}
	eachOf(refs, func(ref *OwnedRef) {
		if k, ok := served[ref.GVR[:strings.LastIndex(ref.GVR, ".")]+"|"+ref.Kind]; ok {
			ref.GVR = k.GVR
			if !k.Namespaced {
				ref.Namespace = ""
			}
		}
		if ref.Live, ref.Err = g.Get(ctx, contextName, ref.GVR, ref.Namespace, ref.Name); ref.Err != nil {
			slox.Debug(ctx, "helm owned: object could not be read", "gvr", ref.GVR, "name", ref.Name, "error", ref.Err)
		}
	})
}

// Owned are the objects in the manifest of a release, and what else is marked as its
// own in the cluster.
func Owned(ctx context.Context, contextName string, rel *release.Release, getter Getter) []OwnedRef {
	namespace := rel.Namespace
	refs := refsOf(documents(rel.Manifest, namespace))
	lookUp(ctx, contextName, refs, getter)

	// Label-fallback pass.
	seen := map[string]bool{}
	for _, r := range refs {
		seen[r.GVR+"|"+r.Namespace+"|"+r.Name] = true
	}
	type scan struct {
		gvr   string
		items []map[string]any
	}
	scans := make([]scan, len(defaultLabelScanGVRs))
	for i, gvr := range defaultLabelScanGVRs {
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
			if !OwnedBy(obj, namespace, rel.Name) {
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
				Live:       obj,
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
	return refs
}

// document is one object of a manifest.
type document struct {
	OwnedRef
	object map[string]any
	// keep: its document has the policy to keep it. That of an object in a list is
	// the list's.
	keep bool
}

// key is what makes it the same object to Helm.
func (d document) key() string {
	group, _, _ := strings.Cut(d.APIVersion, "/")
	if group == d.APIVersion {
		group = ""
	}
	return group + "|" + d.Kind + "|" + d.Namespace + "|" + d.Name
}

func refsOf(docs []document) []OwnedRef {
	refs := make([]OwnedRef, len(docs))
	for i, d := range docs {
		refs[i] = d.OwnedRef
	}
	return refs
}

// documents are the objects of a manifest, also those in lists, each once.
// defaultNS is the namespace of one that names none.
func documents(manifest, defaultNS string) []document {
	seen := map[string]bool{}
	var out []document
	for _, part := range splitManifest(manifest) {
		var m map[string]any
		if err := yaml.Unmarshal([]byte(part.text), &m); err != nil {
			continue
		}
		keep := strings.EqualFold(strings.TrimSpace(policyOf(m)), "keep")
		for _, obj := range flat(m) {
			apiVersion, _ := obj["apiVersion"].(string)
			kind, _ := obj["kind"].(string)
			meta, _ := obj["metadata"].(map[string]any)
			name, _ := meta["name"].(string)
			ns, _ := meta["namespace"].(string)
			if name == "" || apiVersion == "" || kind == "" {
				continue
			}
			d := document{object: obj, keep: keep, OwnedRef: OwnedRef{
				APIVersion: apiVersion, Kind: kind, GVR: apiVersionKindToGVR(apiVersion, kind),
				Namespace: cmp.Or(ns, defaultNS), Name: name, ResourcePolicy: policyOf(obj),
			}}
			if !seen[d.key()] {
				seen[d.key()] = true
				out = append(out, d)
			}
		}
	}
	return out
}

func policyOf(obj map[string]any) string {
	meta, _ := obj["metadata"].(map[string]any)
	annotations, _ := meta["annotations"].(map[string]any)
	policy, _ := annotations["helm.sh/resource-policy"].(string)
	return policy
}

// flat is obj, or the objects in it if it is a list. As for the API machinery, those
// of a ConfigMapList need not say that they are ConfigMaps.
func flat(obj map[string]any) []map[string]any {
	items, list := obj["items"].([]any)
	if !list {
		return []map[string]any{obj}
	}
	kind, _ := obj["kind"].(string)
	kind = strings.TrimSuffix(kind, "List")
	var out []map[string]any
	for _, item := range items {
		item, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if own, _ := item["kind"].(string); own == "" && kind != "" {
			item["kind"], item["apiVersion"] = kind, obj["apiVersion"]
		}
		out = append(out, flat(item)...)
	}
	return out
}

// part is a document of a manifest behind what separates it from the one before: ""
// for the first, "---", or "..." which ends one.
type part struct{ separator, text string }

// splitManifest cuts a manifest where YAML does. A "---" that is indented is in a text
// of a document. What it returns is all of the manifest.
func splitManifest(manifest string) []part {
	out := []part{{}}
	start := 0
	for at := 0; at < len(manifest); {
		line := manifest[at:]
		if i := strings.IndexByte(line, '\n'); i >= 0 {
			line = line[:i+1]
		}
		if (strings.HasPrefix(line, "---") || strings.HasPrefix(line, "...")) && (len(line) == 3 || strings.ContainsRune(" \t\r\n", rune(line[3]))) {
			out[len(out)-1].text = manifest[start:at]
			out = append(out, part{separator: line[:3]})
			start = at + 3 // a comment, or the document itself, may follow
		}
		at += len(line)
	}
	out[len(out)-1].text = manifest[start:]
	return out
}

// apiVersionKindToGVR maps (apiVersion, kind) into the klados dot-separated
// GVR, guessing the plural: lookUp corrects it for what the cluster serves.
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
