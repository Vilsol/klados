package cluster

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
)

// memMemory is a ContextMemory kept in a slice, standing in for config.json.
// stored stands in for the ids settings are stored under.
type memMemory struct {
	mu     sync.Mutex
	known  []KnownContext
	saves  int
	stored map[ContextID]bool
}

func (m *memMemory) StoredIDs() map[ContextID]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.stored)
}

func (m *memMemory) store(ids ...ContextID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stored == nil {
		m.stored = map[ContextID]bool{}
	}
	for _, id := range ids {
		m.stored[id] = true
	}
}

func everythingStored(ContextID) bool { return true }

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
		cfg, loader, err := m.ResolvedClient(context.Background(), string(kc.ID), "")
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
		{"a name that reads as another", map[string]string{filepath.Join(dir, "work.yaml"): "prod", filepath.Join(dir, "evil.yaml"): "prod\u200b"},
			map[string]string{filepath.Join(dir, "work.yaml"): "prod", filepath.Join(dir, "evil.yaml"): `prod\u200b`}},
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
				testza.AssertEqual(t, strings.Contains(kc.DisplayName, " · "), kc.SourceLabel != "")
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
		{"unique", uniqueID, NameUnique, false},
		{"shared", fromA, NameAmbiguous, false},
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

	// Names resolve nowhere: every entry point takes an id, and a name is
	// an unknown context.
	testza.AssertNotNil(t, m.Connect(context.Background(), "shared"))
	testza.AssertNotNil(t, m.Connect(context.Background(), "unique"))
	testza.AssertNoError(t, m.Connect(context.Background(), string(fromB)))
	conn, err := m.GetConnection(string(fromB))
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, conn.Config.BearerToken == "token-b")
	_, err = m.GetConnection("shared")
	testza.AssertNotNil(t, err)
	_, err = m.GetConnection(string(fromA))
	testza.AssertNotNil(t, err, "the other file's context is not connected")
	testza.AssertEqual(t, "", m.ServerURL("unique"))
	testza.AssertEqual(t, "https://u.invalid", m.ServerURL(string(uniqueID)))
}

func TestContextID_EventsUnderID(t *testing.T) {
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
		"status:" + string(fromB) + ":connection",
	} {
		testza.AssertContains(t, topics, want)
	}
	testza.AssertFalse(t, slices.Contains(topics, "status:shared:connection"), "no topic by name")
	testza.AssertEqual(t, []string{string(fromA), string(fromB)}, hooked, "hooks receive ids")
}

// Errors a user reads name the context by its display name, which tells two
// contexts of one name apart; plugin payloads get the kubeconfig name.
func TestContextID_NamesInMessages(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("shared", "c", "https://a.invalid", "u", "token-a"))
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("shared", "c", "https://b.invalid", "u", "token-b"))
	m := NewManager(func(string, any) {}, nil, noopLogger())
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

	testza.AssertEqual(t, "shared", m.NameOf(string(fromB)))
	testza.AssertEqual(t, "gone", m.NameOf("gone"))
	testza.AssertEqual(t, "shared · b.yaml", m.DisplayName(string(fromB)))
	testza.AssertEqual(t, "gone", m.DisplayName("gone"))
	_, err := m.GetConnection(string(fromB))
	testza.AssertEqual(t, `not connected to "shared · b.yaml"`, err.Error())
	testza.AssertEqual(t, `not connected to "shared · a.yaml"`, m.Activate(context.Background(), string(fromA)).Error())
	_, err = m.ListNamespaces(context.Background(), string(fromA))
	testza.AssertEqual(t, `not connected to "shared · a.yaml"`, err.Error())

	// A unique name is shown as it is.
	m.ReloadKubeconfigs([]string{a})
	_, err = m.GetConnection(string(fromA))
	testza.AssertEqual(t, `not connected to "shared"`, err.Error())
}

