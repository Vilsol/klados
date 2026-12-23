// Package session serves the RealtimeService Session RPC: one bidirectional
// stream per window carrying views, object watches, topic subscriptions and
// requests, with byte credits and heartbeats (docs/REALTIME_REDESIGN.md,
// section 7). Data comes from a realtime.Backend.
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"net"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/Vilsol/slox"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/realtime"
)

// ProtocolVersion is the Hello.protocol_version this server speaks.
const ProtocolVersion = 1

type Config struct {
	HeartbeatInterval time.Duration
	HeartbeatTimeout  time.Duration
	// Coalescing tick for changes coming from the Backend. Changes after an
	// idle tick, and everything a client message causes, go out at once.
	Tick          time.Duration
	DefaultCredit uint64
	MinCredit     uint64
	MaxCredit     uint64
	// Concurrent Sessions per remote address; more are refused with
	// resource_exhausted (the client retries with backoff). Per address, so
	// in klados serve one client cannot lock others out; on the desktop
	// every window shares the loopback address and the cap is a leak guard.
	MaxSessionsPerPeer int
	Limits             Limits
}

type Limits struct {
	MaxViews            int
	MaxObjectWatches    int
	MaxTopics           int
	MaxWindowRows       int
	MaxTopicQueueBytes  int
	MaxInflightRequests int
	MaxFetchObjects     int
	MaxResolveKeys      int
	MaxObjectStreams    int
	// Advertised in Welcome; the ObjectStreams backend enforces it.
	MaxObjectStreamObjects int
	MaxPanels              int
	MaxPanelsPerPlugin     int
}

func DefaultConfig() Config {
	return Config{
		HeartbeatInterval:  15 * time.Second,
		HeartbeatTimeout:   45 * time.Second,
		Tick:               50 * time.Millisecond,
		DefaultCredit:      1 << 20,
		MinCredit:          64 << 10,
		MaxCredit:          16 << 20,
		MaxSessionsPerPeer: 64,
		Limits: Limits{
			MaxViews:               64,
			MaxObjectWatches:       256,
			MaxTopics:              256,
			MaxWindowRows:          500,
			MaxTopicQueueBytes:     256 << 10,
			MaxInflightRequests:    16,
			MaxFetchObjects:        1000,
			MaxResolveKeys:         100_000,
			MaxObjectStreams:       16,
			MaxObjectStreamObjects: 2000,
			// A detail page shows a plugin's tab, overview fields and object
			// actions; the shell adds every plugin's status bar and header
			// widgets (docs/PLUGIN_UI.md 4.11 allows 16 per-object slots per
			// kind and plugin).
			MaxPanels:          128,
			MaxPanelsPerPlugin: 32,
		},
	}
}

// Handler implements kladosv1connect.RealtimeServiceHandler.
type Handler struct {
	ctx      context.Context
	backend  realtime.Backend
	cfg      Config
	peersMu  sync.Mutex
	sessions map[string]int
	// Debug logging is on (section 21).
	dbg bool
}

// NewHandler serves Sessions from backend until ctx ends, which closes every
// Session with unavailable.
func NewHandler(ctx context.Context, backend realtime.Backend, cfg Config) *Handler {
	return &Handler{ctx: ctx, backend: backend, cfg: cfg, sessions: map[string]int{}, dbg: realtime.DebugEnabled(ctx)}
}

var _ kladosv1connect.RealtimeServiceHandler = (*Handler)(nil)

// peerOf is the remote host of the call, without its port; empty for
// in-process calls.
func peerOf(ctx context.Context) string {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return ""
	}
	if host, _, err := net.SplitHostPort(info.PeerAddr); err == nil {
		return host
	}
	return info.PeerAddr
}

func (h *Handler) admit(peer string) bool {
	h.peersMu.Lock()
	defer h.peersMu.Unlock()
	if h.sessions[peer] >= h.cfg.MaxSessionsPerPeer {
		return false
	}
	h.sessions[peer]++
	return true
}

func (h *Handler) leave(peer string) {
	h.peersMu.Lock()
	defer h.peersMu.Unlock()
	if h.sessions[peer]--; h.sessions[peer] <= 0 {
		delete(h.sessions, peer)
	}
}

