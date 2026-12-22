package projection

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/Vilsol/slox"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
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

// evalLog is where one Project call reports evaluation failures. With stats
// (a Store while debug logging is on) missing values are counted per cell for
// one aggregated line per batch; otherwise logOnce logs the first failure of
// each evaluator and kind.
type evalLog struct {
	once  *logOnce
	stats *realtime.ProjectStats
	obj   *unstructured.Unstructured
	// whole is the object without plugin output, once a cell asked for it.
	whole map[string]any
}

// self is obj, which one evalLog sees one of, without plugin output.
func (l *evalLog) self(obj map[string]any) map[string]any {
	if l.whole == nil {
		l.whole = withoutPlugins(obj)
	}
	return l.whole
}

func (l *evalLog) log(e *evaluator, kind uint32, msg string) {
	if kind == logMissing && l.stats != nil {
		st := l.stats
		m := st.Missing[e.id]
		if m == nil {
			if st.Missing == nil {
				st.Missing = map[string]*realtime.MissingCells{}
			}
			m = &realtime.MissingCells{Example: objectName(l.obj), Error: msg}
			st.Missing[e.id] = m
		}
		m.Count++
		return
	}
	l.once.log(e, kind, msg)
}

// wants reports whether a failure of kind would be reported, so a caller can
// skip building its message.
func (l *evalLog) wants(e *evaluator, kind uint32) bool {
	return (kind == logMissing && l.stats != nil) || e.logged.Load()&kind == 0
}

func objectName(obj *unstructured.Unstructured) string {
	if ns := obj.GetNamespace(); ns != "" {
		return ns + "/" + obj.GetName()
	}
	return obj.GetName()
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
