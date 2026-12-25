package services

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session"
)

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	testza.AssertNoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

func TestAddKubeconfigPath_RejectsUnusableFileWithoutPersisting(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name    string
		path    string
		message string
	}{
		{"missing", filepath.Join(dir, "missing.yaml"), "no such file"},
		{"malformed", writeFile(t, dir, "bad.yaml", "apiVersion: v1\nclusters: [::: oops\n"), "not a valid kubeconfig"},
		{"empty", writeFile(t, dir, "empty.yaml", "apiVersion: v1\nkind: Config\n"), "defines no contexts, clusters or users"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, cfg := setupClusterServiceWithConfig(t)
			_, err := svc.AddKubeconfigPath(tc.path)
			_, invalid := errors.AsType[*InvalidKubeconfigError](err)
			testza.AssertTrue(t, invalid)
			testza.AssertContains(t, err.Error(), tc.message)
			cfg.Read(func(c *config.Config) {
				testza.AssertFalse(t, slices.Contains(c.KubeconfigPaths, tc.path))
			})
		})
	}
}

func TestAddKubeconfigPath_AcceptsUsersOnlyFile(t *testing.T) {
	svc, cfg := setupClusterServiceWithConfig(t)
	users := writeFile(t, t.TempDir(), "users.yaml", "apiVersion: v1\nkind: Config\nusers:\n- name: u\n  user: {token: tok}\n")
	_, err := svc.AddKubeconfigPath(users)
	testza.AssertNoError(t, err)
	cfg.Read(func(c *config.Config) { testza.AssertTrue(t, slices.Contains(c.KubeconfigPaths, users)) })
}

func TestListKubeconfigIssues_BrokenFileDoesNotHideOthers(t *testing.T) {
	svc, _ := setupClusterServiceWithConfig(t)
	second := writeSecondKubeconfig(t)
	_, err := svc.AddKubeconfigPath(second)
	testza.AssertNoError(t, err)

	// The file breaks on disk after it was added.
	testza.AssertNoError(t, os.WriteFile(second, []byte("apiVersion: v1\nclusters: [::: oops\n"), 0o600))
	third := writeFile(t, t.TempDir(), "third.yaml", importableKubeconfig("third-context", "third", "https://third.invalid:6443"))
	contexts, err := svc.AddKubeconfigPath(third)
	testza.AssertNoError(t, err)

	names := map[string]bool{}
	for _, kc := range contexts {
		names[kc.Name] = true
	}
	testza.AssertTrue(t, names["test-context"])
	testza.AssertTrue(t, names["third-context"])
	issues := svc.ListKubeconfigIssues()
	testza.AssertLen(t, issues.Errors, 1)
	testza.AssertEqual(t, second, issues.Errors[0].Path)
}

// seedContextState stores settings and session state for the contexts
// names name, under their keys (the id of the first loaded context of the
// name; the name itself otherwise), and returns those keys.
func seedContextState(t *testing.T, svc *ClusterService, cfg *config.Config, names ...string) map[string]string {
	t.Helper()
	keys := map[string]string{}
	for _, n := range names {
		keys[n] = n
		if id, match := svc.manager().ResolveName(n); match != cluster.NameUnknown {
			keys[n] = string(id)
		}
	}
	testza.AssertNoError(t, cfg.Update(func(c *config.Config) {
		c.Clusters = map[string]*config.ClusterPrefs{}
		c.Metrics = map[string]*config.MetricsConfig{}
		c.PortForwards = map[string][]config.SavedPortForward{}
		for _, k := range keys {
			c.Clusters[k] = &config.ClusterPrefs{}
			c.Metrics[k] = &config.MetricsConfig{PrometheusURL: "http://prom.invalid"}
			c.PortForwards[k] = []config.SavedPortForward{{ID: k + "-fwd"}}
		}
	}))
	svc.session.Update(func(s *session.Session) {
		s.ConnectedClusters = slices.Collect(maps.Values(keys))
		s.ActiveNamespaces = map[string]string{}
		for _, k := range keys {
			s.ActiveNamespaces[k] = "ns"
		}
	})
	return keys
}

