package session_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// What the credit of a slow window is shared by: every class of data, and
// every subscription in a class, is served in turn. Each test keeps one
// subscription busier than the acks and counts the messages it gets before
// another one's first.

// big is a model that takes most of slowCredit.
var big = []byte(`"` + strings.Repeat("x", 18_000) + `"`)

const slowCredit = 20_000

func ackMsg(seq uint64) *kladosv1.ClientMessage {
	return &kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Ack{Ack: &kladosv1.Ack{AppliedSeq: seq}}}
}

// drain acks everything until every subscription has settled: until done
// says so of what arrived.
func (c *client) drain(done func(*kladosv1.ServerMessage) bool) (seq uint64) {
	c.t.Helper()
	for {
		m := c.next()
		seq = m.GetSeq()
		c.send(ackMsg(seq))
		if done(m) {
			return seq
		}
	}
}

// waitsAtMost acks one message at a time, changing the busy subscription
// before every ack, until want arrives. pause leaves the change a flush of
// its own, so every ack comes with two flushes.
func (c *client) waitsAtMost(limit int, first *kladosv1.ServerMessage, busy func(), pause time.Duration, want func(*kladosv1.ServerMessage) bool) {
	c.t.Helper()
	next := first
	for n := range limit + 1 {
		if want(next) {
			return
		}
		if n == limit {
			c.t.Fatalf("%d messages of others went out first", limit)
		}
		busy()
		time.Sleep(pause)
		c.send(ackMsg(next.GetSeq()))
		next = c.next()
	}
}

func isPanel(id uint32) func(*kladosv1.ServerMessage) bool {
	return func(m *kladosv1.ServerMessage) bool { return m.GetPanelState().GetPanelId() == id }
}

func TestABusyPanelDoesNotStarveAnother(t *testing.T) {
	panels := realtimetest.NewPanels()
	c := dialWS(t, realtime.Backend{Panels: panels}, testConfig())
	c.hello(slowCredit)
	c.send(openPanel(1, "busy", "t"))
	c.send(openPanel(2, "quiet", "t"))
	c.drain(isPanel(2))
	busy := func() { panels.Publish(panelKey("busy", "t"), realtime.PanelLive, "", big) }
	busy()
	panels.Publish(panelKey("quiet", "t"), realtime.PanelLive, "", big)
	c.waitsAtMost(2, c.next(), busy, 0, isPanel(2))
}

func TestABusyPanelDoesNotStarveViews(t *testing.T) {
	// Flushes that send nothing before the busy time starts must not matter.
	for extra := range 6 {
		t.Run(fmt.Sprint(extra), func(t *testing.T) {
			panels := realtimetest.NewPanels()
			views := realtimetest.NewViews()
			c := dialWS(t, realtime.Backend{Panels: panels, Views: views}, testConfig())
			c.hello(slowCredit)
			c.send(openPanel(1, "busy", "t"))
			c.send(openView(7, "g", 0, 100))
			seq := c.drain(func(m *kladosv1.ServerMessage) bool { return m.GetWindowState() != nil })
			for range extra {
				c.send(ackMsg(seq))
			}
			busy := func() { panels.Publish(panelKey("busy", "t"), realtime.PanelLive, "", big) }
			busy()
			var first *kladosv1.ServerMessage
			for first = c.next(); first.GetPanelState() == nil; first = c.next() {
			}
			// About 5 KB of changed rows: more than the credit left.
			recs := make([]*realtime.Record, 100)
			for i := range recs {
				recs[i] = realtimetest.Rec(fmt.Sprintf("uid-%04d", i), strings.Repeat("n", 40), int64(i), uint64(i+1))
			}
			views.View("g").Set(recs...)
			c.waitsAtMost(6, first, busy, 3*testConfig().Tick, func(m *kladosv1.ServerMessage) bool { return m.GetWindowState() != nil })
		})
	}
}

func TestABusyObjectWatchDoesNotStarveAnother(t *testing.T) {
	objects := &liveObjects{objects: map[string]*liveObject{}}
	c := dialWS(t, realtime.Backend{Objects: objects}, testConfig())
	c.hello(slowCredit)
	v := uint64(0)
	set := func(name string) {
		v++
		rec := realtimetest.Rec("uid-"+name, name, 1, v)
		rec.Object = realtime.Plain(big)
		objects.get(name).set(rec)
	}
	set("busy")
	set("quiet")
	watch := func(id uint32, name string) {
		c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{
			WatchId: id, Context: "c", Gvr: "core.v1.pods", Namespace: "ns", Name: name, IncludeObject: true,
		}}})
	}
	quiet := func(m *kladosv1.ServerMessage) bool { return m.GetObjectState().GetWatchId() == 2 }
	watch(1, "busy")
	watch(2, "quiet")
	c.drain(quiet)
	set("busy")
	set("quiet")
	c.waitsAtMost(2, c.next(), func() { set("busy") }, 0, quiet)
}

func TestABusyObjectStreamDoesNotStarveAnother(t *testing.T) {
	streams := &endlessStreams{}
	c := dialWS(t, realtime.Backend{ObjectStreams: streams}, testConfig())
	c.hello(slowCredit)
	open := func(id uint32) {
		c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObjects{WatchObjects: &kladosv1.WatchObjects{
			StreamId: id, Plugin: "p", Context: "c", Gvr: "core.v1.pods",
		}}})
	}
	open(1)
	open(2)
	got := map[uint32]int{}
	for range 10 {
		m := c.next()
		got[m.GetObjectEvents().GetStreamId()]++
		c.send(ackMsg(m.GetSeq()))
	}
	testza.AssertTrue(t, got[1] >= 4 && got[2] >= 4, "messages per stream: %v", got)
}