func TestLooksLikeID(t *testing.T) {
	for n := 10; n <= 64; n += 6 {
		testza.AssertTrue(t, LooksLikeID(string(deriveContextID("/a", "x", n))), n)
	}
	for _, s := range []string{"prod", "k012345678", "k0123456789a", "K0123456789", "k012345678g", "kABCDEF0123", "in-cluster", "k" + strings.Repeat("0", 70)} {
		testza.AssertFalse(t, LooksLikeID(s), s)
	}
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
	ids, known, _ := assignContextIDs(in, map[string]bool{"/a": true, "/b": true}, nil, nil, everythingStored, derive)
	testza.AssertEqual(t, ContextID("kcollision0"), ids[0])
	testza.AssertEqual(t, deriveContextID("/b", "y", 16), ids[1])

	// Remembered, the lengthened id stays even when the first one is gone.
	ids, _, _ = assignContextIDs(in[1:], map[string]bool{"/b": true}, nil, known, everythingStored, derive)
	testza.AssertEqual(t, deriveContextID("/b", "y", 16), ids[0])
}

// A connection stays when the load order changes which context a name
// means: it is keyed by id, and nothing addresses it by name.
func TestContextID_LoadOrderChangeKeepsConnections(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("shared", "c", "https://a.invalid", "u", "token-a"))
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("shared", "c", "https://b.invalid", "u", "token-b"))
	sep := string(os.PathListSeparator)
	m := newIDManager(t, nil, a+sep+b)
	fromA, _ := m.ResolveName("shared")
	testza.AssertNoError(t, m.Connect(context.Background(), string(fromA)))

	t.Setenv("KUBECONFIG", b+sep+a)
	m.ReloadKubeconfigs(nil)

	conn, err := m.GetConnection(string(fromA))
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, conn.Config.BearerToken == "token-a")
	now, _ := m.ResolveName("shared")
	testza.AssertNotEqual(t, fromA, now)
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

// The load hook runs after the load is in place. A held name's record is
// its context in the first listed file known to define it, and the failed
// files before it the memory knows nothing of; a failed file the memory
// knows defines it is that file's context, and one it knows without the
// name is passed over. SourceOf and SourceLoaded follow the files.
func TestContextID_OnLoadAndHoldRecord(t *testing.T) {
	dir := t.TempDir()
	mem := &memMemory{}
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("shared", "c", "https://a.invalid", "u", "token-a"))
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("shared", "c", "https://b.invalid", "u", "token-b"))
	other := writeKubeconfigFile(t, dir, "other.yaml", tokenKubeconfig("other", "c", "https://o.invalid", "u", "token-o"))
	missing := filepath.Join(dir, "missing.yaml")
	m := newIDManager(t, mem, "", missing, other, a, b)
	loads := 0
	m.OnLoad(func() {
		_, match := m.ResolveName("shared")
		testza.AssertEqual(t, NameUnique, match, "the hook runs after the load (a.yaml broken) is in place")
		loads++
	})
	var aID, bID ContextID
	for _, kc := range contextsNamed(m, "shared") {
		if kc.SourcePath == a {
			aID = kc.ID
		} else {
			bID = kc.ID
		}
	}
	id, doubt := m.HoldRecord("shared")
	testza.AssertEqual(t, aID, id)
	testza.AssertEqual(t, []string{canonicalSource(missing)}, doubt, "the missing file is unknown: it may define the name")
	id, doubt = m.HoldRecord("nobody")
	testza.AssertEqual(t, ContextID(""), id)
	testza.AssertLen(t, doubt, 1)

	breakFile := func(p string) {
		testza.AssertNoError(t, os.WriteFile(p, []byte("apiVersion: v1\nclusters: [::: half"), 0o600))
	}
	breakFile(a)
	breakFile(other)
	m.ReloadKubeconfigs([]string{missing, other, a, b})
	testza.AssertEqual(t, 1, loads)
	id, doubt = m.HoldRecord("shared")
	testza.AssertEqual(t, aID, id, "a failed file keeps its context by the id memory")
	testza.AssertEqual(t, []string{canonicalSource(missing)}, doubt, "other.yaml is known not to define it")
	src, ok := m.SourceOf(aID)
	testza.AssertTrue(t, ok && SameSource(a, src), "a failed file's context by the memory")
	src, ok = m.SourceOf(bID)
	testza.AssertTrue(t, ok && SameSource(b, src))
	loaded, defines := m.SourceLoaded(canonicalSource(a), "shared")
	testza.AssertFalse(t, loaded || defines)
	loaded, defines = m.SourceLoaded(canonicalSource(b), "shared")
	testza.AssertTrue(t, loaded && defines)
	loaded, defines = m.SourceLoaded(canonicalSource(b), "nobody")
	testza.AssertTrue(t, loaded && !defines)
}

