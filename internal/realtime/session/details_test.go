package session_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/session"
)

func loadDetails(id uint32) *kladosv1.ClientMessage {
	return &kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_LoadDetails{LoadDetails: &kladosv1.LoadDetails{ViewId: id}}}
}

func details(st realtime.SourceState, d realtime.Details) realtime.Status {
	return realtime.Status{State: st, Details: d}
}

func TestWelcomeAnnouncesLoadDetails(t *testing.T) {
	c := dial(t, realtime.Backend{}, testConfig())
	testza.AssertTrue(t, slices.Contains(c.hello(0).GetFeatures(), session.FeatureLoadDetails))
	testza.AssertEqual(t, "load_details", session.FeatureLoadDetails)
}

func TestViewStatusCarriesDetails(t *testing.T) {
	views := realtimetest.NewViews()
	view := views.View("pods")
	view.Set(recs(3, 1)...)
	view.SetStatus(details(realtime.StateLive, realtime.Details{Pending: 7, Loaded: 3, OnDemand: true, State: realtime.StateError, Message: "list refused"}))
	c := dial(t, realtime.Backend{Views: views}, testConfig())
	c.hello(0)
	c.send(openView(1, "pods", 0, 10))
	testza.AssertNotNil(t, c.next().GetWindowState())
	st := c.next().GetViewStatus()
	testza.AssertEqual(t, kladosv1.SourceState_SOURCE_STATE_LIVE, st.GetState())
	testza.AssertEqual(t, uint32(7), st.GetDetailsPending())
	testza.AssertEqual(t, uint32(3), st.GetDetailsLoaded())
	testza.AssertTrue(t, st.GetDetailsOnDemand())
	testza.AssertEqual(t, kladosv1.SourceState_SOURCE_STATE_ERROR, st.GetDetailsState())
	testza.AssertEqual(t, "list refused", st.GetDetailsMessage())
}

// A metadata-only Record's row says so; full rows leave the field unset. The
// upgrade to full is a new version, so the row is resent without the flag.
func TestRowsCarryMetadataFidelity(t *testing.T) {
	views := realtimetest.NewViews()
	view := views.View("pods")
	rs := recs(2, 1)
	rs[0].MetadataOnly = true
	view.Set(rs...)
	c := dial(t, realtime.Backend{Views: views}, testConfig())
	c.hello(0)
	c.send(openView(1, "pods", 0, 10))
	ws := c.next().GetWindowState()
	testza.AssertLen(t, ws.GetRows(), 2)
	testza.AssertEqual(t, kladosv1.ObjectFidelity_OBJECT_FIDELITY_METADATA, ws.GetRows()[0].GetFidelity())
	testza.AssertEqual(t, kladosv1.ObjectFidelity_OBJECT_FIDELITY_UNSPECIFIED, ws.GetRows()[1].GetFidelity())
	c.next()
	c.ack()

	full := recs(2, 1)
	full[0].Version = 2
	view.Set(full...)
	ws = c.next().GetWindowState()
	testza.AssertLen(t, ws.GetRows(), 1, "only the upgraded row is resent")
	testza.AssertEqual(t, "uid-000", ws.GetRows()[0].GetUid())
	testza.AssertEqual(t, kladosv1.ObjectFidelity_OBJECT_FIDELITY_UNSPECIFIED, ws.GetRows()[0].GetFidelity())
}

func TestLoadDetailsUpgradesTheView(t *testing.T) {
	views := realtimetest.NewViews()
	view := views.View("pods")
	view.Set(recs(1, 1)...)
	c := dial(t, realtime.Backend{Views: views}, testConfig())
	c.hello(0)
	c.send(openView(1, "pods", 0, 10))
	c.next()
	c.next()

	c.send(loadDetails(1))
	c.send(loadDetails(1))
	// Unknown and closed views are ignored, like other requests on them.
	c.send(loadDetails(9))
	c.quiet(50 * time.Millisecond)
	testza.AssertEqual(t, int64(2), view.Upgrades(), "each request reaches the View, which is idempotent")

	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_CloseView{CloseView: &kladosv1.CloseView{ViewId: 1}}})
	c.send(loadDetails(1))
	c.quiet(50 * time.Millisecond)
	testza.AssertEqual(t, int64(2), view.Upgrades())
}

