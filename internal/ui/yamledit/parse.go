// Package yamledit is what editing the YAML of an object takes beside the
// editor: reading the text as an object, saying where something is wrong with
// it, and putting two versions of it together. It works on text, keeps nothing,
// and may run on any goroutine.
//
// The texts hold what the objects hold, the values of Secrets too. They are not
// for logs.
package yamledit

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/util/json"
)

// Error is what is wrong with a text, and at which of its lines.
type Error struct {
	// Line counts from 1; 0 is none in particular.
	Line int
	Text string
}

func (e *Error) Error() string {
	if e.Line == 0 {
		return e.Text
	}
	return fmt.Sprintf("line %d: %s", e.Line, e.Text)
}

// Doc is one object of a text.
type Doc struct {
	Object map[string]any
	// Line is where it begins, from 1.
	Line int
	node *yaml.Node
}

// Line of a field, named as in Refused, or of the nearest one around it that is
// there; that of the object if there is none.
func (d *Doc) LineOf(field string) int { return cmp.Or(lineOf(d.node, field), d.Line) }

// Parse reads a text that is one object, with values as the web app's editor
// reads them: yes and 2024-01-01 are strings, and so is every key. As kubectl
// has it, and not the web app, 0644 is octal, and a number too long for a
// float64 keeps its digits. The error is an *Error.
func Parse(text string) (map[string]any, error) {
	dec := yaml.NewDecoder(strings.NewReader(text))
	var doc, more yaml.Node
	switch err := dec.Decode(&doc); {
	case errors.Is(err, io.EOF):
		return nil, &Error{Text: "there is no object in it"}
	case err != nil:
		return nil, broken(err)
	}
	obj, err := valuesOf(doc.Content[0])
	if err != nil {
		return nil, err
	}
	switch err := dec.Decode(&more); {
	case err == nil:
		return nil, &Error{more.Line, "a second object begins here, and only one can be saved"}
	case !errors.Is(err, io.EOF):
		return nil, broken(err)
	}
	return obj, nil
}

// ParseAll reads a text with any number of objects, as Parse reads one, and the
// items of a list as objects of their own. The error is an *Error; docs are
// those before it.
func ParseAll(text string) (docs []Doc, err error) {
	dec := yaml.NewDecoder(strings.NewReader(text))
	for {
		var doc yaml.Node
		switch err := dec.Decode(&doc); {
		case errors.Is(err, io.EOF):
			return docs, nil
		case err != nil:
			return docs, broken(err)
		}
		root := doc.Content[0]
		if root.ShortTag() == "!!null" {
			continue // a comment between two "---"
		}
		obj, err := valuesOf(root)
		if err != nil {
			return docs, err
		}
		if kind, _ := obj["kind"].(string); strings.HasSuffix(kind, "List") {
			if items := valueOf(root, "items"); items != nil && items.Kind == yaml.SequenceNode {
				for _, item := range items.Content {
					obj, err := valuesOf(item)
					if err != nil {
						return docs, err
					}
					docs = append(docs, Doc{obj, item.Line, item})
				}
				continue
			}
		}
		docs = append(docs, Doc{obj, root.Line, root})
	}
}

// Encode writes a value as klados shows it.
func Encode(v any) (string, error) {
	var text strings.Builder
	enc := yaml.NewEncoder(&text)
	enc.SetIndent(2)
	err := errors.Join(enc.Encode(v), enc.Close())
	return text.String(), err
}

func valueOf(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func valuesOf(root *yaml.Node) (map[string]any, error) {
	if root.Kind != yaml.MappingNode {
		return nil, &Error{root.Line, "this is not an object"}
	}
	asStrings(root)
	var read map[string]any
	if err := root.Decode(&read); err != nil {
		return nil, broken(err)
	}
	data, err := json.Marshal(read)
	if err != nil {
		return nil, &Error{Text: err.Error()} // .inf
	}
	// The numbers of an object are int64 or float64.
	obj := map[string]any{}
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, &Error{Text: err.Error()}
	}
	return obj, nil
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

var (
	atLine   = regexp.MustCompile(`line (\d+): (.*)`)
	ofSyntax = regexp.MustCompile(`^(found|did not find|could not find|mapping|block) `)
)

// broken is an error of the YAML package, which has the line in its text.
func broken(err error) *Error {
	found := atLine.FindStringSubmatch(err.Error())
	if found == nil {
		says := strings.TrimPrefix(err.Error(), "yaml: ")
		if ofSyntax.MatchString(says) {
			return &Error{1, says} // it leaves out that one
		}
		return &Error{Text: says}
	}
	line, _ := strconv.Atoi(found[1])
	if strings.HasPrefix(found[2], "did not find expected") {
		line++ // these it counts from 0
	}
	return &Error{line, found[2]}
}