func hasContextState(svc *ClusterService, cfg *config.Config, key string) (prefs, inSession bool) {
	cfg.Read(func(c *config.Config) {
		_, a := c.Clusters[key]
		_, b := c.Metrics[key]
		_, d := c.PortForwards[key]
		prefs = a || b || d
	})
	svc.session.Read(func(s *session.Session) {
		_, ns := s.ActiveNamespaces[key]
		inSession = ns || slices.Contains(s.ConnectedClusters, key)
	})
	return prefs, inSession
}

func TestRemoveKubeconfigPath_ForgetsOnlyContextsFromThatPath(t *testing.T) {
	svc, cfg := setupClusterServiceWithConfig(t)
	second := writeSecondKubeconfig(t)
	_, err := svc.AddKubeconfigPath(second)
	testza.AssertNoError(t, err)
	// offline-context comes from no loaded file right now (a file on an
	// unmounted disk, a deleted import): its state stays.
	keys := seedContextState(t, svc, cfg, "test-context", "second-context", "offline-context")
	svc.session.Update(func(s *session.Session) { s.LastActiveContext = keys["second-context"] })
	testza.AssertNoError(t, svc.manager().Connect(context.Background(), keys["second-context"]))

	_, err = svc.RemoveKubeconfigPath(second)
	testza.AssertNoError(t, err)

	prefs, sess := hasContextState(svc, cfg, keys["second-context"])
	testza.AssertFalse(t, prefs)
	testza.AssertFalse(t, sess)
	svc.session.Read(func(s *session.Session) { testza.AssertEqual(t, "", s.LastActiveContext) })
	_, err = svc.manager().GetConnection(keys["second-context"])
	testza.AssertNotNil(t, err, "a context of the removed file is disconnected")

	for _, keep := range []string{"test-context", "offline-context"} {
		prefs, sess := hasContextState(svc, cfg, keys[keep])
		testza.AssertTrue(t, prefs, keep)
		testza.AssertTrue(t, sess, keep)
	}
}

// Removing a file whose user another file's context borrows disconnects that
// context and lists it with an error; its own settings stay.
func TestRemoveKubeconfigPath_BorrowedUserFileRemoved(t *testing.T) {
	svc, cfg := setupClusterServiceWithConfig(t)
	dir := t.TempDir()
	ctxFile := writeFile(t, dir, "ctx.yaml", `apiVersion: v1
kind: Config
clusters:
- name: c
  cluster: {server: "https://split.invalid:6443"}
contexts:
- name: split
  context: {cluster: c, user: shared-user}
`)
	users := writeFile(t, dir, "users.yaml", importableKubeconfigFor("users-ctx", "u", "https://u.invalid:6443", "shared-user", "tok"))
	_, err := svc.AddKubeconfigPath(ctxFile)
	testza.AssertNoError(t, err)
	_, err = svc.AddKubeconfigPath(users)
	testza.AssertNoError(t, err)
	keys := seedContextState(t, svc, cfg, "split")
	testza.AssertNoError(t, svc.manager().Connect(context.Background(), keys["split"]))

	contexts, err := svc.RemoveKubeconfigPath(users)
	testza.AssertNoError(t, err)

	_, err = svc.manager().GetConnection(keys["split"])
	testza.AssertNotNil(t, err)
	var listed bool
	for _, kc := range contexts {
		listed = listed || kc.Name == "split"
	}
	testza.AssertTrue(t, listed)
	testza.AssertEqual(t, "split", svc.ListKubeconfigIssues().Errors[0].Context)
	prefs, _ := hasContextState(svc, cfg, keys["split"])
	testza.AssertTrue(t, prefs)
}

