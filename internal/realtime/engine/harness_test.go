package engine_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"k8s.io/apimachinery/pkg/util/wait"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/engine"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/session"
	"github.com/Vilsol/klados/internal/realtime/source"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
)

// stack is the whole engine as the app wires it, over a synthetic cluster
// read by the real reflector Source, served through the real Session.
type stack struct {
	t       *testing.T
	cluster *synthetic.Cluster
	eng     *engine.Engine
	server  *connect.Server
	info    *realtimetest.ClusterInfo
}

const ctxName = "fake"

func newStack(t *testing.T, cfg synthetic.Config) *stack {
	t.Helper()
	c := synthetic.New(cfg)
	s := newStackOver(t, c.Connector())
	s.cluster = c
	return s
}

// newStackOver is the stack over any cluster connection.
func newStackOver(t *testing.T, conn source.Connector) *stack {
	t.Helper()
	return newStackWith(t, conn, stackOptions{})
}

// stackOptions are what load-plan tests change in the stack.
type stackOptions struct {
	// Descriptors replaces the built-in descriptors, for Projector and Plans.
	descriptors *descriptors
	// descriptor replaces both when set.
	descriptor func(gvr string) *resource.Descriptor
	// Plans of the Stores; nil loads every Store by DefaultPlan.
	plans     realtime.LoadPlans
	autoLimit int
	budget    int64
}

func newStackWith(t *testing.T, conn source.Connector, o stackOptions) *stack {
	t.Helper()
	info := realtimetest.NewClusterInfo()
	info.SetClusterScoped(synthetic.GVRNodes)
	info.SetClusterScoped(synthetic.GVRNamespaces)
	opts := source.DefaultOptions()
	opts.Backoff = wait.Backoff{Duration: 10 * time.Millisecond, Factor: 2, Jitter: 0.1, Steps: 1 << 30, Cap: 100 * time.Millisecond}
	opts.ProgressInterval = 0
	reg, enr := builtins(t)
	descriptor := descriptorsOf(reg)
	if o.descriptors != nil {
		descriptor = o.descriptors.get
	}
	if o.descriptor != nil {
		descriptor = o.descriptor
	}
	eng := engine.New(context.Background(), engine.Config{
		Info:       info,
		Sources:    source.NewFactory(conn, opts, nil),
		Descriptor: descriptor,
		Enrichers:  enr,
		Grace:      time.Minute,
		ViewGrace:  time.Second,
		Plans:      o.plans,
		AutoLimit:  o.autoLimit,
		Budget:     o.budget,
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		eng.Close()
	})
	cfgSession := session.DefaultConfig()
	cfgSession.HeartbeatInterval = time.Hour
	cfgSession.HeartbeatTimeout = 4 * time.Hour
	cfgSession.Tick = 5 * time.Millisecond
	cfgSession.MinCredit = 1
	server := connect.NewServer()
	backend := eng.Backend(nil)
	backend.ObjectStreams = testStreams{stores: eng.Stores}
	kladosv1connect.RegisterRealtimeServiceHandler(server, session.NewHandler(ctx, backend, cfgSession))
	return &stack{t: t, eng: eng, server: server, info: info}
}

// view is a client's copy of one view, kept the way RealtimeClient and
// WindowModel keep it.
type view struct {
	rev    uint32
	total  uint32
	offset uint32
	ids    []uint32
	rows   map[uint32]*kladosv1.Row
	state  kladosv1.SourceState
	msg    string
	states []kladosv1.SourceState
	// Every ViewStatus received, in order.
	statuses []*kladosv1.ViewStatus
	// Rows of the window with a pending cell when a status ending the
	// details arrived (proto ViewStatus: never ahead of its rows).
	doneOverPending int
	// The last WindowState's provisional_order, and how often the details
	// ended over a provisional order.
	provisional         bool
	doneOverProvisional int
	// WindowStates that changed the order of rows already shown.
	reorders int
}

// reordered reports whether the rows of before that next still holds come
// in another order.
func reordered(before, next []string) bool {
	in := func(ids []string) map[string]bool {
		m := make(map[string]bool, len(ids))
		for _, id := range ids {
			m[id] = true
		}
		return m
	}
	inBefore, inNext := in(before), in(next)
	a := slices.DeleteFunc(slices.Clone(before), func(id string) bool { return id == "?" || !inNext[id] })
	b := slices.DeleteFunc(slices.Clone(next), func(id string) bool { return id == "?" || !inBefore[id] })
	return !slices.Equal(a, b)
}

