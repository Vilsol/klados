package prefs

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"
)

var hex = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func color(text string) (any, error) {
	if !hex.MatchString(text) {
		return nil, errors.New("A colour is # and six digits or letters from a to f, as #2563eb")
	}
	return text, nil
}

func number(least, most int) func(string) (any, error) {
	return func(text string) (any, error) {
		n, err := strconv.Atoi(text)
		switch {
		case err != nil:
			return nil, errors.New("That is no whole number")
		case n < least || n > most:
			return nil, fmt.Errorf("It is a number from %d to %d", least, most)
		}
		return n, nil
	}
}

func address(text string) (any, error) {
	u, err := url.Parse(text)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("An address begins with http:// or https://")
	}
	return text, nil
}

func path(text string) (any, error) {
	if !strings.HasPrefix(text, "/") || text == "/" || strings.Contains(text, ":") {
		return nil, errors.New("A path begins with a /, and is not all of it")
	}
	return text, nil
}

func anything(text string) (any, error) { return text, nil }

func word(text string) (any, error) {
	if strings.ContainsAny(text, " \t") {
		return nil, errors.New("There is a space in it")
	}
	return text, nil
}

func split(text string) (out []string) {
	for part := range strings.SplitSeq(text, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func names(text string) (any, error) {
	out := split(text)
	for _, name := range out {
		if len(validation.IsDNS1123Label(name)) > 0 {
			return nil, fmt.Errorf("No namespace can be called %s", name)
		}
	}
	return out, nil
}

func labels(text string) (any, error) {
	out := map[string]string{}
	for _, part := range split(text) {
		key, value, ok := strings.Cut(part, "=")
		if !ok {
			return nil, fmt.Errorf("%s has no =", part)
		}
		if problems := append(validation.IsQualifiedName(key), validation.IsValidLabelValue(value)...); len(problems) > 0 {
			return nil, fmt.Errorf("%s is no label", part)
		}
		out[key] = value
	}
	return out, nil
}

func resources(text string) (any, error) {
	out := map[string]map[string]string{}
	for _, part := range split(text) {
		name, amounts, ok := strings.Cut(part, "=")
		if !ok || (name != "cpu" && name != "memory") {
			return nil, fmt.Errorf("%s does not begin with cpu= or memory=", part)
		}
		asked, most, _ := strings.Cut(amounts, "/")
		for of, amount := range map[string]string{"requests": asked, "limits": most} {
			if amount == "" {
				continue
			}
			if _, err := resource.ParseQuantity(amount); err != nil {
				return nil, fmt.Errorf("%s is no amount, as 100m or 128Mi are", amount)
			}
			if out[of] == nil {
				out[of] = map[string]string{}
			}
			out[of][name] = amount
		}
	}
	return out, nil
}

func printResources(v map[string]any) string {
	requests, _ := v["requests"].(map[string]any)
	limits, _ := v["limits"].(map[string]any)
	var out []string
	for _, name := range []string{"cpu", "memory"} {
		asked, most := Print(requests[name]), Print(limits[name])
		if most != "" {
			most = "/" + most
		}
		if asked+most != "" {
			out = append(out, name+"="+asked+most)
		}
	}
	return strings.Join(out, ", ")
}

func tolerations(text string) (any, error) {
	var out []map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return nil, errors.New("Tolerations are a JSON list of objects")
	}
	return out, nil
}

func sorted(m map[string]any) []string { return slices.Sorted(maps.Keys(m)) }
