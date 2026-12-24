package helm

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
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

// UserValues are the values that somebody gave, ComputedValues those with the
// chart's defaults under them.
func UserValues(rel *release.Release) map[string]any {
	values, _ := deepCopyMap(rel.Config).(map[string]any)
	return values
}

func ComputedValues(rel *release.Release) map[string]any { return mergedValues(rel) }

// Dots writes dots in place of what may be secret. Where it is not the same in all
// the texts that Note saw, a number says which of them has which: "•••••••• (2)".
type Dots map[string][]any

// Note takes in the values that Hide is to tell apart.
func (d Dots) Note(v any, at string) {
	eachValue(v, at, func(at string, v any) any {
		if !slices.ContainsFunc(d[at], func(x any) bool { return reflect.DeepEqual(x, v) }) {
			d[at] = append(d[at], v)
		}
		return v
	})
}

// Hide is v with dots for every text and number that is not empty.
func (d Dots) Hide(v any, at string) any {
	return eachValue(v, at, func(at string, v any) any {
		if len(d[at]) < 2 {
			return MaskValue
		}
		return fmt.Sprintf("%s (%d)", MaskValue, 1+slices.IndexFunc(d[at], func(x any) bool { return reflect.DeepEqual(x, v) }))
	})
}

func eachValue(v any, at string, to func(at string, v any) any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			out[k] = eachValue(x, at+"\x00"+k, to)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = eachValue(x, at+"\x00"+strconv.Itoa(i), to)
		}
		return out
	case nil, bool:
		return v
	case string:
		if v == "" {
			return v
		}
	}
	return to(at, v)
}

// ValuesTexts are the values of several revisions as YAML, "" for none. Unless
// shown, only their names are there.
func ValuesTexts(values []map[string]any, shown bool) []string {
	dots := Dots{}
	for _, v := range slices.Backward(values) {
		dots.Note(v, "")
	}
	out := make([]string, len(values))
	for i, v := range values {
		if len(v) == 0 {
			continue
		}
		var x any = v
		if !shown {
			x = dots.Hide(v, "")
		}
		b, _ := yaml.Marshal(x)
		out[i] = string(b)
	}
	return out
}

// Document is one object of a manifest.
type Document struct {
	APIVersion, Kind, Namespace, Name string
	// Policy is its helm.sh/resource-policy.
	Policy string
	object map[string]any
}

func (d Document) key() string { return d.Kind + "|" + d.Namespace + "|" + d.Name }

// documentStart is the line between two documents. One that is indented belongs to a
// text in a document.
var documentStart = regexp.MustCompile(`(?m)^---(?:[ \t].*)?$\n?`)

// Documents are the objects of a manifest in their order, those of lists too. One
// that does not say its namespace is in the one given.
func Documents(manifest, namespace string) []Document {
	var out []Document
	for _, text := range documentStart.Split(manifest, -1) {
		var obj map[string]any
		if yaml.Unmarshal([]byte(text), &obj) == nil {
			out = append(out, objectsOf(obj, namespace)...)
		}
	}
	return out
}

func objectsOf(obj map[string]any, namespace string) []Document {
	var out []Document
	for _, o := range flat(obj) {
		if d := documentOf(o, namespace); d.Kind != "" && d.Name != "" && d.APIVersion != "" {
			out = append(out, d)
		}
	}
	return out
}

// flat is obj, or the items of a list.
func flat(obj map[string]any) []map[string]any {
	kind, _ := obj["kind"].(string)
	items, ok := obj["items"].([]any)
	if !ok || !strings.HasSuffix(kind, "List") {
		return []map[string]any{obj}
	}
	var out []map[string]any
	for _, item := range items {
		if o, ok := item.(map[string]any); ok {
			out = append(out, flat(o)...)
		}
	}
	return out
}

func documentOf(obj map[string]any, namespace string) Document {
	meta, _ := obj["metadata"].(map[string]any)
	annotations, _ := meta["annotations"].(map[string]any)
	d := Document{Namespace: namespace, object: obj}
	d.APIVersion, _ = obj["apiVersion"].(string)
	d.Kind, _ = obj["kind"].(string)
	d.Name, _ = meta["name"].(string)
	d.Policy, _ = annotations["helm.sh/resource-policy"].(string)
	if ns, _ := meta["namespace"].(string); ns != "" {
		d.Namespace = ns
	}
	return d
}