func (v *view) last() *kladosv1.ViewStatus {
	if len(v.statuses) == 0 {
		return &kladosv1.ViewStatus{}
	}
	return v.statuses[len(v.statuses)-1]
}

// names is the window's row names in order; "?" for a row not received.
func (v *view) names() []string {
	out := make([]string, len(v.ids))
	for i, id := range v.ids {
		if r := v.rows[id]; r != nil {
			out[i] = r.GetName()
		} else {
			out[i] = "?"
		}
	}
	return out
}

func (v *view) row(name string) *kladosv1.Row {
	for _, id := range v.ids {
		if r := v.rows[id]; r != nil && r.GetName() == name {
			return r
		}
	}
	return nil
}

type client struct {
	t      *testing.T
	ctx    context.Context
	stream kladosv1connect.RealtimeServiceSessionClientStream
	cancel func()
	ack    bool

	mu      sync.Mutex
	views   map[uint32]*view
	objects map[uint32]*kladosv1.ObjectState
	// Every ObjectState of each watch, in order.
	objectLog map[uint32][]*kladosv1.ObjectState
	streams   map[uint32]*objectStream
	fetched   []*kladosv1.FetchedObject
	// Object watch failures are recorded here when set, instead of failing
	// the test.
	watchErrs map[uint32]*kladosv1.SubError
	welcome   *kladosv1.Welcome
	data      int
	lastSeq   uint64
	ended     error
	received  chan struct{}
}

// dial opens a Session. An acking client acknowledges every message as it
// applies it; a client that does not ack runs out of credit.
func (s *stack) dial(ack bool, credit uint64) *client {
	s.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	rt := kladosv1connect.NewRealtimeServiceClient(connect.NewClient(connectinprocess.New(s.server)))
	stream, err := rt.Session(ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	c := &client{t: s.t, ctx: ctx, stream: stream, cancel: cancel, ack: ack, views: map[uint32]*view{}, objects: map[uint32]*kladosv1.ObjectState{}, objectLog: map[uint32][]*kladosv1.ObjectState{}, streams: map[uint32]*objectStream{}, received: make(chan struct{}, 1)}
	s.t.Cleanup(c.close)
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: session.ProtocolVersion, CreditBytes: credit}}})
	go c.read()
	return c
}

func (c *client) close() {
	c.cancel()
	_ = c.stream.Close()
}

func (c *client) send(m *kladosv1.ClientMessage) {
	if err := c.stream.Send(m); err != nil && c.ctx.Err() == nil {
		c.t.Errorf("send: %v", err)
	}
}

func (c *client) read() {
	for {
		msg, err := c.stream.Receive()
		c.mu.Lock()
		if err != nil {
			c.ended = err
			c.mu.Unlock()
			return
		}
		if msg.GetSeq() != c.lastSeq+1 {
			c.t.Errorf("seq %d after %d", msg.GetSeq(), c.lastSeq)
		}
		c.lastSeq = msg.GetSeq()
		c.apply(msg)
		seq := msg.GetSeq()
		c.mu.Unlock()
		if msg.GetPing() != nil {
			c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Pong{Pong: &kladosv1.Pong{PingSeq: seq}}})
		}
		if c.ack {
			c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Ack{Ack: &kladosv1.Ack{AppliedSeq: seq}}})
		}
		select {
		case c.received <- struct{}{}:
		default:
		}
	}
}