func TestRemoveKubeconfigPath_ForgetsContextThatAnotherFileNowProvides(t *testing.T) {
	svc, cfg := setupClusterServiceWithConfig(t)
	dir := t.TempDir()
	a := writeFile(t, dir, "a.yaml", importableKubeconfig("shared", "c", "https://a.invalid:6443"))
	b := writeFile(t, dir, "b.yaml", importableKubeconfig("shared", "c", "https://b.invalid:6443"))
	_, err := svc.AddKubeconfigPath(a)
	testza.AssertNoError(t, err)
	_, err = svc.AddKubeconfigPath(b)
	testza.AssertNoError(t, err)
	keys := seedContextState(t, svc, cfg, "shared")

	_, err = svc.RemoveKubeconfigPath(a)
	testza.AssertNoError(t, err)

	// "shared" is now file B's cluster only: file A's settings must not
	// carry over.
	bID := string(contextID(t, svc, "shared"))
	info, err := svc.GetClusterInfo(bID)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "https://b.invalid:6443", info.ServerURL)
	for _, key := range []string{keys["shared"], bID, "shared"} {
		prefs, sess := hasContextState(svc, cfg, key)
		testza.AssertFalse(t, prefs)
		testza.AssertFalse(t, sess)
	}
}

func setupImports(t *testing.T) (*ClusterService, *config.Config, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	xdg.Reload()
	t.Cleanup(xdg.Reload)
	svc, cfg := setupClusterServiceWithConfig(t)
	return svc, cfg, filepath.Join(xdg.ConfigHome, "klados", "kubeconfigs")
}

func TestImportKubeconfigContent_Replacement(t *testing.T) {
	first := importableKubeconfigFor("prod", "default", "https://a.invalid:6443", "admin", "token-a")
	cases := []struct {
		name    string
		second  string
		imports int
		both    bool
	}{
		{"same file again", first, 1, false},
		{"same context, server and user, rotated token", importableKubeconfigFor("prod", "default", "https://a.invalid:6443", "admin", "token-rotated"), 1, false},
		{"same context name, other server", importableKubeconfigFor("prod", "default", "https://b.invalid:6443", "admin", "token-b"), 2, true},
		{"same context name and server, other user", importableKubeconfigFor("prod", "default", "https://a.invalid:6443", "viewer", "token-v"), 2, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, cfg, importDir := setupImports(t)
			_, err := svc.ImportKubeconfigContent(first)
			testza.AssertNoError(t, err)
			_, err = svc.ImportKubeconfigContent(tc.second)
			testza.AssertNoError(t, err)

			cfg.Read(func(c *config.Config) {
				testza.AssertEqual(t, tc.imports, countImportedPaths(c.KubeconfigPaths, importDir))
			})
			entries, err := os.ReadDir(importDir)
			testza.AssertNoError(t, err)
			testza.AssertLen(t, entries, tc.imports, "a kept import keeps its file")
			var servers []string
			for _, kc := range svc.ListContexts() {
				if kc.Name == "prod" {
					info, err := svc.GetClusterInfo(string(kc.ID))
					testza.AssertNoError(t, err)
					servers = append(servers, info.ServerURL)
				}
			}
			testza.AssertLen(t, servers, tc.imports, "both imports' contexts are listed")
			// The earlier import keeps its own cluster.
			testza.AssertEqual(t, "https://a.invalid:6443", servers[0])
		})
	}
}

func TestImportKubeconfigContent_RejectsInvalid(t *testing.T) {
	svc, cfg, importDir := setupImports(t)
	for _, content := range []string{"clusters: [::: oops", "apiVersion: v1\nkind: Config\n"} {
		_, err := svc.ImportKubeconfigContent(content)
		_, invalid := errors.AsType[*InvalidKubeconfigError](err)
		testza.AssertTrue(t, invalid)
	}
	cfg.Read(func(c *config.Config) {
		testza.AssertEqual(t, 0, countImportedPaths(c.KubeconfigPaths, importDir))
	})
}

func importFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	testza.AssertNoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func contextID(t *testing.T, svc *ClusterService, name string) cluster.ContextID {
	t.Helper()
	id, match := svc.manager().ResolveName(name)
	testza.AssertEqual(t, cluster.NameUnique, match, name)
	return id
}

func TestImportKubeconfigContent_StableSource(t *testing.T) {
	prod := importableKubeconfigFor("prod", "default", "https://a.invalid:6443", "admin", "token-a")
	dev := importableKubeconfigFor("dev", "default", "https://d.invalid:6443", "dev-user", "token-d")
	both := `apiVersion: v1
kind: Config
clusters:
- {name: a, cluster: {server: "https://a.invalid:6443"}}
- {name: d, cluster: {server: "https://d.invalid:6443"}}
users:
- {name: admin, user: {token: token-a2}}
- {name: dev-user, user: {token: token-d2}}
contexts:
- {name: prod, context: {cluster: a, user: admin}}
- {name: dev, context: {cluster: d, user: dev-user}}
`
	t.Run("re-import keeps the file and the id", func(t *testing.T) {
		svc, _, importDir := setupImports(t)
		_, err := svc.ImportKubeconfigContent(prod)
		testza.AssertNoError(t, err)
		files := importFiles(t, importDir)
		id := contextID(t, svc, "prod")

		_, err = svc.ImportKubeconfigContent(importableKubeconfigFor("prod", "renamed", "https://a.invalid:6443", "admin", "token-rotated"))
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, files, importFiles(t, importDir))
		testza.AssertEqual(t, id, contextID(t, svc, "prod"))
		testza.AssertNoError(t, svc.manager().Connect(context.Background(), string(id)))
		conn, err := svc.manager().GetConnection(string(id))
		testza.AssertNoError(t, err)
		testza.AssertTrue(t, conn.Config.BearerToken == "token-rotated", "the re-imported credentials are used")
	})
	t.Run("replacing two imports keeps the first file and both ids", func(t *testing.T) {
		svc, cfg, importDir := setupImports(t)
		_, err := svc.ImportKubeconfigContent(prod)
		testza.AssertNoError(t, err)
		first := importFiles(t, importDir)
		_, err = svc.ImportKubeconfigContent(dev)
		testza.AssertNoError(t, err)
		prodID, devID := contextID(t, svc, "prod"), contextID(t, svc, "dev")
		testza.AssertNoError(t, svc.manager().Connect(context.Background(), string(devID)))
		devConn, err := svc.manager().GetConnection(string(devID))
		testza.AssertNoError(t, err)

		_, err = svc.ImportKubeconfigContent(both)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, first, importFiles(t, importDir))
		cfg.Read(func(c *config.Config) { testza.AssertEqual(t, 1, countImportedPaths(c.KubeconfigPaths, importDir)) })
		testza.AssertEqual(t, prodID, contextID(t, svc, "prod"))
		testza.AssertEqual(t, devID, contextID(t, svc, "dev"), "dev's id moved with it into the kept file")
		conn, err := svc.manager().GetConnection(string(devID))
		testza.AssertNoError(t, err, "a connected context of a replaced import is reconnected")
		testza.AssertTrue(t, conn != devConn)
		testza.AssertTrue(t, conn.Config.BearerToken == "token-d2")
	})
	t.Run("a new import beside another gets its own file", func(t *testing.T) {
		svc, _, importDir := setupImports(t)
		_, err := svc.ImportKubeconfigContent(prod)
		testza.AssertNoError(t, err)
		_, err = svc.ImportKubeconfigContent(dev)
		testza.AssertNoError(t, err)
		testza.AssertLen(t, importFiles(t, importDir), 2)
	})
	t.Run("a new import's name taken by another file gets a suffix", func(t *testing.T) {
		svc, _, importDir := setupImports(t)
		testza.AssertNoError(t, os.MkdirAll(importDir, 0o700))
		taken, err := newImportPath(importDir, []byte(prod))
		testza.AssertNoError(t, err)
		testza.AssertNoError(t, os.WriteFile(taken, []byte("something else"), 0o600))

		_, err = svc.ImportKubeconfigContent(prod)
		testza.AssertNoError(t, err)
		kcs := svc.manager().ListContexts()
		var source string
		for _, kc := range kcs {
			if kc.Name == "prod" {
				source = kc.SourcePath
			}
		}
		testza.AssertEqual(t, strings.TrimSuffix(taken, ".yaml")+"-2.yaml", source)
		data, err := os.ReadFile(taken)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, "something else", string(data), "another file is never overwritten")
	})
}