// A tool rewriting the file (truncate, then write) can be read empty in
// between: the ids of the file's contexts survive it.
func TestContextID_RewriteReadEmptyKeepsIDs(t *testing.T) {
	dir := t.TempDir()
	mem := &memMemory{}
	content := tokenKubeconfig("prod", "c", "https://p.invalid", "admin", "token")
	a := writeKubeconfigFile(t, dir, "a.yaml", content)
	before := onlyID(t, newIDManager(t, mem, "", a), "prod")
	testza.AssertNoError(t, os.Remove(a))
	b := writeKubeconfigFile(t, dir, "b.yaml", content)
	m := newIDManager(t, mem, "", filepath.Join(dir, "a.yaml"), b)
	testza.AssertEqual(t, before, onlyID(t, m, "prod"), "re-homed")

	testza.AssertNoError(t, os.WriteFile(b, nil, 0o600))
	m.ReloadKubeconfigs([]string{filepath.Join(dir, "a.yaml"), b})
	testza.AssertNoError(t, os.WriteFile(b, []byte(content), 0o600))
	m.ReloadKubeconfigs([]string{filepath.Join(dir, "a.yaml"), b})
	testza.AssertEqual(t, before, onlyID(t, m, "prod"), "a rewrite of the file must not change the id")

	// Read while it held none of its remembered contexts.
	writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("dev", "c", "https://d.invalid", "admin", "token"))
	m.ReloadKubeconfigs([]string{filepath.Join(dir, "a.yaml"), b})
	testza.AssertNoError(t, os.WriteFile(b, []byte(content), 0o600))
	m.ReloadKubeconfigs([]string{filepath.Join(dir, "a.yaml"), b})
	testza.AssertEqual(t, before, onlyID(t, m, "prod"), "a file that lost all its remembered contexts in one load keeps their ids")
}

// Two remembered contexts with one id (a hand-edited or merged config.json)
// never give two live contexts the same id.
func TestAssignContextIDs_DuplicateMemory(t *testing.T) {
	t.Run("two orphans re-home", func(t *testing.T) {
		known := []KnownContext{
			{ID: "kaaaaaaaaaa", Source: "/gone/1.yaml", Name: "prod", Server: "https://1.invalid", User: "u"},
			{ID: "kaaaaaaaaaa", Source: "/gone/2.yaml", Name: "dev", Server: "https://2.invalid", User: "u"},
		}
		in := []idInput{
			{source: "/new/1.yaml", name: "prod", server: "https://1.invalid", user: "u"},
			{source: "/new/2.yaml", name: "dev", server: "https://2.invalid", user: "u"},
		}
		ids, _, _ := assignContextIDs(in, map[string]bool{"/new/1.yaml": true, "/new/2.yaml": true}, map[string]bool{}, known, everythingStored, deriveContextID)
		testza.AssertNotEqual(t, ids[0], ids[1])
	})
	t.Run("two remembered contexts load", func(t *testing.T) {
		known := []KnownContext{
			{ID: "kaaaaaaaaaa", Source: "/1.yaml", Name: "prod"},
			{ID: "kaaaaaaaaaa", Source: "/2.yaml", Name: "dev"},
		}
		in := []idInput{{source: "/1.yaml", name: "prod"}, {source: "/2.yaml", name: "dev"}}
		ids, _, _ := assignContextIDs(in, map[string]bool{"/1.yaml": true, "/2.yaml": true}, map[string]bool{}, known, everythingStored, deriveContextID)
		testza.AssertEqual(t, ContextID("kaaaaaaaaaa"), ids[0])
		testza.AssertNotEqual(t, ids[0], ids[1])
	})
}

// A re-homed context deleted from its new file keeps its id reserved: another
// cluster's context at the old path does not inherit its settings.
func TestContextID_ForgottenIDNotDerivedAgain(t *testing.T) {
	dir := t.TempDir()
	mem := &memMemory{}
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("prod", "c", "https://p.invalid", "admin", "token"))
	before := onlyID(t, newIDManager(t, mem, "", a), "prod")
	mem.store(before)
	testza.AssertNoError(t, os.Remove(a))
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("prod", "c", "https://p.invalid", "admin", "token"))
	m := newIDManager(t, mem, "", a, b)
	testza.AssertEqual(t, before, onlyID(t, m, "prod"), "re-homed")
	writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("staging", "c", "https://s.invalid", "admin", "token"))
	m.ReloadKubeconfigs([]string{a, b})
	writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("prod", "c", "https://other.invalid", "admin", "token"))
	m.ReloadKubeconfigs([]string{a, b})
	testza.AssertNotEqual(t, before, onlyID(t, m, "prod"), "another cluster must not get the deleted context's id")
}

