package session

import (
	"connectrpc.com/connect/v2"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
)

// contain, deferred, stops a panic in place: it logs where it happened and
// passes an error for the client to fail, when given. Unlike caught.Panic it does so
// under go test, too: a client that sends anything must not end a session.
func (h *Handler) contain(where string, fail func(error)) {
	r := recover()
	if r == nil {
		return
	}
	caught.Log(h.ctx, "a realtime session, "+where, r)
	if fail != nil {
		fail(protocolError(connect.CodeInternal, "internal error; the server log has the details"))
	}
}

// errPanelPanicked ends the one panel whose provider panicked.
var errPanelPanicked = realtime.Errorf(realtime.CodeInternal, "this panel failed with an internal error; the server log has the details")
