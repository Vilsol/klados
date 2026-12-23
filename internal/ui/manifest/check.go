package manifest

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/schema"
	"github.com/Vilsol/klados/internal/ui/editor/text"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// named is a kind as an object says it.
type named struct{ apiVersion, kind string }

// known is what the checks go by. It is never changed, so they may run on any
// goroutine.
type known struct {
	kinds map[named]backend.Kind
	// namespaces is nil while they are not known.
	namespaces map[string]bool
	schemas    map[string]*schema.Schema // by GVR
	namespace  string
	create     bool
}

func byName(kinds []backend.Kind) map[named]backend.Kind {
	if len(kinds) == 0 {
		return nil
	}
	out := map[named]backend.Kind{}
	for _, k := range kinds {
		if api := apiVersionOf(k.GVR); api != "" {
			out[named{api, k.Kind}] = k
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

// items are the objects of a text, namespaces first, and what is wrong with
// them, by line.
func (k *known) items(docs []yamledit.Doc) (out []*Item, wrong []yamledit.Error) {
	made := map[string]bool{} // the namespaces that the text has
	for _, doc := range docs {
		if doc.Object["apiVersion"] == "v1" && doc.Object["kind"] == "Namespace" {
			made[(&unstructured.Unstructured{Object: doc.Object}).GetName()] = true
		}
	}
	seen := map[string]int{}
	for i := range docs {
		item, field, why := k.item(&docs[i])
		id := item.GVR + " " + item.Namespace + "/" + item.Name
		switch {
		case why != "":
		case seen[id] != 0:
			why = fmt.Sprintf("it is the same object as that of line %d", seen[id])
		case item.Namespace != "" && made[item.Namespace] && !k.namespaces[item.Namespace]:
			item.Trial.Untried = "its namespace is made with it"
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
	return out, wrong
}

func order(i *Item) int {
	if i.GVR == "core.v1.namespaces" {
		return 0
	}
	return 1
}

// item is an object as it is sent, or what is wrong with it, at which field.
func (k *known) item(doc *yamledit.Doc) (item *Item, field, why string) {
	u := unstructured.Unstructured{Object: doc.Object}
	item = &Item{Kind: u.GetKind(), Name: u.GetName(), Namespace: u.GetNamespace(), Line: doc.Line, object: doc.Object, doc: doc}
	if item.Name == "" && k.create {
		item.Name = u.GetGenerateName()
	}
	switch {
	case u.GetAPIVersion() == "":
		return item, "apiVersion", "apiVersion is missing"
	case item.Kind == "":
		return item, "kind", "kind is missing"
	}
	kind, ok := k.kinds[named{u.GetAPIVersion(), item.Kind}]
	switch {
	case !ok && k.kinds != nil:
		return item, "kind", fmt.Sprintf("the cluster has no %s in %s", item.Kind, u.GetAPIVersion())
	case item.Name == "":
		return item, "metadata.name", "metadata.name is missing"
	}
	item.GVR = kind.GVR
	switch {
	case !kind.Namespaced:
		item.Namespace = ""
		unstructured.RemoveNestedField(doc.Object, "metadata", "namespace")
	case item.Namespace == "":
		item.Namespace = k.namespace
		u.SetNamespace(k.namespace)
	}
	// The cluster has these for itself, and refuses an object that brings some.
	unstructured.RemoveNestedField(doc.Object, "metadata", "managedFields")
	return item, "", ""
}

// lint is the Linter of the text.
func (d *Draft) lint(t string) ([]editor.Diagnostic, error) {
	if strings.TrimSpace(t) == "" {
		return nil, nil
	}
	r, k := text.New(t), d.known.Load()
	docs, err := yamledit.ParseAll(t)
	if at, is := errors.AsType[*yamledit.Error](err); is {
		return []editor.Diagnostic{editor.LineProblem(r, at.Line, at.Text)}, nil
	}
	var out []editor.Diagnostic
	if k.kinds != nil {
		_, wrong := k.items(docs)
		for _, at := range wrong {
			out = append(out, editor.LineProblem(r, at.Line, at.Text))
		}
	}
	more, err := schema.Validate(t, func(apiVersion, kind string) *schema.Schema {
		of := k.kinds[named{apiVersion, kind}]
		if k.schemas[of.GVR] == nil {
			d.opt.Post(func() { d.schemaOf(apiVersion, kind) })
		}
		return k.schemas[of.GVR]
	})
	if errors.Is(err, schema.ErrTooLarge) {
		err = nil
	}
	return append(out, more...), err
}

var firstName = regexp.MustCompile(`(?m)^( +)name:.*\n`)

// filled is a template with what is known of the object: its kind, where the
// template does not have it, and its namespace, below its name.
func filled(content string, kind backend.Kind, namespace string) string {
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