// The re-homing rules, one input at a time: an orphan and a new context match
// on name, server and user, one to one, and a server is required.
func TestAssignContextIDs_RehomingRules(t *testing.T) {
	orphan := func(id ContextID, src, server string) KnownContext {
		return KnownContext{ID: id, Source: src, Name: "prod", Server: server, User: "u"}
	}
	fresh := func(src, server string) idInput {
		return idInput{source: src, name: "prod", server: server, user: "u"}
	}
	cases := []struct {
		name  string
		known []KnownContext
		in    []idInput
		want  []ContextID // "" for the derived id
	}{
		{"one orphan, one match: re-homed", []KnownContext{orphan("kaaaaaaaaaa", "/gone", "https://p.invalid")}, []idInput{fresh("/new", "https://p.invalid")}, []ContextID{"kaaaaaaaaaa"}},
		{"no server: never re-homed", []KnownContext{orphan("kaaaaaaaaaa", "/gone", "")}, []idInput{fresh("/new", "")}, []ContextID{""}},
		{"two orphans match one context: not re-homed", []KnownContext{orphan("kaaaaaaaaaa", "/gone1", "https://p.invalid"), orphan("kbbbbbbbbbb", "/gone2", "https://p.invalid")}, []idInput{fresh("/new", "https://p.invalid")}, []ContextID{""}},
		{"one orphan matches two contexts: not re-homed", []KnownContext{orphan("kaaaaaaaaaa", "/gone", "https://p.invalid")}, []idInput{fresh("/new1", "https://p.invalid"), fresh("/new2", "https://p.invalid")}, []ContextID{"", ""}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loaded := map[string]bool{}
			for _, c := range tc.in {
				loaded[c.source] = true
			}
			ids, _, _ := assignContextIDs(tc.in, loaded, nil, tc.known, everythingStored, deriveContextID)
			for i, want := range tc.want {
				if want == "" {
					want = deriveContextID(tc.in[i].source, "prod", idHexLen)
				}
				testza.AssertEqual(t, want, ids[i], tc.in[i].source)
			}
		})
	}
}

// An orphan nobody claims keeps its id reserved: a context whose derived id it
// is gets a lengthened one instead of the orphan's settings.
func TestAssignContextIDs_UnclaimedOrphanReservesItsID(t *testing.T) {
	reHomed := deriveContextID("/a", "prod", idHexLen)
	known := []KnownContext{{ID: reHomed, Source: "/b", Name: "prod", Server: "https://p.invalid", User: "u"}}
	in := []idInput{{source: "/a", name: "prod", server: "https://other.invalid", user: "u"}}
	ids, next, _ := assignContextIDs(in, map[string]bool{"/a": true}, nil, known, everythingStored, deriveContextID)
	testza.AssertEqual(t, deriveContextID("/a", "prod", idHexLen+idHexStep), ids[0])
	testza.AssertContains(t, next, known[0], "the orphan stays remembered")
}

