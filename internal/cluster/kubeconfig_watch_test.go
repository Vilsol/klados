package cluster

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

func TestWatchKubeconfigs_DetectsCredentialChange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	kubeconfig := func(server string) string {
		return `apiVersion: v1
kind: Config
clusters:
- name: c1
  cluster: {server: ` + server + `}
users:
- name: u1
  user: {}
contexts:
- name: ctx1
  context: {cluster: c1, user: u1}
`
	}
	testza.AssertNoError(t, os.WriteFile(path, []byte(kubeconfig("https://old.example:6443")), 0600))

	updated := make(chan struct{}, 4)
	m := NewManager(func(name string, _ any) {
		if name == "kubeconfigs:updated" {
			updated <- struct{}{}
		}
	}, nil, context.Background())
	testza.AssertNoError(t, m.LoadKubeconfigs([]string{path}))

	changedCh := make(chan []string, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	testza.AssertNoError(t, m.WatchKubeconfigs(ctx, t.TempDir(),
		func() []string { return []string{path} },
		func(changed []string) { changedCh <- changed }))

	testza.AssertNoError(t, os.WriteFile(path, []byte(kubeconfig("https://new.example:6443")), 0600))

	select {
	case changed := <-changedCh:
		id := onlyID(t, m, "ctx1")
		testza.AssertEqual(t, []string{string(id)}, changed)
	case <-time.After(30 * time.Second):
		t.Fatal("kubeconfig file change was not detected")
	}
	select {
	case <-updated:
	case <-time.After(30 * time.Second):
		t.Fatal("kubeconfigs:updated event not emitted")
	}
}

func TestReloadAfterFileChange_ContextMovedToAnotherFileIsDisconnected(t *testing.T) {
	dir := t.TempDir()
	a := writeKubeconfigFile(t, dir, "a.yaml", tokenKubeconfig("shared", "default", "https://a.invalid:6443", "admin", "token-a"))
	b := writeKubeconfigFile(t, dir, "b.yaml", tokenKubeconfig("shared", "default", "https://b.invalid:6443", "admin", "token-b"))

	m := NewManager(func(string, any) {}, nil, context.Background())
	testza.AssertNoError(t, m.LoadKubeconfigs([]string{a, b}))
	fromA := string(contextsNamed(m, "shared")[0].ID)
	testza.AssertNoError(t, m.Connect(context.Background(), fromA))

	var changed []string
	m.reloadAfterFileChange([]string{b}, func(c []string) { changed = c })

	testza.AssertLen(t, changed, 0)
	_, err := m.GetConnection(fromA)
	testza.AssertNotNil(t, err, "the connection made with file A's credentials must not survive")
	testza.AssertEqual(t, b, contextByName(m.ListContexts(), "shared").SourcePath)
}

// A change is noticed wherever a kubeconfig is linked to, in a folder that
// comes to be later, and in a file that is listed later.
func TestWatchKubeconfigs_Trails(t *testing.T) {
	kubeconfig := func(server string) []byte {
		return []byte("apiVersion: v1\nkind: Config\nclusters:\n- name: c\n  cluster: {server: 'https://" + server + "'}\nusers:\n- name: u\n  user: {}\ncontexts:\n- name: ctx\n  context: {cluster: c, user: u}\n")
	}
	write := func(t *testing.T, path, server string) {
		testza.AssertNoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		testza.AssertNoError(t, os.WriteFile(path, kubeconfig(server), 0o600))
	}
	link := func(t *testing.T, target, path string) {
		testza.AssertNoError(t, os.Symlink(target, path+".new"))
		testza.AssertNoError(t, os.Rename(path+".new", path))
	}
	for _, tc := range []struct {
		name          string
		begin, change func(t *testing.T, dir string)
	}{
		{"the target of a link is written",
			func(t *testing.T, dir string) {
				write(t, filepath.Join(dir, "dotfiles", "kube"), "old")
				link(t, "../dotfiles/kube", filepath.Join(dir, "home", "config"))
			},
			func(t *testing.T, dir string) { write(t, filepath.Join(dir, "dotfiles", "kube"), "new") }},
		{"a mounted Secret is replaced",
			func(t *testing.T, dir string) {
				write(t, filepath.Join(dir, "home", "..1", "config"), "old")
				link(t, "..1", filepath.Join(dir, "home", "..data"))
				link(t, "..data/config", filepath.Join(dir, "home", "config"))
			},
			func(t *testing.T, dir string) {
				write(t, filepath.Join(dir, "home", "..2", "config"), "new")
				link(t, "..2", filepath.Join(dir, "home", "..data"))
			}},
		{"the folder is made",
			func(t *testing.T, dir string) { testza.AssertNoError(t, os.Remove(filepath.Join(dir, "home"))) },
			func(t *testing.T, dir string) { write(t, filepath.Join(dir, "home", "config"), "new") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			testza.AssertNoError(t, os.Mkdir(filepath.Join(dir, "home"), 0o700))
			tc.begin(t, dir)
			watchedServer(t, []string{filepath.Join(dir, "home", "config")}, nil, func(*Manager) { tc.change(t, dir) })
		})
	}
	t.Run("a file is listed later", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config")
		write(t, path, "old")
		var listed atomic.Bool
		watchedServer(t, []string{path}, &listed, func(m *Manager) {
			listed.Store(true)
			m.ReloadKubeconfigs([]string{path})
			// Written until it is noticed: the watcher hears of the load by itself.
			for m.ServerURL(string(onlyID(t, m, "ctx"))) != "https://new" {
				write(t, path, "new")
				time.Sleep(10 * time.Millisecond)
			}
		})
	})
}

// watchedServer changes a kubeconfig that is watched, and waits until its
// context has the new server. The paths are listed once listed is true.
func watchedServer(t *testing.T, paths []string, listed *atomic.Bool, change func(*Manager)) {
	t.Helper()
	was := kubeconfigDebounce
	kubeconfigDebounce = 5 * time.Millisecond
	m := NewManager(func(string, any) {}, nil, context.Background())
	extra := func() []string {
		if listed != nil && !listed.Load() {
			return nil
		}
		return paths
	}
	testza.AssertNoError(t, m.LoadKubeconfigs(extra()))
	ctx, cancel := context.WithCancel(context.Background())
	testza.AssertNoError(t, m.WatchKubeconfigs(ctx, t.TempDir(), extra, nil))
	change(m)
	eventually(t, "the new server", func() bool {
		for _, kc := range m.ListContexts() {
			if kc.Name == "ctx" && m.ServerURL(string(kc.ID)) == "https://new" {
				return true
			}
		}
		return false
	})
	cancel()
	m.reloadMu.Lock() // a reload under way reads kubeconfigDebounce
	defer m.reloadMu.Unlock()
	kubeconfigDebounce = was
}
