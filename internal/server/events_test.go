package server_test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/proto"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// eventsRig is the page of the events in a browser: event-stream.svelte.ts and the
// WindowModel in short.
type eventsRig struct {
	*logsRig
	conn   *websocket.Conn
	rev    int
	query  map[string]any
	rows   map[uint32]*kladosv1.Row
	window *kladosv1.WindowState
	status *kladosv1.ViewStatus
	answer *kladosv1.EventsAnswer
	// sent and size are the rows and bytes of the frames so far.
	sent, size int
}

type fields = map[string]any

func openEvents(t *testing.T, r *logsRig, window fields) *eventsRig {
	t.Helper()
	e := &eventsRig{logsRig: r, rows: map[uint32]*kladosv1.Row{}, query: fields{
		"context": r.c.ID, "sort": "Last seen", "descending": true, "columns": []string{"Type", "Reason", "Object", "Message", "Count"}, "filter": fields{},
	}}
	conn, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d/ws/events", r.port), nil)
	testza.AssertNoError(t, err)
	e.conn = conn
	t.Cleanup(func() { _ = conn.Close() })
	e.ask(fields{}, fields{"window": window, "labels": 10, "shown": true, "zone": 120})
	return e
}

func (e *eventsRig) say(msg fields) { testza.AssertNoError(e.T, e.conn.WriteJSON(msg)) }

// ask changes the query.
func (e *eventsRig) ask(change, also fields) {
	e.rev++
	for k, v := range change {
		e.query[k] = v
	}
	e.query["rev"] = e.rev
	msg := fields{"type": "events", "query": e.query}
	for k, v := range also {
		msg[k] = v
	}
	e.say(msg)
}

func (e *eventsRig) read() {
	_ = e.conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	_, data, err := e.conn.ReadMessage()
	if err != nil {
		e.Fatal(err)
	}
	var f kladosv1.EventsFrame
	testza.AssertNoError(e.T, proto.Unmarshal(data, &f))
	if w := f.GetWindow(); w != nil {
		if e.window.GetQueryRev() != w.GetQueryRev() {
			clear(e.rows)
		}
		for _, id := range w.GetForgetRowIds() {
			delete(e.rows, id)
		}
		for _, row := range w.GetRows() {
			e.rows[row.GetRowId()] = row
		}
		for _, id := range w.GetRowIds() {
			testza.AssertNotNil(e.T, e.rows[id], "a row that was never sent")
		}
		testza.AssertLen(e.T, e.rows, len(w.GetRowIds()))
		e.window, e.sent = w, e.sent+len(w.GetRows())
	}
	if f.GetStatus() != nil {
		e.status = f.GetStatus()
	}
	if f.GetAnswer() != nil {
		e.answer = f.GetAnswer()
	}
	e.size += len(data)
	e.say(fields{"type": "taken"})
}

func (e *eventsRig) until(what string, done func() bool) {
	e.Helper()
	for late := time.Now().Add(30 * time.Second); e.window == nil || e.window.GetQueryRev() != uint32(e.rev) || !done(); e.read() {
		if time.Now().After(late) {
			e.Fatalf("waited in vain for %s: %v rows, %+v", what, e.names(), e.answer)
		}
	}
}

func (e *eventsRig) names() (out []string) {
	for _, id := range e.window.GetRowIds() {
		out = append(out, e.rows[id].GetName())
	}
	return out
}

func (e *eventsRig) live() bool { return e.status.GetState() == kladosv1.SourceState_SOURCE_STATE_LIVE }

func many(n int) (out []uitest.Event) {
	for i := range n {
		ev := uitest.Event{Name: fmt.Sprintf("e%04d", i), Message: fmt.Sprintf("message %d", i), Last: time.Now().Add(-time.Duration(i+10) * time.Second)}
		if i%10 == 0 {
			ev.Type, ev.Reason, ev.Object = "Warning", "BackOff", fmt.Sprintf("Pod/web-%d", i%3)
		}
		out = append(out, ev)
	}
	return out
}

func eventsCluster(t *testing.T, events ...uitest.Event) (*logsRig, *uitest.Events) {
	r := newLogsRig(t, synthetic.Config{Count: map[string]int{synthetic.GVRPods: 1}, Namespaces: 1})
	return r, r.c.WriteEvents(events...)
}

func TestEvents_OnlyWhatIsInViewIsSent(t *testing.T) {
	r, written := eventsCluster(t, many(2000)...)
	e := openEvents(t, r, fields{"offset": 0, "limit": 3})
	e.until("the events", func() bool { return e.live() && e.answer.GetAll() == 2000 })
	testza.AssertEqual(t, []string{"e0000", "e0001", "e0002"}, e.names())
	testza.AssertEqual(t, uint32(2000), e.window.GetTotal())
	testza.AssertEqual(t, uint32(200), e.answer.GetWarnings())
	testza.AssertEqual(t, "BackOff", e.answer.GetReasons()[0].GetValue())
	testza.AssertEqual(t, uint32(200), e.answer.GetReasons()[0].GetCount())
	testza.AssertTrue(t, len(e.answer.GetTimeline().GetTicks()) > 1)

	// One that is not in view changes the counts alone.
	sent := e.sent
	written.Put(uitest.Event{Name: "old", Reason: "Old", Last: time.Now().Add(-time.Hour)})
	e.until("the count", func() bool { return e.answer.GetAll() == 2001 })
	testza.AssertEqual(t, sent, e.sent)
	testza.AssertTrue(t, e.size < 40_000, "bytes", e.size)

	// All of them are looked through, and not the newest alone.
	e.ask(fields{"filter": fields{"text": "MESSAGE 1990", "kinds": []string{"Pod"}}}, fields{"window": fields{"offset": 0, "limit": 3}})
	e.until("the search", func() bool { return true })
	testza.AssertEqual(t, []string{"e1990"}, e.names())
	testza.AssertEqual(t, []uint32{1, 1, 2001}, []uint32{e.answer.GetTotal(), e.answer.GetWarnings(), e.answer.GetAll()})

	e.ask(fields{"filter": fields{"grouped": true, "hideNormal": true}, "sort": "Object", "descending": false}, nil)
	e.until("the groups", func() bool { return true })
	testza.AssertEqual(t, uint32(3), e.window.GetTotal())
	testza.AssertEqual(t, uint32(200), e.answer.GetTotal())
	testza.AssertEqual(t, "Pod/web-0", e.rows[e.window.GetRowIds()[0]].GetCells()[2].GetS())

	from := time.Now().Add(-100 * time.Second)
	e.ask(fields{"filter": fields{"from": from.UnixMilli(), "to": from.Add(30 * time.Second).UnixMilli()}, "sort": "Last seen", "descending": true}, nil)
	e.until("a range", func() bool { return true })
	testza.AssertInRange(t, int(e.answer.GetTotal()), 28, 31)
}