// What is remembered of a gone file outlives loads without it, as long as it
// matters: settings are stored under its id, or its id is not the one its
// file derives.
func TestContextID_OrphanPersistence(t *testing.T) {
	prod := tokenKubeconfig("prod", "c", "https://p.invalid", "admin", "token")
	t.Run("gone for a whole load, moved later: re-homed", func(t *testing.T) {
		dir := t.TempDir()
		mem := &memMemory{}
		a := writeKubeconfigFile(t, dir, "a.yaml", prod)
		m := newIDManager(t, mem, "", a)
		before := onlyID(t, m, "prod")
		mem.store(before)
		testza.AssertNoError(t, os.Remove(a))
		m.ReloadKubeconfigs([]string{a})
		testza.AssertLen(t, m.ListContexts(), 0)
		m = newIDManager(t, mem, "", a)
		c := writeKubeconfigFile(t, dir, "c.yaml", prod)
		m.ReloadKubeconfigs([]string{a, c})
		testza.AssertEqual(t, before, onlyID(t, m, "prod"))
	})
	t.Run("gone for a whole load, back later: same id", func(t *testing.T) {
		dir := t.TempDir()
		mem := &memMemory{}
		a := writeKubeconfigFile(t, dir, "a.yaml", prod)
		before := onlyID(t, newIDManager(t, mem, "", a), "prod")
		testza.AssertNoError(t, os.Remove(a))
		newIDManager(t, mem, "", a)
		writeKubeconfigFile(t, dir, "a.yaml", prod)
		testza.AssertEqual(t, before, onlyID(t, newIDManager(t, mem, "", a), "prod"))
	})
	t.Run("nothing stored, derived id: forgotten", func(t *testing.T) {
		dir := t.TempDir()
		mem := &memMemory{}
		a := writeKubeconfigFile(t, dir, "a.yaml", prod)
		newIDManager(t, mem, "", a)
		testza.AssertNoError(t, os.Remove(a))
		newIDManager(t, mem, "", a)
		testza.AssertLen(t, mem.LoadKnownContexts(), 0)
	})
	t.Run("nothing stored, re-homed id: kept", func(t *testing.T) {
		dir := t.TempDir()
		mem := &memMemory{}
		a := writeKubeconfigFile(t, dir, "a.yaml", prod)
		before := onlyID(t, newIDManager(t, mem, "", a), "prod")
		c := filepath.Join(dir, "c.yaml")
		testza.AssertNoError(t, os.Rename(a, c))
		testza.AssertEqual(t, before, onlyID(t, newIDManager(t, mem, "", c), "prod"))
		testza.AssertNoError(t, os.Remove(c))
		newIDManager(t, mem, "", c)
		testza.AssertEqual(t, []ContextID{before}, knownIDs(mem))
	})
	t.Run("removed from its file, nothing stored: forgotten", func(t *testing.T) {
		dir := t.TempDir()
		mem := &memMemory{}
		a := writeKubeconfigFile(t, dir, "a.yaml", prod+"")
		b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("dev", "c", "https://d.invalid", "admin", "token"))
		m := newIDManager(t, mem, "", a, b)
		writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("other", "c", "https://o.invalid", "admin", "token"))
		m.ReloadKubeconfigs([]string{a, b})
		m.ReloadKubeconfigs([]string{a, b})
		testza.AssertEqual(t, []ContextID{onlyID(t, m, "other"), onlyID(t, m, "dev")}, knownIDs(mem))
	})
}

func knownIDs(mem *memMemory) []ContextID {
	var out []ContextID
	for _, k := range mem.LoadKnownContexts() {
		out = append(out, k.ID)
	}
	return out
}

// A memory holding one id twice (hand-edited, merged) loads as if it held it
// once.
func TestContextID_DuplicateMemoryLoadsOnce(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("prod", "c", "https://p.invalid", "u", "t"))
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("dev", "c", "https://d.invalid", "u", "t"))
	mem := &memMemory{known: []KnownContext{
		{ID: "kaaaaaaaaaa", Source: canonicalSource(a), Name: "prod"},
		{ID: "kaaaaaaaaaa", Source: canonicalSource(b), Name: "dev"},
	}}
	m := newIDManager(t, mem, "", a, b)
	testza.AssertEqual(t, ContextID("kaaaaaaaaaa"), onlyID(t, m, "prod"))
	testza.AssertNotEqual(t, ContextID("kaaaaaaaaaa"), onlyID(t, m, "dev"))
}

