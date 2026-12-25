package events

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/uitest/loop"
)

var columns = realtime.NewColumnSet(1, []string{"Type", "Namespace", "Reason", "Object", "Message", "Count", "First seen", "Last seen", "Source"})

// event is one of web-1, written a while before noon.
type event struct {
	uid, typ, reason, object, message string
	count                             int64
	first, last                       time.Duration
}

func (e event) record() *realtime.Record {
	at := func(d time.Duration) realtime.Cell { return realtime.TimeCell(noon.Add(-d)) }
	return &realtime.Record{UID: e.uid, Namespace: "default", Name: "event-" + e.uid, Columns: columns, Version: realtime.NextVersion(), Cells: []realtime.Cell{
		realtime.StringCell(cmp.Or(e.typ, "Normal")), realtime.StringCell("default"), realtime.StringCell(cmp.Or(e.reason, "Pulled")), realtime.StringCell(cmp.Or(e.object, "Pod/web-1")),
		realtime.StringCell(e.message), realtime.IntCell(max(e.count, 1)), at(max(e.first, e.last)), at(e.last), realtime.StringCell("kubelet"),
	}}
}

// engine is the list of a cluster with these events, the newest first.
type engine struct {
	loop    *loop.Loop
	now     time.Time
	recs    []*realtime.Record
	status  realtime.Status
	version uint64
	opened  int
	lists   []*fakeList
}

type fakeList struct {
	backend.List
	e       *engine
	ctx     context.Context
	q       backend.Query
	changed func()
	pending bool
}

func (l *fakeList) Pending() bool            { return l.pending }
func (l *fakeList) SetQuery(q backend.Query) { l.q = q }
func (l *fakeList) Status() realtime.Status  { return l.e.status }
func (l *fakeList) Descriptor() *resource.Descriptor {
	return &resource.Descriptor{Columns: []resource.Column{{Name: "Reason"}, resource.ControlledByColumn}}
}

func (l *fakeList) Window(req realtime.WindowRequest) realtime.WindowResult {
	return realtime.WindowResult{Version: l.e.version, Total: len(l.e.recs), Records: slices.Clone(l.e.recs)}
}

func (e *engine) set(events ...event) {
	e.recs = nil
	for _, ev := range events {
		e.recs = append(e.recs, ev.record())
	}
	e.version++
	for _, l := range e.lists {
		if l.ctx.Err() == nil {
			e.loop.Post(l.changed)
		}
	}
}

func openStream(t *testing.T, events ...event) (*Stream, *engine) {
	e := &engine{loop: loop.New(), now: noon, status: realtime.Status{State: realtime.StateLive}}
	s := Open(t.Context(), backend.Query{Sort: Newest}, Options{
		Open: func(ctx context.Context, q backend.Query, changed func()) backend.List {
			l := &fakeList{e: e, ctx: ctx, q: q, changed: changed}
			e.opened++
			e.lists = append(e.lists, l)
			e.loop.Post(changed)
			return l
		},
		Post: e.loop.Post, Changed: func() {}, Now: func() time.Time { return e.now },
	})
	e.set(events...)
	e.answered(t, s)
	return s, e
}

// answered waits until s has taken in all there is.
func (e *engine) answered(t *testing.T, s *Stream) {
	t.Helper()
	e.loop.Until(t, "an answer", func() bool {
		e.now = e.now.Add(pace)
		s.look()
		return !s.Pending() && !s.looking && !s.news
	})
}

func uids(s *Stream) (out []string) {
	keys, _, _ := s.Keys(0, 0)
	for _, k := range keys {
		out = append(out, k.UID)
	}
	return out
}

var some = []event{
	{uid: "a", typ: "Warning", reason: "BackOff", object: "Pod/web-1", message: "Back-off restarting failed container", last: time.Minute, count: 5, first: 40 * time.Minute},
	{uid: "b", reason: "Pulled", object: "Pod/web-1", message: "Container image already present", last: 2 * time.Minute, count: 5},
	{uid: "c", typ: "Warning", reason: "NodeNotReady", object: "Node/worker-1", message: "Node is not ready", last: 10 * time.Minute},
	{uid: "d", reason: "ScalingReplicaSet", object: "Deployment/web", message: "Scaled up replica set web-5d", last: 20 * time.Minute},
	{uid: "e", typ: "Warning", reason: "BackOff", object: "Pod/web-1", message: "Back-off pulling image", last: 30 * time.Minute, count: 2, first: 50 * time.Minute},
}