// apply follows the WindowState rules of realtime.proto; c.mu held.
func (c *client) apply(msg *kladosv1.ServerMessage) {
	switch {
	case msg.GetWindowState() != nil:
		c.data++
		ws := msg.GetWindowState()
		v := c.views[ws.GetViewId()]
		if v == nil || ws.GetQueryRev() < v.rev {
			return
		}
		if ws.GetQueryRev() > v.rev {
			v.rev, v.rows, v.ids = ws.GetQueryRev(), map[uint32]*kladosv1.Row{}, nil
		}
		shown := v.names()
		for _, id := range ws.GetForgetRowIds() {
			delete(v.rows, id)
		}
		for _, r := range ws.GetRows() {
			v.rows[r.GetRowId()] = r
		}
		v.ids, v.total, v.offset = ws.GetRowIds(), ws.GetTotal(), ws.GetOffset()
		if reordered(shown, v.names()) {
			v.reorders++
		}
		v.provisional = ws.GetProvisionalOrder()
	case msg.GetViewStatus() != nil:
		vs := msg.GetViewStatus()
		v := c.views[vs.GetViewId()]
		if v == nil || vs.GetQueryRev() < v.rev {
			return
		}
		v.state, v.msg = vs.GetState(), vs.GetMessage()
		if vs.GetDetailsPending() == 0 && v.last().GetDetailsPending() > 0 && vs.GetQueryRev() == v.rev {
			for _, id := range v.ids {
				if r := v.rows[id]; r != nil && slices.ContainsFunc(r.GetCells(), func(c *kladosv1.Cell) bool { return c.GetState() == kladosv1.CellState_CELL_STATE_PENDING }) {
					v.doneOverPending++
				}
			}
			if v.provisional {
				v.doneOverProvisional++
			}
		}
		v.states = append(v.states, vs.GetState())
		v.statuses = append(v.statuses, vs)
	case msg.GetObjectState() != nil:
		c.data++
		c.objects[msg.GetObjectState().GetWatchId()] = msg.GetObjectState()
		c.objectLog[msg.GetObjectState().GetWatchId()] = append(c.objectLog[msg.GetObjectState().GetWatchId()], msg.GetObjectState())
	case msg.GetWelcome() != nil:
		c.welcome = msg.GetWelcome()
	case msg.GetObjectEvents() != nil:
		c.data++
		ev := msg.GetObjectEvents()
		st := c.streams[ev.GetStreamId()]
		if st == nil {
			return
		}
		st.snapshotEnd = st.snapshotEnd || ev.GetSnapshotEnd()
		for _, e := range ev.GetEvents() {
			st.events = append(st.events, e)
			if e.GetType() == kladosv1.ObjectEvent_TYPE_DELETED {
				delete(st.objects, e.GetUid())
			} else {
				st.objects[e.GetUid()] = e
			}
		}
	case msg.GetObjectsPage() != nil:
		c.fetched = append(c.fetched, msg.GetObjectsPage().GetObjects()...)
	case msg.GetSubError() != nil:
		if st := c.streams[msg.GetSubError().GetId()]; st != nil && msg.GetSubError().GetKind() == kladosv1.SubKind_SUB_KIND_OBJECT_STREAM {
			st.err = msg.GetSubError()
			return
		}
		if c.watchErrs != nil && msg.GetSubError().GetKind() == kladosv1.SubKind_SUB_KIND_OBJECT_WATCH {
			c.watchErrs[msg.GetSubError().GetId()] = msg.GetSubError()
			return
		}
		c.t.Errorf("sub error %v", msg.GetSubError())
	}
}

func (c *client) open(id uint32, q *kladosv1.ViewQuery, limit uint32) {
	c.mu.Lock()
	c.views[id] = &view{rev: 1, rows: map[uint32]*kladosv1.Row{}}
	c.mu.Unlock()
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_OpenView{OpenView: &kladosv1.OpenView{
		ViewId: id, QueryRev: 1, Query: q, Window: &kladosv1.Window{Limit: limit},
	}}})
}

func (c *client) update(id uint32, q *kladosv1.ViewQuery, limit uint32) {
	c.mu.Lock()
	v := c.views[id]
	rev := v.rev + 1
	c.mu.Unlock()
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_UpdateView{UpdateView: &kladosv1.UpdateView{
		ViewId: id, QueryRev: rev, Query: q, Window: &kladosv1.Window{Limit: limit},
	}}})
}