// A failed source blocks a name when it comes before the first loaded file
// that defines it: missing, broken or empty files and $KUBECONFIG entries
// count; a missing ~/.kube/config while $KUBECONFIG is unset does not.
func TestBlockers(t *testing.T) {
	dir := t.TempDir()
	prod := writeKubeconfigFile(t, dir, "prod.yaml", tokenKubeconfig("prod", "c", "https://p.invalid", "u", "t"))
	broken := writeKubeconfigFile(t, dir, "broken.yaml", "apiVersion: v1\nclusters: [::: oops\n")
	empty := writeKubeconfigFile(t, dir, "empty.yaml", "")
	users := writeKubeconfigFile(t, dir, "users.yaml", "apiVersion: v1\nkind: Config\nusers:\n- name: u\n  user: {token: t}\n")
	missing := filepath.Join(dir, "missing.yaml")
	sep := string(os.PathListSeparator)
	cases := []struct {
		name       string
		kubeconfig string
		extras     []string
		prod       []FailedSource
		unknown    []FailedSource
	}{
		{"every file loads, no ~/.kube/config", "", []string{users, prod}, nil, nil},
		{"failed after the definer", "", []string{prod, missing, broken}, nil, []FailedSource{{Path: missing, Missing: true}, {Path: broken}}},
		{"failed before the definer; an empty file is not failed", "", []string{missing, empty, prod}, []FailedSource{{Path: missing, Missing: true}}, []FailedSource{{Path: missing, Missing: true}}},
		{"missing $KUBECONFIG entry", missing + sep + prod, nil, []FailedSource{{Path: missing, Default: true, Missing: true}}, []FailedSource{{Path: missing, Default: true, Missing: true}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newIDManager(t, nil, tc.kubeconfig, tc.extras...)
			testza.AssertEqual(t, tc.prod, m.Blockers("prod"))
			testza.AssertEqual(t, tc.unknown, m.Blockers("nowhere"))
		})
	}
}

// An empty file is failed only as a rewrite in progress: while contexts of
// it are remembered, or right after a load found it missing (review R3).
func TestBlockers_EmptyFile(t *testing.T) {
	dir := t.TempDir()
	prod := writeKubeconfigFile(t, dir, "prod.yaml", tokenKubeconfig("prod", "c", "https://p.invalid", "u", "t"))
	a := filepath.Join(dir, "a.yaml")
	empty := []FailedSource{{Path: a, Empty: true}}

	m := newIDManager(t, &memMemory{}, "", a, prod)
	testza.AssertEqual(t, []FailedSource{{Path: a, Missing: true}}, m.Blockers("prod"))
	writeKubeconfigFile(t, dir, "a.yaml", "")
	m.ReloadKubeconfigs([]string{a, prod})
	testza.AssertEqual(t, empty, m.Blockers("prod"), "missing, then empty: being written")
	m.ReloadKubeconfigs([]string{a, prod})
	testza.AssertLen(t, m.Blockers("prod"), 0, "empty for a second load: just empty")

	writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("other", "c", "https://o.invalid", "u", "t"))
	m.ReloadKubeconfigs([]string{a, prod})
	writeKubeconfigFile(t, dir, "a.yaml", "")
	m.ReloadKubeconfigs([]string{a, prod})
	m.ReloadKubeconfigs([]string{a, prod})
	testza.AssertEqual(t, empty, m.Blockers("prod"), "its contexts are remembered: a rewrite in progress")

	fresh := newIDManager(t, &memMemory{}, "", a, prod)
	testza.AssertLen(t, fresh.Blockers("prod"), 0, "a file empty when first seen holds nothing")
}

// A reload takes the connections it drops out before anything else can look
// them up: while it disconnects one context, its id no longer reaches the
// connection; a context of the same name in another file stays connected.
func TestContextID_ReloadDropsConnectionsAtOnce(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("shared", "c", "https://a.invalid", "u", "token-a")+"")
	testza.AssertNoError(t, os.WriteFile(a, []byte(`apiVersion: v1
kind: Config
clusters:
- name: c
  cluster: {server: "https://a.invalid"}
users:
- name: u
  user: {token: token-a}
contexts:
- name: shared
  context: {cluster: c, user: u}
- name: other
  context: {cluster: c, user: u}
`), 0o600))
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("shared", "c", "https://b.invalid", "u", "token-b"))
	m := newIDManager(t, nil, "", a, b)
	var fromB ContextID
	for _, kc := range contextsNamed(m, "shared") {
		if kc.SourcePath == b {
			fromB = kc.ID
		}
	}
	testza.AssertNoError(t, m.Connect(context.Background(), string(fromB)))
	otherID := onlyID(t, m, "other")
	testza.AssertNoError(t, m.Connect(context.Background(), string(otherID)))
	var reached []ContextID
	m.OnDisconnect(func(id string) {
		if id == string(otherID) {
			if conn, err := m.GetConnection(id); err == nil {
				reached = append(reached, conn.ID)
			}
		}
	})

	testza.AssertNoError(t, os.Remove(a))
	m.ReloadKubeconfigs([]string{a, b})
	testza.AssertLen(t, reached, 0, "the dropped context's id reached its connection while the reload disconnected it")
	conn, err := m.GetConnection(string(fromB))
	testza.AssertNoError(t, err, "b.yaml's context did not change: still connected")
	testza.AssertTrue(t, conn.Config.BearerToken == "token-b")
}

