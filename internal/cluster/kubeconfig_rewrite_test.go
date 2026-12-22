package cluster

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// connectedFromFile is a Manager with the context ctx1 of a file connected,
// and the number of times it was disconnected.
func connectedFromFile(t *testing.T) (m *Manager, path, id string, disconnects *int) {
	t.Helper()
	path = writeKubeconfigFile(t, t.TempDir(), "a.yaml", tokenKubeconfig("ctx1", "default", "https://a.invalid:6443", "admin", "token-a"))
	m = NewManager(func(string, any) {}, nil, context.Background())
	t.Cleanup(func() { _ = m.DisconnectAll() })
	disconnects = new(int)
	m.OnDisconnect(func(string) { *disconnects++ })
	testza.AssertNoError(t, m.LoadKubeconfigs([]string{path}))
	id = string(contextsNamed(m, "ctx1")[0].ID)
	testza.AssertNoError(t, m.Connect(context.Background(), id))
	return m, path, id, disconnects
}

func connected(m *Manager, id string) bool {
	_, err := m.GetConnection(id)
	return err == nil
}

func overwrite(t *testing.T, path, content string) {
	t.Helper()
	testza.AssertNoError(t, os.WriteFile(path, []byte(content), 0o600))
}

// A reload may read a file in every state a rewrite leaves it in for a
// moment. The context's connection comes back with the context.
func TestReloadKubeconfigs_AConnectionComesBackWithItsContext(t *testing.T) {
	whole := tokenKubeconfig("ctx1", "default", "https://a.invalid:6443", "admin", "token-a")
	for name, tc := range map[string]struct{ during, after string }{
		"truncated":              {"", whole},
		"not YAML":               {"apiVersion: v1\nclusters: [", whole},
		"without its user":       {strings.Replace(whole, "- name: admin", "- name: other", 1), whole},
		"without its context":    {strings.Replace(whole, "- name: ctx1", "- name: other", 1), whole},
		"new credentials follow": {"", strings.Replace(whole, "token-a", "token-b", 1)},
	} {
		t.Run(name, func(t *testing.T) {
			m, path, id, disconnects := connectedFromFile(t)
			overwrite(t, path, tc.during)
			m.ReloadKubeconfigs([]string{path})
			testza.AssertFalse(t, connected(m, id), "a context that is not defined has no connection")

			overwrite(t, path, tc.after)
			changed := m.ReloadKubeconfigs([]string{path})
			testza.AssertTrue(t, connected(m, id))
			testza.AssertLen(t, changed, 0, "it is connected with the new definition already")
			testza.AssertEqual(t, 1, *disconnects)
		})
	}
}

func TestReloadKubeconfigs_AConnectionComesBackAfterItsFileWasGone(t *testing.T) {
	m, path, id, _ := connectedFromFile(t)
	testza.AssertNoError(t, os.Rename(path, path+".old"))
	m.ReloadKubeconfigs([]string{path})
	testza.AssertFalse(t, connected(m, id))
	testza.AssertNoError(t, os.Rename(path+".old", path))
	m.ReloadKubeconfigs([]string{path})
	testza.AssertTrue(t, connected(m, id))
}

// Only what a reload took comes back, and only as it was.
func TestReloadKubeconfigs_WhatStaysDisconnected(t *testing.T) {
	whole := tokenKubeconfig("ctx1", "default", "https://a.invalid:6443", "admin", "token-a")
	interrupt := func(t *testing.T) (*Manager, string, string) {
		m, path, id, _ := connectedFromFile(t)
		overwrite(t, path, "")
		m.ReloadKubeconfigs([]string{path})
		testza.AssertFalse(t, connected(m, id))
		return m, path, id
	}
	t.Run("the user disconnected it", func(t *testing.T) {
		m, path, id := interrupt(t)
		testza.AssertNoError(t, m.Disconnect(id))
		overwrite(t, path, whole)
		m.ReloadKubeconfigs([]string{path})
		testza.AssertFalse(t, connected(m, id))
	})
	t.Run("the user disconnected it before", func(t *testing.T) {
		m, path, id, _ := connectedFromFile(t)
		testza.AssertNoError(t, m.Disconnect(id))
		overwrite(t, path, "")
		m.ReloadKubeconfigs([]string{path})
		overwrite(t, path, whole)
		m.ReloadKubeconfigs([]string{path})
		testza.AssertFalse(t, connected(m, id))
	})
	t.Run("the user removed the file and added it again", func(t *testing.T) {
		m, path, id := interrupt(t)
		m.ForgetSource(path)
		m.ReloadKubeconfigs(nil)
		overwrite(t, path, whole)
		m.ReloadKubeconfigs([]string{path})
		testza.AssertFalse(t, connected(m, id))
	})
	t.Run("its user comes from another file now", func(t *testing.T) {
		m, path, id := interrupt(t)
		overwrite(t, path, strings.Replace(whole, "- name: admin", "- name: other", 1))
		other := writeKubeconfigFile(t, t.TempDir(), "b.yaml", tokenKubeconfig("ctx2", "b", "https://b.invalid:6443", "admin", "token-b"))
		m.ReloadKubeconfigs([]string{path, other})
		testza.AssertEqual(t, "", contextByName(m.ListContexts(), "ctx1").SourceLabel)
		testza.AssertFalse(t, connected(m, id))
	})
}

func TestAwaitRewrite(t *testing.T) {
	t.Run("the file is written while it waits", func(t *testing.T) {
		m, path, id, disconnects := connectedFromFile(t)
		whole, err := os.ReadFile(path)
		testza.AssertNoError(t, err)
		overwrite(t, path, "")
		pauses := 0
		m.awaitRewrite([]string{path}, func() bool {
			if pauses++; pauses == 2 {
				overwrite(t, path, string(whole))
			}
			return true
		})
		testza.AssertEqual(t, 2, pauses)
		m.reloadAfterFileChange([]string{path}, nil)
		testza.AssertTrue(t, connected(m, id))
		testza.AssertEqual(t, 0, *disconnects)
	})
	t.Run("the change is meant", func(t *testing.T) {
		m, path, _, _ := connectedFromFile(t)
		overwrite(t, path, "")
		pauses := 0
		m.awaitRewrite([]string{path}, func() bool { pauses++; return true })
		testza.AssertEqual(t, rewriteChecks, pauses)
	})
	t.Run("nothing to wait for", func(t *testing.T) {
		m, path, id, _ := connectedFromFile(t)
		never := func() bool { t.Error("waited"); return true }
		overwrite(t, path, tokenKubeconfig("ctx1", "default", "https://a.invalid:6443", "admin", "token-b"))
		m.awaitRewrite([]string{path}, never)
		testza.AssertNoError(t, m.Disconnect(id))
		overwrite(t, path, "")
		m.awaitRewrite([]string{path}, never)
	})
}
