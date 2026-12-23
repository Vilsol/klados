package yamledit

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

const object = `apiVersion: apps/v1
kind: Deployment
metadata:
  generation: 1
  labels:
    app: web
  name: web
  resourceVersion: "10"
spec:
  replicas: 2
  template:
    spec:
      containers:
        - image: web:1
          name: app
status:
  replicas: 2
`

// with is object after some replacements.
func with(pairs ...string) string { return strings.NewReplacer(pairs...).Replace(object) }

func TestMerge(t *testing.T) {
	newer := with(`"10"`, `"11"`, "replicas: 2\n  template", "replicas: 5\n  template", "generation: 1", "generation: 2")
	for _, c := range []struct {
		name, newer, mine, want string
		clashes                 int
	}{
		{"nothing typed", newer, object, newer, 0},
		{"nothing new", object, with("web:1", "web:2"), with("web:1", "web:2"), 0},
		{"elsewhere", newer, with("web:1", "web:2"), strings.Replace(newer, "web:1", "web:2", 1), 0},
		{"the same line", newer, with("replicas: 2\n  template", "replicas: 3\n  template"),
			strings.Replace(newer, "replicas: 5", "replicas: 3", 1), 1},
		{"the same change", newer, with("replicas: 2\n  template", "replicas: 5\n  template"), newer, 0},
		{"next to it", with("app: web", "app: api"), with("  name: web\n", "  name: web\n  namespace: x\n"),
			with("app: web", "app: api", "  name: web\n", "  name: web\n  namespace: x\n"), 0},
		{"both put a line at one place", with("app: web\n", "app: web\n    a: x\n"), with("app: web\n", "app: web\n    b: y\n"),
			with("app: web\n", "app: web\n    b: y\n"), 1},
		{"changed what went away", with("        - image: web:1\n          name: app\n", ""), with("web:1", "web:2"), with("web:1", "web:2"), 1},
		{"took away what changed", with("web:1", "web:2"), with("        - image: web:1\n          name: app\n", ""),
			with("        - image: web:1\n          name: app\n", ""), 1},
	} {
		got, clashes := Merge(object, c.newer, c.mine)
		testza.AssertEqual(t, c.want, got, c.name)
		testza.AssertEqual(t, c.clashes, clashes, c.name)
	}
}

// What was typed is in the result, whatever came in between, and so is every
// change that none of it touches.
func TestMerge_LosesNothing(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	base := make([]string, 30)
	for i := range base {
		base[i] = fmt.Sprintf("line %d", i)
	}
	change := func(who string) (string, []string) {
		var lines, added []string
		for i, l := range base {
			switch rng.IntN(8) {
			case 0:
				continue
			case 1:
				l = fmt.Sprintf("%s %d", who, i)
				added = append(added, l)
			case 2:
				put := fmt.Sprintf("%s before %d", who, i)
				added = append(added, put)
				lines = append(lines, put)
			}
			lines = append(lines, l)
		}
		return strings.Join(lines, "\n"), added
	}
	for range 500 {
		newer, theirs := change("theirs")
		mine, typed := change("mine")
		merged, clashes := Merge(strings.Join(base, "\n"), newer, mine)
		got := strings.Split(merged, "\n")
		for _, l := range typed {
			testza.AssertTrue(t, slices.Contains(got, l), l)
		}
		if clashes == 0 {
			for _, l := range theirs {
				testza.AssertTrue(t, slices.Contains(got, l), l)
			}
		}
	}
}

func TestCompare(t *testing.T) {
	show := func(old, now string) string {
		var out strings.Builder
		for _, l := range Compare(old, now, false) {
			mark := " "
			switch {
			case l.Sign() == 0:
				mark = "~"
			case l.New == 0:
				mark = "-"
			case l.Old == 0:
				mark = "+"
			}
			fmt.Fprintf(&out, "%s%d,%d %s\n", mark, l.Old, l.New, strings.TrimSpace(l.Text))
		}
		return out.String()
	}
	testza.AssertEqual(t, "", show(object, object))
	testza.AssertEqual(t, `~0,0 
 5,5 labels:
 6,6 app: web
 7,7 name: web
-8,0 resourceVersion: "10"
+0,8 resourceVersion: "11"
 9,9 spec:
 10,10 replicas: 2
 11,11 template:
 12,12 spec:
 13,13 containers:
-14,0 - image: web:1
 15,14 name: app
 16,15 status:
 17,16 replicas: 2
`, show(object, with(`"10"`, `"11"`, "        - image: web:1\n", "")))
}

func TestFields(t *testing.T) {
	for _, c := range []struct {
		now  string
		want []string
	}{
		{object, nil},
		{with(`"10"`, `"11"`, "generation: 1", "generation: 2"), nil},
		{with("app: web", "app: api", "web:1", "web:2"), []string{"metadata.labels", "spec.template"}},
		{with("replicas: 2", "replicas: 3"), []string{"spec.replicas", "status.replicas"}},
		{with("status:\n  replicas: 2\n", ""), []string{"status"}},
		{with("spec:\n  replicas", "data:\n  \"a.b\": |\n    x: y\n  replicas"), []string{"spec", "data"}},
		{with("status:\n", "status:\n  \"a.b\": |\n    x: y\n"), []string{"status.a.b"}},
	} {
		got := Fields(object, c.now)
		if c.want == nil {
			testza.AssertLen(t, got, 0)
			continue
		}
		testza.AssertEqual(t, c.want, got)
	}
}

// What a new version of an object of 1 MB costs an edit, on the UI goroutine.
func BenchmarkMerge1MB(b *testing.B) {
	var base strings.Builder
	base.WriteString("data:\n")
	for i := 0; base.Len() < 1<<20; i++ {
		fmt.Fprintf(&base, "  key-%05d: some value or other %d\n", i, i)
	}
	newer := strings.Replace(base.String(), "key-00100:", "key-other:", 1)
	mine := strings.Replace(base.String(), "key-20000:", "key-mine:", 1)
	for b.Loop() {
		Fields(base.String(), newer)
		Merge(base.String(), newer, mine)
	}
}
