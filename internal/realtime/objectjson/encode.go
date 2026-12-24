package objectjson

import (
	"encoding/json"
	"slices"
	"strconv"
	"unicode/utf8"
)

// Encoder writes objects as json.Marshal does. It is for one goroutine.
type Encoder struct {
	// Keys of the objects that are open.
	keys []string
}

// Append appends the JSON of v to b.
func (e *Encoder) Append(b []byte, v any) ([]byte, error) {
	switch v := v.(type) {
	case map[string]any:
		if v == nil {
			break
		}
		from := len(e.keys)
		for k := range v {
			e.keys = append(e.keys, k)
		}
		to := len(e.keys)
		slices.Sort(e.keys[from:to])
		b = append(b, '{')
		for i := from; i < to; i++ {
			if i > from {
				b = append(b, ',')
			}
			k := e.keys[i]
			var err error
			b = append(appendText(b, k), ':')
			if b, err = e.Append(b, v[k]); err != nil {
				e.keys = e.keys[:0]
				return nil, err
			}
		}
		clear(e.keys[from:to])
		e.keys = e.keys[:from]
		return append(b, '}'), nil
	case []any:
		if v == nil {
			break
		}
		b = append(b, '[')
		for i, item := range v {
			if i > 0 {
				b = append(b, ',')
			}
			var err error
			if b, err = e.Append(b, item); err != nil {
				return nil, err
			}
		}
		return append(b, ']'), nil
	case string:
		return appendText(b, v), nil
	case int64:
		return strconv.AppendInt(b, v, 10), nil
	case bool:
		return strconv.AppendBool(b, v), nil
	case nil:
		return append(b, "null"...), nil
	}
	raw, err := json.Marshal(v)
	return append(b, raw...), err
}

func appendText(b []byte, s string) []byte {
	for i := range len(s) {
		if c := s[i]; c < ' ' || c >= utf8.RuneSelf || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			raw, _ := json.Marshal(s) // a string has no error
			return append(b, raw...)
		}
	}
	return append(append(append(b, '"'), s...), '"')
}
