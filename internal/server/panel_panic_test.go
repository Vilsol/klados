package server

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/testenv"
)

// What one message of a panel ends in costs that message.
func TestPanelLoop_APanicCostsThatMessage(t *testing.T) {
	count := caught.Expect(t)
	l := newPanelLoop()
	ctx, end := context.WithCancel(t.Context())
	defer end()
	done := 0
	l.post(func() { panic("on purpose") })
	l.post(func() { done++ })
	var sent []any
	l.run(ctx, func(f any) error { sent = append(sent, f); end(); return nil }, func() bool { return false }, func() (any, bool) { return done, done > 0 })
	testza.AssertEqual(t, []any{1}, sent)
	testza.AssertEqual(t, 1, count())
}

// What failed in the background is told to the pages, as nothing else says it.
func TestServer_APageHearsOfWhatPanickedInTheBackground(t *testing.T) {
	caught.Expect(t)
	srv := startTestServer(t, serveOptions())
	told := make(chan string, 1)
	srv.hub.On("app:failed", func(payload []byte) {
		var where string
		_ = json.Unmarshal(payload, &where)
		told <- where
	})
	fail := func() {
		defer caught.Panic(t.Context(), "checking what plugins show", nil)
		panic("on purpose")
	}
	fail()
	testenv.Eventually(t, "the page is told", func() bool { return len(told) > 0 })
	testza.AssertEqual(t, "checking what plugins show", <-told)
	testza.AssertNoError(t, srv.Stop())
	fail()
	testza.AssertEqual(t, 0, len(told))
}
