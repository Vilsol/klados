package exec

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/sasha-s/go-deadlock"
	"io"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Vilsol/slox"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/Vilsol/klados/internal/cluster"
)

// Conn is the subset of a websocket connection the exec plane needs. Both
// gofiber/websocket and gorilla/websocket conns satisfy it, keeping this
// package independent of the HTTP stack that upgraded the connection.
type Conn interface {
	ReadMessage() (messageType int, p []byte, err error)
	WriteMessage(messageType int, data []byte) error
	SetWriteDeadline(t time.Time) error
}

// RFC 6455 opcodes, matching the constants of both websocket libraries, and
// the close code of a session its guard ended.
const (
	textMessage          = 1
	binaryMessage        = 2
	closeMessage         = 8
	closePolicyViolation = 1008
)

var scheme = runtime.NewScheme()
var codecs = serializer.NewCodecFactory(scheme)

func init() {
	_ = corev1.AddToScheme(scheme)
}

type execSession struct {
	ctxName   string
	ns        string
	podName   string
	container string
	shell     string
	ctx       context.Context
	cancel    context.CancelFunc

	// attached: a terminal shows it, or did. Manager.mu held.
	attached bool

	mu     sync.Mutex
	reason string // why the guard ended the session
}

// attachTime is how long a session that no terminal shows is kept: a plugin can
// open any number.
const attachTime = time.Minute

// end cancels the session for reason; the first reason stays.
func (s *execSession) end(reason string) {
	s.mu.Lock()
	if s.reason == "" {
		s.reason = reason
	}
	s.mu.Unlock()
	s.cancel()
}

func (s *execSession) endReason() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reason
}

// controlMsg is a text frame from the client: a resize, or pause and resume
// of output for the terminal's flow control.
type controlMsg struct {
	Type string `json:"type"`
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// sizeQueue holds only the latest terminal size: a resize that arrives
// before the previous one was taken replaces it, so the last size always wins.
type sizeQueue struct {
	ch   chan remotecommand.TerminalSize
	done <-chan struct{}
}

func newSizeQueue(done <-chan struct{}) *sizeQueue {
	return &sizeQueue{ch: make(chan remotecommand.TerminalSize, 1), done: done}
}

// push must have a single caller; it never blocks.
func (s *sizeQueue) push(size remotecommand.TerminalSize) {
	for {
		select {
		case s.ch <- size:
			return
		default:
		}
		select {
		case <-s.ch:
		default:
		}
	}
}

func (s *sizeQueue) Next() *remotecommand.TerminalSize {
	select {
	case size := <-s.ch:
		return &size
	case <-s.done:
		return nil
	}
}

// stdinBuffer queues keystrokes for the remote stream without ever blocking
// the websocket reader. A remote shell stalled on its output also stops
// reading input, and a blocked reader would no longer see resizes or the
// client going away.
type stdinBuffer struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    bytes.Buffer
	closed bool
}

func newStdinBuffer() *stdinBuffer {
	b := &stdinBuffer{}
	b.cond = sync.NewCond(&b.mu)
	return b
}

func (b *stdinBuffer) Write(p []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Write(p)
	b.cond.Signal()
}

func (b *stdinBuffer) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for b.buf.Len() == 0 && !b.closed {
		b.cond.Wait()
	}
	if b.buf.Len() == 0 {
		return 0, io.EOF
	}
	return b.buf.Read(p)
}

func (b *stdinBuffer) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.cond.Broadcast()
}

type ConnectionProvider interface {
	GetConnection(contextName string) (*cluster.Connection, error)
}

type Manager struct {
	mu       deadlock.Mutex
	sessions map[string]*execSession
	connMgr  ConnectionProvider
	ctx      context.Context

	// writeTimeout bounds one websocket write, so a client that stops
	// reading without disconnecting cannot hold a session open forever.
	writeTimeout time.Duration

	// newExecutor is replaced in tests by an executor that needs no cluster.
	newExecutor func(kconn *cluster.Connection, session *execSession) (remotecommand.Executor, error)

	// guard (SetGuard) and how often a running session asks it.
	guard        func(ctxName string) string
	pollInterval time.Duration
}

// SetGuard sets the check a session's cluster must pass while the session
// lives: before it attaches, before each input it sends, and every
// pollInterval while it runs. A non-empty answer ends the session, with
// that reason in the websocket's close frame. Call before sessions open.
func (m *Manager) SetGuard(guard func(ctxName string) string) {
	m.guard = guard
}

func (m *Manager) refused(ctxName string) string {
	if m.guard == nil {
		return ""
	}
	return m.guard(ctxName)
}