func (h *Handler) Session(ctx context.Context, stream kladosv1connect.RealtimeServiceSessionServerStream) (err error) {
	// The transports run each call on a goroutine of their own, so a panic
	// here would end the process. It ends the Session; the client reconnects.
	defer h.contain("session", func(e error) { err = e })
	peer := peerOf(ctx)
	if !h.admit(peer) {
		return protocolError(connect.CodeResourceExhausted, "too many realtime sessions from this address")
	}
	defer h.leave(peer)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	in := make(chan *kladosv1.ClientMessage, 16)
	recvErr := make(chan error, 1)
	go func() {
		defer h.contain("receive", func(e error) { recvErr <- e })
		for {
			msg, err := stream.Receive()
			if err != nil {
				recvErr <- err
				return
			}
			select {
			case in <- msg:
			case <-ctx.Done():
				return
			}
		}
	}()

	s := newSession(ctx, h, stream)
	defer s.closeAll()
	err = s.run(in, recvErr)
	slox.Debug(h.ctx, "realtime session ended", "session", s.id, "label", s.label, "error", err)
	if d := s.d; d != nil {
		slox.Debug(h.ctx, "rt.session.close", "session", s.id, "label", s.label, "duration_ms", realtime.Ms(time.Since(d.opened)),
			"views_opened", d.viewsOpened, "views_open", len(s.views), "data_msgs", d.dataMsgs, "data_bytes", d.dataBytes,
			"control_msgs", d.controlMsgs, "stalls", d.stalls, "stall_ms", realtime.Ms(d.stallTime), "error", err)
	}
	return err
}

type sentData struct {
	seq  uint64
	size uint64
}

type session struct {
	ctx    context.Context
	h      *Handler
	cfg    Config
	stream kladosv1connect.RealtimeServiceSessionServerStream
	id     string
	label  string

	seq      uint64
	acked    uint64
	credit   uint64
	inFlight []sentData
	inBytes  uint64
	lastRecv time.Time
	lastPing time.Time

	lastFlush time.Time
	flushAt   *time.Timer
	pending   bool

	notes *notifier
	// Debug logging only; nil otherwise.
	d *sessionDiag

	views map[uint32]*viewSub
	// Whose turn the credit is (rotation.go).
	turn rotation

	unknownLogged bool
	watches       map[uint32]*watchSub
	streams       map[uint32]*streamSub
	panels        map[uint32]*panelSub
	part          partInput
	topics        *topicQueue
	requests      map[uint32]*request
	control       []*kladosv1.ServerMessage
}

func newSession(ctx context.Context, h *Handler, stream kladosv1connect.RealtimeServiceSessionServerStream) *session {
	idBytes := make([]byte, 8)
	_, _ = rand.Read(idBytes)
	notes := newNotifier()
	var d *sessionDiag
	if h.dbg {
		d = &sessionDiag{opened: time.Now()}
	}
	return &session{
		d:        d,
		ctx:      ctx,
		h:        h,
		cfg:      h.cfg,
		stream:   stream,
		id:       hex.EncodeToString(idBytes),
		notes:    notes,
		views:    map[uint32]*viewSub{},
		watches:  map[uint32]*watchSub{},
		streams:  map[uint32]*streamSub{},
		panels:   map[uint32]*panelSub{},
		topics:   newTopicQueue(h.cfg.Limits.MaxTopicQueueBytes, notes.poke),
		requests: map[uint32]*request{},
	}
}

func protocolError(code connect.Code, msg string) error {
	return connect.NewError(code, msg)
}

