// Package events is what the page of the events of a cluster shows, without its
// drawing: which events, newest first or as the user sorts them, when they
// were, and what there is to filter them by. internal/native/app draws it.
//
// A Stream is the backend.List of the page's list.Table. The engine has the
// events sorted; what the page filters by is done here, over all of them, off
// the UI goroutine: the timeline has to go through all of them anyway, and a
// range, a text or a group then costs no View of its own.
package events

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
)

// GVR is the kind that the page is of.
const GVR = "core.v1.events"

// Newest is the order in which the page follows what happens.
var Newest = realtime.Sort{ColumnID: lastSeen, Descending: true}

const (
	// pace is the least time between two looks at events that change.
	pace = 200 * time.Millisecond
	// share is how much of the time a Stream looks at them at the most, one part in so
	// many: 100,000 events take longer than what changes among them is worth.
	share = 10
)

// Filter is what the user wants to see. The zero Filter is everything.
type Filter struct {
	HideWarnings, HideNormal bool
	// Kinds of the objects that the events are about, and Reasons; none is all.
	Kinds, Reasons []string
	// Text is a part of the reason, the message or the object, whatever its case.
	Text  string
	Range Range
	// Grouped has one row for the events of a reason about an object: the last
	// one, with the count of them all.
	Grouped bool
}

// Narrow reports whether f hides anything.
func (f Filter) Narrow() bool {
	return f.HideWarnings || f.HideNormal || len(f.Kinds) > 0 || len(f.Reasons) > 0 || strings.TrimSpace(f.Text) != "" || !f.Range.IsZero()
}

// Choice is a value to filter by, and how many events have it.
type Choice struct {
	Value string
	Count int
}

// Answer is what a Stream found. Nobody changes it.
type Answer struct {
	// Total and Warnings are the events that the filter leaves, All those there
	// are.
	Total, Warnings, All int
	// Kinds and Reasons are those of all events, by name (choices).
	Kinds, Reasons []Choice
	// Timeline stays the same one while nothing in it changes.
	Timeline *Timeline

	rows   []row
	win    realtime.WindowResult
	status realtime.Status
	asked  int // the question that it answers
}

