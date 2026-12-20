package ui

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/Vilsol/klados/internal/plugin/types"
)

func repoRoot(t testing.TB) string {
	t.Helper()
	_, self, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Join(filepath.Dir(self), "..", "..", "..")
}

// manifest builds a manifest from JSON, as the plugin loader reads it.
func manifest(t testing.TB, js string) *types.ManifestV1Json {
	t.Helper()
	var m types.ManifestV1Json
	if err := json.Unmarshal([]byte(js), &m); err != nil {
		t.Fatalf("manifest: %v\n%s", err, js)
	}
	return &m
}

// plugin writes files into a fresh plugin directory and returns it.
func plugin(t testing.TB, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// loadPlugin loads the plugin in dir with the manifest m.
func loadPlugin(t testing.TB, dir string, m *types.ManifestV1Json) *Set {
	t.Helper()
	key := pluginKey(m.Name)
	return Load(Input{Dir: dir, Manifest: m, OwnKey: key})
}

// pluginKey mirrors plugin.PluginKey (which this package cannot import).
func pluginKey(name string) string {
	var b strings.Builder
	upper := false
	for _, r := range name {
		if r == '-' {
			upper = true
			continue
		}
		if upper && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		upper = false
		b.WriteRune(r)
	}
	return b.String()
}

func problemLines(ps []Problem) string {
	var b strings.Builder
	for _, p := range ps {
		b.WriteString(p.String())
		b.WriteByte('\n')
	}
	return b.String()
}

// fence is one fenced code block of the spec.
type fence struct {
	Name string
	Lang string
	Line int
	Body []byte
}

var headingNumber = regexp.MustCompile(`^#{2,4} ([0-9]+(\.[0-9]+)*)\.? `)

func specFences(t testing.TB) []fence {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "PLUGIN_UI.md"))
	if err != nil {
		t.Fatal(err)
	}
	var out []fence
	section, n := "", 0
	var cur *fence
	sc := bufio.NewScanner(bytes.NewReader(src))
	for line := 1; sc.Scan(); line++ {
		text := sc.Text()
		switch {
		case cur != nil && text == "```":
			out = append(out, *cur)
			cur = nil
		case cur != nil:
			cur.Body = append(cur.Body, text+"\n"...)
		case strings.HasPrefix(text, "```"):
			n++
			cur = &fence{Name: fmt.Sprintf("%s#%d", section, n), Lang: strings.TrimPrefix(text, "```"), Line: line + 1}
		default:
			if m := headingNumber.FindStringSubmatch(text); m != nil {
				section, n = m[1], 0
			}
		}
	}
	return out
}