func (s *session) run(in <-chan *kladosv1.ClientMessage, recvErr <-chan error) error {
	hello, err := s.awaitHello(in, recvErr)
	if err != nil {
		return err
	}
	if hello.GetProtocolVersion() != ProtocolVersion {
		return protocolError(connect.CodeFailedPrecondition, "unsupported protocol version")
	}
	s.label = hello.GetClientLabel()
	s.credit = s.grantCredit(hello.GetCreditBytes())
	if err := s.sendWelcome(); err != nil {
		return err
	}
	s.lastPing = time.Now()
	slox.Debug(s.h.ctx, "realtime session started", "session", s.id, "label", s.label, "credit", s.credit)
	if s.d != nil {
		slox.Debug(s.h.ctx, "rt.session.open", "session", s.id, "label", s.label, "credit", s.credit, "peer", peerOf(s.ctx),
			"heartbeat_s", s.cfg.HeartbeatInterval.Seconds(), "tick_ms", realtime.Ms(s.cfg.Tick), "hello_ms", realtime.Ms(time.Since(s.d.opened)))
	}

	check := min(s.cfg.HeartbeatInterval, s.cfg.HeartbeatTimeout/4)
	ticker := time.NewTicker(check)
	defer ticker.Stop()
	s.flushAt = time.NewTimer(time.Hour)
	s.flushAt.Stop()
	defer s.flushAt.Stop()

	for {
		immediate := false
		select {
		case <-s.h.ctx.Done():
			return protocolError(connect.CodeUnavailable, "server shutting down")
		case <-s.ctx.Done():
			return nil
		case err := <-recvErr:
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		case msg := <-in:
			s.lastRecv = time.Now()
			if err := s.handle(msg); err != nil {
				return err
			}
			immediate = true
		case now := <-ticker.C:
			if now.Sub(s.lastRecv) >= s.cfg.HeartbeatTimeout {
				if s.d != nil {
					slox.Debug(s.h.ctx, "rt.session.heartbeat.timeout", "session", s.id, "silent_ms", realtime.Ms(now.Sub(s.lastRecv)))
				}
				return protocolError(connect.CodeDeadlineExceeded, "heartbeat timeout")
			}
			if now.Sub(s.lastPing) >= s.cfg.HeartbeatInterval {
				if s.d != nil && now.Sub(s.lastRecv) >= s.cfg.HeartbeatInterval {
					// Nothing from the client since before the previous ping.
					slox.Debug(s.h.ctx, "rt.session.heartbeat.miss", "session", s.id, "silent_ms", realtime.Ms(now.Sub(s.lastRecv)),
						"timeout_ms", realtime.Ms(s.cfg.HeartbeatTimeout))
				}
				s.lastPing = now
				s.control = append(s.control, &kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_Ping{Ping: &kladosv1.Ping{}}})
				immediate = true
			}
		case <-s.notes.wake:
			s.pending = true
		case <-s.notes.urgent:
			// A panel's first state: no tick (panelSub.fresh).
			s.pending = true
			immediate = true
		case <-s.flushAt.C:
			immediate = true
		}
		if s.pending && !immediate {
			if wait := s.cfg.Tick - time.Since(s.lastFlush); wait > 0 {
				s.flushAt.Reset(wait)
				continue
			}
		}
		if err := s.flush(); err != nil {
			return err
		}
	}
}

func (s *session) awaitHello(in <-chan *kladosv1.ClientMessage, recvErr <-chan error) (*kladosv1.Hello, error) {
	timer := time.NewTimer(s.cfg.HeartbeatTimeout)
	defer timer.Stop()
	select {
	case msg := <-in:
		s.lastRecv = time.Now()
		if err := checkSize(msg); err != nil {
			return nil, err
		}
		hello := msg.GetHello()
		if hello == nil {
			return nil, protocolError(connect.CodeInvalidArgument, "first message must be Hello")
		}
		return hello, nil
	case err := <-recvErr:
		if errors.Is(err, io.EOF) {
			return nil, protocolError(connect.CodeInvalidArgument, "session closed before Hello")
		}
		return nil, err
	case <-timer.C:
		return nil, protocolError(connect.CodeDeadlineExceeded, "no Hello")
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	case <-s.h.ctx.Done():
		return nil, protocolError(connect.CodeUnavailable, "server shutting down")
	}
}

func (s *session) grantCredit(requested uint64) uint64 {
	if requested == 0 {
		return s.cfg.DefaultCredit
	}
	return min(max(requested, s.cfg.MinCredit), s.cfg.MaxCredit)
}

func (s *session) sendWelcome() error {
	l := s.cfg.Limits
	return s.sendControl(&kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_Welcome{Welcome: &kladosv1.Welcome{
		SessionId:         s.id,
		ProtocolVersion:   ProtocolVersion,
		CreditBytes:       s.credit,
		HeartbeatInterval: durationpb.New(s.cfg.HeartbeatInterval),
		HeartbeatTimeout:  durationpb.New(s.cfg.HeartbeatTimeout),
		Limits: &kladosv1.Limits{
			MaxViews:               uint32(l.MaxViews),
			MaxObjectWatches:       uint32(l.MaxObjectWatches),
			MaxTopics:              uint32(l.MaxTopics),
			MaxWindowRows:          uint32(l.MaxWindowRows),
			MaxClientMessageBytes:  realtime.MaxClientMessageBytes,
			MaxTopicQueueBytes:     uint32(l.MaxTopicQueueBytes),
			MaxInflightRequests:    uint32(l.MaxInflightRequests),
			MaxFetchObjects:        uint32(l.MaxFetchObjects),
			MaxResolveKeys:         uint32(l.MaxResolveKeys),
			MaxObjectStreams:       uint32(l.MaxObjectStreams),
			MaxObjectStreamObjects: uint32(l.MaxObjectStreamObjects),
			MaxPanels:              uint32(l.MaxPanels),
			MaxPanelsPerPlugin:     uint32(l.MaxPanelsPerPlugin),
		},
		Features: s.features(),
	}}})
}

