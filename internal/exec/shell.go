package exec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
)

// Shell is a shell that runs in a container: Read has its output, Write and
// Resize are for its terminal, and never wait. HandleConn puts one behind a
// websocket.
//
// Output is never dropped: once execBufSize chunks wait to be read, the program
// waits, as it does for a terminal. So read it on a goroutine, and stop reading
// to pause it.
type Shell struct {
	m       *Manager
	session *execSession
	ctx     context.Context
	stop    context.CancelFunc
	stdin   *stdinBuffer
	typed   atomic.Bool
	out     chan []byte
	began   chan struct{} // closed once the shell runs, with name
	name    string
	done    chan struct{} // closed once the program is over, with err
	err     error
	rest    []byte // of the chunk that Read is at

	mu    sync.Mutex
	size  *remotecommand.TerminalSize // the last one, nil before the first
	sizes *sizeQueue                  // of the exec that runs
}

// maxAnswers is how many bytes may wait for the program for Answer to add more.
const maxAnswers = 64 << 10

var errNotRead = errors.New("the program does not read its input")

// EndedError ends a shell that its cluster does not allow any more, or that it
// refuses to open. Reason is for the user.
type EndedError struct{ Reason string }

func (e *EndedError) Error() string { return e.Reason }

// Open starts a shell, by its name or Auto, which runs until it ends by itself, or ctx
// does. Close it in the end.
func (m *Manager) Open(ctx context.Context, ctxName, ns, podName, container, shell string) (*Shell, error) {
	session, err := m.newSession(ctx, ctxName, ns, podName, container, shell)
	if err != nil {
		return nil, err
	}
	sh, err := m.start(session)
	if err != nil {
		m.CloseSession(session.id)
		return nil, err
	}
	context.AfterFunc(sh.ctx, func() { m.CloseSession(session.id) })
	return sh, nil
}

// start runs the shell of a session.
func (m *Manager) start(session *execSession) (*Shell, error) {
	if err := m.refused(session); err != nil {
		return nil, err
	}
	kconn, err := m.connMgr.GetConnection(session.ctxName)
	if err != nil {
		return nil, err
	}

	allowed := func() error { return m.refused(session) }
	ctx, stop := context.WithCancel(cluster.Writing(cluster.FailFast(session.ctx), allowed))
	sh := &Shell{
		m: m, session: session, ctx: ctx, stop: stop, stdin: newStdinBuffer(),
		out: make(chan []byte, execBufSize), began: make(chan struct{}), done: make(chan struct{}),
	}
	context.AfterFunc(ctx, sh.stdin.Close)
	go func() {
		_, sh.err = caught.Do(m.ctx, "running a shell", func() (struct{}, error) { return struct{}{}, sh.run(kconn) })
		if sh.err != nil && ctx.Err() == nil {
			slox.Warn(m.ctx, "exec stream ended with error", "id", session.id, "error", sh.err)
		}
		sh.stdin.Close()
		close(sh.done)
	}()
	if m.guard != nil {
		go sh.watch()
	}
	return sh, nil
}

func (sh *Shell) begins(name string) {
	sh.name = name
	close(sh.began)
}

// Began waits until the shell runs, and has its name, which is "" if Auto cannot tell.
// False if it ended before that. Nothing that it wrote is there earlier.
func (sh *Shell) Began() (name string, ok bool) {
	select {
	case <-sh.began:
	case <-sh.done:
	case <-sh.ctx.Done():
	}
	select {
	case <-sh.began:
		return sh.name, true
	default:
		return "", false
	}
}

// watch asks the guard while the shell runs.
func (sh *Shell) watch() {
	tick := time.NewTicker(sh.m.pollInterval)
	defer tick.Stop()
	for {
		select {
		case <-sh.ctx.Done():
			return
		case <-sh.done:
			return
		case <-tick.C:
			if sh.m.refused(sh.session) != nil {
				return
			}
		}
	}
}

// output is where the program writes.
type output struct{ sh *Shell }

func (o output) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	select {
	case o.sh.out <- bytes.Clone(p):
		return len(p), nil
	case <-o.sh.ctx.Done():
		return 0, o.sh.ctx.Err()
	}
}

// next waits for a chunk of output, and is nil once there will be none: all was
// taken that the program wrote, or the shell was ended.
func (sh *Shell) next() []byte {
	if sh.ctx.Err() != nil {
		return nil
	}
	select {
	case chunk := <-sh.out:
		return chunk
	case <-sh.ctx.Done():
		return nil
	case <-sh.done:
	}
	select {
	case chunk := <-sh.out:
		return chunk
	default:
		return nil
	}
}

// Read waits for output. After all of it comes io.EOF, if the program ended
// well, or why it did not: *EndedError, *NotFoundError, the end of the ctx, or what
// the cluster says.
func (sh *Shell) Read(p []byte) (int, error) {
	if len(sh.rest) == 0 {
		if sh.rest = sh.next(); sh.rest == nil {
			return 0, sh.end()
		}
	}
	n := copy(p, sh.rest)
	sh.rest = sh.rest[n:]
	return n, nil
}

func (sh *Shell) end() error {
	if reason := sh.session.endReason(); reason != "" {
		return &EndedError{Reason: reason}
	}
	if err := sh.ctx.Err(); err != nil {
		return err
	}
	if sh.err != nil {
		return sh.err
	}
	return io.EOF
}

// Write sends input, unless the shell has ended, or ends now because its cluster
// has become read-only.
func (sh *Shell) Write(p []byte) (int, error) {
	sh.typed.Store(true)
	return sh.write(p)
}

func (sh *Shell) write(p []byte) (int, error) {
	if err := sh.m.refused(sh.session); err != nil {
		return 0, err
	}
	if !sh.stdin.Write(p) {
		return 0, io.ErrClosedPipe
	}
	return len(p), nil
}

// Answer is Write for what the terminal says by itself, because the program asked
// it something. A program that asks and does not read gets no more answers.
func (sh *Shell) Answer(p []byte) (int, error) {
	if sh.stdin.waiting() > maxAnswers {
		return 0, errNotRead
	}
	return sh.write(p)
}

// Resize tells the program the size of its terminal.
func (sh *Shell) Resize(cols, rows uint16) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	sh.size = &remotecommand.TerminalSize{Width: cols, Height: rows}
	if sh.sizes != nil {
		sh.sizes.push(*sh.size)
	}
}

// sizesFor has the sizes of the terminal for an exec that ends with ctx.
func (sh *Shell) sizesFor(ctx context.Context) *sizeQueue {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	sh.sizes = newSizeQueue(ctx.Done())
	if sh.size != nil {
		sh.sizes.push(*sh.size)
	}
	return sh.sizes
}

// Close ends the shell. What it wrote and nobody read is lost.
func (sh *Shell) Close() { sh.m.CloseSession(sh.session.id) }
