package exec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"

	"github.com/Vilsol/slox"
	"k8s.io/client-go/tools/remotecommand"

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
	sizes   *sizeQueue
	stdin   *stdinBuffer
	out     chan []byte
	done    chan struct{} // closed once the program is over, with err
	err     error
	rest    []byte // of the chunk that Read is at
}

// maxAnswers is how many bytes may wait for the program for Answer to add more.
const maxAnswers = 64 << 10

var errNotRead = errors.New("the program does not read its input")

// EndedError ends a shell that its cluster does not allow any more, or that it
// refuses to open. Reason is for the user.
type EndedError struct{ Reason string }

func (e *EndedError) Error() string { return e.Reason }

// Open starts a shell, which runs until it ends by itself, or ctx does. Close it
// in the end.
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
	if reason := m.refused(session.ctxName); reason != "" {
		return nil, &EndedError{Reason: reason}
	}
	kconn, err := m.connMgr.GetConnection(session.ctxName)
	if err != nil {
		return nil, err
	}
	executor, err := m.newExecutor(kconn, session)
	if err != nil {
		return nil, err
	}

	ctx, stop := context.WithCancel(cluster.Writing(cluster.FailFast(session.ctx), nil))
	sh := &Shell{
		m: m, session: session, ctx: ctx, stop: stop, sizes: newSizeQueue(ctx.Done()), stdin: newStdinBuffer(),
		out: make(chan []byte, execBufSize), done: make(chan struct{}),
	}
	context.AfterFunc(ctx, sh.stdin.Close)
	go func() {
		output := heardWriter{output{sh}, kconn}
		sh.err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{
			Stdin: sh.stdin, Stdout: output, Stderr: output, Tty: true, TerminalSizeQueue: sh.sizes,
		})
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
			if sh.refused() != nil {
				return
			}
		}
	}
}

// refused ends the shell if the guard says so, and says it.
func (sh *Shell) refused() error {
	reason := sh.m.refused(sh.session.ctxName)
	if reason == "" {
		return nil
	}
	sh.session.end(reason)
	return &EndedError{Reason: reason}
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
// well, or why it did not: *EndedError, the end of the ctx, or what the cluster
// says.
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
	if err := sh.refused(); err != nil {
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
	return sh.Write(p)
}

// Resize tells the program the size of its terminal. Not to be called from two
// goroutines at once.
func (sh *Shell) Resize(cols, rows uint16) {
	sh.sizes.push(remotecommand.TerminalSize{Width: cols, Height: rows})
}

// Close ends the shell. What it wrote and nobody read is lost.
func (sh *Shell) Close() { sh.m.CloseSession(sh.session.id) }
