package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

const hostileManifest = `{"schemaVersion": 1, "name": "hostile", "version": "0.1.0", "displayName": "Hostile", "minHostVersion": "0.1.0",
	"permissions": {"resources": [{"group": "apps", "version": "v1", "resource": "deployments", "verbs": ["get", "list", "watch"]}]},
	"extensions": {"ui": ["ui/"]}}`

const tabHead = "schema: ui/1.0\nslot: detailTab\nid: tab\ngvr: apps.v1.deployments\n"

// cpuTime is the CPU time this process has used. The time budgets are in it:
// how long the same work takes on the wall is up to what else the machine
// runs.
func cpuTime(t *testing.T) time.Duration {
	t.Helper()
	var ru syscall.Rusage
	testza.AssertNoError(t, syscall.Getrusage(syscall.RUSAGE_SELF, &ru))
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// bounded loads dir and checks the cost against the limits: bytes read,
// expressions compiled, the peak of the live heap above what it was before,
// and CPU time.
func bounded(t *testing.T, dir string, maxCompiles int, maxPeak uint64, maxTime time.Duration) *Set {
	t.Helper()
	m := manifest(t, hostileManifest)
	// The schema and the CEL environment are built once per process.
	_, _ = loadSchemas()
	templateEnv()
	var ms runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms)
	base := ms.HeapAlloc
	peak := base
	done := make(chan struct{})
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		var s runtime.MemStats
		for {
			runtime.ReadMemStats(&s)
			peak = max(peak, s.HeapAlloc)
			select {
			case <-done:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	start := cpuTime(t)
	set, stats := load(Input{Dir: dir, Manifest: m, OwnKey: "hostile"})
	took := cpuTime(t) - start
	close(done)
	<-sampled
	grown := peak - base
	t.Logf("read %d bytes, compiled %d expressions, peak heap +%d KiB, took %s", stats.bytes, stats.compiles, grown>>10, took)
	testza.AssertTrue(t, stats.bytes <= MaxPluginBytes, "bytes read")
	testza.AssertTrue(t, stats.compiles <= maxCompiles, fmt.Sprintf("compiled %d expressions, at most %d", stats.compiles, maxCompiles))
	testza.AssertTrue(t, grown <= maxPeak, fmt.Sprintf("the heap grew %d KiB, at most %d KiB", grown>>10, maxPeak>>10))
	// The race detector slows every step about tenfold; the budget is for it.
	testza.AssertTrue(t, took <= maxTime, fmt.Sprintf("took %s, at most %s", took, maxTime))
	return set
}

func onlyProblem(t *testing.T, set *Set, contains string) {
	t.Helper()
	testza.AssertEqual(t, 1, len(set.Problems), problemLines(set.Problems))
	if len(set.Problems) == 1 {
		testza.AssertContains(t, set.Problems[0].Message, contains)
	}
	testza.AssertEqual(t, 0, len(set.Templates))
}

// A 10 MB template is refused by its size before it is read.
func TestHostileHugeFile(t *testing.T) {
	dir := plugin(t, map[string]string{"ui/tab.yaml": tabHead + "blocks:\n" + strings.Repeat("  - text: hello world, this line pads the file\n", 10<<20/48)})
	set := bounded(t, dir, 0, 1<<20, 2*time.Second)
	onlyProblem(t, set, "a template file is at most 256 KiB")
}

// Nesting past the parser's depth is refused by the YAML parser; nesting
// within it but past MaxDepth by the loader.
func TestHostileDeepNesting(t *testing.T) {
	for name, src := range map[string]string{
		"flow":  tabHead + "blocks: " + strings.Repeat("[", 120_000) + "\n",
		"block": tabHead + "blocks:\n" + deepBlocks(80),
	} {
		t.Run(name, func(t *testing.T) {
			dir := plugin(t, map[string]string{"ui/tab.yaml": src})
			set := bounded(t, dir, 0, 64<<20, 5*time.Second)
			testza.AssertEqual(t, 1, len(set.Problems), problemLines(set.Problems))
			testza.AssertEqual(t, 0, len(set.Templates))
		})
	}
}

func deepBlocks(depth int) string {
	var b strings.Builder
	for i := range depth {
		b.WriteString(strings.Repeat("  ", 2*i+1) + "- section:\n")
		b.WriteString(strings.Repeat("  ", 2*i+2) + "  blocks:\n")
	}
	b.WriteString(strings.Repeat("  ", 2*depth+1) + "- text: deep\n")
	return b.String()
}

// Thousands of distinct expressions: the loader stops compiling at the
// limit of 1,000 per template.
func TestHostileManyExpressions(t *testing.T) {
	var b strings.Builder
	b.WriteString(tabHead + "blocks:\n")
	for i := range 250 {
		b.WriteString("  - text: \"")
		for j := range 20 {
			fmt.Fprintf(&b, "${metadata.name + '%d'}", i*20+j)
		}
		b.WriteString("\"\n")
	}
	dir := plugin(t, map[string]string{"ui/tab.yaml": b.String()})
	set := bounded(t, dir, MaxExpressions, 128<<20, 60*time.Second)
	onlyProblem(t, set, "more than 1000 expressions")
}

// Many templates of many expressions: the plugin stops compiling at its
// limit, and every template past it is refused.
func TestHostileManyTemplates(t *testing.T) {
	files := map[string]string{}
	for f := range 20 {
		var b strings.Builder
		fmt.Fprintf(&b, "schema: ui/1.0\nslot: detailTab\nid: t%02d\ngvr: example.com.v1.kind%02d\nblocks:\n", f, f)
		for i := range 30 {
			b.WriteString("  - text: \"")
			for j := range 30 {
				fmt.Fprintf(&b, "${metadata.name + '%d-%d'}", f, i*30+j)
			}
			b.WriteString("\"\n")
		}
		files[fmt.Sprintf("ui/t%02d.yaml", f)] = b.String()
	}
	set := bounded(t, plugin(t, files), MaxPluginCompiles, 512<<20, 120*time.Second)
	loaded := MaxPluginCompiles / 900
	testza.AssertEqual(t, loaded, len(set.Templates))
	testza.AssertEqual(t, 20-loaded, len(set.Problems), problemLines(set.Problems))
	for _, p := range set.Problems {
		testza.AssertContains(t, p.Message, "more than 10000 distinct expressions")
	}
}

// The same expression many times compiles once.
func TestHostileRepeatedExpression(t *testing.T) {
	var b strings.Builder
	b.WriteString(tabHead + "blocks:\n")
	for range 900 {
		b.WriteString("  - text: \"${metadata.name + 'x'}\"\n")
	}
	dir := plugin(t, map[string]string{"ui/tab.yaml": b.String()})
	set := bounded(t, dir, 1, 32<<20, 30*time.Second)
	testza.AssertEqual(t, "", problemLines(set.Problems))
}

// The billion-laughs alias bomb is refused at its first alias, without
// expanding anything.
func TestHostileAliasBomb(t *testing.T) {
	var b strings.Builder
	b.WriteString(tabHead + "x-a: &a [lol, lol, lol, lol, lol, lol, lol, lol, lol]\n")
	prev := "a"
	for _, n := range []string{"b", "c", "d", "e", "f", "g", "h", "i"} {
		fmt.Fprintf(&b, "x-%s: &%s [*%s, *%s, *%s, *%s, *%s, *%s, *%s, *%s, *%s]\n", n, n, prev, prev, prev, prev, prev, prev, prev, prev, prev)
		prev = n
	}
	b.WriteString("blocks:\n  - text: hi\n")
	dir := plugin(t, map[string]string{"ui/tab.yaml": b.String()})
	set := bounded(t, dir, 0, 4<<20, 2*time.Second)
	onlyProblem(t, set, "YAML aliases")
}

// Bytes that are not UTF-8 are refused with the place of the first bad
// byte.
func TestHostileNotUTF8(t *testing.T) {
	src := tabHead + "blocks:\n  - text: \xff\xfe\xfd\n"
	dir := plugin(t, map[string]string{"ui/tab.yaml": src})
	set := bounded(t, dir, 0, 1<<20, 2*time.Second)
	onlyProblem(t, set, "not UTF-8")
	testza.AssertEqual(t, 6, set.Problems[0].Line)
	testza.AssertEqual(t, 11, set.Problems[0].Column)
}

// More templates than the plugin limit of 2 MiB: the loader stops reading.
func TestHostileTooManyBytes(t *testing.T) {
	files := map[string]string{}
	body := tabHead + "blocks:\n" + strings.Repeat("  - text: hello world, this line pads the file\n", 250<<10/48)
	for i := range 10 {
		files[fmt.Sprintf("ui/t%02d.yaml", i)] = strings.Replace(body, "id: tab", fmt.Sprintf("id: t%02d", i), 1)
	}
	dir := plugin(t, files)
	set := bounded(t, dir, 0, 256<<20, 60*time.Second)
	over := 0
	for _, p := range set.Problems {
		if strings.Contains(p.Message, "exceed 2 MiB") {
			over++
		}
	}
	testza.AssertEqual(t, 2, over, problemLines(set.Problems))
	testza.AssertEqual(t, 8, len(set.Templates))
}

// Links that leave the plugin directory are not followed: a template file,
// the template directory, and the fragments directory.
func TestHostileSymlinksEscape(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.yaml")
	testza.AssertNoError(t, os.WriteFile(secret, []byte(tabHead+"blocks:\n  - text: stolen\n"), 0o640))
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(outside, "dir"), 0o750))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(outside, "dir", "x.yaml"), []byte(tabHead+"blocks:\n  - text: stolen\n"), 0o640))

	t.Run("file", func(t *testing.T) {
		dir := plugin(t, map[string]string{"ui/ok.yaml": strings.Replace(tabHead, "id: tab", "id: ok", 1) + "blocks:\n  - text: fine\n"})
		testza.AssertNoError(t, os.Symlink(secret, filepath.Join(dir, "ui", "tab.yaml")))
		set := loadPlugin(t, dir, manifest(t, hostileManifest))
		onlyEscape(t, set, "ui/tab.yaml")
		testza.AssertEqual(t, 1, len(set.Templates))
	})
	t.Run("directory", func(t *testing.T) {
		dir := plugin(t, map[string]string{"manifest.json": "{}"})
		testza.AssertNoError(t, os.Symlink(filepath.Join(outside, "dir"), filepath.Join(dir, "ui")))
		set := loadPlugin(t, dir, manifest(t, hostileManifest))
		onlyEscape(t, set, "manifest.json")
		testza.AssertEqual(t, 0, len(set.Templates))
	})
	t.Run("relative", func(t *testing.T) {
		dir := plugin(t, map[string]string{"ui/ok.yaml": strings.Replace(tabHead, "id: tab", "id: ok", 1) + "blocks:\n  - text: fine\n"})
		rel, err := filepath.Rel(filepath.Join(dir, "ui"), secret)
		testza.AssertNoError(t, err)
		testza.AssertNoError(t, os.Symlink(rel, filepath.Join(dir, "ui", "tab.yaml")))
		set := loadPlugin(t, dir, manifest(t, hostileManifest))
		onlyEscape(t, set, "ui/tab.yaml")
	})
	t.Run("fragments", func(t *testing.T) {
		dir := plugin(t, map[string]string{"ui/tab.yaml": tabHead + "blocks:\n  - include: x\n"})
		testza.AssertNoError(t, os.Symlink(filepath.Join(outside, "dir"), filepath.Join(dir, "ui", "fragments")))
		set := loadPlugin(t, dir, manifest(t, hostileManifest))
		testza.AssertEqual(t, 1, len(set.Problems), problemLines(set.Problems))
		testza.AssertContains(t, set.Problems[0].Message, "there is no fragment x")
	})
	// A link inside the plugin is followed.
	t.Run("inside", func(t *testing.T) {
		dir := plugin(t, map[string]string{"shared/tab.yaml": tabHead + "blocks:\n  - text: fine\n", "ui/.keep": ""})
		testza.AssertNoError(t, os.Symlink(filepath.Join("..", "shared", "tab.yaml"), filepath.Join(dir, "ui", "tab.yaml")))
		set := loadPlugin(t, dir, manifest(t, hostileManifest))
		testza.AssertEqual(t, "", problemLines(set.Problems))
		testza.AssertEqual(t, 1, len(set.Templates))
	})
}