func TestEvents_ARowStaysInItsPlace(t *testing.T) {
	r, written := eventsCluster(t, many(50)...)
	e := openEvents(t, r, fields{"offset": 0, "limit": 5})
	e.until("the events", func() bool { return e.live() && e.answer.GetAll() == 50 })
	uid := "uid-of-e0021"
	e.say(fields{"type": "events", "window": fields{"offset": 20, "limit": 5, "anchorUid": uid, "anchorIndex": 21}})
	e.until("the window", func() bool { return e.window.GetOffset() == 20 })
	written.Put(uitest.Event{Name: "new-1"}, uitest.Event{Name: "new-2"})
	e.until("both", func() bool { return e.answer.GetAll() == 52 })
	testza.AssertEqual(t, uint32(22), e.window.GetOffset())
	testza.AssertEqual(t, []string{"e0020", "e0021", "e0022", "e0023", "e0024"}, e.names())
	testza.AssertEqual(t, uid, e.rows[e.window.GetAnchorRowId()].GetUid())
	// If it goes, the next one holds its place.
	written.Forget("e0021")
	e.until("one less", func() bool { return e.answer.GetAll() == 51 })
	testza.AssertEqual(t, []string{"e0019", "e0020", "e0022", "e0023", "e0024"}, e.names())
}

// Summer time begins while the page is open.
func TestEvents_TheTimesAreThoseOfTheBrowsersClock(t *testing.T) {
	r, _ := eventsCluster(t, many(20)...)
	e := openEvents(t, r, fields{"offset": 0, "limit": 5})
	by := func(minutes int) func() bool {
		return func() bool {
			tl := e.answer.GetTimeline()
			for _, tick := range tl.GetTicks() {
				at := time.UnixMilli(int64(tl.GetFrom() + tick.GetAt()*tl.GetStep())).In(time.FixedZone("", minutes*60))
				if !strings.HasSuffix(tick.GetLabel(), at.Format("15:04")) {
					return false
				}
			}
			return e.live() && len(tl.GetTicks()) > 1
		}
	}
	e.until("the times by its clock", by(120))
	e.say(fields{"type": "events", "zone": 180})
	e.until("the times by its new clock", by(180))
}

func TestEvents_ThatNobodyMayRead(t *testing.T) {
	r := newLogsRig(t, synthetic.Config{Count: map[string]int{synthetic.GVRPods: 1}, Namespaces: 1})
	r.c.API.Forbid(synthetic.GVREvents, true)
	e := openEvents(t, r, fields{"offset": 0, "limit": 5})
	e.until("why", func() bool { return e.status.GetState() == kladosv1.SourceState_SOURCE_STATE_FORBIDDEN })
	testza.AssertEqual(t, uint32(0), e.window.GetTotal())
}

func TestEvents_APageThatIsNotOnScreenAndOneThatIsGoneHoldNothing(t *testing.T) {
	r, written := eventsCluster(t, many(200)...)
	was := runtime.MemProfileRate
	runtime.MemProfileRate = 1
	t.Cleanup(func() { runtime.MemProfileRate = was })
	e := openEvents(t, r, fields{"offset": 0, "limit": 5})
	e.until("the events", func() bool { return e.live() && e.answer.GetAll() == 200 })

	e.say(fields{"type": "events", "shown": false})
	written.Put(uitest.Event{Name: "unseen"})
	e.say(fields{"type": "events", "shown": true})
	e.until("the event that came meanwhile", func() bool { return e.answer.GetAll() == 201 })

	testza.AssertTrue(t, held("events.Open") > 0, "the test sees a Stream that lives")
	testza.AssertTrue(t, running("serveEvents"))
	testza.AssertNoError(t, e.conn.Close())
	testenv.Eventually(t, "the end of its goroutines", func() bool { return !running("serveEvents") })
	testenv.Eventually(t, "the end of its Stream", func() bool { return held("events.Open") == 0 })
}

// held is how many objects live that a function made itself.
func held(in string) (n int64) {
	runtime.GC()
	runtime.GC()
	records := make([]runtime.MemProfileRecord, 1<<20)
	count, _ := runtime.MemProfile(records, false)
	for _, rec := range records[:count] {
		frames := runtime.CallersFrames(rec.Stack())
		f, more := frames.Next()
		for more && strings.HasPrefix(f.Function, "runtime.") {
			f, more = frames.Next()
		}
		if strings.HasSuffix(f.Function, in) {
			n += rec.InUseObjects()
		}
	}
	return n
}

func running(in string) bool {
	buf := make([]byte, 16<<20)
	return strings.Contains(string(buf[:runtime.Stack(buf, true)]), in)
}