// FeatureLoadDetails in Welcome.features: load plans (section 22), with
// ViewStatus.details_*, LoadDetails and object fidelities.
const FeatureLoadDetails = "load_details"

// FeatureCellFacets in Welcome.features: FacetRequest.KIND_CELL and
// FilterTerm.FIELD_CELL.
const FeatureCellFacets = "cell_facets"

func (s *session) features() []string {
	out := []string{FeatureLoadDetails, FeatureCellFacets}
	if s.h.backend.ObjectStreams != nil {
		out = append(out, "object_stream")
	}
	if s.h.backend.Panels != nil {
		out = append(out, FeaturePanels, FeaturePanelInput)
		out = append(out, s.h.backend.Panels.Versions()...)
	}
	if s.h.dbg {
		out = append(out, FeatureDebugLog)
	}
	return out
}

// checkSize applies the client message limit on transports that do not
// (HTTP/2, in-process); the WebSocket transport rejects earlier.
func checkSize(msg *kladosv1.ClientMessage) error {
	if proto.Size(msg) > realtime.MaxClientMessageBytes {
		return protocolError(connect.CodeResourceExhausted, "client message exceeds the size limit")
	}
	return nil
}

func (s *session) handle(msg *kladosv1.ClientMessage) error {
	if err := checkSize(msg); err != nil {
		return err
	}
	switch m := msg.GetMsg().(type) {
	case *kladosv1.ClientMessage_Hello:
		return protocolError(connect.CodeInvalidArgument, "duplicate Hello")
	case *kladosv1.ClientMessage_Ack:
		return s.ack(m.Ack.GetAppliedSeq())
	case *kladosv1.ClientMessage_Pong:
	case *kladosv1.ClientMessage_OpenView:
		s.openView(m.OpenView)
	case *kladosv1.ClientMessage_UpdateView:
		s.updateView(m.UpdateView)
	case *kladosv1.ClientMessage_SetWindow:
		s.setWindow(m.SetWindow)
	case *kladosv1.ClientMessage_CloseView:
		s.closeView(m.CloseView.GetViewId())
	case *kladosv1.ClientMessage_LoadDetails:
		s.loadDetails(m.LoadDetails.GetViewId())
	case *kladosv1.ClientMessage_WatchObject:
		s.watchObject(m.WatchObject)
	case *kladosv1.ClientMessage_Unwatch:
		s.unwatch(m.Unwatch.GetWatchId())
	case *kladosv1.ClientMessage_SubscribeTopics:
		s.subscribeTopics(m.SubscribeTopics)
	case *kladosv1.ClientMessage_Unsubscribe:
		s.topics.remove(m.Unsubscribe.GetSubId())
	case *kladosv1.ClientMessage_ResolveKeys:
		s.resolveKeys(m.ResolveKeys)
	case *kladosv1.ClientMessage_FetchObjects:
		s.fetchObjects(m.FetchObjects)
	case *kladosv1.ClientMessage_GetFacets:
		s.getFacets(m.GetFacets)
	case *kladosv1.ClientMessage_WatchObjects:
		s.watchObjects(m.WatchObjects)
	case *kladosv1.ClientMessage_UnwatchObjects:
		s.unwatchObjects(m.UnwatchObjects.GetStreamId())
	case *kladosv1.ClientMessage_OpenPanel:
		s.openPanel(m.OpenPanel)
	case *kladosv1.ClientMessage_ClosePanel:
		s.closePanel(m.ClosePanel.GetPanelId())
	case *kladosv1.ClientMessage_UpdatePanelHost:
		s.updatePanelHost(m.UpdatePanelHost)
	case *kladosv1.ClientMessage_UpdatePanelInput:
		s.updatePanelInput(m.UpdatePanelInput)
	default:
		if !s.unknownLogged {
			s.unknownLogged = true
			slox.Warn(s.h.ctx, "ignoring unknown realtime client message", "session", s.id, "label", s.label)
		}
	}
	return nil
}

