package yamledit

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// FuzzValues: an object is what the YAML package makes of it.
func FuzzValues(f *testing.F) {
	for _, s := range samples(f) {
		f.Add(s)
	}
	f.Add("a: &x {b: 1, c: [1, 0x1f, 1.5, ~, yes, 2024-01-01]}\nd:\n  <<: *x\n  b: 2\ne: {<<: [*x, {z: 1, b: 3}]}\nf: !!binary aGk=\ng: !!float 1\nh: !x y\n*x : 1")
	f.Add("a: &x 1\n<<: *x")
	f.Add("a: 1\n<<: {a: 2, b: 3}\n? [a]\n: 1")
	f.Add("a: 1\n<<: {a: 2}\n<<: {b: 3}")
	f.Fuzz(func(t *testing.T, text string) {
		if len(text) > 4<<10 {
			return
		}
		roots, err := rootsOf(strings.NewReader(text))
		if err != nil || len(roots) == 0 || roots[0].Kind != yaml.MappingNode {
			return
		}
		asStrings(roots[0])
		want, err := decoded(roots[0])
		d := decoder{open: map[*yaml.Node]bool{}, aliased: new(int)}
		got := d.value(roots[0])
		if (err == nil) != (len(d.wrong) == 0) && !infinite(want) {
			t.Fatalf("%q: %v, but %v", text, err, d.wrong)
		}
		if err == nil && len(d.wrong) == 0 && !reflect.DeepEqual(any(want), got) {
			t.Fatalf("%q: %#v, but %#v", text, want, got)
		}
	})
}

// decoded is what the YAML package says, which panics for some.
func decoded(n *yaml.Node) (v map[string]any, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("%v", p)
		}
	}()
	err = n.Decode(&v)
	return v, err
}

func infinite(v any) bool {
	switch v := v.(type) {
	case map[string]any:
		for _, v := range v {
			if infinite(v) {
				return true
			}
		}
	case []any:
		for _, v := range v {
			if infinite(v) {
				return true
			}
		}
	case float64:
		return math.IsInf(v, 0) || math.IsNaN(v)
	}
	return false
}
