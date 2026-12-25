package server

import (
	"context"
	"slices"
	"time"

	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/proto"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/session"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/events"
)

const (
	// eventsRequestSize bounds a message of the browser.
	eventsRequestSize = 1 << 20
	// eventsRows bounds a window, as a Session does.
	eventsRows = 500
)

// eventsPanel is the page of the events in the web app: the events.Stream of the native
// client, over a websocket (/ws/events). The Stream has all events of the cluster. The
// browser has the rows in view, the timeline and the counts, and is sent of them what is
// not as it was. While nobody sees the page, and when the connection ends, there is no View.
type eventsPanel struct {
	*panelLoop
	stream *events.Stream
	now    func() time.Time // by the clock of the browser, in zone
	zone   *time.Location
	dirty  bool // something may be new

	// What the browser asked for.
	rev     uint32
	columns []string
	window  eventsWindow
	labels  int

	// What it has.
	rows   map[string]*kladosv1.Row
	order  []string // of the rows
	state  *kladosv1.WindowState
	status *kladosv1.ViewStatus
	answer *kladosv1.EventsAnswer
	lastID uint32
}

// panelEventsMessage changes what it has. The first one has all of it.
type panelEventsMessage struct {
	Query  *eventsQuery  `json:"query"`
	Window *eventsWindow `json:"window"`
	// Labels is how many times have room below the timeline.
	Labels *int `json:"labels"`
	// Shown is whether anybody sees the page.
	Shown *bool `json:"shown"`
	// Zone is the minutes that the browser's clock is ahead of UTC, which summer time changes.
	Zone *int `json:"zone"`
}

type eventsQuery struct {
	// Rev is what the answers to it have.
	Rev uint32 `json:"rev"`
	// Context is read from the first message only.
	Context    string       `json:"context"`
	Namespaces []string     `json:"namespaces"`
	Sort       string       `json:"sort"`
	Descending bool         `json:"descending"`
	Columns    []string     `json:"columns"`
	Filter     eventsFilter `json:"filter"`
}