// Two files with the same context name: the RPC list keeps one per name while
// the frontend keys by name, and removing the file whose context the name
// does not resolve to leaves the name's settings alone.
func TestSameNameInTwoFiles_ServiceLayer(t *testing.T) {
	svc, cfg := setupClusterServiceWithConfig(t)
	dir := t.TempDir()
	a := writeFile(t, dir, "a.yaml", importableKubeconfig("shared", "c", "https://a.invalid:6443"))
	b := writeFile(t, dir, "b.yaml", importableKubeconfig("shared", "c", "https://b.invalid:6443"))
	_, err := svc.AddKubeconfigPath(a)
	testza.AssertNoError(t, err)
	contexts, err := svc.AddKubeconfigPath(b)
	testza.AssertNoError(t, err)

	var shared []cluster.KubeContext
	for _, kc := range contexts {
		if kc.Name == "shared" {
			shared = append(shared, kc)
		}
	}
	testza.AssertLen(t, shared, 2, "the RPC lists every context, in load order")
	testza.AssertEqual(t, a, shared[0].SourcePath)
	testza.AssertEqual(t, b, shared[1].SourcePath)
	testza.AssertNotEqual(t, shared[0].ID, shared[1].ID)
	testza.AssertEqual(t, "shared · a.yaml", shared[0].DisplayName)
	testza.AssertEqual(t, "shared · b.yaml", shared[1].DisplayName)
	testza.AssertLen(t, contexts, 3)

	keys := seedContextState(t, svc, cfg, "shared")
	_, err = svc.RemoveKubeconfigPath(b)
	testza.AssertNoError(t, err)
	prefs, sess := hasContextState(svc, cfg, keys["shared"])
	testza.AssertTrue(t, prefs)
	testza.AssertTrue(t, sess)
}

// Removing one of two paths that lead to the same file forgets nothing: the
// file stays loaded, with its contexts' ids (re-homed ones too) and settings.
func TestRemoveKubeconfigPath_FileStillListedAnotherWay(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", importableKubeconfig("unrelated", "u", "https://u.invalid:6443")))
	writeStateFiles(t, `{"schemaVersion":1}`, `{"schemaVersion":1}`)
	app, svc := startApp(t)
	configSvc := NewConfigService(app.ctx, app.config)
	configSvc.SetAppService(app)

	// prod's id is re-homed: derived from old.yaml, now in a.yaml.
	old := writeFile(t, dir, "old.yaml", importableKubeconfig("prod", "c", "https://p.invalid:6443"))
	_, err := svc.AddKubeconfigPath(old)
	testza.AssertNoError(t, err)
	id := string(contextID(t, svc, "prod"))
	testza.AssertNoError(t, configSvc.UpdateClusterSettings(id, config.ClusterSettingsPatch{DisplayName: config.Optional[string]{Set: true, Value: new("P")}}))
	a := filepath.Join(dir, "a.yaml")
	testza.AssertNoError(t, os.Rename(old, a))
	_, err = svc.AddKubeconfigPath(a)
	testza.AssertNoError(t, err)
	_, err = svc.RemoveKubeconfigPath(old)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, id, string(contextID(t, svc, "prod")), "re-homed")

	link := filepath.Join(dir, "link.yaml")
	testza.AssertNoError(t, os.Symlink(a, link))
	_, err = svc.AddKubeconfigPath(link)
	testza.AssertNoError(t, err)
	for _, remove := range []string{link, a} {
		_, err = svc.RemoveKubeconfigPath(remove)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, id, string(contextID(t, svc, "prod")), remove)
		testza.AssertEqual(t, "P", *configSvc.GetClusterPrefs(id).DisplayName, remove)
		_, err = svc.AddKubeconfigPath(remove)
		testza.AssertNoError(t, err)
	}
}

