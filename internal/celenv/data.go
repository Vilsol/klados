package celenv

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"sigs.k8s.io/yaml"
)

// MaxDecodeInput bounds the text fromJson and fromYaml read (section 5.3).
const MaxDecodeInput = 256 << 10

// decodeJSON reads JSON with integers as int64 (float64 past its range).
func decodeJSON(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("more than one JSON value")
	}
	return numbers(out), nil
}

func numbers(v any) any {
	switch v := v.(type) {
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i
		}
		f, _ := v.Float64()
		return f
	case map[string]any:
		for k, x := range v {
			v[k] = numbers(x)
		}
	case []any:
		for i, x := range v {
			v[i] = numbers(x)
		}
	}
	return v
}

func decode(name string, v ref.Val, yamlInput bool) ref.Val {
	s := string(v.(types.String))
	if len(s) > MaxDecodeInput {
		return errorf("%s: input of %d bytes is over the %d byte limit", name, len(s), MaxDecodeInput)
	}
	raw := []byte(s)
	if yamlInput {
		if strings.TrimSpace(s) == "" {
			return types.NullValue
		}
		var err error
		if raw, err = yaml.YAMLToJSON(raw); err != nil {
			return errorf("%s: %v", name, err)
		}
	}
	out, err := decodeJSON(raw)
	if err != nil {
		return errorf("%s: %v", name, err)
	}
	return types.DefaultTypeAdapter.NativeToValue(out)
}

// fromJson(string) -> dyn, at most MaxDecodeInput bytes.
func fromJSON(v ref.Val) ref.Val { return decode("fromJson", v, false) }

// fromYaml(string) -> dyn: the first document, at most MaxDecodeInput
// bytes; "" is null.
func fromYAML(v ref.Val) ref.Val { return decode("fromYaml", v, true) }

func encodeJSON(name string, v ref.Val) ([]byte, ref.Val) {
	n, err := toNative(v)
	if err != nil {
		return nil, errorf("%s: %v", name, err)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(n); err != nil {
		return nil, errorf("%s: %v", name, err)
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// toJson(dyn) -> string: compact JSON, map keys sorted. Timestamps are RFC
// 3339 strings, durations Go duration strings, bytes base64.
func toJSON(v ref.Val) ref.Val {
	raw, err := encodeJSON("toJson", v)
	if err != nil {
		return err
	}
	return types.String(raw)
}

// toYaml(dyn) -> string: block YAML, map keys sorted, values as toJson
// writes them.
func toYAML(v ref.Val) ref.Val {
	raw, err := encodeJSON("toYaml", v)
	if err != nil {
		return err
	}
	out, e := yaml.JSONToYAML(raw)
	if e != nil {
		return errorf("toYaml: %v", e)
	}
	return types.String(out)
}

// fromNativeJSON fills out from a JSON-shaped value.
func fromNativeJSON(in any, out any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

type pathStep struct {
	key   string
	index int
	isIdx bool
}

// parsePath reads a.b[0]['c.d']["e"], a leading dot allowed.
func parsePath(p string) ([]pathStep, error) {
	var out []pathStep
	p = strings.TrimPrefix(p, ".")
	for i := 0; i < len(p); {
		switch p[i] {
		case '.':
			if i+1 >= len(p) || p[i+1] == '.' || p[i+1] == '[' {
				return nil, fmt.Errorf("empty name at %d", i+1)
			}
			i++
		case '[':
			end := strings.IndexByte(p[i:], ']')
			if end < 0 {
				return nil, fmt.Errorf("unclosed [ at %d", i)
			}
			inner := p[i+1 : i+end]
			if len(inner) >= 2 && (inner[0] == '\'' || inner[0] == '"') && inner[len(inner)-1] == inner[0] {
				out = append(out, pathStep{key: inner[1 : len(inner)-1]})
			} else {
				n, err := strconv.Atoi(inner)
				if err != nil || n < 0 {
					return nil, fmt.Errorf("index %q at %d is no list index or quoted key", inner, i)
				}
				out = append(out, pathStep{index: n, isIdx: true})
			}
			i += end + 1
		default:
			j := i
			for j < len(p) && p[j] != '.' && p[j] != '[' {
				j++
			}
			out = append(out, pathStep{key: p[i:j]})
			i = j
		}
	}
	return out, nil
}

// dig(dyn, string path) -> optional<dyn>: the value at a path like
// spec.template.spec.containers[0].image or metadata.labels['app.kubernetes.io/name'];
// none when any step is missing or of another shape. A malformed path is
// an error.
func dig(v, path ref.Val) ref.Val {
	cur, e := toNative(unopt(v))
	if e != nil {
		return errorf("dig: %v", e)
	}
	at, found, err := Dig(cur, string(path.(types.String)))
	switch {
	case err != nil:
		return errorf("dig: %v", err)
	case !found:
		return types.OptionalNone
	}
	return types.OptionalOf(types.DefaultTypeAdapter.NativeToValue(at))
}

// Dig is dig for a value as JSON decodes to.
func Dig(cur any, path string) (at any, found bool, err error) {
	steps, err := parsePath(path)
	if err != nil {
		return nil, false, err
	}
	for _, s := range steps {
		switch c := cur.(type) {
		case map[string]any:
			next, ok := c[s.key]
			if s.isIdx || !ok {
				return nil, false, nil
			}
			cur = next
		case []any:
			if !s.isIdx || s.index >= len(c) {
				return nil, false, nil
			}
			cur = c[s.index]
		default:
			return nil, false, nil
		}
	}
	return cur, true, nil
}
