// Package objectjson reads and writes the JSON of Kubernetes objects as the
// maps of unstructured.Unstructured. It gives what k8s.io/apimachinery's
// util/json and encoding/json give (the tests compare them), with a third of
// their garbage: a list of 100,000 pods is read once, and most of what those
// packages allocate for it is text that was there before.
package objectjson

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"strconv"
	"unicode/utf8"
)

// Decoder decodes one object after the other. It is for one goroutine.
type Decoder struct {
	b     []byte
	at    int
	depth int
	// Items of the lists that are open.
	items []any
	// Strings met lately, boxed, by their hash.
	seen [1024]any
}

// place says what the object being read is, for the one thing the Decoder
// leaves out: metadata.managedFields of the object itself, which no Store
// keeps and which is a third of a pod.
type place int

const (
	inside place = iota
	event
	root
	metadata
	// The values of a Secret: the Decoder keeps none of them.
	values
)

// Object decodes an object without its managedFields.
func (d *Decoder) Object(raw []byte) (map[string]any, error) { return d.decode(raw, root) }

// Event decodes a frame of a watch, whose "object" is read as Object does.
func (d *Decoder) Event(raw []byte) (map[string]any, error) { return d.decode(raw, event) }

func (d *Decoder) decode(raw []byte, p place) (map[string]any, error) {
	d.b, d.at, d.depth = raw, 0, 0
	clear(d.items)
	d.items = d.items[:0]
	defer func() { d.b = nil }()
	v, err := d.value(p)
	if err != nil {
		return nil, err
	}
	if d.next() != 0 || d.at < len(raw) {
		return nil, d.unexpected("after the object")
	}
	m, ok := v.(map[string]any)
	if !ok && v != nil {
		return nil, errors.New("json: not an object")
	}
	return m, nil
}

const maxDepth = 10_000

var errEnd = errors.New("json: unexpected end")

func (d *Decoder) unexpected(where string) error {
	if d.at >= len(d.b) {
		return errEnd
	}
	return fmt.Errorf("json: unexpected %q %s, at byte %d", d.b[d.at], where, d.at)
}

// next skips white space and returns the byte that follows, 0 at the end.
func (d *Decoder) next() byte {
	for ; d.at < len(d.b); d.at++ {
		switch c := d.b[d.at]; c {
		case ' ', '\t', '\r', '\n':
		default:
			return c
		}
	}
	return 0
}

func (d *Decoder) value(p place) (any, error) {
	switch c := d.next(); {
	case c == '{':
		return d.object(p)
	case c == '[':
		return d.list(p)
	case c == '"':
		return d.text(p != values)
	case c == 't':
		return true, d.word("true")
	case c == 'f':
		return false, d.word("false")
	case c == 'n':
		return nil, d.word("null")
	case c == '-' || c >= '0' && c <= '9':
		return d.number()
	}
	return nil, d.unexpected("where a value begins")
}

func (d *Decoder) enter() error {
	d.at++
	if d.depth++; d.depth > maxDepth {
		return errors.New("json: exceeded max depth")
	}
	return nil
}

func (d *Decoder) object(p place) (any, error) {
	if err := d.enter(); err != nil {
		return nil, err
	}
	m := map[string]any{}
	if d.next() == '}' {
		d.at++
		d.depth--
		return m, nil
	}
	for {
		if d.next() != '"' {
			return nil, d.unexpected("where a key begins")
		}
		k, err := d.text(true)
		if err != nil {
			return nil, err
		}
		if d.next() != ':' {
			return nil, d.unexpected("after a key")
		}
		d.at++
		key, in := k.(string), inside
		switch {
		case p == event && key == "object":
			in = root
		case p == root && key == "metadata":
			in = metadata
		case p == values || p == root && (key == "data" || key == "stringData"):
			in = values
		}
		if p == metadata && key == "managedFields" {
			err = d.skip()
		} else {
			m[key], err = d.value(in)
		}
		if err != nil {
			return nil, err
		}
		switch d.next() {
		case ',':
			d.at++
		case '}':
			d.at++
			d.depth--
			return m, nil
		default:
			return nil, d.unexpected("after a value")
		}
	}
}

