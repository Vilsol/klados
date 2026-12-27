package exec

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sasha-s/go-deadlock"
	"io"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Vilsol/slox"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/Vilsol/klados/internal/caught"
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

func init() {
	_ = corev1.AddToScheme(scheme)
}

type execSession struct {
	id        string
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

// Write is false once nobody will read it.
func (b *stdinBuffer) Write(p []byte) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	b.buf.Write(p)
	b.cond.Signal()
	return true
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

func (b *stdinBuffer) waiting() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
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
	// began is what Auto began with in an image, "" if it has no shell.
	began   map[image]string
	connMgr ConnectionProvider
	ctx     context.Context

	// writeTimeout bounds one websocket write, so a client that stops
	// reading without disconnecting cannot hold a session open forever.
	writeTimeout time.Duration

	// newExecutor is replaced in tests by an executor that needs no cluster.
	newExecutor func(kconn *cluster.Connection, session *execSession, command []string) (remotecommand.Executor, error)

	// guard (SetGuard) and how often a running session asks it.
	guard        func(ctxName string) string
	pollInterval time.Duration
}

// SetGuard sets the check a session's cluster must pass while the session
// lives: before its shell starts, right before each request for one goes out,
// before each input it is sent, and every pollInterval while it runs. A
// non-empty answer ends the session, with that reason in the EndedError, and in
// the websocket's close frame. Call before sessions open.
func (m *Manager) SetGuard(guard func(ctxName string) string) {
	m.guard = guard
}

// refused ends a session if the guard says so, and says it.
func (m *Manager) refused(session *execSession) error {
	if m.guard == nil {
		return nil
	}
	reason := m.guard(session.ctxName)
	if reason == "" {
		return nil
	}
	session.end(reason)
	return &EndedError{Reason: reason}
}

func NewManager(connMgr ConnectionProvider, ctx context.Context) *Manager {
	return &Manager{
		sessions:     make(map[string]*execSession),
		connMgr:      connMgr,
		ctx:          ctx,
		writeTimeout: defaultWriteTimeout,
		newExecutor:  podExecutor,
		pollInterval: defaultPollInterval,
	}
}

// OpenSession prepares a shell, by its name or Auto, that starts once HandleConn has a
// websocket for it.
func (m *Manager) OpenSession(ctxName, ns, podName, container, shell string) (string, error) {
	session, err := m.newSession(m.ctx, ctxName, ns, podName, container, shell)
	if err != nil {
		return "", err
	}
	time.AfterFunc(attachTime, func() {
		m.mu.Lock()
		attached := session.attached
		m.mu.Unlock()
		if !attached {
			m.CloseSession(session.id)
		}
	})
	return session.id, nil
}

func (m *Manager) newSession(ctx context.Context, ctxName, ns, podName, container, shell string) (*execSession, error) {
	if _, err := m.connMgr.GetConnection(ctxName); err != nil {
		return nil, fmt.Errorf("getting connection: %w", err)
	}

	id, err := newID()
	if err != nil {
		return nil, err
	}

	sessionCtx, cancel := context.WithCancel(ctx)
	session := &execSession{
		id:        id,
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

	slox.Info(m.ctx, "exec session opened", "pod", podName, "container", container)
	return session, nil
}

func buildExecRequest(kconn *cluster.Connection, session *execSession, command []string) *rest.Request {
	req := kconn.Clientset.CoreV1().RESTClient().Post().
		Resource("pods").
		Name(session.podName).
		Namespace(session.ns).
		SubResource("exec").
		Param("container", session.container).
		Param("stdin", "true").
		Param("stdout", "true").
		Param("stderr", "true").
		Param("tty", "true")
	for _, word := range command {
		req.Param("command", word)
	}
	return req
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
		m.sendError(conn, errors.New("session not found"))
		return
	}

	defer m.CloseSession(sessionID)
	shell, err := m.start(session)
	if ended, ok := errors.AsType[*EndedError](err); ok {
		slox.Info(m.ctx, "exec session refused on attach", "id", sessionID, "reason", ended.Reason)
		closeWithReason(conn, ended.Reason)
		return
	}
	if err != nil {
		slox.Warn(m.ctx, "exec session failed to start", "id", sessionID, "error", err)
		m.sendError(conn, err)
		return
	}

	out := &wsWriter{ctx: shell.ctx, conn: conn, timeout: m.writeTimeout}

	// Read WS messages: binary = stdin, text = control. A client that goes
	// away ends the session; nothing would read its output.
	go func() {
		defer shell.stop()
		defer caught.Panic(m.ctx, "reading what goes to a shell", nil)
		for {
			mt, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			switch mt {
			case binaryMessage:
				if _, err := shell.Write(msg); err != nil {
					return
				}
			case textMessage:
				var cm controlMsg
				if json.Unmarshal(msg, &cm) != nil {
					continue
				}
				switch cm.Type {
				case "resize":
					shell.Resize(cm.Cols, cm.Rows)
				case "pause":
					out.pause()
				case "resume":
					out.resume()
				}
			}
		}
	}()

	// The route closes conn after this, which frees a write that is stuck.
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		if name, began := shell.Began(); began && session.shell == Auto {
			tell(conn, m.writeTimeout, map[string]string{"type": "shell", "name": name})
		}
		for chunk := shell.next(); chunk != nil; chunk = shell.next() {
			if !out.write(chunk) {
				shell.stop()
			}
		}
	}()
	select {
	case <-sent:
	case <-shell.ctx.Done():
	}
	<-shell.done
	if reason := session.endReason(); reason != "" {
		slox.Info(m.ctx, "exec session ended by its guard", "id", sessionID, "reason", reason)
		closeWithReason(conn, reason)
	} else if shell.err != nil && shell.ctx.Err() == nil {
		m.sendError(conn, shell.err)
	}
}

// sendError tells the terminal why its shell ended, or never began. Not a close
// frame: what a runtime says is longer than one can hold.
func (m *Manager) sendError(conn Conn, err error) {
	tell(conn, m.writeTimeout, map[string]string{"type": "error", "message": cluster.Cause(err)})
}

func tell(conn Conn, timeout time.Duration, what map[string]string) {
	msg, _ := json.Marshal(what)
	_ = conn.SetWriteDeadline(time.Now().Add(timeout))
	_ = conn.WriteMessage(textMessage, msg)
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

// EndContext ends the shells of a context, for a reason that their terminals show.
func (m *Manager) EndContext(ctxName, reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, session := range m.sessions {
		if session.ctxName == ctxName {
			session.end(reason)
		}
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
	execBufSize         = 32
	defaultWriteTimeout = 60 * time.Second
	defaultPollInterval = 500 * time.Millisecond
)

// wsWriter carries a shell's output to the websocket. For a client that does not
// take it, no more is taken from the Shell; a write that fails, or takes longer
// than timeout, ends the session.
//
// The client pauses it while its terminal catches up. A paused session holds
// its output, like a terminal stopped with XOFF, until resume, close or
// disconnect; there is then no write, so no deadline runs.
type wsWriter struct {
	ctx     context.Context
	conn    Conn
	timeout time.Duration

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

// write sends a chunk, and is false once nothing can be sent any more.
func (w *wsWriter) write(chunk []byte) bool {
	if !w.waitResumed() {
		return false
	}
	_ = w.conn.SetWriteDeadline(time.Now().Add(w.timeout))
	if err := w.conn.WriteMessage(binaryMessage, chunk); err != nil {
		slox.Debug(w.ctx, "exec websocket write failed", "error", err)
		return false
	}
	return true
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

func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generating id: %w", err)
	}
	return hex.EncodeToString(b), nil
}
