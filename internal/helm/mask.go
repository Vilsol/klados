package helm

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"

	"sigs.k8s.io/yaml"
)

// SecretKeyPattern is the case-insensitive regex used to identify values map
// keys that should be masked before display or diffing. The same pattern is
// re-implemented client-side in Phase 6.
const SecretKeyPattern = `(?i)(password|token|secret|key|cert|credential|apikey|passphrase)`

// secretKeyRE is the compiled form of SecretKeyPattern.
var secretKeyRE = regexp.MustCompile(SecretKeyPattern)

// MaskValue is the placeholder substituted for secret-like values.
const MaskValue = "••••••••"

// MaskValues walks a values map and replaces any value whose key matches
// SecretKeyPattern with MaskValue. Nested maps and slices of maps are walked
// recursively. The input is mutated in place and returned for chaining.
func MaskValues(v any) any { return maskValues(v, maskedValue) }

func maskedValue(any) string { return MaskValue }

// tagged is a mask for the two sides of a diff: values that differ stay
// different, which says that a secret changed and nothing about it.
func tagged() func(any) string {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	return func(v any) string {
		raw, _ := json.Marshal(v)
		mac := hmac.New(sha256.New, key)
		mac.Write(raw)
		return MaskValue + " " + hex.EncodeToString(mac.Sum(nil))[:6]
	}
}

func maskValues(v any, mask func(any) string) any {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			if secretKeyRE.MatchString(k) {
				t[k] = mask(child)
				continue
			}
			t[k] = maskValues(child, mask)
		}
		return t
	case []any:
		for i, child := range t {
			t[i] = maskValues(child, mask)
		}
		return t
	default:
		return v
	}
}

// maskAll is v with a mask for every text and number: no name says of
// "dsn: postgres://user:pw@db", or of the value beside "name: PIN", that it is secret.
func maskAll(v any, mask func(any) string) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, child := range t {
			out[k] = maskAll(child, mask)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, child := range t {
			out[i] = maskAll(child, mask)
		}
		return out
	case nil, bool:
		return t
	default:
		if t == "" {
			return t
		}
		return mask(t)
	}
}

var secretKindRE = regexp.MustCompile(`\bkind["']?\s*:\s*["']?Secret\b`)

// maskSecrets masks the data of the Secrets of a manifest. Their documents are
// written anew, the others stay as they are.
func maskSecrets(manifest string, mask func(any) string) string {
	if !strings.Contains(manifest, "Secret") {
		return manifest
	}
	var out, doc strings.Builder
	flush := func() {
		text := doc.String()
		doc.Reset()
		var obj map[string]any
		err := yaml.Unmarshal([]byte(text), &obj)
		if err != nil && secretKindRE.MatchString(text) {
			out.WriteString("# A Secret that is no valid YAML is not shown.\n")
			return
		}
		if err != nil || !maskSecret(obj, mask) {
			out.WriteString(text)
			return
		}
		for line := range strings.Lines(text) {
			if !strings.HasPrefix(line, "#") { // "# Source:" and the like
				break
			}
			out.WriteString(line)
		}
		masked, _ := yaml.Marshal(obj)
		out.Write(masked)
	}
	for line := range strings.Lines(manifest) {
		if rest, ok := strings.CutPrefix(line, "---"); ok && strings.TrimLeft(rest, " \t\r\n") != rest {
			flush()
			if rest = strings.TrimLeft(rest, " \t\r\n"); rest == "" {
				out.WriteString(line)
				continue
			}
			// A comment, or the document itself, behind the separator.
			out.WriteString("---\n")
			line = rest
		} else if line == "---" {
			flush()
			out.WriteString(line)
			continue
		}
		doc.WriteString(line)
	}
	flush()
	return out.String()
}

// maskSecret says whether obj is or holds a Secret, whose data it masks.
func maskSecret(obj map[string]any, mask func(any) string) bool {
	found := false
	items, _ := obj["items"].([]any)
	for _, item := range items {
		item, _ := item.(map[string]any)
		found = maskSecret(item, mask) || found
	}
	if obj["kind"] != "Secret" {
		return found
	}
	for _, field := range []string{"data", "stringData"} {
		data, _ := obj[field].(map[string]any)
		for k, v := range data {
			data[k] = mask(v)
		}
	}
	return true
}
