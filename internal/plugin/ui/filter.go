package ui

import "context"

// Filter is the filter of a lookupAll for the arguments that the panel has now.
// It is evaluated for each object of the kind, by whoever reads them.
type Filter struct {
	t    *Template
	expr *Expr
	gvr  string
	args map[string]any
	key  string
}

func (f *Filter) identity() string {
	if f == nil {
		return ""
	}
	return f.expr.Source + "|" + f.key
}

// Sift is one pass of a filter over objects. All of it costs no more than one
// evaluation of a panel may (5.6).
type Sift struct {
	f    *Filter
	ev   *ev
	base *bind
	// Failed counts the objects it could not be evaluated for, Problem says why
	// for the first of them.
	Failed  int
	Problem string
}

// Sift starts a pass, which ends with ctx.
func (f *Filter) Sift(ctx context.Context) *Sift {
	ev := newEv(ctx, f.t, &Bindings{})
	return &Sift{f: f, ev: ev, base: &bind{ev: ev}}
}

// Wants tells whether the filter is true for obj, which is as the API server or
// the cache has it. Of one that it cannot be evaluated for it is not known.
func (s *Sift) Wants(obj map[string]any) bool {
	r := s.ev.eval(s.f.expr, s.base.withItem(nItem, strip(s.f.gvr, obj), 0).withItem(nArgs, s.f.args, 0))
	if s.Over() {
		return false
	}
	if !r.ok() {
		if s.Failed++; s.Problem == "" {
			s.Problem = r.msg
		}
	}
	return r.ok() && r.v == true
}

// Over: the pass cost too much, or its context ended, and answers nothing more.
func (s *Sift) Over() bool { return s.ev.stopped() }