func TestStream_Filters(t *testing.T) {
	s, e := openStream(t, some...)
	testza.AssertEqual(t, []string{"a", "b", "c", "d", "e"}, uids(s))
	testza.AssertEqual(t, []Choice{{"Deployment", 1}, {"Node", 1}, {"Pod", 3}}, s.Answer().Kinds)
	testza.AssertEqual(t, []Choice{{"BackOff", 2}, {"NodeNotReady", 1}, {"Pulled", 1}, {"ScalingReplicaSet", 1}}, s.Answer().Reasons)
	last := func(d time.Duration) Range { return Range{From: noon.Add(-d), To: noon} }
	for _, tt := range []struct {
		name   string
		filter Filter
		want   []string
		warns  int
	}{
		{"warnings", Filter{HideNormal: true}, []string{"a", "c", "e"}, 3},
		{"neither", Filter{HideNormal: true, HideWarnings: true}, nil, 0},
		{"kinds", Filter{Kinds: []string{"Node", "Deployment"}}, []string{"c", "d"}, 1},
		{"reasons", Filter{Reasons: []string{"BackOff"}}, []string{"a", "e"}, 2},
		{"a text of the message", Filter{Text: " IMAGE "}, []string{"b", "e"}, 1},
		{"a text of the object", Filter{Text: "worker"}, []string{"c"}, 1},
		{"a text of the reason", Filter{Text: "scaling"}, []string{"d"}, 0},
		{"a range", Filter{Range: last(15 * time.Minute)}, []string{"a", "b", "c"}, 2},
		{"all of them", Filter{HideNormal: true, Kinds: []string{"Pod"}, Range: last(15 * time.Minute), Text: "restarting"}, []string{"a"}, 1},
	} {
		s.SetFilter(tt.filter)
		testza.AssertTrue(t, s.Pending(), tt.name)
		e.answered(t, s)
		testza.AssertEqual(t, tt.want, uids(s), tt.name)
		testza.AssertEqual(t, len(tt.want), s.Answer().Total, tt.name)
		testza.AssertEqual(t, tt.warns, s.Answer().Warnings, tt.name)
		testza.AssertEqual(t, 5, s.Answer().All, tt.name)
		testza.AssertTrue(t, s.Filter().Narrow(), tt.name)
	}
}

func TestStream_Groups(t *testing.T) {
	s, e := openStream(t, some...)
	s.SetFilter(Filter{Grouped: true})
	testza.AssertFalse(t, s.Filter().Narrow())
	e.answered(t, s)
	w := s.Window(realtime.WindowRequest{Limit: 10})
	testza.AssertEqual(t, 4, w.Total)
	testza.AssertEqual(t, 5, s.Answer().Total, "it counts events")
	g := w.Records[0]
	cell := func(id string) realtime.Cell { c, _ := g.Cell(id); return c }
	testza.AssertEqual(t, "event-a", g.Name, "the last one is what opens")
	testza.AssertEqual(t, int64(7), cell("Count").Int())
	testza.AssertTrue(t, cell("First seen").Time().Equal(noon.Add(-50*time.Minute)))
	testza.AssertTrue(t, cell("Last seen").Time().Equal(noon.Add(-time.Minute)))
	again := s.Window(realtime.WindowRequest{Limit: 1, Anchors: []realtime.Anchor{{UID: g.UID}}})
	testza.AssertEqual(t, g.UID, again.AnchorUID)
	c, _ := s.src.Window(realtime.WindowRequest{}).Records[0].Cell("Count")
	testza.AssertEqual(t, int64(5), c.Int(), "the Records are shared")
}

func TestStream_GroupsAreSortedByWhatTheyShow(t *testing.T) {
	s, e := openStream(t, some...)
	about := func() (out []string) {
		for _, rec := range s.Window(realtime.WindowRequest{Limit: 10}).Records {
			c, _ := rec.Cell(reason)
			out = append(out, c.Str())
		}
		return out
	}
	// The fake engine has them by last seen, whatever is asked: only the groups are sorted here.
	for _, tt := range []struct {
		by   realtime.Sort
		want []string
	}{
		{realtime.Sort{ColumnID: count, Descending: true}, []string{"BackOff", "Pulled", "NodeNotReady", "ScalingReplicaSet"}},
		{realtime.Sort{ColumnID: count}, []string{"NodeNotReady", "ScalingReplicaSet", "Pulled", "BackOff"}},
		{realtime.Sort{ColumnID: firstSeen}, []string{"BackOff", "ScalingReplicaSet", "NodeNotReady", "Pulled"}},
		{realtime.Sort{ColumnID: lastSeen}, []string{"ScalingReplicaSet", "NodeNotReady", "Pulled", "BackOff"}},
		{realtime.Sort{ColumnID: kindOf, Descending: true}, []string{"BackOff", "NodeNotReady", "Pulled", "ScalingReplicaSet"}},
	} {
		s.SetQuery(backend.Query{Sort: tt.by})
		s.SetFilter(Filter{Grouped: true})
		e.answered(t, s)
		testza.AssertEqual(t, tt.want, about(), tt.by.ColumnID, tt.by.Descending)
	}
}

