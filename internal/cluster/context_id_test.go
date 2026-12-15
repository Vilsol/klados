package cluster

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// memMemory is a ContextMemory kept in a slice, standing in for config.json.
type memMemory struct {
	mu    sync.Mutex
	known []KnownContext
	saves int
}

func (m *memMemory) LoadKnownContexts() []KnownContext {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]KnownContext(nil), m.known...)
}

func (m *memMemory) SaveKnownContexts(k []KnownContext) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.known = append([]KnownContext(nil), k...)
	m.saves++
	return nil
}

func newIDManager(t *testing.T, mem ContextMemory, kubeconfigEnv string, extras ...string) *Manager {
	t.Helper()
	if kubeconfigEnv == "" {
		// Unset means ~/.kube/config inside testenv's home, which is absent.
		t.Setenv("KUBECONFIG", "")
		testza.AssertNoError(t, os.Unsetenv("KUBECONFIG"))
	} else {
		t.Setenv("KUBECONFIG", kubeconfigEnv)
	}
	m := NewManager(func(string, any) {}, nil, noopLogger())
	if mem != nil {
		m.SetContextMemory(mem)
	}
	testza.AssertNoError(t, m.LoadKubeconfigs(extras))
	return m
}

func contextsNamed(m *Manager, name string) []KubeContext {
	var out []KubeContext
	for _, kc := range m.ListContexts() {
		if kc.Name == name {
			out = append(out, kc)
		}
	}
	return out
}

func onlyID(t *testing.T, m *Manager, name string) ContextID {
	t.Helper()
	kcs := contextsNamed(m, name)
	testza.AssertLen(t, kcs, 1, name)
	return kcs[0].ID
}

var idFormat = regexp.MustCompile(`^k[0-9a-f]{10}$`)

func TestContextID_TwoFilesSameNameBothUsable(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "work.yaml", tokenKubeconfig("prod", "default", "https://work.invalid:6443", "admin", "token-work"))
	b := writeKubeconfigFile(t, dir, "home.yaml", tokenKubeconfig("prod", "default", "https://home.invalid:6443", "admin", "token-home"))
	m := newIDManager(t, nil, "", a, b)

	prods := contextsNamed(m, "prod")
	testza.AssertLen(t, prods, 2)
	testza.AssertNotEqual(t, prods[0].ID, prods[1].ID)
	want := map[string]struct{ host, token, label string }{
		a: {"https://work.invalid:6443", "token-work", "work.yaml"},
		b: {"https://home.invalid:6443", "token-home", "home.yaml"},
	}
	for _, kc := range prods {
		w := want[kc.SourcePath]
		testza.AssertTrue(t, idFormat.MatchString(string(kc.ID)), kc.ID)
		testza.AssertEqual(t, w.label, kc.SourceLabel)
		testza.AssertEqual(t, "prod · "+w.label, kc.DisplayName)
		testza.AssertNoError(t, m.Connect(context.Background(), string(kc.ID)))
	}
	// Both connected at once, each with its own server and credentials.
	for _, kc := range prods {
		conn, err := m.GetConnection(string(kc.ID))
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, kc.ID, conn.ID)
		testza.AssertEqual(t, want[kc.SourcePath].host, conn.Config.Host)
		testza.AssertTrue(t, conn.Config.BearerToken == want[kc.SourcePath].token, "each context uses its own file's credentials")
		testza.AssertEqual(t, want[kc.SourcePath].host, m.ServerURL(string(kc.ID)))
		cfg, loader, err := m.ResolvedClient(string(kc.ID), "")
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, want[kc.SourcePath].host, cfg.Host)
		raw, err := loader.RawConfig()
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, "prod", raw.CurrentContext)
	}
	for _, kc := range prods {
		testza.AssertNoError(t, m.Disconnect(string(kc.ID)))
	}
}