func (d *Decoder) list(p place) (any, error) {
	if err := d.enter(); err != nil {
		return nil, err
	}
	if d.next() == ']' {
		d.at++
		d.depth--
		return []any{}, nil
	}
	if p != values {
		p = inside
	}
	from := len(d.items)
	for {
		v, err := d.value(p)
		if err != nil {
			return nil, err
		}
		d.items = append(d.items, v)
		switch d.next() {
		case ',':
			d.at++
		case ']':
			d.at++
			d.depth--
			out := make([]any, len(d.items)-from)
			copy(out, d.items[from:])
			clear(d.items[from:])
			d.items = d.items[:from]
			return out, nil
		default:
			return nil, d.unexpected("after an item")
		}
	}
}

func (d *Decoder) word(w string) error {
	if len(d.b)-d.at < len(w) || string(d.b[d.at:d.at+len(w)]) != w {
		return d.unexpected("in " + w)
	}
	d.at += len(w)
	return nil
}

var seed = maphash.MakeSeed()

// text reads a string, boxed: the same text is mostly the same allocation
// where it may be kept.
func (d *Decoder) text(keep bool) (any, error) {
	start := d.at + 1
	plain, ascii := true, true
	for i := start; i < len(d.b); i++ {
		switch c := d.b[i]; {
		case c == '"':
			d.at = i + 1
			b := d.b[start:i]
			if !plain || !ascii && !utf8.Valid(b) {
				var s string
				err := json.Unmarshal(d.b[start-1:i+1], &s)
				return s, err
			}
			if !keep || len(b) > 64 {
				return string(b), nil
			}
			slot := &d.seen[maphash.Bytes(seed, b)%uint64(len(d.seen))]
			if s, ok := (*slot).(string); !ok || s != string(b) {
				*slot = string(b)
			}
			return *slot, nil
		case c == '\\':
			plain = false
			i++
		case c >= utf8.RuneSelf:
			ascii = false
		case c < ' ':
			d.at = i
			return nil, d.unexpected("in a string")
		}
	}
	return nil, errEnd
}

// number gives an int64 for a whole number that is one, else a float64.
func (d *Decoder) number() (any, error) {
	start := d.at
	digits := func() bool {
		from := d.at
		for d.at < len(d.b) && d.b[d.at] >= '0' && d.b[d.at] <= '9' {
			d.at++
		}
		return d.at > from
	}
	is := func(set string) bool {
		for i := range len(set) {
			if d.at < len(d.b) && d.b[d.at] == set[i] {
				d.at++
				return true
			}
		}
		return false
	}
	is("-")
	if !is("0") && !digits() {
		return nil, d.unexpected("in a number")
	}
	if is(".") && !digits() {
		return nil, d.unexpected("in a number")
	}
	if is("eE") {
		is("+-")
		if !digits() {
			return nil, d.unexpected("in a number")
		}
	}
	s := string(d.b[start:d.at])
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return i, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil, fmt.Errorf("json: number %s: %w", s, err)
	}
	return f, nil
}

// skip passes over a value: by its brackets alone, so what is wrong inside it
// is not found.
func (d *Decoder) skip() error {
	depth := 0
	for d.next() != 0 {
		switch c := d.b[d.at]; c {
		case '{', '[':
			depth++
			d.at++
		case '}', ']':
			depth--
			d.at++
		case '"':
			for d.at++; d.at < len(d.b) && d.b[d.at] != '"'; d.at++ {
				if d.b[d.at] == '\\' {
					d.at++
				}
			}
			d.at++
		case ',', ':':
			if depth == 0 {
				return d.unexpected("where a value begins")
			}
			d.at++
		default:
			for d.at++; d.at < len(d.b) && !delimiter(d.b[d.at]); d.at++ {
			}
		}
		if depth <= 0 {
			break
		}
	}
	if depth < 0 || d.at > len(d.b) {
		return errEnd
	}
	return nil
}

func delimiter(c byte) bool {
	return c <= ' ' || c == ',' || c == ':' || c == '{' || c == '}' || c == '[' || c == ']' || c == '"'
}