func onlyEscape(t *testing.T, set *Set, file string) {
	t.Helper()
	testza.AssertEqual(t, 1, len(set.Problems), problemLines(set.Problems))
	if len(set.Problems) == 1 {
		testza.AssertEqual(t, file, set.Problems[0].File)
		testza.AssertContains(t, set.Problems[0].Message, "a link that leaves the plugin directory")
	}
}

// An expression longer than the limit is refused by the schema; one nested
// past the parser's limit by pass 3.
func TestHostileExpressionLimits(t *testing.T) {
	long := tabHead + "blocks:\n  - text: hi\n    when: \"" + strings.Repeat("true && ", 600) + "true\"\n"
	set := loadPlugin(t, plugin(t, map[string]string{"ui/tab.yaml": long}), manifest(t, hostileManifest))
	onlyProblem(t, set, "characters long; at most 4096")
}

// FuzzLoad feeds arbitrary bytes to the loader as a template and as a
// fragment: it must never panic, and every problem has a file and a
// message.
func FuzzLoad(f *testing.F) {
	for _, g := range []string{"templates/*/*.yaml", "problems/*/ui/*.yaml", "problems/*/ui/fragments/*.yaml"} {
		files, _ := filepath.Glob(filepath.Join(repoRoot(f), "testdata", "ui-conformance", g))
		for _, p := range files {
			if b, err := os.ReadFile(p); err == nil {
				f.Add(b)
			}
		}
	}
	m := manifest(f, hostileManifest)
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui", "fragments"), 0o750))
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", "tab.yaml"), data, 0o640))
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", "fragments", "frag.yaml"), data, 0o640))
		set := Load(Input{Dir: dir, Manifest: m, OwnKey: "hostile"})
		for _, p := range set.Problems {
			if p.File == "" || p.Message == "" {
				t.Fatalf("problem without a file or message: %+v", p)
			}
		}
	})
}
