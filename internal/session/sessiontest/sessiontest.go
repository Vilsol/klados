// Package sessiontest builds Sessions for tests that are closed when the test
// ends, so no debounced save outlives the test that scheduled it.
package sessiontest

import (
	"testing"

	"github.com/Vilsol/klados/internal/session"
)

// New returns an in-memory Session that never writes a file.
func New(t testing.TB) *session.Session {
	t.Helper()
	s := &session.Session{
		ConnectedClusters: []string{},
		ActiveNamespaces:  map[string]string{},
	}
	closeOnCleanup(t, s)
	return s
}

// Load loads the Session from the current XDG state directory.
func Load(t testing.TB) *session.Session {
	t.Helper()
	s, err := session.Load()
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, s)
	return s
}

func closeOnCleanup(t testing.TB, s *session.Session) {
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("closing session: %v", err)
		}
	})
}
