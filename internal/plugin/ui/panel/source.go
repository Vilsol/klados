package panel

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"k8s.io/apimachinery/pkg/util/json"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/view"
)

// sources are the objects and lists of objects that panels read now, each
// followed once however many panels read it.
type sources struct {
	ctx context.Context
	cfg Config
	m   *Manager

	mu   sync.Mutex
	held map[string]*source // by ui.SourceRequest.Key
}

// source is one object, by its name, or the objects of a View.
type source struct {
	key  string
	list bool
	// current gives the objects, and why there may be more of what was asked for.
	current   func() ([]*realtime.Record, realtime.Status, string)
	subscribe func(fn func()) (cancel func())
	release   func()
	refs      int // under sources.mu

	whole atomic.Bool // the kind was read to its end once

	// Held while objects are decoded, which may take long.
	mu      sync.Mutex
	decoded map[string]decoded // by UID
}

type decoded struct {
	raw   realtime.Packed
	value map[string]any
}

func objectKey(ref ui.ObjectRef) string {
	return ui.SourceRequest{Kind: "lookup", Lookup: ref}.Identity()
}

// object follows one object, with those cells; changed runs after it may have
// changed.
func (s *sources) object(ref ui.ObjectRef, cells []string, changed func()) *reading {
	key := objectKey(ref)
	if len(cells) > 0 {
		key += "\x00" + strings.Join(cells, "\x00")
	}
	r := s.read(key, changed, func() (*source, error) {
		w, release, err := s.cfg.Objects.Watch(s.ctx, realtime.ObjectRef(ref), realtime.FidelityFull, cells)
		if err != nil {
			return nil, err
		}
		return &source{subscribe: w.Subscribe, release: release, current: func() ([]*realtime.Record, realtime.Status, string) {
			rec, st := w.Current()
			if rec == nil {
				return nil, st, ""
			}
			return []*realtime.Record{rec}, st, ""
		}}, nil
	})
	r.cells = cells
	return r
}

// list follows the objects a lookupAll of the panel of req names, through a View
// that requires no column, so it costs no pass over the kind. Only its filter
// makes one, in the plugin's turns.
func (s *sources) list(req realtime.PanelRequest, r ui.SourceRequest, changed func()) *reading {
	key := r.Key
	if r.List.Filter != nil {
		key = templateKey(req) + req.Plugin + key
	}
	return s.read(key, changed, func() (*source, error) {
		q := r.List
		scope := view.TemplateScope{OwnerUID: q.OwnerUID}
		if q.LabelSelector != "" {
			scope.LabelSelector = q.LabelSelector
		}
		terms, err := view.ScopeTerms(scope)
		if err != nil {
			return nil, err
		}
		query := realtime.Query{Scope: realtime.Scope{Context: q.Context, GVR: q.GVR}, Filter: realtime.Filter{Terms: terms}}
		if q.Namespace != "" {
			query.Namespaces = []string{q.Namespace}
		}
		v, release, err := s.cfg.Views.Acquire(s.ctx, query)
		if err != nil {
			return nil, err
		}
		v.Upgrade() // for a Store that holds metadata only
		if q.Filter != nil {
			ctx, cancel := context.WithCancel(s.ctx)
			sift := &sift{m: s.m, req: req, view: v, q: q}
			s.m.wg.Go(func() { caught.Loop(ctx, "filtering what a panel shows", func() { sift.run(ctx) }) })
			return &source{list: true, subscribe: sift.subscribe, release: func() { cancel(); release() }, current: sift.current}, nil
		}
		return &source{list: true, subscribe: v.Subscribe, release: release, current: func() ([]*realtime.Record, realtime.Status, string) {
			st, why := v.Status(), ""
			w := v.Window(realtime.WindowRequest{Limit: q.Max})
			if w.Total > len(w.Records) {
				why = fmt.Sprintf("Only %d of the %d %s are here.", len(w.Records), w.Total, resourceOf(q.GVR))
			}
			return w.Records, st, why
		}}, nil
	})
}

// read holds the source of key, which open makes if nobody else reads it.
func (s *sources) read(key string, changed func(), open func() (*source, error)) *reading {
	s.mu.Lock()
	src := s.held[key]
	if src == nil {
		var err error
		if src, err = open(); err != nil {
			s.mu.Unlock()
			return &reading{refused: err}
		}
		src.key, src.decoded = key, map[string]decoded{}
		s.held[key] = src
	}
	src.refs++
	s.mu.Unlock()
	r := &reading{src: src, cancel: src.subscribe(changed)}
	r.look()
	return r
}

func (s *sources) drop(src *source) {
	s.mu.Lock()
	src.refs--
	last := src.refs == 0
	if last {
		delete(s.held, src.key)
	}
	s.mu.Unlock()
	if last {
		src.release()
	}
}

// objects decodes recs, each version once for all panels, unless ctx ends
// before. The result is shared.
func (s *source) objects(ctx context.Context, recs []*realtime.Record) ([]map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]map[string]any, len(recs))
	now := make(map[string]decoded, len(recs))
	for i, rec := range recs {
		d := s.decoded[rec.UID]
		if d.value == nil || !d.raw.Equal(rec.Object) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			v, err := decode(rec.Object.JSON())
			if err != nil {
				return nil, fmt.Errorf("reading %s: %w", rec.Name, err)
			}
			d = decoded{rec.Object, v}
		}
		now[rec.UID], out[i] = d, d.value
	}
	s.decoded = now
	return out, nil
}