// Options of a Stream.
type Options struct {
	// Open is Backend.OpenList of the events of the cluster.
	Open func(ctx context.Context, q backend.Query, changed func()) backend.List
	Post backend.Post
	// Changed runs when anything here may have changed.
	Changed func()
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

// Stream belongs to the UI goroutine, and ends with its ctx.
type Stream struct {
	ctx context.Context
	opt Options

	query  backend.Query
	filter Filter
	// src is nil while the Stream is hidden.
	src  backend.List
	stop context.CancelFunc
	desc *resource.Descriptor

	// asked counts what the user asked for. An Answer to an older question
	// stands until there is a newer one.
	asked int
	out   *Answer
	// looking: a look is under way. news came since it began.
	looking, news bool
	lookedAt      time.Time
	took          time.Duration // the last look
	timer         *time.Timer
	scratch       []int64 // of the look that is under way
}

// Open is the events of a cluster, until ctx ends.
func Open(ctx context.Context, q backend.Query, opt Options) *Stream {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	s := &Stream{ctx: ctx, opt: opt, query: q, out: &Answer{Timeline: newTimeline(nil, opt.Now())}}
	context.AfterFunc(ctx, func() { opt.Post(s.rest) })
	s.Show(true)
	return s
}

// Show says whether anybody sees the page. A hidden one holds no View, and does
// nothing; what it had stays until there is more.
func (s *Stream) Show(shown bool) (changed bool) {
	if shown == (s.src != nil) || s.ctx.Err() != nil {
		return false
	}
	if !shown {
		s.stop()
		s.src = nil
		s.rest()
		return true
	}
	ctx, stop := context.WithCancel(s.ctx)
	s.stop = stop
	s.asked++
	s.src = s.opt.Open(ctx, s.query, s.changed)
	return true
}

func (s *Stream) rest() {
	s.news = false
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

func (s *Stream) changed() {
	if d := s.src.Descriptor(); d != nil && (s.desc == nil || !slices.EqualFunc(d.Columns, s.desc.Columns, func(a, b resource.Column) bool { return a.ColumnID() == b.ColumnID() })) {
		// No event has an owner.
		own := *d
		own.Columns = slices.DeleteFunc(slices.Clone(d.Columns), func(c resource.Column) bool { return c.RenderType == resource.RenderControlledBy })
		s.desc = &own
		s.opt.Changed()
	}
	s.news = true
	s.look()
}

// look goes through the events, now or as soon as the pace allows it.
func (s *Stream) look() {
	if s.src == nil || s.looking || s.ctx.Err() != nil || s.src.Pending() {
		return
	}
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	now := s.opt.Now()
	wait := s.lookedAt.Add(pace).Sub(now)
	if !s.out.reading() {
		wait = max(wait, s.lookedAt.Add(share*s.took).Sub(now))
	}
	if s.out.asked != s.asked || (s.news && s.out.All == 0) {
		wait = 0 // also the first events of all show at once
	} else if !s.news {
		// Only the time goes on.
		wait = s.out.Timeline.To.Sub(now)
	}
	if wait > 0 {
		s.timer = time.AfterFunc(wait, func() { s.opt.Post(s.look) })
		return
	}
	s.looking, s.news, s.lookedAt = true, false, now
	began := time.Now()
	in := question{status: s.src.Status(), sort: s.query.Sort, filter: s.filter, asked: s.asked, now: now, before: s.out.Timeline, scratch: s.scratch}
	in.win = s.src.Window(realtime.WindowRequest{Limit: everything})
	go func() {
		out, scratch := s.shown(in)
		took := time.Since(began)
		s.opt.Post(func() {
			s.looking, s.scratch, s.took = false, scratch, took
			if s.src == nil || s.ctx.Err() != nil {
				return
			}
			if out == nil {
				return // until there is something new
			}
			s.out = out
			s.opt.Changed()
			s.look()
		})
	}()
}

func (s *Stream) shown(in question) (out *Answer, scratch []int64) {
	defer caught.Panic(s.ctx, "sorting the events", nil)
	return in.answer()
}

const everything = 1 << 30

// Filter is what the user asked for last.
func (s *Stream) Filter() Filter { return s.filter }

// SetFilter asks for something else to see. Until there is an answer the Stream
// is Pending.
func (s *Stream) SetFilter(f Filter) {
	s.filter = f
	s.asked++
	s.look()
}

// Answer is what there is to show now. It is never nil.
func (s *Stream) Answer() *Answer { return s.out }

// SetQuery asks the engine for other namespaces or another order. Its Filter is
// not used here.
func (s *Stream) SetQuery(q backend.Query) {
	s.query = q
	s.asked++
	if s.src != nil {
		s.src.SetQuery(q)
		s.look()
	}
}

func (s *Stream) Query() backend.Query { return s.query }

func (s *Stream) Pending() bool { return s.src == nil || s.src.Pending() || s.out.asked != s.asked }

func (s *Stream) Descriptor() *resource.Descriptor { return s.desc }

func (s *Stream) Status() realtime.Status { return s.out.status }

// LoadDetails has nothing to load: events are always read in full.
func (s *Stream) LoadDetails() {}

// Facets offers nothing: the page has the Answer's Kinds and Reasons.
func (s *Stream) Facets([]realtime.FacetRequest, func([]realtime.FacetResult)) {}

func (s *Stream) Keys(offset, limit int) (keys []realtime.ObjectKey, total int, version uint64) {
	rows := s.out.rows[min(offset, len(s.out.rows)):]
	if limit > 0 {
		rows = rows[:min(limit, len(rows))]
	}
	for _, r := range rows {
		keys = append(keys, realtime.ObjectKey{UID: r.uid(), Namespace: r.rec.Namespace, Name: r.rec.Name})
	}
	return keys, len(s.out.rows), s.out.win.Version
}

func (s *Stream) Window(req realtime.WindowRequest) realtime.WindowResult {
	rows := s.out.rows
	w := realtime.WindowResult{Version: s.out.win.Version, Total: len(rows), Offset: req.Offset, Provisional: s.out.win.Provisional}
	for _, a := range req.Anchors {
		if i := place(rows, a.UID, req.Offset+a.Pos); i >= 0 {
			w.AnchorUID, w.Offset = a.UID, max(i-a.Pos, 0)
			break
		}
	}
	rows = rows[min(w.Offset, len(rows)):]
	rows = rows[:min(req.Limit, len(rows))]
	w.Records = make([]*realtime.Record, len(rows))
	for i, r := range rows {
		w.Records[i] = r.record()
	}
	return w
}

// place is where the row with uid is, or -1. It looks around where the row was
// first: most have hardly moved.
func place(rows []row, uid string, near int) int {
	near = min(max(near, 0), len(rows))
	for d := 0; near-d >= 0 || near+d < len(rows); d++ {
		if i := near + d; i < len(rows) && rows[i].uid() == uid {
			return i
		}
		if i := near - d; i >= 0 && i < len(rows) && rows[i].uid() == uid {
			return i
		}
	}
	return -1
}

// Column is how the page shows a column of events: warnings stand out, and the
// room is the message's.
func Column(c *list.Column) {
	switch c.ID {
	case kindOf:
		if c.From = (typeCells{}); !c.Fixed {
			c.Width = 92 // for the word in any font
		}
	case reason:
		c.From = reasonCells{}
	case message:
		c.Grows = true
	}
}

type typeCells struct{}

func (typeCells) Cell(rec *realtime.Record) list.Cell {
	c, _ := rec.Cell(kindOf)
	if c.Str() == warning {
		return list.Cell{Kind: list.Badge, Text: warning, Tone: list.Bad}
	}
	return list.Cell{Text: c.Str(), Tone: list.Neutral}
}

type reasonCells struct{}

func (reasonCells) Cell(rec *realtime.Record) list.Cell {
	c, _ := rec.Cell(reason)
	out := list.Cell{Text: c.Str()}
	if typ, _ := rec.Cell(kindOf); typ.Str() == warning {
		out.Tone = list.Bad
	}
	return out
}

var _ list.Source = (*Stream)(nil)