func TestContextID_Format(t *testing.T) {
	dir := t.TempDir()
	arn := "arn:aws:eks:eu-west-1:123456789012:cluster/prod"
	a := writeKubeconfigFile(t, dir, "eks.yaml", tokenKubeconfig(arn, "c", "https://eks.invalid:6443", "u", "t"))
	m := newIDManager(t, nil, "", a)
	id := onlyID(t, m, arn)
	testza.AssertTrue(t, idFormat.MatchString(string(id)), id)
	testza.AssertFalse(t, strings.Contains(string(id), ":"))
	testza.AssertEqual(t, deriveContextID(canonicalSource(a), arn, 10), id)
}

func TestContextID_Stable(t *testing.T) {
	cases := []struct {
		name string
		// first and second load the same files in two ways; the ids of
		// ctx-a and ctx-b must not change.
		run func(t *testing.T, a, b, dir string) (first, second *Manager)
	}{
		{"reload", func(t *testing.T, a, b, _ string) (*Manager, *Manager) {
			m := newIDManager(t, nil, "", a, b)
			before := NewManager(func(string, any) {}, nil, noopLogger())
			testza.AssertNoError(t, before.LoadKubeconfigs([]string{a, b}))
			m.ReloadKubeconfigs([]string{a, b})
			return before, m
		}},
		{"process restart", func(t *testing.T, a, b, _ string) (*Manager, *Manager) {
			return newIDManager(t, nil, "", a, b), newIDManager(t, nil, "", a, b)
		}},
		{"reordered KUBECONFIG", func(t *testing.T, a, b, _ string) (*Manager, *Manager) {
			sep := string(os.PathListSeparator)
			return newIDManager(t, nil, a+sep+b), newIDManager(t, nil, b+sep+a)
		}},
		{"symlinked path", func(t *testing.T, a, b, dir string) (*Manager, *Manager) {
			link := filepath.Join(dir, "link.yaml")
			testza.AssertNoError(t, os.Symlink(a, link))
			linkDir := filepath.Join(t.TempDir(), "linked-dir")
			testza.AssertNoError(t, os.Symlink(dir, linkDir))
			return newIDManager(t, nil, "", a, b), newIDManager(t, nil, "", link, filepath.Join(linkDir, "b.yaml"))
		}},
		{"relative path", func(t *testing.T, a, b, dir string) (*Manager, *Manager) {
			first := newIDManager(t, nil, "", a, b)
			t.Chdir(dir)
			return first, newIDManager(t, nil, "", "a.yaml", "./sub/../b.yaml")
		}},
		{"same file listed twice through a symlink loads once", func(t *testing.T, a, b, dir string) (*Manager, *Manager) {
			link := filepath.Join(dir, "again.yaml")
			testza.AssertNoError(t, os.Symlink(a, link))
			second := newIDManager(t, nil, "", a, link, b)
			testza.AssertLen(t, second.ListContexts(), 2)
			testza.AssertLen(t, second.Issues().Shadowed, 0)
			return newIDManager(t, nil, "", a, b), second
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "sub"), 0o700))
			a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("ctx-a", "default", "https://a.invalid:6443", "admin", "token-a"))
			b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("ctx-b", "default", "https://b.invalid:6443", "admin", "token-b"))
			first, second := tc.run(t, a, b, dir)
			for _, name := range []string{"ctx-a", "ctx-b"} {
				testza.AssertEqual(t, onlyID(t, first, name), onlyID(t, second, name), name)
			}
		})
	}
}