func TestStream_FindsATextOfAnyLanguage(t *testing.T) {
	s, e := openStream(t, event{uid: "a", message: "Kļūda: Ошибка чтения"}, event{uid: "b", message: "Read error"})
	for text, want := range map[string][]string{"ошибка": {"a"}, "KĻŪDA": {"a"}, "ERROR": {"b"}} {
		s.SetFilter(Filter{Text: text})
		e.answered(t, s)
		testza.AssertEqual(t, want, uids(s), text)
	}
}

func TestStream_HoldsAnchorsWhileEventsCome(t *testing.T) {
	s, e := openStream(t, some...)
	w := s.Window(realtime.WindowRequest{Offset: 1, Limit: 2, Anchors: []realtime.Anchor{{UID: "gone", Pos: 0}, {UID: "c", Pos: 1}}})
	testza.AssertEqual(t, "c", w.AnchorUID)
	testza.AssertEqual(t, 1, w.Offset)
	e.set(append([]event{{uid: "x"}, {uid: "y"}, {uid: "z"}}, some...)...)
	e.answered(t, s)
	w = s.Window(realtime.WindowRequest{Offset: 1, Limit: 2, Anchors: []realtime.Anchor{{UID: "c", Pos: 1}}})
	testza.AssertEqual(t, 4, w.Offset)
	testza.AssertEqual(t, "c", w.Records[1].UID)
	testza.AssertEqual(t, 8, w.Total)
	testza.AssertLen(t, s.Window(realtime.WindowRequest{Offset: 100, Limit: 5}).Records, 0)
}

func TestStream_ItsTimelineIsOfTheFilterButForTheRange(t *testing.T) {
	s, e := openStream(t, some...)
	tl := s.Answer().Timeline
	testza.AssertEqual(t, 1, tl.Most)
	warns, normal := tl.Count(Range{From: tl.From, To: tl.To})
	testza.AssertEqual(t, []int{3, 2}, []int{warns, normal})

	s.SetFilter(Filter{Range: Range{From: noon.Add(-15 * time.Minute), To: noon}})
	e.answered(t, s)
	testza.AssertTrue(t, tl == s.Answer().Timeline, "nothing to draw again")

	s.SetFilter(Filter{Reasons: []string{"BackOff"}})
	e.answered(t, s)
	tl = s.Answer().Timeline
	warns, normal = tl.Count(Range{From: tl.From, To: tl.To})
	testza.AssertEqual(t, []int{2, 0}, []int{warns, normal})
	testza.AssertEqual(t, 1, tl.Bins[tl.at(noon.Add(-10*time.Minute).UnixNano())].All)
}

func TestStream_HiddenHoldsNothing(t *testing.T) {
	s, e := openStream(t, some...)
	testza.AssertTrue(t, s.Show(false))
	testza.AssertFalse(t, s.Show(false))
	testza.AssertNotNil(t, e.lists[0].ctx.Err())
	testza.AssertNil(t, s.timer)
	testza.AssertEqual(t, 5, len(uids(s)), "what there was stays")

	s.SetFilter(Filter{HideNormal: true})
	s.SetQuery(backend.Query{Namespaces: []string{"default"}, Sort: Newest})
	testza.AssertEqual(t, 1, e.opened)

	testza.AssertTrue(t, s.Show(true))
	testza.AssertTrue(t, s.Pending())
	testza.AssertEqual(t, []string{"default"}, e.lists[1].q.Namespaces)
	e.answered(t, s)
	testza.AssertEqual(t, []string{"a", "c", "e"}, uids(s))
}

func TestStream_WaitsForTheEngine(t *testing.T) {
	s, e := openStream(t, some...)
	e.lists[0].pending = true
	s.SetQuery(backend.Query{Sort: realtime.Sort{ColumnID: "Reason"}})
	e.loop.Drain()
	testza.AssertTrue(t, s.Pending())
	testza.AssertEqual(t, 5, len(uids(s)))
	e.lists[0].pending = false
	e.set(some[0])
	e.answered(t, s)
	testza.AssertEqual(t, []string{"a"}, uids(s))
}

func TestStream_AtRestItWakesForTheNextStepOnly(t *testing.T) {
	s, e := openStream(t, some...)
	testza.AssertNotNil(t, s.timer)
	tl, out := s.Answer().Timeline, s.Answer()
	s.look()
	testza.AssertFalse(t, s.looking)
	testza.AssertTrue(t, out == s.Answer())
	e.now = tl.To
	s.look()
	testza.AssertTrue(t, s.looking)
	e.answered(t, s)
	testza.AssertTrue(t, s.Answer().Timeline.To.After(tl.To))
}

