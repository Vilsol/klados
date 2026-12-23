package yamledit

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// Refused is an answer of the API server that names fields of the text sent.
type Refused struct {
	Err error
	// At has what is said of each field, at its line, or at that of the nearest
	// field around it that is there.
	At []Error
}

func (e *Refused) Error() string { return e.Err.Error() }
func (e *Refused) Unwrap() error { return e.Err }

// ofType is how the API server says that a value is of the wrong type, without
// the indices of lists.
var ofType = regexp.MustCompile(`json: (cannot unmarshal .*) into Go struct field \w+\.([\w.]+) of type (.*)`)

// Locate makes a *Refused of an error that names fields. Any other stays as it
// is.
func Locate(text string, err error) error {
	causes := causesOf(err)
	var doc yaml.Node
	if len(causes) == 0 || yaml.Unmarshal([]byte(text), &doc) != nil || len(doc.Content) == 0 {
		return err
	}
	return locate(doc.Content[0], err, causes)
}

// Locate is the function of that name, for one object of a text.
func (d *Doc) Locate(err error) error {
	if causes := causesOf(err); len(causes) > 0 {
		return locate(d.node, err, causes)
	}
	return err
}

type cause struct{ field, says string }

func causesOf(err error) (causes []cause) {
	var status apierrors.APIStatus
	if !errors.As(err, &status) {
		return nil
	}
	if d := status.Status().Details; d != nil {
		for _, c := range d.Causes {
			if c.Field != "" && c.Field != "<nil>" {
				causes = append(causes, cause{c.Field, c.Field + ": " + c.Message})
			}
		}
	}
	if m := ofType.FindStringSubmatch(status.Status().Message); m != nil && len(causes) == 0 {
		causes = append(causes, cause{m[2], m[2] + ": " + m[1] + " into " + m[3]})
	}
	if len(causes) == 0 {
		// One that the kind does not have, by a strict validation, and by an apply.
		for _, m := range unknown.FindAllStringSubmatch(status.Status().Message, -1) {
			field := cmp.Or(m[1], m[2])
			causes = append(causes, cause{field, field + " is not a field of this kind"})
		}
	}
	return causes
}

var unknown = regexp.MustCompile(`unknown field "([^"]+)"|\.?(\S+): field not declared in schema`)

func locate(n *yaml.Node, err error, causes []cause) error {
	out := &Refused{Err: err}
	for _, c := range causes {
		out.At = append(out.At, Error{lineOf(n, c.field), c.says})
	}
	return out
}

// LineOf is the line of a field, named as in Refused, or of the nearest one
// around it that is there; 0 if there is none.
func LineOf(text, field string) int {
	var doc yaml.Node
	if yaml.Unmarshal([]byte(text), &doc) != nil || len(doc.Content) == 0 {
		return 0
	}
	return lineOf(doc.Content[0], field)
}

// lineOf finds a field as the API server names it:
// spec.containers[0].image, data[a.b].
func lineOf(n *yaml.Node, field string) int {
	line := 0
	for field != "" {
		var name string
		if rest, in := strings.CutPrefix(field, "["); in {
			name, field, _ = strings.Cut(rest, "]")
		} else if end := strings.IndexAny(field, ".["); end >= 0 {
			name, field = field[:end], field[end:]
		} else {
			name, field = field, ""
		}
		field = strings.TrimPrefix(field, ".")
		if n.Kind == yaml.AliasNode {
			n = n.Alias
		}
		if n.Kind == yaml.SequenceNode {
			i, err := strconv.Atoi(name)
			if err != nil && len(n.Content) == 1 {
				n = n.Content[0] // the index was not said
				if n.Kind != yaml.MappingNode {
					return line
				}
			} else if err != nil || i >= len(n.Content) {
				return line
			} else {
				n = n.Content[i]
				line = n.Line
				continue
			}
		}
		if n.Kind != yaml.MappingNode {
			return line
		}
		found := false
		for i := 0; i+1 < len(n.Content) && !found; i += 2 {
			if n.Content[i].Value == name {
				line, n, found = n.Content[i].Line, n.Content[i+1], true
			}
		}
		if !found {
			return line
		}
	}
	return line
}

// Reason is what an error says to a user: of an answer of the API server only
// its message.
func Reason(err error) string {
	if refused, is := errors.AsType[*Refused](err); is {
		first := refused.At[0]
		says := first.Error()
		if more := len(refused.At) - 1; more > 0 {
			says += fmt.Sprintf(", and %d more", more)
		}
		return says
	}
	var status apierrors.APIStatus
	if errors.As(err, &status) && status.Status().Message != "" {
		return status.Status().Message
	}
	return err.Error()
}