func TestContextID_Lifecycle(t *testing.T) {
	prod := func(server, user string) string {
		return tokenKubeconfig("prod", "c", server, user, "token")
	}
	cases := []struct {
		name string
		run  func(t *testing.T, dir string, mem *memMemory) (before, after ContextID, wantSame bool)
	}{
		{"file moved, same process: re-homed", func(t *testing.T, dir string, _ *memMemory) (ContextID, ContextID, bool) {
			a := writeKubeconfigFile(t, dir, "a.yaml", prod("https://p.invalid", "admin"))
			m := newIDManager(t, nil, "", a)
			before := onlyID(t, m, "prod")
			c := filepath.Join(dir, "moved.yaml")
			testza.AssertNoError(t, os.Rename(a, c))
			m.ReloadKubeconfigs([]string{c})
			return before, onlyID(t, m, "prod"), true
		}},
		{"file moved between runs: re-homed from memory", func(t *testing.T, dir string, mem *memMemory) (ContextID, ContextID, bool) {
			a := writeKubeconfigFile(t, dir, "a.yaml", prod("https://p.invalid", "admin"))
			before := onlyID(t, newIDManager(t, mem, "", a), "prod")
			c := filepath.Join(dir, "moved.yaml")
			testza.AssertNoError(t, os.Rename(a, c))
			return before, onlyID(t, newIDManager(t, mem, "", c), "prod"), true
		}},
		{"file moved, rotated credentials: still re-homed", func(t *testing.T, dir string, mem *memMemory) (ContextID, ContextID, bool) {
			a := writeKubeconfigFile(t, dir, "a.yaml", prod("https://p.invalid", "admin"))
			before := onlyID(t, newIDManager(t, mem, "", a), "prod")
			testza.AssertNoError(t, os.Remove(a))
			c := writeKubeconfigFile(t, dir, "c.yaml", tokenKubeconfig("prod", "other-cluster-entry", "https://p.invalid", "admin", "rotated"))
			return before, onlyID(t, newIDManager(t, mem, "", c), "prod"), true
		}},
		{"file moved, two copies match: no re-homing", func(t *testing.T, dir string, mem *memMemory) (ContextID, ContextID, bool) {
			a := writeKubeconfigFile(t, dir, "a.yaml", prod("https://p.invalid", "admin"))
			before := onlyID(t, newIDManager(t, mem, "", a), "prod")
			testza.AssertNoError(t, os.Remove(a))
			c := writeKubeconfigFile(t, dir, "c.yaml", prod("https://p.invalid", "admin"))
			d := writeKubeconfigFile(t, dir, "d.yaml", prod("https://p.invalid", "admin"))
			m := newIDManager(t, mem, "", c, d)
			kcs := contextsNamed(m, "prod")
			testza.AssertLen(t, kcs, 2)
			testza.AssertNotEqual(t, before, kcs[1].ID)
			testza.AssertEqual(t, deriveContextID(canonicalSource(c), "prod", 10), kcs[0].ID)
			testza.AssertEqual(t, deriveContextID(canonicalSource(d), "prod", 10), kcs[1].ID)
			return before, kcs[0].ID, false
		}},
		{"two moved files match one context: no re-homing", func(t *testing.T, dir string, mem *memMemory) (ContextID, ContextID, bool) {
			a := writeKubeconfigFile(t, dir, "a.yaml", prod("https://p.invalid", "admin"))
			b := writeKubeconfigFile(t, dir, "b.yaml", prod("https://p.invalid", "admin"))
			first := newIDManager(t, mem, "", a, b)
			before := contextsNamed(first, "prod")[0].ID
			testza.AssertNoError(t, os.Remove(a))
			testza.AssertNoError(t, os.Remove(b))
			c := writeKubeconfigFile(t, dir, "c.yaml", prod("https://p.invalid", "admin"))
			return before, onlyID(t, newIDManager(t, mem, "", c), "prod"), false
		}},
		{"file moved, other server: new id", func(t *testing.T, dir string, mem *memMemory) (ContextID, ContextID, bool) {
			a := writeKubeconfigFile(t, dir, "a.yaml", prod("https://p.invalid", "admin"))
			before := onlyID(t, newIDManager(t, mem, "", a), "prod")
			testza.AssertNoError(t, os.Remove(a))
			c := writeKubeconfigFile(t, dir, "c.yaml", prod("https://other.invalid", "admin"))
			return before, onlyID(t, newIDManager(t, mem, "", c), "prod"), false
		}},
		{"file moved, other user entry: new id", func(t *testing.T, dir string, mem *memMemory) (ContextID, ContextID, bool) {
			a := writeKubeconfigFile(t, dir, "a.yaml", prod("https://p.invalid", "admin"))
			before := onlyID(t, newIDManager(t, mem, "", a), "prod")
			testza.AssertNoError(t, os.Remove(a))
			c := writeKubeconfigFile(t, dir, "c.yaml", prod("https://p.invalid", "viewer"))
			return before, onlyID(t, newIDManager(t, mem, "", c), "prod"), false
		}},
		{"context renamed in its file: new id", func(t *testing.T, dir string, mem *memMemory) (ContextID, ContextID, bool) {
			a := writeKubeconfigFile(t, dir, "a.yaml", prod("https://p.invalid", "admin"))
			m := newIDManager(t, mem, "", a)
			before := onlyID(t, m, "prod")
			writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("production", "c", "https://p.invalid", "admin", "token"))
			m.ReloadKubeconfigs([]string{a})
			testza.AssertLen(t, contextsNamed(m, "prod"), 0)
			return before, onlyID(t, m, "production"), false
		}},
		{"context removed from a file that stays: not re-homed later", func(t *testing.T, dir string, mem *memMemory) (ContextID, ContextID, bool) {
			a := writeKubeconfigFile(t, dir, "a.yaml", prod("https://p.invalid", "admin"))
			m := newIDManager(t, mem, "", a)
			before := onlyID(t, m, "prod")
			writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("other", "c", "https://o.invalid", "admin", "token"))
			m.ReloadKubeconfigs([]string{a})
			c := writeKubeconfigFile(t, dir, "c.yaml", prod("https://p.invalid", "admin"))
			m.ReloadKubeconfigs([]string{a, c})
			return before, onlyID(t, m, "prod"), false
		}},
		{"forgotten source: not re-homed", func(t *testing.T, dir string, mem *memMemory) (ContextID, ContextID, bool) {
			a := writeKubeconfigFile(t, dir, "a.yaml", prod("https://p.invalid", "admin"))
			m := newIDManager(t, mem, "", a)
			before := onlyID(t, m, "prod")
			m.ForgetSource(a)
			m.ReloadKubeconfigs(nil)
			c := writeKubeconfigFile(t, dir, "c.yaml", prod("https://p.invalid", "admin"))
			m.ReloadKubeconfigs([]string{c})
			return before, onlyID(t, m, "prod"), false
		}},
		{"re-homed id survives its file breaking for a while", func(t *testing.T, dir string, mem *memMemory) (ContextID, ContextID, bool) {
			a := writeKubeconfigFile(t, dir, "a.yaml", prod("https://p.invalid", "admin"))
			before := onlyID(t, newIDManager(t, mem, "", a), "prod")
			testza.AssertNoError(t, os.Remove(a))
			c := writeKubeconfigFile(t, dir, "c.yaml", prod("https://p.invalid", "admin"))
			m := newIDManager(t, mem, "", c)
			testza.AssertEqual(t, before, onlyID(t, m, "prod"))
			// While c is unreadable, a copy of its context appears in d: c
			// is not gone, so d does not take c's id.
			writeKubeconfigFile(t, dir, "c.yaml", "apiVersion: v1\nclusters: [::: oops\n")
			d := writeKubeconfigFile(t, dir, "d.yaml", prod("https://p.invalid", "admin"))
			m.ReloadKubeconfigs([]string{c, d})
			testza.AssertNotEqual(t, before, onlyID(t, m, "prod"))
			writeKubeconfigFile(t, dir, "c.yaml", prod("https://p.invalid", "admin"))
			m = newIDManager(t, mem, "", c, d)
			for _, kc := range contextsNamed(m, "prod") {
				if kc.SourcePath == d {
					testza.AssertNotEqual(t, before, kc.ID)
				}
			}
			return before, contextsNamed(m, "prod")[0].ID, true
		}},
		{"a new file at a re-homed id's old path gets another id", func(t *testing.T, dir string, mem *memMemory) (ContextID, ContextID, bool) {
			a := writeKubeconfigFile(t, dir, "a.yaml", prod("https://p.invalid", "admin"))
			before := onlyID(t, newIDManager(t, mem, "", a), "prod")
			c := filepath.Join(dir, "c.yaml")
			testza.AssertNoError(t, os.Rename(a, c))
			m := newIDManager(t, mem, "", c)
			testza.AssertEqual(t, before, onlyID(t, m, "prod"))
			writeKubeconfigFile(t, dir, "a.yaml", prod("https://p.invalid", "admin"))
			m.ReloadKubeconfigs([]string{c, a})
			var fromA ContextID
			for _, kc := range contextsNamed(m, "prod") {
				if kc.SourcePath == a {
					fromA = kc.ID
				} else {
					testza.AssertEqual(t, before, kc.ID, "the re-homed context keeps its id")
				}
			}
			testza.AssertEqual(t, deriveContextID(canonicalSource(a), "prod", 16), fromA)
			return before, fromA, false
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before, after, same := tc.run(t, t.TempDir(), &memMemory{})
			testza.AssertEqual(t, same, before == after, fmt.Sprintf("before %s after %s", before, after))
		})
	}
}

