package inproc

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/export"
	"github.com/Vilsol/klados/internal/ui/backend"
)

func (b *Backend) Export(ctx context.Context, id cluster.ContextID, gvr string, q backend.Query, format string, choose func(ctx context.Context, name string) (string, error), fn func(backend.Exported, error)) {
	type answer struct {
		done backend.Exported
		err  error
	}
	once(ctx, b, func(ctx context.Context) answer {
		// The wait is that of the web app (server.NewViewExport).
		from := export.Export{Views: b.views, Timeout: 30 * time.Second, MaxWait: 10 * time.Minute}
		view, release, st, err := from.Open(ctx, ctx, viewQuery(id, gvr, q))
		if err != nil {
			return answer{err: err}
		}
		defer release()
		path, err := choose(ctx, export.FileName(gvr, format))
		if err != nil || path == "" {
			return answer{err: err}
		}
		n, err := write(ctx, path, view, format, gvr)
		return answer{backend.Exported{Path: path, Counts: n, State: st.State, Details: st.Details.State}, err}
	}, func(a answer) { fn(a.done, a.err) })
}

// write leaves no file that has only a part.
func write(ctx context.Context, path string, view realtime.View, format, gvr string) (export.Counts, error) {
	f, err := os.Create(path)
	if err != nil {
		return export.Counts{}, err
	}
	n, err := export.Write(f, view, format, gvr)
	if err = errors.Join(err, f.Close(), ctx.Err()); err != nil {
		_ = os.Remove(path)
	}
	return n, err
}

func viewQuery(id cluster.ContextID, gvr string, q backend.Query) realtime.Query {
	return realtime.Query{
		Scope:  realtime.Scope{Context: string(id), GVR: gvr, Namespaces: q.Namespaces, FieldSelector: q.FieldSelector},
		Filter: q.Filter,
		Sort:   q.Sort,
	}
}
