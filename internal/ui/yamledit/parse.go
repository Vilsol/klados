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
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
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
	// Partial: something is wrong with it, and left out (Check).
	Partial bool
	Node    *yaml.Node
}

// Line of a field, named as in Refused, or of the nearest one around it that is
// there; that of the object if there is none.
func (d *Doc) LineOf(field string) int { return cmp.Or(lineOf(d.Node, field), d.Line) }

// Parse reads a text that is one object, with values as the web app's editor
// reads them: yes and 2024-01-01 are strings, and so is every key. As kubectl
// has it, and not the web app, 0644 is octal, and a number too long for a
// float64 keeps its digits. The error is an *Error.
func Parse(text string) (map[string]any, error) {
	roots, err := rootsOf(strings.NewReader(text))
	if len(roots) == 0 && err == nil {
		return nil, errNone
	}
	var obj map[string]any
	if len(roots) > 0 {
		var bad []Error
		if obj, bad = valuesOf(roots[0], new(int)); bad != nil {
			return nil, &bad[0]
		}
	}
	switch {
	case len(roots) > 1:
		return nil, second(roots[1].Line)
	case err != nil:
		return nil, broken(err)
	}
	return obj, nil
}

var errNone = &Error{Text: "there is no object in it"}

func second(line int) *Error {
	return &Error{line, "a second object begins here, and only one can be saved"}
}

// ParseAll reads a text with any number of objects, as Parse reads one, and the
// items of a list as objects of their own. The error is an *Error; docs are
// those before it.
func ParseAll(text string) (docs []Doc, err error) {
	roots, err := rootsOf(strings.NewReader(text))
	aliased := 0
	for _, root := range roots {
		obj, bad := valuesOf(root, &aliased)
		if bad != nil {
			return docs, &bad[0]
		}
		items, bad := Items(Doc{Object: obj, Line: root.Line, Node: root})
		if docs = append(docs, items...); bad != nil {
			return docs, &bad[0]
		}
	}
	if err != nil {
		return docs, broken(err)
	}
	return docs, nil
}

// Items are the objects of a list, or the one that doc is.
func Items(doc Doc) (docs []Doc, wrong []Error) {
	if kind, _ := doc.Object["kind"].(string); strings.HasSuffix(kind, "List") {
		if items := valueOf(doc.Node, "items"); items != nil && items.Kind == yaml.SequenceNode {
			aliased := 0
			for _, item := range items.Content {
				obj, bad := valuesOf(item, &aliased)
				if wrong = append(wrong, bad...); obj != nil {
					docs = append(docs, Doc{Object: obj, Line: item.Line, Partial: doc.Partial, Node: item})
				}
			}
			return docs, wrong
		}
	}
	return []Doc{doc}, nil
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