func TestContextID_ConnectedContextFileChanges(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("prod", "c", "https://p.invalid", "admin", "token-1"))
	m := newIDManager(t, nil, "", a)
	id := onlyID(t, m, "prod")
	testza.AssertNoError(t, m.Connect(context.Background(), string(id)))

	writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("prod", "c", "https://p.invalid", "admin", "token-2"))
	changed := m.ReloadKubeconfigs([]string{a})
	testza.AssertEqual(t, []string{string(id)}, changed, "same id, new credentials: the caller reconnects")
	testza.AssertEqual(t, id, onlyID(t, m, "prod"))
	_, err := m.GetConnection(string(id))
	testza.AssertNoError(t, err, "kept until the caller reconnects")

	writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("other", "c", "https://p.invalid", "admin", "token-2"))
	testza.AssertLen(t, m.ReloadKubeconfigs([]string{a}), 0)
	_, err = m.GetConnection(string(id))
	testza.AssertNotNil(t, err, "a context removed from its file is disconnected")
	_, ok := m.LookupContext(id)
	testza.AssertFalse(t, ok)
}

func TestContextID_DisplayLabels(t *testing.T) {
	dir := t.TempDir()
	x := mkdir(t, dir, "x")
	y := mkdir(t, dir, "y")
	cases := []struct {
		name  string
		files map[string]string // path -> context name
		want  map[string]string // path -> display name of its context
	}{
		{"no collision", map[string]string{filepath.Join(dir, "a.yaml"): "prod", filepath.Join(dir, "b.yaml"): "dev"},
			map[string]string{filepath.Join(dir, "a.yaml"): "prod", filepath.Join(dir, "b.yaml"): "dev"}},
		{"collision", map[string]string{filepath.Join(dir, "work.yaml"): "prod", filepath.Join(dir, "home.yaml"): "prod"},
			map[string]string{filepath.Join(dir, "work.yaml"): "prod · work.yaml", filepath.Join(dir, "home.yaml"): "prod · home.yaml"}},
		{"collision, same file name in two directories", map[string]string{filepath.Join(x, "config"): "prod", filepath.Join(y, "config"): "prod"},
			map[string]string{filepath.Join(x, "config"): "prod · x/config", filepath.Join(y, "config"): "prod · y/config"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			for p, name := range tc.files {
				writeKubeconfigFile(t, filepath.Dir(p), filepath.Base(p), tokenKubeconfig(name, "c", "https://p.invalid", "u", "t"))
				paths = append(paths, p)
			}
			m := newIDManager(t, nil, "", paths...)
			for _, kc := range m.ListContexts() {
				testza.AssertEqual(t, tc.want[kc.SourcePath], kc.DisplayName)
				testza.AssertEqual(t, kc.DisplayName == kc.Name, kc.SourceLabel == "")
			}
		})
	}
}