func (s *session) ack(applied uint64) error {
	if applied > s.seq || applied < s.acked {
		return protocolError(connect.CodeInvalidArgument, "ack outside the sent range")
	}
	s.acked = applied
	n := 0
	for n < len(s.inFlight) && s.inFlight[n].seq <= applied {
		s.inBytes -= s.inFlight[n].size
		n++
	}
	s.inFlight = s.inFlight[n:]
	return nil
}

func (s *session) subError(kind kladosv1.SubKind, id uint32, err error) {
	s.control = append(s.control, &kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_SubError{SubError: &kladosv1.SubError{
		Kind:    kind,
		Id:      id,
		Code:    kladosv1.ErrorCode(realtime.CodeOf(err)),
		Message: err.Error(),
	}}})
}

func (s *session) sendControl(msg *kladosv1.ServerMessage) error {
	s.seq++
	msg.Seq = s.seq
	if s.d != nil {
		s.d.controlMsgs++
	}
	return s.stream.Send(msg)
}

// sendData sends msg if the credit allows it. sent is false when it does
// not; msg is then left untouched so the caller can retry with fresher state.
func (s *session) sendData(msg *kladosv1.ServerMessage) (sent bool, err error) {
	msg.Seq = s.seq + 1
	size := uint64(proto.Size(msg))
	if s.inBytes > 0 && s.inBytes+size > s.credit {
		return false, nil
	}
	s.seq++
	s.inFlight = append(s.inFlight, sentData{seq: s.seq, size: size})
	s.inBytes += size
	if s.d != nil {
		s.d.dataMsgs++
		s.d.dataBytes += int64(size)
		s.d.lastSize = size
	}
	return true, s.stream.Send(msg)
}

// flush sends queued control messages, then as much data as the credit
// allows. Anything left stays dirty and goes out after the next Ack.
func (s *session) flush() error {
	s.pending = false
	s.lastFlush = time.Now()
	s.collectNotes()
	s.queueStatuses()
	s.queuePanelEnds()
	for _, id := range s.topics.overflows() {
		if s.d != nil {
			slox.Debug(s.h.ctx, "rt.session.topic.overflow", "session", s.id, "sub", id)
		}
		s.control = append(s.control, &kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_TopicOverflow{TopicOverflow: &kladosv1.TopicOverflow{SubId: id}}})
	}
	if err := s.sendQueuedControl(); err != nil {
		return err
	}
	if err := s.flushData(); err != nil {
		return err
	}
	// Flushing data can fail a subscription (a stream past its cap); its
	// SubError must not wait for the next flush, which may never come.
	return s.sendQueuedControl()
}

func (s *session) sendQueuedControl() error {
	for _, msg := range s.control {
		if err := s.sendControl(msg); err != nil {
			return err
		}
	}
	s.control = s.control[:0]
	return nil
}

func (s *session) flushData() error {
	if s.inBytes > 0 && s.inBytes >= s.credit {
		if s.d != nil {
			s.flushBlocked(s.viewsDirty())
		}
		return nil
	}
	classes := [classCount]func() (bool, error){
		classViews: s.flushViews, classWatches: s.flushWatches, classTopics: s.flushTopics,
		classRequests: s.flushRequests, classStreams: s.flushStreams, classPanels: s.flushPanels,
	}
	first := s.turn.class
	for i := range classCount {
		blocked, err := classes[(first+i)%classCount]()
		if err != nil || blocked {
			if s.d != nil && err == nil {
				s.flushBlocked(true)
			}
			return err
		}
	}
	if s.d != nil {
		s.flushBlocked(false)
	}
	return nil
}

// viewsDirty reports whether a view waits to send (debug log only).
func (s *session) viewsDirty() bool {
	for _, v := range s.views {
		if v.dirty {
			return true
		}
	}
	return false
}

// closeAll closes every subscription, each on its own: one whose backend
// panics must not keep the others open.
func (s *session) closeAll() {
	each := func(ids []uint32, fn func(uint32)) {
		for _, id := range ids {
			func() {
				defer s.h.contain("close", nil)
				fn(id)
			}()
		}
	}
	each(slices.Collect(maps.Keys(s.views)), s.closeView)
	each(slices.Collect(maps.Keys(s.watches)), s.unwatch)
	each(slices.Collect(maps.Keys(s.streams)), s.unwatchObjects)
	each(slices.Collect(maps.Keys(s.panels)), s.closePanel)
	each(s.topics.ids(), s.topics.remove)
}