// wait fails the test unless cond holds for view id within the timeout.
func (c *client) wait(id uint32, what string, cond func(v *view) bool) {
	c.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		c.mu.Lock()
		v := c.views[id]
		ok := v != nil && cond(v)
		var state string
		if v != nil {
			state = fmt.Sprintf("state %v %q, total %d, window %v", v.state, v.msg, v.total, abbreviate(v.names()))
		}
		ended := c.ended
		c.mu.Unlock()
		if ok {
			return
		}
		if ended != nil {
			c.t.Fatalf("%s: session ended: %v", what, ended)
		}
		if time.Now().After(deadline) {
			c.t.Fatalf("timed out waiting for %s (%s)", what, state)
		}
		select {
		case <-c.received:
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (c *client) waitObject(id uint32, what string, cond func(o *kladosv1.ObjectState) bool) {
	c.t.Helper()
	realtimetest.Eventually(c.t, what, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		o := c.objects[id]
		return o != nil && cond(o)
	})
}

func abbreviate(names []string) []string {
	if len(names) > 6 {
		return append(slices.Clip(names[:3]), "...", names[len(names)-1])
	}
	return names
}

func live(v *view) bool { return v.state == kladosv1.SourceState_SOURCE_STATE_LIVE }

func podsQuery(namespaces ...string) *kladosv1.ViewQuery {
	return &kladosv1.ViewQuery{
		Context: ctxName, Gvr: synthetic.GVRPods, Namespaces: namespaces,
		Sort:      &kladosv1.Sort{ColumnId: "Name"},
		ColumnIds: []string{"Name", "Namespace", "Restarts", "Status"},
	}
}

// cell returns the cell of column index i as a string or int.
func cell(r *kladosv1.Row, i int) any {
	c := r.GetCells()[i]
	switch v := c.GetV().(type) {
	case *kladosv1.Cell_S:
		return v.S
	case *kladosv1.Cell_I:
		return v.I
	case *kladosv1.Cell_D:
		return v.D
	case *kladosv1.Cell_B:
		return v.B
	default:
		return fmt.Sprintf("%v", c)
	}
}

func podNames(c *synthetic.Cluster, idx ...int) []string {
	out := make([]string, len(idx))
	for i, n := range idx {
		out[i] = c.Name(synthetic.GVRPods, n)
	}
	return out
}

func span(from, to int) []int {
	var out []int
	for i := from; i < to; i++ {
		out = append(out, i)
	}
	return out
}

// podStore is the cluster-wide pod Store, whatever its state.
func (s *stack) podStore() realtime.Store {
	st, release, err := s.eng.Stores.Acquire(context.Background(), realtime.SourceKey{Context: ctxName, GVR: synthetic.GVRPods})
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(release)
	return st
}

// objectStream is a client's copy of one object stream.
type objectStream struct {
	events      []*kladosv1.ObjectEvent
	objects     map[string]*kladosv1.ObjectEvent
	snapshotEnd bool
	err         *kladosv1.SubError
}

func (c *client) watchObjects(id uint32, gvr, namespace string) {
	c.mu.Lock()
	c.streams[id] = &objectStream{objects: map[string]*kladosv1.ObjectEvent{}}
	c.mu.Unlock()
	c.send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_WatchObjects{WatchObjects: &kladosv1.WatchObjects{
		StreamId: id, Context: ctxName, Gvr: gvr, Namespace: namespace, Plugin: "test",
	}}})
}

func (c *client) waitStream(id uint32, what string, cond func(*objectStream) bool) {
	c.t.Helper()
	realtimetest.Eventually(c.t, what, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return cond(c.streams[id])
	})
}

// testStreams is the plugin object stream over the engine's Stores, with
// a cap of 100 objects and no permission check.
type testStreams struct{ stores realtime.Stores }

func (s testStreams) Open(ctx context.Context, _ string, key realtime.SourceKey, notify func()) (realtime.ObjectStream, error) {
	st, err := plugin.OpenObjectStream(ctx, s.stores, key, 100, notify)
	if err != nil {
		return nil, err
	}
	return testStream{st}, nil
}

type testStream struct{ *plugin.ObjectStream }

func (s testStream) Next(max int) ([]realtime.ObjectEvent, bool, error) {
	events, end, err := s.ObjectStream.Next(max)
	out := make([]realtime.ObjectEvent, len(events))
	for i, ev := range events {
		out[i] = realtime.ObjectEvent{Type: ev.Type, UID: ev.UID, Namespace: ev.Namespace, Name: ev.Name, Object: ev.Object, Fidelity: ev.Fidelity}
	}
	return out, end, err
}