func TestContextID_NameResolution(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("shared", "c", "https://a.invalid", "u", "token-a"))
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("shared", "c", "https://b.invalid", "u", "token-b"))
	u := writeKubeconfigFile(t, dir, "u.yaml", tokenKubeconfig("unique", "c", "https://u.invalid", "u", "token-u"))
	m := newIDManager(t, nil, "", a, b, u)
	var fromA, fromB ContextID
	for _, kc := range contextsNamed(m, "shared") {
		if kc.SourcePath == a {
			fromA = kc.ID
		} else {
			fromB = kc.ID
		}
	}
	uniqueID := onlyID(t, m, "unique")

	cases := []struct {
		ref       string
		wantID    ContextID
		wantMatch NameMatch
		resolves  bool
	}{
		{"unique", uniqueID, NameUnique, true},
		{"shared", fromA, NameAmbiguous, true},
		{"missing", "", NameUnknown, false},
		{string(fromB), fromB, NameUnknown, true},
	}
	for _, tc := range cases {
		t.Run(tc.ref, func(t *testing.T) {
			id, match := m.ResolveName(tc.ref)
			testza.AssertEqual(t, tc.wantMatch, match)
			if match != NameUnknown {
				testza.AssertEqual(t, tc.wantID, id)
			}
			got, ok := m.Resolve(tc.ref)
			testza.AssertEqual(t, tc.resolves, ok)
			if ok {
				testza.AssertEqual(t, tc.wantID, got)
			}
		})
	}

	// The transitional name entry points: an ambiguous name is the first
	// file's context, as before ids.
	testza.AssertNoError(t, m.Connect(context.Background(), "shared"))
	conn, err := m.GetConnection("shared")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, fromA, conn.ID)
	testza.AssertTrue(t, conn.Config.BearerToken == "token-a")
	_, err = m.GetConnection(string(fromB))
	testza.AssertNotNil(t, err, "the other file's context is not connected")

	names := map[string]int{}
	for _, kc := range m.NameKeyedContexts() {
		names[kc.Name]++
		if kc.Name == "shared" {
			testza.AssertEqual(t, fromA, kc.ID)
		}
	}
	testza.AssertEqual(t, map[string]int{"shared": 1, "unique": 1}, names)
}