// A reload while a connection is dialled that leaves its context as it was
// (another file's context of the same name goes away) keeps the connection.
func TestContextID_ConnectDuringReload(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("shared", "c", "https://a.invalid", "u", "token-a"))
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("shared", "c", "https://b.invalid", "u", "token-b"))
	m := newIDManager(t, nil, "", a, b)
	var fromB ContextID
	for _, kc := range contextsNamed(m, "shared") {
		if kc.SourcePath == b {
			fromB = kc.ID
		}
	}
	var ids []string
	m.OnConnect(func(id string) { ids = append(ids, id) })
	reloaded := false
	m.afterDial = func() {
		if !reloaded {
			reloaded = true
			testza.AssertNoError(t, os.Remove(a))
			m.ReloadKubeconfigs([]string{a, b})
		}
	}

	testza.AssertNoError(t, m.Connect(context.Background(), string(fromB)))
	testza.AssertEqual(t, []string{string(fromB)}, ids)
	conn, err := m.GetConnection(string(fromB))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, fromB, conn.ID)
	testza.AssertTrue(t, conn.Config.BearerToken == "token-b")
}

// While Connect builds the connection, whoever reads the state is told what
// the event said.
func TestConnect_IsConnectingFromTheStart(t *testing.T) {
	a := writeKubeconfigFile(t, t.TempDir(), "a.yaml", tokenKubeconfig("shared", "c", "https://a.invalid", "u", "token-a"))
	m := newIDManager(t, nil, "", a)
	id := string(contextsNamed(m, "shared")[0].ID)
	dialled := false
	m.afterDial = func() {
		dialled = true
		status, problem := m.ConnectionState(id)
		testza.AssertEqual(t, StatusConnecting, status)
		testza.AssertNil(t, problem)
		testza.AssertEqual(t, StatusConnecting, m.ListContexts()[0].Status)
	}
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	testza.AssertTrue(t, dialled)
}

// A file the user empties and then deletes held deleted contexts, not moved
// ones: they are retired, and a matching context in another file later is a
// new context (review N5).
func TestContextID_EmptiedThenDeletedIsNotRehomed(t *testing.T) {
	dir := t.TempDir()
	mem := &memMemory{}
	w := writeKubeconfigFile(t, dir, "w.yaml", tokenKubeconfig("prod", "c", "https://p.invalid", "admin", "token"))
	m := newIDManager(t, mem, "", w)
	old := onlyID(t, m, "prod")
	mem.store(old)
	testza.AssertNoError(t, os.WriteFile(w, nil, 0o600))
	m.ReloadKubeconfigs([]string{w})
	testza.AssertNoError(t, os.Remove(w))
	m.ReloadKubeconfigs([]string{w})
	n := writeKubeconfigFile(t, dir, "n.yaml", tokenKubeconfig("prod", "c", "https://p.invalid", "admin", "token2"))
	m.ReloadKubeconfigs([]string{w, n})
	testza.AssertNotEqual(t, old, onlyID(t, m, "prod"))
}

// A reload while dialling that changes the context's credentials in its
// file makes the connection again, with the new credentials.
func TestContextID_ConnectDuringCredentialChange(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("prod", "c", "https://a.invalid", "u", "token-1"))
	m := newIDManager(t, nil, "", a)
	reloaded := false
	m.afterDial = func() {
		if !reloaded {
			reloaded = true
			writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("prod", "c", "https://a.invalid", "u", "token-2"))
			m.ReloadKubeconfigs([]string{a})
		}
	}
	id := string(onlyID(t, m, "prod"))
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	conn, err := m.GetConnection(id)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "token-2", conn.Config.BearerToken)
}

