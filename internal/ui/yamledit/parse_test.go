package yamledit

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestParse_Values(t *testing.T) {
	for text, want := range map[string]string{
		"a: yes\nb: on\nc: n":                                     `{"a":"yes","b":"on","c":"n"}`,
		"a: true\nb: null\nc: ~\nd:":                              `{"a":true,"b":null,"c":null,"d":null}`,
		"at: 2024-01-01\nz: 2024-01-01T00:00:00Z":                 `{"at":"2024-01-01","z":"2024-01-01T00:00:00Z"}`,
		"a: 9007199254740993\nb: 1.50\nc: 1e3":                    `{"a":9007199254740993,"b":1.5,"c":1000}`,
		"mode: 0644\nnew: 0o644\ns: '0644'":                       `{"mode":420,"new":420,"s":"0644"}`,
		"data:\n  8080: x\n  true: y\n  null: z\n  2024-01-01: d": `{"data":{"2024-01-01":"d","8080":"x","null":"z","true":"y"}}`,
		"a: &x\n  b: 1\nc: *x\nd:\n  <<: *x\n  e: 2":              `{"a":{"b":1},"c":{"b":1},"d":{"b":1,"e":2}}`,
		"# why\na: 1 # so\n":                                      `{"a":1}`,
		"---\na: 1\n...\n":                                        `{"a":1}`,
		"a: |\n  one\n   two\nb: >-\n  x\n  y":                    `{"a":"one\n two\n","b":"x y"}`,
	} {
		obj, err := Parse(text)
		testza.AssertNoError(t, err, text)
		got, err := json.Marshal(obj)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, want, string(got), text)
	}
}

func TestParse_SaysWhere(t *testing.T) {
	for text, line := range map[string]int{
		"":                             0,
		"# only this":                  0,
		"- a":                          1,
		"just words":                   1,
		"a: 1\n---\nb: 2\n":            2,
		"a: 1\nb: 2: 3\n":              2,
		"z: 1\na: [1, 2\nb: 3\nc: 4\n": 2,
		"z: 1\na:\n\tb: 1\n":           3,
		"z: 1\na: \"x\nb: 1\n":         2,
		"z: 1\na:\n  b: 1\n c: 2\n":    4,
		"z: 1\n- a\n":                  2,
		"z: 1\ny:\n  z: 2\n  z: 3\n":   4,
		"a: b: c\nd: e":                1,
		"[a, b\n":                      2,
		"a: *x":                        0,
		"a: .inf":                      0,
	} {
		_, err := Parse(text)
		at, is := errors.AsType[*Error](err)
		testza.AssertTrue(t, is, "%q: %v", text, err)
		if is {
			testza.AssertEqual(t, line, at.Line, "%q: %v", text, err)
		}
	}
}