type eventsFilter struct {
	HideWarnings bool     `json:"hideWarnings"`
	HideNormal   bool     `json:"hideNormal"`
	Kinds        []string `json:"kinds"`
	Reasons      []string `json:"reasons"`
	Text         string   `json:"text"`
	Grouped      bool     `json:"grouped"`
	// From and To are Unix times in milliseconds, 0 for all of the time.
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

// eventsWindow is a kladosv1.Window.
type eventsWindow struct {
	Offset      int    `json:"offset"`
	Limit       int    `json:"limit"`
	AnchorUID   string `json:"anchorUid"`
	AnchorIndex int    `json:"anchorIndex"`
}

func (s *Server) serveEvents(conn *websocket.Conn) {
	var first panelMessage
	conn.SetReadLimit(eventsRequestSize)
	if s.deps.Realtime == nil || asked(conn, &first) != nil || first.Query == nil {
		return
	}
	ctx, end := context.WithCancel(s.closing)
	defer end()
	// The Stream is told that nobody sees it before it ends: else its timer would keep it.
	life, free := context.WithCancel(s.ctx)
	defer free()
	p := &eventsPanel{panelLoop: newPanelLoop()}
	p.open(life, s, first.panelEventsMessage)
	defer p.stream.Show(false)
	go func() {
		defer end()
		p.hear(conn, func(msg panelMessage) { p.heard(msg.panelEventsMessage) })
	}()
	p.run(ctx, func(f any) error {
		data, err := proto.Marshal(f.(proto.Message))
		if err != nil {
			return err
		}
		return conn.WriteMessage(websocket.BinaryMessage, data)
	}, func() bool { return false }, func() (any, bool) { return p.frame() })
}

func (p *eventsPanel) open(ctx context.Context, s *Server, first panelEventsMessage) {
	id := first.Query.Context
	if known, ok := s.deps.App.ContextID(id); ok {
		id = known
	}
	b := panelBackend{s: s, post: p.post, contextID: id}
	p.zone = time.UTC
	p.now = func() time.Time { return time.Now().In(p.zone) }
	p.stream = events.Open(ctx, first.Query.engine(), events.Options{
		Open: func(ctx context.Context, q backend.Query, changed func()) backend.List {
			return b.OpenList(ctx, cluster.ContextID(id), events.GVR, q, changed)
		},
		Post: p.post, Changed: func() { p.dirty = true }, Now: p.now,
	})
	p.heard(first)
}

func (q *eventsQuery) engine() backend.Query {
	return backend.Query{Namespaces: q.Namespaces, Sort: realtime.Sort{ColumnID: q.Sort, Descending: q.Descending}}
}

func (f eventsFilter) stream() events.Filter {
	out := events.Filter{HideWarnings: f.HideWarnings, HideNormal: f.HideNormal, Kinds: f.Kinds, Reasons: f.Reasons, Text: f.Text, Grouped: f.Grouped}
	if f.To > f.From {
		out.Range = events.Range{From: time.UnixMilli(f.From), To: time.UnixMilli(f.To)}
	}
	return out
}

func (p *eventsPanel) heard(msg panelEventsMessage) {
	p.dirty = true
	if msg.Zone != nil {
		p.zone = time.FixedZone("", *msg.Zone*60)
	}
	if q := msg.Query; q != nil {
		p.rev, p.columns, p.rows = q.Rev, q.Columns, nil
		p.stream.SetQuery(q.engine())
		p.stream.SetFilter(q.Filter.stream())
	}
	if w := msg.Window; w != nil {
		p.window = *w
		p.window.Offset, p.window.Limit = max(w.Offset, 0), min(max(w.Limit, 1), eventsRows)
	}
	if msg.Labels != nil {
		p.labels = max(*msg.Labels, 1)
	}
	if msg.Shown != nil {
		p.stream.Show(*msg.Shown)
	}
}

func (p *eventsPanel) frame() (f *kladosv1.EventsFrame, news bool) {
	if !p.dirty || p.stream.Pending() {
		return nil, false
	}
	p.dirty = false
	f = &kladosv1.EventsFrame{Window: p.windowNews()}
	if st := session.Status(0, p.rev, p.stream.Status()); !proto.Equal(st, p.status) {
		p.status, f.Status = st, st
	}
	if a := p.answered(); !proto.Equal(a, p.answer) {
		p.answer, f.Answer = a, a
	}
	return f, f.Window != nil || f.Status != nil || f.Answer != nil
}

// windowNews is nil if the browser has the rows.
func (p *eventsPanel) windowNews() *kladosv1.WindowState {
	w := p.stream.Window(realtime.WindowRequest{Offset: p.window.Offset, Limit: p.window.Limit, Anchors: p.anchors()})
	state := &kladosv1.WindowState{QueryRev: p.rev, Total: uint32(w.Total), Offset: uint32(w.Offset), ProvisionalOrder: w.Provisional}
	var fresh []*kladosv1.Row
	rows := make(map[string]*kladosv1.Row, len(w.Records))
	p.order = make([]string, len(w.Records))
	for i, rec := range w.Records {
		had := p.rows[rec.UID]
		id := had.GetRowId()
		if had == nil {
			p.lastID++
			id = p.lastID
		}
		row := session.Row(id, rec, p.columns)
		if !proto.Equal(row, had) {
			fresh = append(fresh, row)
		}
		rows[rec.UID], p.order[i] = row, rec.UID
		state.RowIds = append(state.RowIds, id)
		if rec.UID == w.AnchorUID {
			state.AnchorRowId = id
			p.window.AnchorUID, p.window.AnchorIndex = rec.UID, w.Offset+i
		}
	}
	p.window.Offset = w.Offset
	var gone []uint32
	for uid, row := range p.rows {
		if rows[uid] == nil {
			gone = append(gone, row.GetRowId())
		}
	}
	same := len(fresh)+len(gone) == 0 && proto.Equal(state, p.state)
	p.rows, p.state = rows, state
	if same {
		return nil
	}
	out := proto.CloneOf(state)
	out.Rows, out.ForgetRowIds = fresh, gone
	return out
}

// anchors are the row that is to stay in its place and, should it be gone, those that
// were around it.
func (p *eventsPanel) anchors() []realtime.Anchor {
	if p.window.AnchorUID == "" {
		return nil
	}
	pos := p.window.AnchorIndex - p.window.Offset
	out := []realtime.Anchor{{UID: p.window.AnchorUID, Pos: pos}}
	at := slices.Index(p.order, p.window.AnchorUID)
	for d := 1; at >= 0 && d <= 10; d++ {
		for _, i := range []int{at + d, at - d} {
			if i >= 0 && i < len(p.order) {
				out = append(out, realtime.Anchor{UID: p.order[i], Pos: pos + i - at})
			}
		}
	}
	return out
}

func (p *eventsPanel) answered() *kladosv1.EventsAnswer {
	a, now := p.stream.Answer(), p.now()
	choices := func(of []events.Choice) (out []*kladosv1.EventsChoice) {
		for _, c := range of {
			out = append(out, &kladosv1.EventsChoice{Value: c.Value, Count: uint32(c.Count)})
		}
		return out
	}
	t := a.Timeline
	tl := &kladosv1.EventsTimeline{From: float64(t.From.UnixMilli()), Step: float64(t.Step.Milliseconds()), Most: uint32(t.Most)}
	if !t.Oldest.IsZero() {
		tl.Oldest = float64(t.Oldest.UnixMilli())
	}
	for _, b := range t.Bins {
		tl.Bins = append(tl.Bins, &kladosv1.EventsBin{Warnings: uint32(b.Warnings), Normal: uint32(b.Normal), All: uint32(b.All)})
	}
	for _, tick := range t.Ticks(float64(len(t.Bins))/float64(max(p.labels, 1)), now.Location()) {
		tl.Ticks = append(tl.Ticks, &kladosv1.EventsTick{At: tick.At, Label: tick.Label})
	}
	return &kladosv1.EventsAnswer{
		Total: uint32(a.Total), Warnings: uint32(a.Warnings), All: uint32(a.All),
		Kinds: choices(a.Kinds), Reasons: choices(a.Reasons), Timeline: tl, Since: a.Since(now),
	}
}
