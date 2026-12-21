package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Reproductions of docs/audit/plugin-ui-review-loader-evaluator.md. They
// document defects, so they run only with KLADOS_REVIEW=1. Run them one at a
// time, under a memory limit and a timeout.
func review(t testing.TB) {
	t.Helper()
	if os.Getenv("KLADOS_REVIEW") == "" {
		t.Skip("a reproduction from the loader and evaluator review; set KLADOS_REVIEW=1")
	}
}

func reviewLoad(t testing.TB, body string) (*Set, time.Duration) {
	t.Helper()
	dir := plugin(t, map[string]string{"ui/t.yaml": body})
	m := manifest(t, evalManifest)
	_, _ = loadSchemas()
	templateEnv()
	start := time.Now()
	set := Load(Input{Dir: dir, Manifest: m, OwnKey: pluginKey(m.Name)})
	return set, time.Since(start)
}

const podTab = "schema: ui/1.0\nslot: detailTab\nid: t\ngvr: core.v1.pods\n"

// The optMap macro copies its target, so a chain doubles at every link.
func TestReviewOptMapChainAtLoad(t *testing.T) {
	review(t)
	for _, n := range []int{4, 6, 8, 9, 10} {
		expr := "spec.?a" + strings.Repeat(".optMap(x, x)", n)
		set, took := reviewLoad(t, podTab+"blocks:\n  - text: \"${"+expr+"}\"\n")
		t.Logf("%d links, %d bytes of expression: load took %s, %d templates, %s", n, len(expr), took, len(set.Templates), problemLines(set.Problems))
	}
}

// Nested fallbacks: every branch of the Block union validates the fallback.
func TestReviewNestedFallbackAtLoad(t *testing.T) {
	review(t)
	for _, n := range []int{1, 2, 3, 4} {
		s := "{text: x}"
		for range n {
			s = "{text: x, fallback: " + s + "}"
		}
		set, took := reviewLoad(t, podTab+"blocks:\n  - "+s+"\n")
		t.Logf("%d fallbacks: load took %s, %d templates, %s", n, took, len(set.Templates), problemLines(set.Problems))
	}
}

func TestReviewNestedActionAtLoad(t *testing.T) {
	review(t)
	for _, n := range []int{1, 2, 3, 4} {
		s := "{label: a, open: self}"
		for range n {
			s = "{label: a, open: self, onSuccess: {navigate: " + s + "}}"
		}
		set, took := reviewLoad(t, podTab+"blocks:\n  - actions: ["+s+"]\n")
		t.Logf("%d onSuccess.navigate: load took %s, %d templates, %s", n, took, len(set.Templates), problemLines(set.Problems))
	}
}

func TestReviewManyProblems(t *testing.T) {
	review(t)
	for _, n := range []int{1000, 2000, 4000, 8000} {
		var b strings.Builder
		b.WriteString(podTab + "blocks:\n  - text: x\n")
		for i := range n {
			fmt.Fprintf(&b, "    k%d: 1\n", i)
		}
		set, took := reviewLoad(t, b.String())
		t.Logf("%d unknown keys (%d bytes): load took %s, %d problems, %d bytes of problem text", n, b.Len(), took, len(set.Problems), len(Format(set.Problems)))
	}
}

func TestReviewFIFO(t *testing.T) {
	review(t)
	dir := plugin(t, map[string]string{"ui/ok.yaml": podTab + "blocks:\n  - text: x\n"})
	if err := syscall.Mkfifo(filepath.Join(dir, "ui", "t.yaml"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := manifest(t, evalManifest)
	done := make(chan *Set, 1)
	go func() { done <- Load(Input{Dir: dir, Manifest: m, OwnKey: "testPlugin"}) }()
	select {
	case s := <-done:
		t.Logf("returned: %s", problemLines(s.Problems))
	case <-time.After(5 * time.Second):
		t.Error("Load hangs on a FIFO named t.yaml")
	}
}

// Files past the 257th directory entry are dropped with no problem.
func TestReviewCrowdedDirectory(t *testing.T) {
	review(t)
	files := map[string]string{}
	for i := range 2000 {
		files[fmt.Sprintf("ui/icon-%04d.png", i)] = "x"
	}
	for i := range 5 {
		files[fmt.Sprintf("ui/t%d.yaml", i)] = strings.Replace(podTab, "id: t", fmt.Sprintf("id: t%d", i), 1) + "blocks:\n  - text: x\n"
	}
	set := loadPlugin(t, plugin(t, files), manifest(t, evalManifest))
	if len(set.Templates) != 5 {
		t.Errorf("%d of 5 templates loaded; problems: %q", len(set.Templates), problemLines(set.Problems))
	}
}

// Nested containers: how load time grows with their depth.
func TestReviewNestedSections(t *testing.T) {
	review(t)
	for _, c := range []struct{ name, open string }{
		{"section", "{section: {blocks: ["}, {"group", "{group: {blocks: ["}, {"card", "{card: {title: x, blocks: ["},
	} {
		for _, n := range []int{8, 10, 12, 13, 14} {
			s := strings.Repeat(c.open, n) + "{text: x}" + strings.Repeat("]}}", n)
			set, took := reviewLoad(t, podTab+"blocks: ["+s+"]\n")
			t.Logf("%d nested %s (%d bytes): load took %s, %d templates, %.200s", n, c.name, len(s), took, len(set.Templates), problemLines(set.Problems))
		}
	}
}

// The same with one mistake at the bottom.
func TestReviewNestedMistake(t *testing.T) {
	review(t)
	for _, n := range []int{1, 2, 3, 4} {
		s := strings.Repeat("{section: {blocks: [", n) + "{txt: x}" + strings.Repeat("]}}", n)
		set, took := reviewLoad(t, podTab+"blocks: ["+s+"]\n")
		t.Logf("%d nested sections, one typo: load took %s, %d templates, %.300s", n, took, len(set.Templates), problemLines(set.Problems))
	}
	for _, n := range []int{1, 2, 3, 4, 5, 6} {
		s := "{txt: x}"
		for range n {
			s = "{text: x, fallback: " + s + "}"
		}
		set, took := reviewLoad(t, podTab+"blocks: ["+s+"]\n")
		t.Logf("%d nested fallbacks, one typo: load took %s, %d templates, %.300s", n, took, len(set.Templates), problemLines(set.Problems))
	}
}

func TestReviewNestedSectionsWide(t *testing.T) {
	review(t)
	for _, wide := range []int{1, 50, 200} {
		s := strings.Repeat("{section: {blocks: [", 12) + strings.TrimSuffix(strings.Repeat("{text: x}, ", wide), ", ") + strings.Repeat("]}}", 12)
		set, took := reviewLoad(t, podTab+"blocks: ["+s+"]\n")
		t.Logf("12 nested sections with %d texts at the bottom (%d bytes): load took %s, %d templates", wide, len(s), took, len(set.Templates))
	}
}