// ManifestTexts are the manifests of several revisions, unless shown with dots for
// the values of Secrets, and how many Secrets each has.
func ManifestTexts(manifests []string, shown bool) (texts []string, secrets []int) {
	dots := Dots{}
	for _, m := range slices.Backward(manifests) {
		for _, doc := range documentStart.Split(m, -1) {
			eachSecret(doc, func(o map[string]any, field, at string) { dots.Note(o[field], at) })
		}
	}
	for _, m := range manifests {
		var out strings.Builder
		n := 0
		write := func(doc string) {
			if hidden, is := dots.document(doc); is {
				n++
				if !shown {
					doc = hidden
				}
			}
			out.WriteString(doc)
		}
		at := 0
		for _, sep := range documentStart.FindAllStringIndex(m, -1) {
			write(m[at:sep[0]])
			out.WriteString(m[sep[0]:sep[1]])
			at = sep[1]
		}
		write(m[at:])
		texts, secrets = append(texts, strings.TrimSpace(out.String())), append(secrets, n)
	}
	return texts, secrets
}

// document is a document of a manifest that is a Secret, or a list with one, or may
// be one, with dots for its values; is says whether it is.
func (d Dots) document(doc string) (text string, is bool) {
	obj, is, err := eachSecret(doc, func(o map[string]any, field, at string) { o[field] = d.Hide(o[field], at) })
	if err != nil {
		return "# Hidden: it is no valid YAML, and may be a Secret\n", strings.Contains(doc, "Secret")
	}
	if !is {
		return "", false
	}
	var out strings.Builder
	for line := range strings.Lines(doc) {
		if !strings.HasPrefix(line, "#") {
			break
		}
		out.WriteString(line)
	}
	b, _ := yaml.Marshal(obj)
	out.Write(b)
	return out.String(), true
}

// eachSecret calls fn for the fields with values of every Secret in a document,
// which it returns as fn left it.
func eachSecret(doc string, fn func(o map[string]any, field, at string)) (obj map[string]any, any bool, err error) {
	if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
		return nil, false, err
	}
	for _, o := range flat(obj) {
		if o["kind"] != "Secret" {
			continue
		}
		any = true
		for _, field := range []string{"data", "stringData"} {
			if o[field] != nil {
				fn(o, field, documentOf(o, "").key()+"\x00"+field)
			}
		}
	}
	return obj, any, nil
}

// Change is what an action of Helm does to one object of a release: Create, Change,
// Same, Delete or Keep.
type Change struct {
	Document
	What string
}

// RollbackChanges are what a rollback from one revision to another does, by their
// manifests: Helm creates and changes what the target has, and deletes the rest, but
// what its policy keeps.
func RollbackChanges(from, to *release.Release) []Change {
	was := map[string]Document{}
	for _, d := range Documents(from.Manifest, from.Namespace) {
		was[d.key()] = d
	}
	var out []Change
	for _, d := range Documents(to.Manifest, to.Namespace) {
		old, both := was[d.key()]
		delete(was, d.key())
		switch {
		case !both:
			out = append(out, Change{d, "Create"})
		case reflect.DeepEqual(old.object, d.object):
			out = append(out, Change{d, "Same"})
		default:
			out = append(out, Change{d, "Change"})
		}
	}
	for _, d := range Documents(from.Manifest, from.Namespace) {
		if _, left := was[d.key()]; left {
			out = append(out, Change{d, goes(d)})
		}
	}
	return out
}

// UninstallChanges are what an uninstall does.
func UninstallChanges(rel *release.Release) []Change {
	var out []Change
	for _, d := range Documents(rel.Manifest, rel.Namespace) {
		out = append(out, Change{d, goes(d)})
	}
	return out
}

func goes(d Document) string {
	if strings.EqualFold(strings.TrimSpace(d.Policy), "keep") {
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
