package session

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
)

// One address at its cap cannot take Sessions from another.
func TestSessionCapIsPerPeer(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MaxSessionsPerPeer = 1
	h := NewHandler(context.Background(), realtime.Backend{}, cfg)
	testza.AssertTrue(t, h.admit("10.0.0.1"))
	testza.AssertFalse(t, h.admit("10.0.0.1"))
	testza.AssertTrue(t, h.admit("10.0.0.2"))
	h.leave("10.0.0.1")
	testza.AssertTrue(t, h.admit("10.0.0.1"))
}