func NewManager(connMgr ConnectionProvider, ctx context.Context) *Manager {
	return &Manager{
		sessions:     make(map[string]*execSession),
		connMgr:      connMgr,
		ctx:          ctx,
		writeTimeout: defaultWriteTimeout,
		newExecutor:  spdyExecutor,
		pollInterval: defaultPollInterval,
	}
}

func spdyExecutor(kconn *cluster.Connection, session *execSession) (remotecommand.Executor, error) {
	return remotecommand.NewSPDYExecutor(kconn.Config, "POST", buildExecRequest(kconn, session).URL())
}

func (m *Manager) OpenSession(ctxName, ns, podName, container, shell string) (string, error) {
	if _, err := m.connMgr.GetConnection(ctxName); err != nil {
		return "", fmt.Errorf("getting connection: %w", err)
	}

	id, err := newID()
	if err != nil {
		return "", err
	}

	sessionCtx, cancel := context.WithCancel(m.ctx)
	session := &execSession{
		ctxName:   ctxName,
		ns:        ns,
		podName:   podName,
		container: container,
		shell:     shell,
		ctx:       sessionCtx,
		cancel:    cancel,
	}

	m.mu.Lock()
	m.sessions[id] = session
	m.mu.Unlock()
	time.AfterFunc(attachTime, func() {
		m.mu.Lock()
		attached := session.attached
		m.mu.Unlock()
		if !attached {
			m.CloseSession(id)
		}
	})

	slox.Info(m.ctx, "exec session opened", "id", id, "pod", podName, "container", container)
	return id, nil
}

func buildExecRequest(kconn *cluster.Connection, session *execSession) *rest.Request {
	return kconn.Clientset.CoreV1().RESTClient().Post().
		Resource("pods").
		Name(session.podName).
		Namespace(session.ns).
		SubResource("exec").
		Param("container", session.container).
		Param("stdin", "true").
		Param("stdout", "true").
		Param("stderr", "true").
		Param("tty", "true").
		Param("command", "env").
		Param("command", "TERM=xterm-256color").
		Param("command", session.shell)
}

func (m *Manager) HandleConn(sessionID string, conn Conn) {
	m.mu.Lock()
	session, ok := m.sessions[sessionID]
	if ok {
		session.attached = true
	}
	m.mu.Unlock()

	if !ok {
		slox.Warn(m.ctx, "exec session not found", "id", sessionID)
		_ = conn.WriteMessage(textMessage, []byte(`{"type":"error","message":"session not found"}`))
		return
	}

	defer func() {
		m.CloseSession(sessionID)
	}()

	if reason := m.refused(session.ctxName); reason != "" {
		slox.Info(m.ctx, "exec session refused on attach", "id", sessionID, "reason", reason)
		closeWithReason(conn, reason)
		return
	}

	kconn, err := m.connMgr.GetConnection(session.ctxName)
	if err != nil {
		slox.Warn(m.ctx, "exec session lost connection", "id", sessionID, "error", err)
		return
	}

	executor, err := m.newExecutor(kconn, session)
	if err != nil {
		slox.Warn(m.ctx, "exec session failed to create executor", "id", sessionID, "error", err)
		return
	}

	ctx, cancel := context.WithCancel(cluster.Writing(cluster.FailFast(session.ctx), nil))
	defer cancel()

	sq := newSizeQueue(ctx.Done())
	stdin := newStdinBuffer()
	defer stdin.Close()

	out := newWSWriter(ctx, cancel, conn, m.writeTimeout)
	heard := heardWriter{out, kconn}

	// Read WS messages: binary = stdin, text = control. A client that goes
	// away ends the session; nothing would read its output.
	go func() {
		defer cancel()
		defer stdin.Close()
		for {
			mt, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			switch mt {
			case binaryMessage:
				if reason := m.refused(session.ctxName); reason != "" {
					session.end(reason)
					return
				}
				stdin.Write(msg)
			case textMessage:
				var cm controlMsg
				if json.Unmarshal(msg, &cm) != nil {
					continue
				}
				switch cm.Type {
				case "resize":
					sq.push(remotecommand.TerminalSize{Width: cm.Cols, Height: cm.Rows})
				case "pause":
					out.pause()
				case "resume":
					out.resume()
				}
			}
		}
	}()

	if m.guard != nil {
		go func() {
			tick := time.NewTicker(m.pollInterval)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					if reason := m.refused(session.ctxName); reason != "" {
						session.end(reason)
						return
					}
				}
			}
		}()
	}

	err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdin:             stdin,
		Stdout:            heard,
		Stderr:            heard,
		Tty:               true,
		TerminalSizeQueue: sq,
	})
	out.flush()
	if err != nil && ctx.Err() == nil {
		slox.Warn(m.ctx, "exec stream ended with error", "id", sessionID, "error", err)
	}
	if reason := session.endReason(); reason != "" {
		slox.Info(m.ctx, "exec session ended by its guard", "id", sessionID, "reason", reason)
		closeWithReason(conn, reason)
	}
}

