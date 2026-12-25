package yamledit

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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
		"a: 1\n---\nb: 2\n":            3,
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
		"a: .inf":                      1,
	} {
		_, err := Parse(text)
		at, is := errors.AsType[*Error](err)
		testza.AssertTrue(t, is, "%q: %v", text, err)
		if is {
			testza.AssertEqual(t, line, at.Line, "%q: %v", text, err)
		}
	}
}

func TestParseAll(t *testing.T) {
	docs, err := ParseAll("# all of it\n---\nkind: A\nspec:\n  mode: 0644\n---\n# nothing\n---\nkind: BList\napiVersion: v1\nitems:\n  - kind: B\n    metadata:\n      name: b\n  - kind: C\n---\nkind: List\n")
	testza.AssertNoError(t, err)
	var got []string
	for _, d := range docs {
		got = append(got, fmt.Sprint(d.Line, d.Object["kind"]))
	}
	testza.AssertEqual(t, []string{"3A", "12B", "15C", "17List"}, got)
	testza.AssertEqual(t, int64(420), docs[0].Object["spec"].(map[string]any)["mode"])
	testza.AssertEqual(t, 14, docs[1].LineOf("metadata.name"))
	testza.AssertEqual(t, 15, docs[2].LineOf("metadata.name"), "that of the object if there is none")

	docs, err = ParseAll("kind: A\n---\nkind: B\n  x: 1\n")
	testza.AssertLen(t, docs, 1)
	testza.AssertEqual(t, 4, err.(*Error).Line)
	for _, none := range []string{"", "---\n", "# x"} {
		docs, err = ParseAll(none)
		testza.AssertNoError(t, err)
		testza.AssertLen(t, docs, 0)
	}
	_, err = ParseAll("kind: A\n---\n- 1\n")
	testza.AssertEqual(t, 3, err.(*Error).Line)

	docs, _ = ParseAll("kind: A\n---\nspec:\n  replicsa: 1\n  a: {}\n")
	bad := apierrors.NewBadRequest(`strict decoding error: unknown field "spec.replicsa", unknown field "spec.a.b"`)
	refused := docs[1].Locate(bad).(*Refused)
	testza.AssertEqual(t, []Error{{4, "spec.replicsa is not a field of this kind"}, {5, "spec.a.b is not a field of this kind"}}, refused.At)
	refused = docs[1].Locate(apierrors.NewBadRequest(`failed to create typed patch object (x/y; apps/v1, Kind=Deployment): .spec.replicsa: field not declared in schema`)).(*Refused)
	testza.AssertEqual(t, []Error{{4, "spec.replicsa is not a field of this kind"}}, refused.At)
}

// What comes of the aliases is bounded for a text, however many objects it has: a megabyte
// of small ones would take all of the memory.
func TestAliasesOfManyDocuments(t *testing.T) {
	many := "a: &a [x, x, x, x, x, x, x, x, x, x]\n"
	for _, l := range []string{"ab", "bc", "cd", "de"} {
		many += fmt.Sprintf("%c: &%c [%s]\n", l[1], l[1], strings.TrimSuffix(strings.Repeat("*"+l[:1]+", ", 10), ", "))
	}
	many += "f: [*e, *e]\n---\n"
	few := "a: &a [x]\nb: *a\n---\n"

	docs, wrong := Check(strings.Repeat(many, 5) + strings.Repeat("a: 1\n---\n", 3))
	testza.AssertEqual(t, 4, len(docs), "one of them, and those without any")
	testza.AssertEqual(t, 4, len(wrong))
	testza.AssertTrue(t, len(wrong) > 0 && strings.Contains(wrong[0].Text, "excessive aliasing"))
	docs, err := ParseAll(strings.Repeat(many, 5))
	testza.AssertEqual(t, 1, len(docs))
	testza.AssertNotNil(t, err)

	docs, wrong = Check(strings.Repeat(few, 1000))
	testza.AssertEqual(t, 1000, len(docs))
	testza.AssertLen(t, wrong, 0)
}