func TestStream_LooksForATenthOfTheTimeAtTheMost(t *testing.T) {
	s, e := openStream(t, some...)
	s.took = 60 * time.Millisecond
	news := func(after time.Duration) bool {
		e.now = s.lookedAt.Add(after)
		e.set(some...)
		e.loop.Drain()
		return s.looking
	}
	testza.AssertFalse(t, news(500*time.Millisecond))
	testza.AssertTrue(t, news(600*time.Millisecond))
	e.answered(t, s)
	s.took = time.Minute
	s.SetFilter(Filter{HideNormal: true})
	testza.AssertTrue(t, s.looking, "what the user asks for waits for nothing")
}

func TestStream_TheFirstEventsShowAtOnce(t *testing.T) {
	s, e := openStream(t)
	testza.AssertEqual(t, 0, s.Answer().All)
	e.now = s.lookedAt
	e.set(some...)
	e.loop.Until(t, "the events", func() bool { return s.Answer().All == len(some) })
	testza.AssertTrue(t, e.now.Equal(s.lookedAt), "no time went by")
}

func TestStream_NoEventHasAnOwner(t *testing.T) {
	s, _ := openStream(t)
	testza.AssertLen(t, s.Descriptor().Columns, 1)
}

func BenchmarkAnswer(b *testing.B) {
	recs := make([]*realtime.Record, 50_000)
	for i := range recs {
		recs[i] = event{uid: fmt.Sprintf("%036d", i), typ: []string{"Warning", "Normal", "Normal"}[i%3], reason: []string{"BackOff", "Pulled", "Created", "Started"}[i%4], object: fmt.Sprintf("Pod/pod-%07d", i%10_000),
			message: "Back-off restarting failed container app in pod with a name that is as long as they are", last: time.Duration(i) * 70 * time.Millisecond}.record()
	}
	for name, f := range map[string]Filter{"all": {}, "text": {Text: "as they are not"}, "grouped": {Grouped: true}} {
		b.Run(name, func(b *testing.B) {
			var scratch []int64
			for range b.N {
				_, scratch = question{win: realtime.WindowResult{Version: 1, Records: recs}, filter: f, now: noon, scratch: scratch}.answer()
			}
		})
	}
}

func TestPicker(t *testing.T) {
	known := []Choice{{"Node", 1}, {"Pod", 30}, {"Service", 2}}
	p := OpenPicker([]string{"Pod", "Job"})
	testza.AssertEqual(t, []Pick{{"", 0, false}, {"Pod", 30, true}, {"Job", 0, true}, {"Node", 1, false}, {"Service", 2, false}}, p.Rows(known, []string{"Pod", "Job"}))
	testza.AssertEqual(t, []Pick{{"", 0, true}, {"Pod", 30, false}, {"Job", 0, false}, {"Node", 1, false}, {"Service", 2, false}}, p.Rows(known, nil), "no row moves")
	p.Filter = "SER"
	testza.AssertEqual(t, []Pick{{"Service", 2, false}}, p.Rows(known, nil))

	testza.AssertEqual(t, []string{"Pod", "Node"}, Toggle([]string{"Pod"}, "Node"))
	testza.AssertEqual(t, []string{"Node"}, Toggle([]string{"Pod", "Node"}, "Pod"))
	testza.AssertNil(t, Toggle([]string{"Pod"}, ""))
}

// Whoever may write events can make up any number of reasons, of any length.
func TestStream_OffersNoMoreThanAUserCanChooseFrom(t *testing.T) {
	made := []event{{uid: "long", reason: strings.Repeat("x", 100_000)}, {uid: "seldom", reason: "Zzz"}, {uid: "often-1", reason: "Often"}, {uid: "often-2", reason: "Often"}}
	for i := range 5000 {
		made = append(made, event{uid: fmt.Sprint("made-", i), reason: fmt.Sprint("Made", i), object: fmt.Sprintf("Kind%d/x", i)})
	}
	s, e := openStream(t, made...)
	s.SetFilter(Filter{Reasons: []string{"Zzz"}})
	e.answered(t, s)
	a, size := s.Answer(), 0
	for _, c := range a.Reasons {
		size += len(c.Value)
	}
	testza.AssertTrue(t, len(a.Reasons) <= 501 && len(a.Kinds) <= 501, len(a.Reasons), len(a.Kinds))
	testza.AssertTrue(t, size < 50_000, size)
	testza.AssertContains(t, a.Reasons, Choice{"Often", 2})
	testza.AssertContains(t, a.Reasons, Choice{"Zzz", 1}, "what is chosen has its count")
	testza.AssertTrue(t, slices.IsSortedFunc(a.Reasons, func(a, b Choice) int { return cmp.Compare(a.Value, b.Value) }))
	testza.AssertEqual(t, len(made), a.All)
}