// decode reads a JSON object as Kubernetes does: whole numbers are int64.
func decode(data []byte) (map[string]any, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var v map[string]any
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	return v, nil
}

// reading is one panel's hold on a source, and what it last saw of it.
type reading struct {
	src    *source
	cancel func()
	recs   []*realtime.Record
	st     realtime.Status
	why    string // it lacks some of what was asked for
	cells  []string
	own    []string // those of cells that klados computes itself, at once
	// Set, and nothing else, when what was asked cannot be followed.
	refused error
}

func (s *sources) stop(r *reading) {
	if r.refused != nil {
		return
	}
	r.cancel()
	s.drop(r.src)
}

// look reads the source again, and tells whether its Records are new, or those
// of their cells that it was asked for.
func (r *reading) look() bool {
	if r.refused != nil {
		return false
	}
	recs, st, why := r.src.current()
	if r.src.list && why == "" {
		why = r.src.lacks(st)
	}
	same := why == r.why && st.State == r.st.State && st.Message == r.st.Message && len(recs) == len(r.recs)
	for i := 0; same && i < len(recs); i++ {
		a, b := recs[i], r.recs[i]
		same = a == b || a.UID == b.UID && a.Fidelity() == b.Fidelity() && a.Object.Equal(b.Object) && !slices.ContainsFunc(r.cells, func(id string) bool {
			was, had := b.Cell(id)
			is, has := a.Cell(id)
			return is != was || has != had
		})
	}
	r.recs, r.st, r.why = recs, st, why
	return !same
}

// lacks is why the objects of a View in state st may not be all there are, or "".
// Those that were all there are stay so while the cluster is away: that they may
// be old is said elsewhere (outdatedSince).
func (s *source) lacks(st realtime.Status) string {
	switch st.State {
	case realtime.StateLive, realtime.StatePolling:
		s.whole.Store(true)
	case realtime.StatePartial, realtime.StateForbidden, realtime.StateUnsupported, realtime.StateSyncing, realtime.StateUnspecified:
		s.whole.Store(false)
	}
	switch {
	case s.whole.Load():
		return ""
	case st.Message != "" && !loadingFirst(st.State):
		return "Not everything can be read: " + st.Message
	}
	return ui.NotReadYet
}

// outdatedSince is since when what the source holds may be behind the cluster;
// zero while it follows.
func (r *reading) outdatedSince() time.Time {
	if r.known() && !following(r.st.State) {
		return r.st.Since
	}
	return time.Time{}
}

// known: there is something to give, if only that there is nothing.
func (r *reading) known() bool { return len(r.recs) > 0 || r.src != nil && r.src.list && r.why == "" }

func following(s realtime.SourceState) bool {
	return s == realtime.StateLive || s == realtime.StatePolling || s == realtime.StatePartial
}

// failure is why the source has no objects to give; nil when it has, or when
// there are none.
func (r *reading) failure(gvr string) error {
	if r.refused != nil {
		return r.refused
	}
	for _, rec := range r.recs {
		switch f := rec.Fidelity(); {
		case f == realtime.FidelityNone && r.src.list:
			return fmt.Errorf("there are too many objects of %s to read them whole", gvr)
		case f != realtime.FidelityFull:
			// The watch has asked for more.
			return ui.ErrPending
		case slices.ContainsFunc(r.own, func(id string) bool { c, _ := rec.Cell(id); return c.Kind() == realtime.CellPending }):
			return ui.ErrPending
		}
	}
	if r.known() && r.st.State != realtime.StateForbidden {
		return nil
	}
	return unreadable(r.st)
}

// unreadable is why nothing can be read in state st; nil when what is not there
// does not exist.
func unreadable(st realtime.Status) error {
	switch st.State {
	case realtime.StateLive, realtime.StatePolling, realtime.StatePartial:
		return nil
	case realtime.StateForbidden:
		return ui.ErrForbidden
	case realtime.StateUnsupported:
		return ui.ErrUnserved
	case realtime.StateUnspecified, realtime.StateSyncing, realtime.StateRelisting:
		return ui.ErrPending
	}
	if st.Message == "" {
		return errors.New("the cluster cannot be read")
	}
	return errors.New(st.Message)
}

// readings answers ui.ResolveSources from what the panel follows, by request
// key.
type readings map[string]*reading

func (rs readings) Get(ctx context.Context, ref ui.ObjectRef) (map[string]any, error) {
	objs, err := rs.objects(ctx, objectKey(ref), ref.GVR)
	if err != nil || len(objs) == 0 {
		return nil, err
	}
	return objs[0], nil
}

func (rs readings) List(ctx context.Context, q ui.ListQuery) ([]map[string]any, string, error) {
	key := ui.SourceRequest{Kind: "lookupAll", List: q}.Identity()
	objs, err := rs.objects(ctx, key, q.GVR)
	if err != nil {
		return nil, "", err
	}
	return objs, rs[key].why, nil
}

func resourceOf(gvr string) string { return gvr[strings.LastIndexByte(gvr, '.')+1:] }

func (rs readings) objects(ctx context.Context, key, gvr string) ([]map[string]any, error) {
	r := rs[key]
	if r == nil {
		return nil, ui.ErrPending
	}
	if err := r.failure(gvr); err != nil {
		return nil, err
	}
	return r.src.objects(ctx, r.recs)
}
