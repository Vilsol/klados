package session

import (
	"os"
	"runtime"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/statefile"
)

func TestSecond_TakesOver(t *testing.T) {
	p, err := sessionPath(file)
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = os.Remove(p) })
	testza.AssertNoError(t, os.WriteFile(p, []byte(`{"schemaVersion":1,"lastActiveContext":"k1","activeNamespaces":{"k1":"a","k2":"a"},"connectedClusters":["k1"],"openTabs":[],"sidebarWidth":200}`), 0o600))
	s, err := LoadSecond()
	testza.AssertNoError(t, err)
	s.Update(func(s *Session) {
		s.LastActiveContext, s.ActiveNamespaces["k1"] = "k2", "mine"
		s.OpenTabs = []TabState{{ClusterContext: "k2", Name: "x"}, {ClusterContext: "k1", Name: "x"}}
	})
	testza.AssertNoError(t, s.Save())

	first, err := Load()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "k1", first.LastActiveContext, "a second one saves nothing")
	first.Update(func(s *Session) {
		s.LastActiveContext, s.ActiveNamespaces["k1"], s.ActiveNamespaces["k2"], s.SidebarWidth = "k3", "theirs", "theirs", 300
		s.OpenTabs = []TabState{{ClusterContext: "k3", Name: "y"}}
	})
	testza.AssertNoError(t, first.Close())

	testza.AssertNoError(t, s.TakeOver())
	saved, err := Load()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "k2", saved.LastActiveContext, "the window that goes on")
	testza.AssertEqual(t, map[string]string{"k1": "mine", "k2": "theirs"}, saved.ActiveNamespaces)
	testza.AssertLen(t, saved.OpenTabs, 2)
	testza.AssertEqual(t, 300, saved.SidebarWidth)
	s.Update(func(s *Session) { s.SidebarWidth = 250 })
	testza.AssertNoError(t, s.Close())
	saved, err = Load()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 250, saved.SidebarWidth)
}

// The tabs are one value, whatever is open in them: those of the window that goes on.
func TestSecond_KeepsItsOwnTabs(t *testing.T) {
	p, err := sessionPath(file)
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = os.Remove(p) })
	testza.AssertNoError(t, os.WriteFile(p, []byte(`{"schemaVersion":1,"openTabs":[{"name":"was"}]}`), 0o600))
	s, err := LoadSecond()
	testza.AssertNoError(t, err)
	s.Update(func(s *Session) { s.OpenTabs = []TabState{{Name: "was"}, {Name: "mine"}} })
	first, err := Load()
	testza.AssertNoError(t, err)
	first.Update(func(s *Session) { s.OpenTabs = []TabState{{Name: "was"}, {Name: "theirs"}} })
	testza.AssertNoError(t, first.Close())
	testza.AssertNoError(t, s.TakeOver())
	saved, err := Load()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []TabState{{Name: "was"}, {Name: "mine"}}, saved.OpenTabs)
}

func TestSecond_LeavesACorruptFileToItsOwner(t *testing.T) {
	p, err := sessionPath(file)
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = os.Remove(p) })
	testza.AssertNoError(t, os.WriteFile(p, []byte(`{"openTabs":`), 0o600))
	s, err := LoadSecond()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, s.Close())
	data, err := os.ReadFile(p)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `{"openTabs":`, string(data))
}

// The lock file of the klados that has session.json is removed while it runs, and
// another one saves.
func TestOwner_LostLockFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nobody removes an open file there")
	}
	p, err := sessionPath(file)
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = os.Remove(p) })
	for _, runs := range []bool{false, true} {
		testza.AssertNoError(t, os.WriteFile(p, []byte(`{"schemaVersion":1,"activeNamespaces":{"k1":"was"},"sidebarWidth":200}`), 0o600))
		owner := statefile.NewOwner(LockFile())
		mark, err := owner.Check()
		testza.AssertNoError(t, err)
		s, err := Load()
		testza.AssertNoError(t, err)
		s.SetOwner(owner, mark)
		testza.AssertNoError(t, os.Remove(LockFile()))

		theirs, err := statefile.Own(LockFile())
		testza.AssertNoError(t, err)
		other, err := Load()
		testza.AssertNoError(t, err)
		other.Update(func(s *Session) { s.ActiveNamespaces["k2"] = "theirs" })
		testza.AssertNoError(t, other.Save())
		if !runs {
			theirs.Release()
		}
		s.Update(func(s *Session) { s.SidebarWidth = 300 })
		testza.AssertNoError(t, s.Save())
		saved, err := Load()
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, map[bool]int{false: 300, true: 200}[runs], saved.SidebarWidth)
		if runs {
			theirs.Release()
			testza.AssertNoError(t, s.TakeOver())
			saved, err = Load()
			testza.AssertNoError(t, err)
			testza.AssertEqual(t, 300, saved.SidebarWidth)
		}
		testza.AssertEqual(t, map[string]string{"k1": "was", "k2": "theirs"}, saved.ActiveNamespaces)
		owner.Release()
	}
}