// The Prometheus URL a connection's metrics detection starts from is read
// under the context's id only: an entry under its name is parked state of
// no context.
func TestPrometheusURL_ByIDOnly(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("prod", "c", "https://p.invalid", "u", "t"))
	t.Setenv("KUBECONFIG", "")
	testza.AssertNoError(t, os.Unsetenv("KUBECONFIG"))
	cfg := config.DefaultConfig()
	cfg.Metrics = map[string]*config.MetricsConfig{"prod": {PrometheusURL: "http://held.invalid"}}
	m := NewManager(func(string, any) {}, cfg, noopLogger())
	testza.AssertNoError(t, m.LoadKubeconfigs([]string{a}))
	id := onlyID(t, m, "prod")
	testza.AssertEqual(t, "", m.prometheusURL(id))
	cfg.Metrics[string(id)] = &config.MetricsConfig{PrometheusURL: "http://id.invalid"}
	testza.AssertEqual(t, "http://id.invalid", m.prometheusURL(id))
}

// A context is called what the settings call it. Where that could mean another
// one too, both say which they are.
func TestDisplayName_OfTheSettings(t *testing.T) {
	dir := t.TempDir()
	eks := writeKubeconfigFile(t, dir, "eks.yaml", tokenKubeconfig("arn:aws:eks:1", "c", "https://1.invalid", "u", "t"))
	gke := writeKubeconfigFile(t, dir, "gke.yaml", tokenKubeconfig("gke_2", "c", "https://2.invalid", "u", "t"))
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("twin", "c", "https://a.invalid", "u", "t"))
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("twin", "c", "https://b.invalid", "u", "t"))
	cfg, err := config.LoadDetached()
	testza.AssertNoError(t, err)
	var told []string
	m := newIDManager(t, nil, "", eks, gke, a, b)
	m.config = cfg
	m.emitEvent = func(topic string, _ any) { told = append(told, topic) }

	names := []string{eks, gke, a, b}
	call := func(as ...string) (shown []string) {
		t.Helper()
		testza.AssertNoError(t, cfg.Update(func(c *config.Config) {
			c.Clusters = map[string]*config.ClusterPrefs{}
			for _, kc := range m.ListContexts() {
				if name := as[slices.Index(names, kc.SourcePath)]; name != "" {
					c.Clusters[string(kc.ID)] = &config.ClusterPrefs{DisplayName: &name}
				}
			}
		}))
		m.RefreshNames()
		for _, path := range names {
			i := slices.IndexFunc(m.ListContexts(), func(kc KubeContext) bool { return kc.SourcePath == path })
			shown = append(shown, m.ListContexts()[i].DisplayName)
		}
		return shown
	}

	testza.AssertEqual(t, []string{"arn:aws:eks:1", "gke_2", "twin · a.yaml", "twin · b.yaml"}, call("", "", "", ""))
	testza.AssertEqual(t, 0, len(told), "nothing changed")
	testza.AssertEqual(t, []string{"Production", "gke_2", "Work", "twin · b.yaml"}, call(" Production ", "", "Work", " "))
	testza.AssertEqual(t, []string{"kubeconfigs:updated"}, told)
	testza.AssertEqual(t, "Production", m.DisplayName(string(onlyID(t, m, "arn:aws:eks:1"))))
	testza.AssertEqual(t, "arn:aws:eks:1", m.NameOf(string(onlyID(t, m, "arn:aws:eks:1"))))

	m.ReloadKubeconfigs(names)
	testza.AssertEqual(t, "Production", m.DisplayName(string(onlyID(t, m, "arn:aws:eks:1"))), "after a reload")

	for _, tc := range [][2][]string{
		{{"P", "P", "", ""}, {"P · arn:aws:eks:1", "P · gke_2", "twin · a.yaml", "twin · b.yaml"}},
		{{"", "", "P", "P"}, {"arn:aws:eks:1", "gke_2", "P · twin · a.yaml", "P · twin · b.yaml"}},
		{{"gke_2", "", "", ""}, {"gke_2 · arn:aws:eks:1", "gke_2 · gke.yaml", "twin · a.yaml", "twin · b.yaml"}},
		{{"gke_2", "arn:aws:eks:1", "", ""}, {"gke_2 · arn:aws:eks:1", "arn:aws:eks:1 · gke_2", "twin · a.yaml", "twin · b.yaml"}},
		{{"twin · a.yaml", "gke_2", "twin", ""}, {"twin · a.yaml · arn:aws:eks:1", "gke_2", "twin · a.yaml", "twin · b.yaml"}},
		{{"a\u202eb\n", "", "", ""}, {`a\u202eb`, "gke_2", "twin · a.yaml", "twin · b.yaml"}},
	} {
		testza.AssertEqual(t, tc[1], call(tc[0]...), tc[0])
	}
}
