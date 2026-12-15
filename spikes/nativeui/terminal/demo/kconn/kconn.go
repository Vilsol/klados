// Package kconn connects the native terminal and log view to klados in
// process: exec sessions through internal/exec's Manager and log streams
// through internal/logs' Streamer, the same code paths the WebSocket
// routes (/ws/exec, /ws/logs) drive today. In place of a WebSocket it
// hands them a Conn whose messages are Go values: binary frames carry
// bytes, text frames JSON control messages, exactly as on the wire.
//
// This is the part of the spike that moves into the application (next to
// the services), probably as internal/ui/termconn.
package kconn

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/services"
)

// RFC 6455 opcodes, as internal/exec and internal/logs use them.
const (
	textMessage   = 1
	binaryMessage = 2
)

var errClosed = errors.New("connection closed")

type message struct {
	mt   int
	data []byte
}

// pipe is an in-process stand-in for a WebSocket connection: what klados
// reads comes from in, what it writes goes to onWrite.
type pipe struct {
	in      chan message
	done    chan struct{}
	once    sync.Once
	onWrite func(mt int, data []byte)
}

func newPipe(onWrite func(int, []byte)) *pipe {
	return &pipe{in: make(chan message, 4096), done: make(chan struct{}), onWrite: onWrite}
}

func (p *pipe) ReadMessage() (int, []byte, error) {
	select {
	case m := <-p.in:
		return m.mt, m.data, nil
	case <-p.done:
		return 0, nil, errClosed
	}
}

func (p *pipe) WriteMessage(mt int, data []byte) error {
	select {
	case <-p.done:
		return errClosed
	default:
	}
	p.onWrite(mt, data)
	return nil
}

// SetWriteDeadline is a no-op: onWrite never blocks on a network.
func (p *pipe) SetWriteDeadline(time.Time) error { return nil }

func (p *pipe) send(m message) {
	select {
	case p.in <- m:
	case <-p.done:
	}
}

func (p *pipe) close() { p.once.Do(func() { close(p.done) }) }

// Exec is one shell session in a pod's container.
type Exec struct {
	svc  *services.ExecService
	id   string
	p    *pipe
	done chan struct{}
	// Received counts the output bytes that reached the terminal.
	Received atomic.Int64
}

// OpenExec starts `shell` in a container through ExecService (internal/
// exec's Manager): output goes to out, called on one goroutine in order
// (parse it there; it is the session's reader). onEnd runs when the
// session ends.
func OpenExec(deps Deps, ctxName, ns, pod, container, shell string, out func([]byte), onEnd func()) (*Exec, error) {
	id, err := deps.Exec.OpenExecSession(ctxName, ns, pod, container, shell)
	if err != nil {
		return nil, err
	}
	e := &Exec{svc: deps.Exec, id: id, done: make(chan struct{})}
	e.p = newPipe(func(mt int, data []byte) {
		if mt == binaryMessage {
			e.Received.Add(int64(len(data)))
			out(data)
		}
	})
	mgr := deps.App.ExecManager()
	go func() {
		defer close(e.done)
		mgr.HandleConn(id, e.p)
		e.p.close()
		if onEnd != nil {
			onEnd()
		}
	}()
	return e, nil
}

// Write sends keystrokes (a binary frame, as the frontend does), in order;
// it blocks only when 4,096 frames are queued.
func (e *Exec) Write(b []byte) {
	e.p.send(message{binaryMessage, append([]byte(nil), b...)})
}

// Resize tells the program the terminal's size (a text frame
// {"type":"resize","cols":..,"rows":..}).
func (e *Exec) Resize(cols, rows int) {
	b, _ := json.Marshal(map[string]any{"type": "resize", "cols": cols, "rows": rows})
	e.p.send(message{textMessage, b})
}

// Close ends the session the way a closed WebSocket does: klados closes
// the program's stdin and the stream ends when the container side hangs
// up. (ExecService.CloseExecSession alone does not stop a running stream:
// the context it cancels is not the stream's.)
func (e *Exec) Close() {
	e.p.close()
	e.svc.CloseExecSession(e.id)
	select {
	case <-e.done:
	case <-time.After(5 * time.Second):
	}
}

// Done is closed when the session has ended.
func (e *Exec) Done() <-chan struct{} { return e.done }

// Logs is one log stream.
type Logs struct {
	svc  *services.LogService
	id   string
	p    *pipe
	done chan struct{}
	// EOF is set when the stream ended (a non-following stream, or the
	// container stopped); Err holds an error the server reported.
	EOF atomic.Bool
	Err atomic.Value
}

// OpenLogs streams a pod's logs (all containers when container is empty,
// each line prefixed [name] by the streamer) through LogService (internal/
// logs' Streamer). out receives raw log bytes in order on one goroutine.
func OpenLogs(deps Deps, ctxName, ns, pod string, opts logs.LogOptions, out func([]byte), onEnd func()) (*Logs, error) {
	id, err := deps.Log.StartLogStream(ctxName, ns, pod, opts)
	if err != nil {
		return nil, err
	}
	l := &Logs{svc: deps.Log, id: id, done: make(chan struct{})}
	l.p = newPipe(func(mt int, data []byte) {
		switch mt {
		case binaryMessage:
			out(data)
		case textMessage:
			var m struct{ Type, Message string }
			if json.Unmarshal(data, &m) == nil {
				switch m.Type {
				case "eof":
					l.EOF.Store(true)
				case "error":
					l.Err.Store(m.Message)
				}
			}
		}
	})
	streamer := deps.App.LogStreamer()
	go func() {
		defer close(l.done)
		streamer.HandleConn(id, l.p)
		if onEnd != nil {
			onEnd()
		}
	}()
	return l, nil
}

// Close stops the stream.
func (l *Logs) Close() {
	l.svc.StopLogStream(l.id)
	l.p.close()
	<-l.done
}

// Deps are the services kconn uses (from server.Deps).
type Deps struct {
	App  *services.AppService
	Exec *services.ExecService
	Log  *services.LogService
}