// liveObjects is a realtime.Objects whose objects the test changes.
type liveObjects struct {
	mu      sync.Mutex
	objects map[string]*liveObject
}

func (o *liveObjects) get(name string) *liveObject {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.objects[name] == nil {
		o.objects[name] = &liveObject{}
	}
	return o.objects[name]
}

func (o *liveObjects) Watch(_ context.Context, ref realtime.ObjectRef, _ realtime.Fidelity, _ []string) (realtime.ObjectWatch, func(), error) {
	return o.get(ref.Name), func() {}, nil
}

type liveObject struct {
	mu  sync.Mutex
	rec *realtime.Record
	fn  func()
}

func (o *liveObject) set(rec *realtime.Record) {
	o.mu.Lock()
	o.rec = rec
	fn := o.fn
	o.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (o *liveObject) Current() (*realtime.Record, realtime.Status) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.rec, realtime.Status{State: realtime.StateLive}
}

func (o *liveObject) Subscribe(fn func()) func() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.fn = fn
	return func() {}
}

// endlessStreams always have one more big event.
type endlessStreams struct{}

func (endlessStreams) Open(context.Context, string, realtime.SourceKey, func()) (realtime.ObjectStream, error) {
	return endlessStream{}, nil
}

type endlessStream struct{}

func (endlessStream) Next(int) ([]realtime.ObjectEvent, bool, error) {
	return []realtime.ObjectEvent{{Type: realtime.ObjectModified, UID: "u", Name: "n", Object: big, Fidelity: realtime.FidelityFull}}, false, nil
}

func (endlessStream) Close() {}

// Everything in the window is busy at once (two panels, an object, an endless
// stream, a topic, a view), each message taking most of the credit, and acks
// and flushes interleave at random: nobody waits longer than the others need
// for a turn each, with room for the two flushes an ack can meet.
func TestEveryoneBusyEveryoneIsServed(t *testing.T) {
	for seed := range uint64(2) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rnd := rand.New(rand.NewPCG(seed, 1))
			panels, views, topics := realtimetest.NewPanels(), realtimetest.NewViews(), realtimetest.NewTopics()
			objects := &liveObjects{objects: map[string]*liveObject{}}
			c := dialWS(t, realtime.Backend{Panels: panels, Views: views, Objects: objects, ObjectStreams: &endlessStreams{}, Topics: topics}, testConfig())
			c.hello(slowCredit)
			version := uint64(0)
			busy := func() {
				version++
				for _, p := range []string{"one", "two"} {
					panels.Publish(panelKey(p, "t"), realtime.PanelLive, "", []byte(`"`+strings.Repeat("x", 1000+rnd.IntN(18_000))+`"`))
				}
				rec := realtimetest.Rec("uid-o", "o", 1, version)
				rec.Object = realtime.Plain(big)
				objects.get("o").set(rec)
				recs := make([]*realtime.Record, 100)
				for i := range recs {
					recs[i] = realtimetest.Rec(fmt.Sprintf("uid-%04d", i), strings.Repeat("n", 40), int64(i), version<<8+uint64(i))
				}
				views.View("g").Set(recs...)
				topics.Publish("t", []byte(`"`+strings.Repeat("y", 6000)+`"`))
			}
			c.send(openPanel(1, "one", "t"))
			c.send(openPanel(2, "two", "t"))
			c.send(openView(7, "g", 0, 100))
			c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_SubscribeTopics{SubscribeTopics: &kladosv1.SubscribeTopics{SubId: 5, Topics: []string{"t"}}}})
			c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{WatchId: 3, Context: "c", Gvr: "core.v1.pods", Namespace: "ns", Name: "o", IncludeObject: true}}})
			c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObjects{WatchObjects: &kladosv1.WatchObjects{StreamId: 4, Plugin: "p", Context: "c", Gvr: "core.v1.pods"}}})
			who := func(m *kladosv1.ServerMessage) string {
				switch {
				case m.GetPanelState() != nil:
					return fmt.Sprint("panel", m.GetPanelState().GetPanelId())
				case m.GetWindowState() != nil:
					return "view"
				case m.GetObjectState() != nil:
					return "object"
				case m.GetTopicEvents() != nil:
					return "topic"
				case m.GetObjectEvents() != nil:
					return "stream"
				}
				return ""
			}
			all := []string{"panel1", "panel2", "view", "object", "topic", "stream"}
			last, worst := map[string]int{}, map[string]int{}
			for n := 0; n < 250; {
				busy()
				if rnd.IntN(2) == 0 {
					time.Sleep(time.Duration(rnd.IntN(3)) * testConfig().Tick)
				}
				m := c.next()
				if m.GetSeq() > 0 {
					c.send(ackMsg(m.GetSeq()))
				}
				w := who(m)
				if w == "" {
					continue
				}
				n++
				last[w] = n
				if n > 30 {
					for _, x := range all {
						worst[x] = max(worst[x], n-last[x])
					}
				}
			}
			for x, n := range worst {
				if n > 24 {
					t.Errorf("%s waited for %d messages of others", x, n)
				}
			}
		})
	}
}
