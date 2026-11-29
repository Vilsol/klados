package projection

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/Vilsol/slox"
)

// maxLogKeys bounds the remembered failures: user-typed cel: filters can
// produce new ones without end.
const maxLogKeys = 4096

// logOnce logs the first failure per key and drops the rest.
type logOnce struct {
	ctx  context.Context
	seen sync.Map
	n    atomic.Int64
}

func (l *logOnce) once(key, msg string, args ...any) {
	if l.n.Load() >= maxLogKeys {
		return
	}
	if _, loaded := l.seen.LoadOrStore(key, struct{}{}); loaded {
		return
	}
	l.n.Add(1)
	slox.Warn(l.ctx, msg, args...)
}

// log reports an evaluator's first failure of one kind. Missing fields are
// expected on real cluster data and go to debug.
func (l *logOnce) log(e *evaluator, kind uint32, msg string) {
	for {
		old := e.logged.Load()
		if old&kind != 0 {
			return
		}
		if e.logged.CompareAndSwap(old, old|kind) {
			break
		}
	}
	args := []any{"gvr", e.gvr, "id", e.id, "expr", e.expr, "error", msg}
	if kind == logMissing {
		slox.Debug(l.ctx, "column has no value", args...)
		return
	}
	slox.Warn(l.ctx, "column evaluation failed", args...)
}