// heardWriter tells the connection that its cluster is alive: a shell has a
// TCP connection of its own that nothing else watches.
type heardWriter struct {
	io.Writer
	conn *cluster.Connection
}

func (w heardWriter) Write(p []byte) (int, error) {
	w.conn.Heard()
	return w.Writer.Write(p)
}

// closeWithReason sends a websocket close frame carrying reason (the
// terminal shows it), when conn can send control frames.
func closeWithReason(conn Conn, reason string) {
	c, ok := conn.(interface {
		WriteControl(messageType int, data []byte, deadline time.Time) error
	})
	if !ok {
		return
	}
	// A close frame's payload is at most 125 bytes: the code and the reason.
	for len(reason) > 123 {
		_, size := utf8.DecodeLastRuneInString(reason)
		reason = reason[:len(reason)-size]
	}
	payload := binary.BigEndian.AppendUint16(nil, closePolicyViolation)
	_ = c.WriteControl(closeMessage, append(payload, reason...), time.Now().Add(time.Second))
}

func (m *Manager) CloseSession(sessionID string) {
	m.mu.Lock()
	session, ok := m.sessions[sessionID]
	if ok {
		delete(m.sessions, sessionID)
	}
	m.mu.Unlock()

	if ok {
		slox.Debug(m.ctx, "exec session closed", "id", sessionID)
		session.cancel()
	}
}

func (m *Manager) StopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()

	for id, session := range m.sessions {
		session.cancel()
		delete(m.sessions, id)
	}
}

const (
	execBufSize         = 256
	defaultWriteTimeout = 60 * time.Second
	defaultPollInterval = 500 * time.Millisecond
)

// wsWriter carries the stream's output to the websocket in order and never
// drops it: once execBufSize chunks wait on a slow client, Write blocks, which
// stalls the remote stream and with it the shell, as a terminal does.
//
// A blocked Write ends when ctx does: on session close, client disconnect
// (the reader cancels), manager shutdown, or a failed or timed-out websocket
// write (drain cancels). The websocket is written only by drain, whose writes
// are bounded by timeout and also fail once the route closes the conn.
//
// The client pauses drain while its terminal catches up. A paused session
// holds its output, like a terminal stopped with XOFF, until resume, close or
// disconnect; drain is then not inside a write, so no deadline runs.
type wsWriter struct {
	ctx     context.Context
	cancel  context.CancelFunc
	conn    Conn
	timeout time.Duration
	ch      chan []byte
	done    chan struct{}

	mu      sync.Mutex
	resumed chan struct{} // non-nil while paused, closed on resume
}

func (w *wsWriter) pause() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.resumed == nil {
		w.resumed = make(chan struct{})
	}
}

func (w *wsWriter) resume() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.resumed != nil {
		close(w.resumed)
		w.resumed = nil
	}
}

func newWSWriter(ctx context.Context, cancel context.CancelFunc, conn Conn, timeout time.Duration) *wsWriter {
	w := &wsWriter{
		ctx:     ctx,
		cancel:  cancel,
		conn:    conn,
		timeout: timeout,
		ch:      make(chan []byte, execBufSize),
		done:    make(chan struct{}),
	}
	go w.drain()
	return w
}

func (w *wsWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	select {
	case w.ch <- bytes.Clone(p):
		return len(p), nil
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	}
}

func (w *wsWriter) drain() {
	defer close(w.done)
	for {
		select {
		case chunk := <-w.ch:
			if chunk == nil || !w.waitResumed() {
				return
			}
			_ = w.conn.SetWriteDeadline(time.Now().Add(w.timeout))
			if err := w.conn.WriteMessage(binaryMessage, chunk); err != nil {
				slox.Debug(w.ctx, "exec websocket write failed", "error", err)
				w.cancel()
				return
			}
		case <-w.ctx.Done():
			return
		}
	}
}

// waitResumed returns once output is not paused, false if ctx ends first.
func (w *wsWriter) waitResumed() bool {
	w.mu.Lock()
	resumed := w.resumed
	w.mu.Unlock()
	if resumed == nil {
		return true
	}
	select {
	case <-resumed:
		return true
	case <-w.ctx.Done():
		return false
	}
}

// flush waits for every chunk written so far to reach the websocket, unless
// the session is cancelled first. Writes must have stopped, as they have once
// StreamWithContext returns without ctx ending.
func (w *wsWriter) flush() {
	select {
	case w.ch <- nil:
	case <-w.ctx.Done():
		return
	}
	select {
	case <-w.done:
	case <-w.ctx.Done():
	}
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generating id: %w", err)
	}
	return hex.EncodeToString(b), nil
}
