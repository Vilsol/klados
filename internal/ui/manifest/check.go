package manifest

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/schema"
	"github.com/Vilsol/klados/internal/ui/editor/text"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// known is what the checks go by. It is never changed, so they may run on any
// goroutine.
type known struct {
	// kinds are those that the cluster lists, nil while they are not known, and found
	// the others that it was asked about.
	kinds map[backend.KindName]backend.Kind
	found map[backend.KindName]backend.Found
	// namespaces is nil while they are not known, and looked says that they are, or
	// that it was found out why not.
	namespaces map[string]bool
	looked     bool
	schemas    map[string]*schema.Schema // by GVR
	namespace  string
	create     bool
}

func (k *known) kind(name backend.KindName) (kind backend.Found, asked bool) {
	if kind, listed := k.kinds[name]; listed {
		return backend.Found{Kind: kind}, true
	}
	kind, asked = k.found[name]
	return kind, asked
}

func nameOf(obj map[string]any) backend.KindName {
	u := unstructured.Unstructured{Object: obj}
	return backend.KindName{APIVersion: u.GetAPIVersion(), Kind: u.GetKind()}
}

// unasked are the kinds that the cluster is still to be asked about.
func (k *known) unasked(docs []yamledit.Doc) (out []backend.KindName) {
	for _, doc := range docs {
		name := nameOf(doc.Object)
		if _, asked := k.kind(name); !asked && !doc.Partial && name.APIVersion != "" && name.Kind != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// defined are the kinds that an object defines, if it is a CustomResourceDefinition.
func defined(obj map[string]any) map[backend.KindName]backend.Kind {
	if (&unstructured.Unstructured{Object: obj}).GetKind() != "CustomResourceDefinition" {
		return nil
	}
	of := func(path ...string) string {
		s, _, _ := unstructured.NestedString(obj, append([]string{"spec"}, path...)...)
		return s
	}
	all, _, _ := unstructured.NestedFieldNoCopy(obj, "spec", "versions")
	versions, _ := all.([]any)
	out := map[backend.KindName]backend.Kind{}
	for _, v := range versions {
		if v, _ := v.(map[string]any); v["served"] == true {
			group := of("group") + "/" + fmt.Sprint(v["name"])
			if gvr, err := resource.GVRStringFromAPIResource(group, of("names", "plural")); err == nil {
				out[backend.KindName{APIVersion: group, Kind: of("names", "kind")}] = backend.Kind{GVR: gvr, Kind: of("names", "kind"), Namespaced: of("scope") == "Namespaced"}
			}
		}
	}
	return out
}

func byName(kinds []backend.Kind) map[backend.KindName]backend.Kind {
	if len(kinds) == 0 {
		return nil
	}
	out := map[backend.KindName]backend.Kind{}
	for _, k := range kinds {
		if api := apiVersionOf(k.GVR); api != "" {
			out[backend.KindName{APIVersion: api, Kind: k.Kind}] = k
		}
	}
	return out
}

func apiVersionOf(gvr string) string {
	g, err := resource.ParseGVR(gvr)
	if err != nil {
		return ""
	}
	return g.GroupVersion().String()
}

func namesIn(ns backend.Namespaces) map[string]bool {
	if ns.Status.State != realtime.StateLive {
		return nil
	}
	out := map[string]bool{}
	for _, name := range ns.Names {
		out[name] = true
	}
	return out
}

func with[V any](m map[string]V, key string, v V) map[string]V {
	m = maps.Clone(m)
	if m == nil {
		m = map[string]V{}
	}
	m[key] = v
	return m
}

// items are the objects of a text in the order in which they are sent, and what is
// wrong with them, by line.
func (k *known) items(docs []yamledit.Doc) (out []*Item, wrong []yamledit.Error) {
	made := map[string]bool{} // the namespaces that the text has
	kinds := map[backend.KindName]backend.Kind{}
	for _, doc := range docs {
		if nameOf(doc.Object) == (backend.KindName{APIVersion: "v1", Kind: "Namespace"}) {
			made[(&unstructured.Unstructured{Object: doc.Object}).GetName()] = true
		}
		maps.Copy(kinds, defined(doc.Object))
	}
	seen := map[string]int{}
	definitions := map[backend.KindName]*Item{}
	for i := range docs {
		if docs[i].Partial {
			continue // what is not in it may only be left out
		}
		item, field, why := k.item(&docs[i], kinds)
		for name := range defined(docs[i].Object) {
			definitions[name] = item
		}
		id := item.GVR + " " + item.Namespace + "/" + item.Name
		switch {
		case why != "" || item.GVR == "":
		case seen[id] != 0 && !item.unnamed:
			why = fmt.Sprintf("it is the same object as that of line %d", seen[id])
		case item.Namespace != "" && made[item.Namespace] && !k.namespaces[item.Namespace]:
			item.Trial.Untried = cmp.Or(item.Trial.Untried, "its namespace is made with it")
		case item.Namespace != "" && k.namespaces != nil && !k.namespaces[item.Namespace]:
			field, why = "metadata.namespace", fmt.Sprintf("there is no namespace %s in the cluster", item.Namespace)
		}
		if why != "" {
			at := yamledit.Error{Line: docs[i].LineOf(field), Text: why}
			item.State, item.Err = Barred, &at
			wrong = append(wrong, at)
		} else {
			seen[id] = item.Line
		}
		out = append(out, item)
	}
	slices.SortStableFunc(out, func(a, b *Item) int { return order(a) - order(b) })
	for n, item := range out {
		if item.ID = n; item.Trial.Untried == ofItsKind {
			item.definition = definitions[nameOf(item.object)]
		}
	}
	return out, wrong
}

const ofItsKind = "its kind is made with it"

// order has first what others are made in, or of.
func order(i *Item) int {
	switch i.GVR {
	case "core.v1.namespaces":
		return 0
	case "apiextensions.k8s.io.v1.customresourcedefinitions":
		return 1
	}
	return 2
}

// item is an object as it is sent, or what is wrong with it, at which field. made are
// the kinds that the text defines. It has no GVR while its kind is not known.
func (k *known) item(doc *yamledit.Doc, made map[backend.KindName]backend.Kind) (item *Item, field, why string) {
	u := unstructured.Unstructured{Object: doc.Object}
	item = &Item{Kind: u.GetKind(), Name: u.GetName(), Namespace: u.GetNamespace(), Line: doc.Line, object: doc.Object, sends: doc.Object, doc: doc}
	if item.Name == "" && k.create {
		item.Name, item.unnamed = u.GetGenerateName(), true
	}
	switch {
	case u.GetAPIVersion() == "":
		return item, "apiVersion", "apiVersion is missing"
	case item.Kind == "":
		return item, "kind", "kind is missing"
	}
	kind, asked := k.kind(nameOf(doc.Object))
	if own, ok := made[nameOf(doc.Object)]; ok && kind.GVR == "" && kind.Err == nil {
		kind.Kind, item.Trial.Untried = own, ofItsKind
	}
	switch {
	case kind.Err != nil:
		return item, "kind", fmt.Sprintf("it is not known whether the cluster has %s in %s: %s", item.Kind, u.GetAPIVersion(), cluster.Cause(kind.Err))
	case asked && kind.GVR == "":
		return item, "kind", fmt.Sprintf("the cluster has no %s in %s", item.Kind, u.GetAPIVersion())
	case item.Name == "":
		return item, "metadata.name", "metadata.name is missing"
	case kind.GVR == "":
		return item, "", ""
	}
	item.GVR = kind.GVR
	switch {
	case !kind.Namespaced:
		item.Namespace = ""
		unstructured.RemoveNestedField(doc.Object, "metadata", "namespace")
	case item.Namespace == "":
		item.Namespace, item.filled = k.namespace, true
		u.SetNamespace(k.namespace)
	}
	// The cluster has these for itself, and refuses an object that brings some.
	unstructured.RemoveNestedField(doc.Object, "metadata", "managedFields")
	return item, "", ""
}

// Wrong is what is wrong with a text, by line: its syntax, and what klados knows of the
// cluster by now. When it knows more Recheck runs. It is for any goroutine.
func (d *Draft) Wrong(t string) []yamledit.Error {
	_, wrong := d.wrong(t, d.known.Load())
	return wrong
}

func (d *Draft) wrong(t string, k *known) (docs []yamledit.Doc, wrong []yamledit.Error) {
	read, wrong := yamledit.Check(t)
	for _, doc := range read {
		items, more := yamledit.Items(doc)
		docs, wrong = append(docs, items...), append(wrong, more...)
	}
	if k.kinds != nil {
		_, more := k.items(docs)
		wrong = append(wrong, more...)
		if names := k.unasked(docs); len(names) > 0 {
			d.opt.Post(func() { d.find(names) })
		}
	}
	return docs, wrong
}

// lint is the Linter of the text.
func (d *Draft) lint(t string) ([]editor.Diagnostic, error) {
	if strings.TrimSpace(t) == "" {
		return nil, nil
	}
	r, k := text.New(t), d.known.Load()
	docs, wrong := d.wrong(t, k)
	return schema.Validate(r, docs, wrong, func(apiVersion, kind string) *schema.Schema {
		of, _ := k.kind(backend.KindName{APIVersion: apiVersion, Kind: kind})
		if k.schemas[of.GVR] == nil {
			d.opt.Post(func() { d.schemaOf(apiVersion, kind) })
		}
		return k.schemas[of.GVR]
	}), nil
}

var firstName = regexp.MustCompile(`(?m)^( +)name:.*\n`)

// Filled is a template with what is known of the object: its kind, where the
// template does not have it, and its namespace, below its name.
func Filled(content string, kind backend.Kind, namespace string) string {
	content = strings.Replace(content, `apiVersion: ""`, "apiVersion: "+apiVersionOf(kind.GVR), 1)
	content = strings.Replace(content, `kind: ""`, "kind: "+kind.Kind, 1)
	if !kind.Namespaced || strings.Contains(content, "namespace:") {
		return content
	}
	at := firstName.FindStringSubmatchIndex(content)
	if at == nil {
		return content
	}
	return content[:at[1]] + content[at[2]:at[3]] + "namespace: " + namespace + "\n" + content[at[1]:]
}
