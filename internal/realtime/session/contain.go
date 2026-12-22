package session

import (
	"fmt"
	"runtime"
	"runtime/debug"

	"connectrpc.com/connect/v2"
	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/realtime"
)

// contain, deferred, stops a panic in place: it logs where it happened and
// passes an error for the client to fail, when given. The value of a panic
// may quote the object that caused it, so only its type is logged, or the
// text of a runtime error, which never does.
func (h *Handler) contain(where string, fail func(error)) {
	r := recover()
	if r == nil {
		return
	}
	what := fmt.Sprintf("%T", r)
	if re, ok := r.(runtime.Error); ok {
		what = re.Error()
	}
	slox.Error(h.ctx, "panic in a realtime session", "where", where, "panic", what, "stack", string(debug.Stack()))
	if fail != nil {
		fail(protocolError(connect.CodeInternal, "internal error; the server log has the details"))
	}
}

// errPanelPanicked ends the one panel whose provider panicked.
var errPanelPanicked = realtime.Errorf(realtime.CodeInternal, "this panel failed with an internal error; the server log has the details")
