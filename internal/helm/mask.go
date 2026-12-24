package helm

import (
	"cmp"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	release "helm.sh/helm/v4/pkg/release/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

// MaskValue is the placeholder substituted for secret-like values.
const MaskValue = "••••••••"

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

// maskSecrets masks what the Secrets of a manifest hold. Their documents are
// written anew, the others stay as they are.
func maskSecrets(manifest string, mask func(any) string) string {
	var out strings.Builder
	for _, d := range splitManifest(manifest) {
		out.WriteString(d.separator)
		masked, found := maskDocument(d.text, mask)
		if found && d.separator != "" {
			out.WriteString("\n")
		}
		out.WriteString(masked)
	}
	return out.String()
}

// maskDocument says whether text is or holds a Secret, or may do so.
func maskDocument(text string, mask func(any) string) (string, bool) {
	secret := strings.Contains(text, "Secret")
	if !secret && !strings.Contains(text, `\`) { // "\x53ecret" is one, too
		return text, false
	}
	var obj map[string]any
	if err := yaml.Unmarshal([]byte(text), &obj); err != nil {
		if secret {
			return "# This names a Secret, and is not shown as it is no valid YAML.\n", true
		}
		return text, false
	}
	if !maskSecret(obj, "", mask) {
		return text, false
	}
	var out strings.Builder
	for line := range strings.Lines(text) {
		if strings.HasPrefix(line, "# Source: ") { // which Helm wrote
			out.WriteString(line)
			break
		}
	}
	masked, _ := yaml.Marshal(obj)
	out.Write(masked)
	return out.String(), true
}

// maskSecret says whether obj is or holds a Secret, of any group, of which it masks
// all but what says which one it is. kind is what it is if it does not say so.
func maskSecret(obj map[string]any, kind string, mask func(any) string) bool {
	if k, _ := obj["kind"].(string); k != "" {
		kind = k
	}
	found := false
	items, _ := obj["items"].([]any)
	for _, item := range items {
		if item, ok := item.(map[string]any); ok {
			found = maskSecret(item, strings.TrimSuffix(kind, "List"), mask) || found
		}
	}
	if kind != "Secret" {
		return found
	}
	for field, v := range obj {
		switch field {
		case "apiVersion", "kind", "type", "immutable":
		case "metadata":
			meta, _ := v.(map[string]any)
			annotations, _ := meta["annotations"].(map[string]any)
			if applied, ok := annotations[corev1.LastAppliedConfigAnnotation]; ok {
				annotations[corev1.LastAppliedConfigAnnotation] = mask(applied)
			}
		default:
			obj[field] = maskAll(v, mask)
		}
	}
	return true
}

// maskShortest is the shortest value that Redactor looks for: a shorter one is
// somewhere in every text.
const maskShortest = 4

// shownValue is a value in an error of a server-side apply.
var shownValue = regexp.MustCompile(`Value:[^{}]+\}`)

// Redactor returns a function that takes what the Secrets of the releases hold out of
// a text: the API server quotes values in its errors, which Helm keeps and logs.
func Redactor(rels ...*release.Release) func(string) string {
	known := map[string]bool{}
	add := func(s string) {
		for _, s := range []string{s, strings.Trim(strconv.Quote(s), `"`), strings.TrimSpace(s)} {
			if len(s) >= maskShortest {
				known[s] = true
			}
		}
	}
	learn := func(v any) string {
		s, text := v.(string)
		if !text {
			raw, _ := json.Marshal(v)
			s = string(raw)
		}
		add(s)
		add(base64.StdEncoding.EncodeToString([]byte(s)))
		if raw, err := base64.StdEncoding.DecodeString(s); err == nil {
			add(string(raw))
		}
		return ""
	}
	for _, rel := range rels {
		texts := []string{rel.Manifest}
		for _, h := range rel.Hooks {
			if h != nil {
				texts = append(texts, h.Manifest)
			}
		}
		for _, text := range texts {
			for _, d := range splitManifest(text) {
				maskDocument(d.text, learn)
			}
		}
	}
	for _, rel := range rels {
		delete(known, rel.Name)
		delete(known, rel.Namespace)
	}
	var pairs []string
	for _, s := range slices.SortedFunc(maps.Keys(known), func(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) }) {
		pairs = append(pairs, s, MaskValue)
	}
	replace := strings.NewReplacer(pairs...)
	return func(text string) string {
		return shownValue.ReplaceAllString(replace.Replace(text), "Value:"+MaskValue+"}")
	}
}
