package yamledit

import (
	"errors"
	"fmt"
	"math"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/util/json"
)

// mostAliased is how many nodes of a text may come of aliases: a few lines of them
// can be billions.
const mostAliased = 400_000

// valuesOf is the object of a node, with the first of what is there twice. It is
// nil for what is none, or cannot be walked through. aliased counts the nodes of the
// text that came of aliases.
func valuesOf(root *yaml.Node, aliased *int) (map[string]any, []Error) {
	if root.Kind != yaml.MappingNode {
		return nil, []Error{{root.Line, "this is not an object"}}
	}
	asStrings(root)
	before := *aliased
	d := decoder{open: map[*yaml.Node]bool{}, aliased: aliased}
	data, err := json.Marshal(d.value(root))
	if *aliased > max(before, mostAliased) {
		return nil, []Error{{Text: "document contains excessive aliasing"}}
	}
	if d.endless {
		return nil, d.wrong
	}
	// The numbers of an object are int64 or float64.
	obj := map[string]any{}
	if err = errors.Join(err, json.Unmarshal(data, &obj)); err != nil {
		return nil, append(d.wrong, Error{Text: err.Error()})
	}
	return obj, d.wrong
}

// asStrings makes strings of what is one to the web app and would not be one in
// Go: dates, and keys of any kind.
func asStrings(n *yaml.Node) {
	if n.ShortTag() == "!!timestamp" {
		n.Tag = "!!str"
	}
	for i, child := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 && child.Kind == yaml.ScalarNode && child.ShortTag() != "!!merge" {
			child.Tag = "!!str"
			continue
		}
		asStrings(child)
	}
}

// decoder does what yaml.Node.Decode does for an object, but does not compare each
// field with each other one, which takes minutes for a ConfigMap of some
// megabytes, and goes on after an error.
type decoder struct {
	wrong   []Error
	open    map[*yaml.Node]bool // the anchors whose aliases are being followed
	aliased *int
	endless bool // an anchor has itself in it
}

func (d *decoder) say(n *yaml.Node, format string, args ...any) {
	d.wrong = append(d.wrong, Error{n.Line, fmt.Sprintf(format, args...)})
}

func (d *decoder) value(n *yaml.Node) any {
	if len(d.open) > 0 {
		if *d.aliased++; *d.aliased > mostAliased {
			return nil
		}
	}
	switch n.Kind {
	case yaml.AliasNode:
		if d.open[n.Alias] {
			d.endless = true
			d.say(n, "anchor '%s' value contains itself", n.Value)
			return nil
		}
		d.open[n.Alias] = true
		v := d.value(n.Alias)
		delete(d.open, n.Alias)
		return v
	case yaml.SequenceNode:
		out := make([]any, len(n.Content))
		for i, item := range n.Content {
			out[i] = d.value(item)
		}
		return out
	case yaml.MappingNode:
		return d.object(n)
	}
	if n.ShortTag() == "!!str" {
		return n.Value
	}
	var v any
	if err := n.Decode(&v); err != nil {
		d.say(n, "%s", broken(err).Text)
	}
	if f, is := v.(float64); is && (math.IsInf(f, 0) || math.IsNaN(f)) {
		d.say(n, "%s is no number that an object can have", n.Value)
		return nil
	}
	return v
}

func (d *decoder) object(n *yaml.Node) map[string]any {
	out := make(map[string]any, len(n.Content)/2)
	var merged *yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Kind == yaml.AliasNode {
			k = k.Alias
		}
		if k.Kind != yaml.ScalarNode {
			d.say(n.Content[i], "the name of a field cannot be an object or a list")
			continue
		}
		_, twice := out[k.Value]
		merges := k.ShortTag() == "!!merge"
		if twice || merges && merged != nil {
			if len(d.open) == 0 && len(d.wrong) < mostErrors {
				d.say(n.Content[i], "mapping key %q already defined at line %d", k.Value, lineOfKey(n, k.Value))
			}
		} else if merges {
			merged = v
		} else {
			out[k.Value] = d.value(v)
		}
	}
	if merged == nil {
		return out
	}
	from := []*yaml.Node{merged}
	if merged.Kind == yaml.SequenceNode {
		from = merged.Content
	}
	for _, m := range from {
		more, is := d.value(m).(map[string]any)
		if !is && !d.endless && *d.aliased <= mostAliased {
			d.say(m, "only an object can be merged into another")
		}
		for k, v := range more {
			if _, has := out[k]; !has {
				out[k] = v
			}
		}
	}
	return out
}

func lineOfKey(n *yaml.Node, key string) int {
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i].Line
		}
	}
	return 0
}
