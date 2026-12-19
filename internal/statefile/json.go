package statefile

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
)

// Object is a JSON object that keeps its members in file order, for changing
// a state file without decoding it into a struct (which drops what the
// struct does not declare). A key that appears twice keeps its first
// position and its last value, the value encoding/json reads.
type Object struct {
	keys   []string
	values map[string]json.RawMessage
}

func NewObject() *Object {
	return &Object{values: map[string]json.RawMessage{}}
}

// ParseObject reads data as a JSON object; anything else is an error.
func ParseObject(data []byte) (*Object, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if tok != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	o := NewObject()
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		o.Set(key, v)
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("data after the JSON object")
	}
	return o, nil
}

func (o *Object) Keys() []string { return append([]string(nil), o.keys...) }

func (o *Object) Get(key string) (json.RawMessage, bool) {
	v, ok := o.values[key]
	return v, ok
}

// Set replaces key's value in place, or appends key.
func (o *Object) Set(key string, v json.RawMessage) {
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = v
}

// SetFirst sets key and moves it to the front.
func (o *Object) SetFirst(key string, v json.RawMessage) {
	o.Delete(key)
	o.keys = append([]string{key}, o.keys...)
	o.values[key] = v
}

func (o *Object) Delete(key string) {
	if _, ok := o.values[key]; !ok {
		return
	}
	delete(o.values, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			return
		}
	}
}

// Rename moves from's value to to, at from's position. to must be absent.
func (o *Object) Rename(from, to string) {
	v, ok := o.values[from]
	if !ok || from == to {
		return
	}
	delete(o.values, from)
	o.values[to] = v
	for i, k := range o.keys {
		if k == from {
			o.keys[i] = to
			return
		}
	}
}

func (o *Object) Len() int { return len(o.keys) }

func (o *Object) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, err := json.Marshal(k)
		if err != nil {
			return nil, err
		}
		buf.Write(kb)
		buf.WriteByte(':')
		if err := json.Compact(&buf, o.values[k]); err != nil {
			return nil, err
		}
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// Indent is v as JSON indented like the state files.
func Indent(v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, data, "", "  "); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// KeepUnknown returns next, the JSON of a value of type t, with the object
// members of prev that t does not declare put back, so that saving a file
// never drops what a newer version (or a hand edit) wrote. It descends into
// struct fields and into map entries present in both; an array element only
// while what t declares of it is unchanged, since a changed or reordered
// array may no longer hold the same element at that index. Members named in
// retired are top-level settings this version removed on purpose and stay
// dropped. Map keys missing from next were deleted and stay deleted.
func KeepUnknown(prev, next []byte, t reflect.Type, retired ...string) ([]byte, error) {
	merged, err := keepUnknown(prev, next, t, retired)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, merged, "", "  "); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

var rawMessageType = reflect.TypeFor[json.RawMessage]()

func keepUnknown(prev, next json.RawMessage, t reflect.Type, retired []string) (json.RawMessage, error) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct:
		po, err1 := ParseObject(prev)
		no, err2 := ParseObject(next)
		if err1 != nil || err2 != nil {
			return next, nil
		}
		fields := map[string]reflect.Type{}
		jsonFields(t, fields)
		for _, k := range no.Keys() {
			ft, ok := fields[strings.ToLower(k)]
			pv, found := getFold(po, k)
			if !ok || !found {
				continue
			}
			nv, _ := no.Get(k)
			merged, err := keepUnknown(pv, nv, ft, nil)
			if err != nil {
				return nil, err
			}
			no.Set(k, merged)
		}
		for _, k := range po.Keys() {
			lk := strings.ToLower(k)
			if _, known := fields[lk]; known {
				continue
			}
			if containsFold(retired, k) {
				continue
			}
			pv, _ := po.Get(k)
			no.Set(k, pv)
		}
		return no.MarshalJSON()
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return next, nil
		}
		po, err1 := ParseObject(prev)
		no, err2 := ParseObject(next)
		if err1 != nil || err2 != nil {
			return next, nil
		}
		for _, k := range no.Keys() {
			pv, ok := po.Get(k)
			if !ok {
				continue
			}
			nv, _ := no.Get(k)
			merged, err := keepUnknown(pv, nv, t.Elem(), nil)
			if err != nil {
				return nil, err
			}
			no.Set(k, merged)
		}
		return no.MarshalJSON()
	case reflect.Slice, reflect.Array:
		if t == rawMessageType || t.Elem().Kind() == reflect.Uint8 {
			return next, nil
		}
		var pa, na []json.RawMessage
		if json.Unmarshal(prev, &pa) != nil || json.Unmarshal(next, &na) != nil || na == nil {
			return next, nil
		}
		for i := range min(len(pa), len(na)) {
			if !sameKnown(pa[i], na[i], t.Elem()) {
				continue
			}
			merged, err := keepUnknown(pa[i], na[i], t.Elem(), nil)
			if err != nil {
				return nil, err
			}
			na[i] = merged
		}
		return json.Marshal(na)
	default:
		return next, nil
	}
}

// sameKnown reports whether prev, read as a t, is next.
func sameKnown(prev, next json.RawMessage, t reflect.Type) bool {
	v := reflect.New(t)
	if json.Unmarshal(prev, v.Interface()) != nil {
		return false
	}
	known, err := json.Marshal(v.Elem().Interface())
	if err != nil {
		return false
	}
	var a, b bytes.Buffer
	return json.Compact(&a, known) == nil && json.Compact(&b, next) == nil && bytes.Equal(a.Bytes(), b.Bytes())
}

// jsonFields adds the lower-cased JSON names of t's fields, as encoding/json
// matches them, with their types.
func jsonFields(t reflect.Type, out map[string]reflect.Type) {
	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				jsonFields(ft, out)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		out[strings.ToLower(name)] = f.Type
	}
}

func getFold(o *Object, key string) (json.RawMessage, bool) {
	if v, ok := o.Get(key); ok {
		return v, true
	}
	for _, k := range o.keys {
		if strings.EqualFold(k, key) {
			return o.values[k], true
		}
	}
	return nil, false
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}