func TestContextID_EventsUnderIDAndName(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("shared", "c", "https://a.invalid", "u", "token-a"))
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("shared", "c", "https://b.invalid", "u", "token-b"))
	var mu sync.Mutex
	var topics []string
	m := NewManager(func(topic string, _ any) {
		mu.Lock()
		topics = append(topics, topic)
		mu.Unlock()
	}, nil, noopLogger())
	t.Setenv("KUBECONFIG", "")
	testza.AssertNoError(t, os.Unsetenv("KUBECONFIG"))
	testza.AssertNoError(t, m.LoadKubeconfigs([]string{a, b}))
	var fromA, fromB ContextID
	for _, kc := range contextsNamed(m, "shared") {
		if kc.SourcePath == a {
			fromA = kc.ID
		} else {
			fromB = kc.ID
		}
	}
	var hooked []string
	m.OnConnect(func(key string) { hooked = append(hooked, key) })

	testza.AssertNoError(t, m.Connect(context.Background(), string(fromA)))
	testza.AssertNoError(t, m.Connect(context.Background(), string(fromB)))

	mu.Lock()
	defer mu.Unlock()
	for _, want := range []string{
		"status:" + string(fromA) + ":connection",
		"status:shared:connection",
		"status:" + string(fromB) + ":connection",
	} {
		testza.AssertContains(t, topics, want)
	}
	n := 0
	for _, tp := range topics {
		if tp == "status:shared:connection" {
			n++
		}
	}
	testza.AssertEqual(t, 2, n, "the name topic carries only the context the name resolves to (connecting, connected)")
	testza.AssertEqual(t, []string{"shared", string(fromB)}, hooked)
}

func TestAssignContextIDs_HashCollision(t *testing.T) {
	// Every pair hashes to the same short id.
	derive := func(source, name string, n int) ContextID {
		if n == 10 {
			return "kcollision0"
		}
		return deriveContextID(source, name, n)
	}
	in := []idInput{{source: "/a", name: "x"}, {source: "/b", name: "y"}}
	ids, known, _ := assignContextIDs(in, map[string]bool{"/a": true, "/b": true}, nil, nil, derive)
	testza.AssertEqual(t, ContextID("kcollision0"), ids[0])
	testza.AssertEqual(t, deriveContextID("/b", "y", 16), ids[1])

	// Remembered, the lengthened id stays even when the first one is gone.
	ids, _, _ = assignContextIDs(in[1:], map[string]bool{"/b": true}, nil, known, derive)
	testza.AssertEqual(t, deriveContextID("/b", "y", 16), ids[0])
}