// Details progress alone goes out at most once a second, like synced; the
// start and end of details, on demand and trouble go out at once.
func TestDetailsProgressIsRateLimited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		views := realtimetest.NewViews()
		view := views.View("pods")
		view.Set(recs(3, 1)...)
		view.SetStatus(details(realtime.StateDisconnected, realtime.Details{}))
		c := dial(t, realtime.Backend{Views: views}, testConfig())
		c.hello(0)
		c.send(openView(1, "pods", 0, 10))
		testza.AssertEqual(t, uint32(0), c.next().GetViewStatus().GetDetailsPending())
		c.next()
		c.ack()

		view.SetStatus(details(realtime.StateDisconnected, realtime.Details{Pending: 10}))
		testza.AssertEqual(t, uint32(10), c.next().GetViewStatus().GetDetailsPending(), "details starting")

		view.SetStatus(details(realtime.StateDisconnected, realtime.Details{Pending: 9, Loaded: 1}))
		view.SetStatus(details(realtime.StateDisconnected, realtime.Details{Pending: 8, Loaded: 2}))
		c.quiet(50 * time.Millisecond)

		view.SetStatus(details(realtime.StateDisconnected, realtime.Details{Pending: 8, Loaded: 2, OnDemand: true}))
		st := c.next().GetViewStatus()
		testza.AssertTrue(t, st.GetDetailsOnDemand(), "on demand at once")
		testza.AssertEqual(t, uint32(8), st.GetDetailsPending())

		view.SetStatus(details(realtime.StateDisconnected, realtime.Details{Pending: 8, Loaded: 2, OnDemand: true, State: realtime.StateForbidden, Message: "no"}))
		testza.AssertEqual(t, kladosv1.SourceState_SOURCE_STATE_FORBIDDEN, c.next().GetViewStatus().GetDetailsState(), "trouble at once")
		sent := time.Now()

		view.SetStatus(details(realtime.StateDisconnected, realtime.Details{Pending: 7, Loaded: 3, OnDemand: true, State: realtime.StateForbidden, Message: "no"}))
		c.quiet(50 * time.Millisecond)
		time.Sleep(time.Second + 20*time.Millisecond - time.Since(sent))
		view.SetStatus(details(realtime.StateDisconnected, realtime.Details{Pending: 6, Loaded: 4, OnDemand: true, State: realtime.StateForbidden, Message: "no"}))
		st = c.next().GetViewStatus()
		testza.AssertEqual(t, uint32(6), st.GetDetailsPending(), "progress after its interval")
		testza.AssertEqual(t, uint32(4), st.GetDetailsLoaded())
	})
}

// The end of details is sent like LIVE: only after a WindowState computed
// after it, so the chip never says done over rows whose cells still wait.
// DISCONNECTED keeps the state itself from vouching for the rows.
func TestDetailsEndFollowsTheRows(t *testing.T) {
	views := realtimetest.NewViews()
	view := views.View("pods")
	view.Set(recs(3, 1)...)
	view.SetStatus(details(realtime.StateDisconnected, realtime.Details{Pending: 3}))
	c := dial(t, realtime.Backend{Views: views}, testConfig())
	c.hello(1)
	c.send(openView(1, "pods", 0, 10))
	testza.AssertEqual(t, uint32(3), c.next().GetViewStatus().GetDetailsPending())
	testza.AssertEqual(t, uint32(3), c.next().GetWindowState().GetTotal())

	// Out of credit: the end of details waits with the rows it vouches for.
	view.Set(recs(3, 2)...)
	view.SetStatus(details(realtime.StateDisconnected, realtime.Details{Loaded: 3}))
	c.quiet(50 * time.Millisecond)
	c.ack()
	ws := c.next().GetWindowState()
	testza.AssertEqual(t, uint64(2), ws.GetRows()[0].GetVersion())
	st := c.next().GetViewStatus()
	testza.AssertEqual(t, uint32(0), st.GetDetailsPending())
	testza.AssertEqual(t, uint32(3), st.GetDetailsLoaded())
	c.ack()

	// With credit, in the same flush: the rows first.
	view.SetStatus(details(realtime.StateDisconnected, realtime.Details{Pending: 3}))
	testza.AssertEqual(t, uint32(3), c.next().GetViewStatus().GetDetailsPending())
	c.ack()
	view.Set(recs(3, 3)...)
	view.SetStatus(details(realtime.StateDisconnected, realtime.Details{Loaded: 3}))
	for {
		msg := c.next()
		if st := msg.GetViewStatus(); st != nil {
			t.Fatalf("details end %v before the rows", st)
		}
		if ws := msg.GetWindowState(); ws != nil && ws.GetRows()[0].GetVersion() == 3 {
			break
		}
	}
	testza.AssertEqual(t, uint32(0), c.next().GetViewStatus().GetDetailsPending())
}

