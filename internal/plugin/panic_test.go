package plugin

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/caught"
)

// A panic of klados in a call of a guest is the error of that call.
func TestRuntime_APanicInACall(t *testing.T) {
	caught.Expect(t)
	r := newRuntimeIn(t, context.Background())
	r.calls, r.wake, r.stop, r.exited = make(chan *syncCall), make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
	go r.run()
	defer func() { close(r.stop); <-r.exited }()
	testza.AssertErrorIs(t, r.do(t.Context(), func() error { panic("on purpose") }), caught.Err)
	ran := false
	testza.AssertNoError(t, r.do(t.Context(), func() error { ran = true; return nil }))
	testza.AssertTrue(t, ran)
}