// Transitional: a connection announced under a name is dropped when the name
// comes to mean another file's context, as before ids.
func TestContextID_NameMovesToAnotherContextDisconnects(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("shared", "c", "https://a.invalid", "u", "token-a"))
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("shared", "c", "https://b.invalid", "u", "token-b"))
	sep := string(os.PathListSeparator)
	m := newIDManager(t, nil, a+sep+b)
	fromA, _ := m.Resolve("shared")
	testza.AssertNoError(t, m.Connect(context.Background(), "shared"))

	t.Setenv("KUBECONFIG", b+sep+a)
	m.ReloadKubeconfigs(nil)

	_, err := m.GetConnection(string(fromA))
	testza.AssertNotNil(t, err)
	now, _ := m.Resolve("shared")
	testza.AssertNotEqual(t, fromA, now)
	_, ok := m.LookupContext(fromA)
	testza.AssertTrue(t, ok, "the context itself stays, under its id")
}

// The id comes from the file of the context entry only: a borrowed user
// whose file moves changes nothing about the id.
func TestContextID_SplitKubeconfigUsesTheContextsFile(t *testing.T) {
	dir := t.TempDir()
	ctxFile := writeKubeconfigFile(t, dir, "ctx.yaml", clusterOnlyContext("split", "c", "https://split.invalid:6443", "shared-user"))
	users := writeKubeconfigFile(t, dir, "users.yaml", tokenKubeconfig("other", "o", "https://o.invalid:6443", "shared-user", "token-u"))
	m := newIDManager(t, &memMemory{}, "", ctxFile, users)
	id := onlyID(t, m, "split")
	testza.AssertEqual(t, deriveContextID(canonicalSource(ctxFile), "split", 10), id)
	cfg, err := m.restConfigFor(string(id))
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, cfg.BearerToken == "token-u", "the borrowed user is used")

	moved := filepath.Join(dir, "users-moved.yaml")
	testza.AssertNoError(t, os.Rename(users, moved))
	m.ReloadKubeconfigs([]string{ctxFile, moved})
	testza.AssertEqual(t, id, onlyID(t, m, "split"))
	kc, _ := m.LookupContext(id)
	testza.AssertEqual(t, moved, kc.UserSourcePath)
}

// The transitional translation between the id-keyed state files and
// name-keyed callers, and the load hook that attaches legacy state.
func TestContextID_StateKeysAndOnLoad(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("shared", "c", "https://a.invalid", "u", "token-a"))
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("shared", "c", "https://b.invalid", "u", "token-b"))
	m := newIDManager(t, nil, "", a, b)
	loads := 0
	m.OnLoad(func() {
		_, match := m.ResolveName("shared")
		testza.AssertEqual(t, NameUnique, match, "the hook runs after the load is in place")
		loads++
	})
	var fromA, fromB ContextID
	for _, kc := range contextsNamed(m, "shared") {
		if kc.SourcePath == a {
			fromA = kc.ID
		} else {
			fromB = kc.ID
		}
	}

	testza.AssertEqual(t, string(fromA), m.StateKey("shared"))
	testza.AssertEqual(t, string(fromB), m.StateKey(string(fromB)))
	testza.AssertEqual(t, "gone", m.StateKey("gone"))
	testza.AssertEqual(t, "shared", m.ContextKey(string(fromA)))
	testza.AssertEqual(t, string(fromB), m.ContextKey(string(fromB)), "its name means the other context")
	testza.AssertEqual(t, "k0123456789", m.ContextKey("k0123456789"))

	m.ReloadKubeconfigs([]string{b})
	testza.AssertEqual(t, 1, loads)
	testza.AssertEqual(t, "shared", m.ContextKey(string(fromB)))
}