func TestFetchedObjectsCarryFidelity(t *testing.T) {
	views := realtimetest.NewViews()
	meta := realtimetest.Rec("uid-1", "helm", 0, 1)
	meta.MetadataOnly = true
	rowsOnly := realtimetest.Rec("uid-2", "rows", 0, 1)
	rowsOnly.Object = realtime.Packed{}
	views.View("secrets").Set(realtimetest.Rec("uid-0", "full", 0, 1), meta, rowsOnly)
	c := dial(t, realtime.Backend{Views: views}, testConfig())
	c.hello(0)
	c.send(openView(1, "secrets", 0, 10))
	ws := c.next().GetWindowState()
	c.next()
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_FetchObjects{FetchObjects: &kladosv1.FetchObjects{RequestId: 1, ViewId: 1, RowIds: ws.GetRowIds()}}})
	objs := c.next().GetObjectsPage().GetObjects()
	testza.AssertLen(t, objs, 3)
	testza.AssertEqual(t, kladosv1.ObjectFidelity_OBJECT_FIDELITY_FULL, objs[0].GetFidelity())
	testza.AssertEqual(t, kladosv1.ObjectFidelity_OBJECT_FIDELITY_METADATA, objs[1].GetFidelity())
	testza.AssertEqual(t, `{"metadata":{"name":"helm","uid":"uid-1"}}`, string(objs[1].GetObjectJson()))
	testza.AssertTrue(t, objs[2].GetUnavailable())
	testza.AssertEqual(t, kladosv1.ObjectFidelity_OBJECT_FIDELITY_UNSPECIFIED, objs[2].GetFidelity())
}

type oneWatch struct{ rec *realtime.Record }

func (w oneWatch) Watch(context.Context, realtime.ObjectRef, realtime.Fidelity, []string) (realtime.ObjectWatch, func(), error) {
	return w, func() {}, nil
}
func (w oneWatch) Current() (*realtime.Record, realtime.Status) {
	return w.rec, realtime.Status{State: realtime.StateLive}
}
func (oneWatch) Subscribe(func()) func() { return func() {} }

func TestObjectStateCarriesMetadataFidelity(t *testing.T) {
	rec := realtimetest.Rec("u1", "helm", 0, 1)
	rec.MetadataOnly = true
	c := dial(t, realtime.Backend{Objects: oneWatch{rec}}, testConfig())
	c.hello(0)
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObject{WatchObject: &kladosv1.WatchObject{
		WatchId: 1, Context: "c", Gvr: "core.v1.secrets", Namespace: "a", Name: "helm", IncludeObject: true,
	}}})
	st := c.next().GetObjectState()
	testza.AssertTrue(t, st.GetExists())
	testza.AssertEqual(t, kladosv1.ObjectFidelity_OBJECT_FIDELITY_METADATA, st.GetFidelity())
	testza.AssertEqual(t, `{"metadata":{"name":"helm","uid":"u1"}}`, string(st.GetObjectJson()))
}

type scriptedStreams struct{ events []realtime.ObjectEvent }

func (s scriptedStreams) Open(context.Context, string, realtime.SourceKey, func()) (realtime.ObjectStream, error) {
	return &scriptedStream{events: s.events}, nil
}

type scriptedStream struct {
	mu     sync.Mutex
	events []realtime.ObjectEvent
	done   bool
}

func (s *scriptedStream) Next(int) ([]realtime.ObjectEvent, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return nil, false, nil
	}
	s.done = true
	return s.events, true, nil
}

func (s *scriptedStream) Close() {}

func TestObjectEventsCarryFidelity(t *testing.T) {
	streams := scriptedStreams{events: []realtime.ObjectEvent{
		{Type: realtime.ObjectAdded, UID: "u1", Name: "helm", Object: []byte(`{}`), Fidelity: realtime.FidelityMetadata},
		{Type: realtime.ObjectModified, UID: "u1", Name: "helm", Object: []byte(`{"data":{}}`), Fidelity: realtime.FidelityFull},
		{Type: realtime.ObjectDeleted, UID: "u1", Name: "helm", Fidelity: realtime.FidelityNone},
	}}
	c := dial(t, realtime.Backend{ObjectStreams: streams}, testConfig())
	c.hello(0)
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObjects{WatchObjects: &kladosv1.WatchObjects{StreamId: 1, Plugin: "p", Context: "c", Gvr: "core.v1.secrets"}}})
	evs := c.next().GetObjectEvents()
	testza.AssertTrue(t, evs.GetSnapshotEnd())
	testza.AssertLen(t, evs.GetEvents(), 3)
	testza.AssertEqual(t, kladosv1.ObjectFidelity_OBJECT_FIDELITY_METADATA, evs.GetEvents()[0].GetFidelity())
	testza.AssertEqual(t, kladosv1.ObjectFidelity_OBJECT_FIDELITY_FULL, evs.GetEvents()[1].GetFidelity())
	testza.AssertEqual(t, kladosv1.ObjectFidelity_OBJECT_FIDELITY_NONE, evs.GetEvents()[2].GetFidelity())
}
