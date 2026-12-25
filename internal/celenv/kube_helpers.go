package celenv

import (
	"fmt"
	"sort"
	"strings"

	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

func strMapVal(m map[string]string) ref.Val { return types.DefaultTypeAdapter.NativeToValue(m) }

// ref(gvr, ns, name) -> {gvr, namespace, name}.
func objectRef(gvr, ns, name ref.Val) ref.Val {
	return strMapVal(map[string]string{"gvr": string(gvr.(types.String)), "namespace": string(ns.(types.String)), "name": string(name.(types.String))})
}

// refOf(map, ns = ”, group = ”) -> map: a ref from an owner reference (apiVersion,
// kind, name) or a typed reference (group, kind, name; apiGroup as
// TypedLocalObjectReference spells it). The reference's own namespace wins
// over ns, and its own group over group. text is kind/name. The host resolves the GVR and the kind's scope.
func refOf(r, ns, group ref.Val) ref.Val {
	m, ok := asMap(unopt(r))
	if !ok {
		return errorf("refOf: %s is no reference", describe(r))
	}
	kind, name := str0(m, "kind"), str0(m, "name")
	if kind == "" || name == "" {
		return errorf("refOf: a reference needs a kind and a name")
	}
	out := map[string]string{"kind": kind, "name": name, "text": kind + "/" + name}
	switch {
	case str0(m, "apiVersion") != "":
		out["apiVersion"] = str0(m, "apiVersion")
	case str0(m, "group") != "":
		out["group"] = str0(m, "group")
	case str0(m, "apiGroup") != "":
		out["group"] = str0(m, "apiGroup")
	case group != types.String(""):
		out["group"] = string(group.(types.String))
	}
	namespace := str0(m, "namespace")
	if namespace == "" {
		namespace = string(ns.(types.String))
	}
	if namespace != "" {
		out["namespace"] = namespace
	}
	return strMapVal(out)
}

// readSelector reads a LabelSelector ({matchLabels, matchExpressions}), a
// plain label map, or a selector string ("app=web,tier!=db").
func readSelector(name string, v ref.Val) (labels.Selector, ref.Val) {
	v = unopt(v)
	if s, ok := v.(types.String); ok {
		sel, err := labels.Parse(string(s))
		if err != nil {
			return nil, errorf("%s: %v", name, err)
		}
		return sel, nil
	}
	m, ok := asMap(v)
	if !ok {
		return nil, errorf("%s: %s is no selector", name, describe(v))
	}
	if isLabelSelector(m) {
		var ls metav1.LabelSelector
		if err := fromNativeJSON(m, &ls); err != nil {
			return nil, errorf("%s: %v", name, err)
		}
		sel, err := metav1.LabelSelectorAsSelector(&ls)
		if err != nil {
			return nil, errorf("%s: %v", name, err)
		}
		return sel, nil
	}
	set, err := stringMap(m)
	if err != nil {
		return nil, errorf("%s: %v", name, err)
	}
	sel, err := labels.ValidatedSelectorFromSet(set)
	if err != nil {
		return nil, errorf("%s: %v", name, err)
	}
	return sel, nil
}

func isLabelSelector(m map[string]any) bool {
	if len(m) == 0 {
		return false
	}
	for k := range m {
		if k != "matchLabels" && k != "matchExpressions" {
			return false
		}
	}
	return true
}

func stringMap(m map[string]any) (map[string]string, error) {
	out := make(map[string]string, len(m))
	var bad []string
	for k, v := range m {
		s, ok := v.(string)
		if !ok {
			bad = append(bad, k)
			continue
		}
		out[k] = s
	}
	if len(bad) > 0 {
		// The first in key order, so the message does not depend on Go's
		// map order.
		sort.Strings(bad)
		return nil, fmt.Errorf("label %q has a %T value, not a string", bad[0], m[bad[0]])
	}
	return out, nil
}

// selectorString(map) -> string: a label map or LabelSelector as kubectl
// writes it, keys sorted: "app=web,tier=fe"; "" for an empty one.
func selectorString(v ref.Val) ref.Val {
	sel, err := readSelector("selectorString", v)
	if err != nil {
		return err
	}
	return types.String(sel.String())
}

// matchesSelector(labels, selector) -> bool. labels null is no labels. An
// empty LabelSelector matches everything, a null selector nothing, as in
// Kubernetes.
func matchesSelector(lv, sv ref.Val) ref.Val {
	if _, null := unopt(sv).(types.Null); null {
		return types.False
	}
	sel, err := readSelector("matchesSelector", sv)
	if err != nil {
		return err
	}
	set := labels.Set{}
	if _, null := unopt(lv).(types.Null); !null {
		m, ok := asMap(unopt(lv))
		if !ok {
			return errorf("matchesSelector: labels are %s, not a map", describe(lv))
		}
		s, e := stringMap(m)
		if e != nil {
			return errorf("matchesSelector: %v", e)
		}
		set = s
	}
	return types.Bool(sel.Matches(set))
}

// parseImage(string) -> {registry, repository, tag, digest}. The registry
// is the first path component when it has a dot or a port or is localhost,
// else docker.io; the repository is as written (no library/ prefix); the
// tag is latest when there is neither tag nor digest.
func parseImage(v ref.Val) ref.Val {
	s := strings.TrimSpace(string(v.(types.String)))
	if s == "" {
		return errorf("parseImage: empty image reference")
	}
	out := map[string]string{"registry": "docker.io", "repository": "", "tag": "", "digest": ""}
	if i := strings.Index(s, "@"); i >= 0 {
		out["digest"] = s[i+1:]
		s = s[:i]
	}
	if i := strings.LastIndex(s, ":"); i > strings.LastIndex(s, "/") {
		out["tag"] = s[i+1:]
		s = s[:i]
	}
	if i := strings.Index(s, "/"); i > 0 {
		if first := s[:i]; strings.ContainsAny(first, ".:") || first == "localhost" {
			out["registry"] = first
			s = s[i+1:]
		}
	}
	if s == "" {
		return errorf("parseImage: %s has no repository", describe(v))
	}
	out["repository"] = s
	if out["tag"] == "" && out["digest"] == "" {
		out["tag"] = "latest"
	}
	return strMapVal(out)
}