// A removed path's contexts are forgotten: one with the same name, server
// and user in another file later is a new context, not the removed one.
func TestRemoveKubeconfigPath_NotRehomedLater(t *testing.T) {
	svc, _ := setupClusterServiceWithConfig(t)
	dir := t.TempDir()
	a := writeFile(t, dir, "a.yaml", importableKubeconfig("prod", "c", "https://p.invalid:6443"))
	_, err := svc.AddKubeconfigPath(a)
	testza.AssertNoError(t, err)
	removed := string(contextID(t, svc, "prod"))
	_, err = svc.RemoveKubeconfigPath(a)
	testza.AssertNoError(t, err)

	c := writeFile(t, dir, "c.yaml", importableKubeconfig("prod", "c", "https://p.invalid:6443"))
	_, err = svc.AddKubeconfigPath(c)
	testza.AssertNoError(t, err)
	testza.AssertNotEqual(t, removed, string(contextID(t, svc, "prod")))
}

// config.json cannot be saved: nothing is imported, listed or forgotten, and no file
// with credentials is left that nothing names.
func TestKubeconfigs_WhatCannotBeSavedIsNotSo(t *testing.T) {
	svc, cfg, importDir := setupImports(t)
	kubeconfig := func(server, token string) string {
		return importableKubeconfigFor("prod", "default", "https://"+server+".invalid:6443", "admin", token)
	}
	_, err := svc.ImportKubeconfigContent(kubeconfig("a", "token-a"))
	testza.AssertNoError(t, err)
	state := func() (out []string) {
		cfg.Read(func(c *config.Config) { out = slices.Clone(c.KubeconfigPaths) })
		entries, err := os.ReadDir(importDir)
		testza.AssertNoError(t, err)
		for _, e := range entries {
			out = append(out, e.Name())
		}
		for _, kc := range svc.ListContexts() {
			out = append(out, string(kc.ID))
		}
		return out
	}
	was := state()
	var listed string
	cfg.Read(func(c *config.Config) { listed = c.KubeconfigPaths[len(c.KubeconfigPaths)-1] })
	own := writeFile(t, t.TempDir(), "own.yaml", kubeconfig("c", "token-c"))

	folder := filepath.Join(xdg.ConfigHome, "klados")
	testza.AssertNoError(t, os.Chmod(folder, 0o500))
	defer func() { _ = os.Chmod(folder, 0o700) }()
	testza.AssertNotNil(t, cfg.Save(), "the test needs a folder that nobody writes")
	_, err = svc.ImportKubeconfigContent(kubeconfig("b", "token-b"))
	testza.AssertNotNil(t, err)
	testza.AssertEqual(t, was, state(), "after an import")
	_, err = svc.AddKubeconfigPath(own)
	testza.AssertNotNil(t, err)
	testza.AssertEqual(t, was, state(), "after a file")
	_, err = svc.RemoveKubeconfigPath(listed)
	testza.AssertNotNil(t, err)
	testza.AssertEqual(t, was, state(), "after a removal")

	testza.AssertNoError(t, os.Chmod(folder, 0o700))
	_, err = svc.ImportKubeconfigContent(kubeconfig("b", "token-b"))
	testza.AssertNoError(t, err)
	testza.AssertLen(t, state(), len(was)+3, "a file, its place in the list, and its context")
}
