package exec

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/gorilla/websocket"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/Vilsol/klados/internal/cluster"
)

const roReason = `shell closed: cluster "prod" is read-only`

// readStdin is a stream that keeps what the shell reads until ctx ends.
func readStdin(got *lockedBuf) func(ctx context.Context, opts remotecommand.StreamOptions) error {
	return func(ctx context.Context, opts remotecommand.StreamOptions) error {
		buf := make([]byte, 64)
		for {
			n, err := opts.Stdin.Read(buf)
			got.write(buf[:n])
			if err != nil {
				<-ctx.Done()
				return nil
			}
		}
	}
}

type lockedBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuf) write(p []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// closeReason reads until the server closes the websocket and returns the
// close frame's code and reason.
func closeReason(t *testing.T, client *websocket.Conn) (int, string) {
	t.Helper()
	_ = client.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		_, _, err := client.ReadMessage()
		if err == nil {
			continue
		}
		var ce *websocket.CloseError
		if errors.As(err, &ce) {
			return ce.Code, ce.Text
		}
		t.Fatalf("no close frame: %v", err)
		return 0, ""
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A running shell whose cluster turns read-only is ended within the poll
// interval, with the reason in the close frame, though nobody types.
func TestHandleConn_GuardEndsARunningShell(t *testing.T) {
	h := newExecHarness(t, context.Background(), 0)
	h.m.pollInterval = 20 * time.Millisecond
	var readOnly atomic.Bool
	h.m.SetGuard(func(string) string {
		if readOnly.Load() {
			return roReason
		}
		return ""
	})
	var got lockedBuf
	id, client, exe := h.open(readStdin(&got))
	testza.AssertNoError(t, client.WriteMessage(websocket.BinaryMessage, []byte("ls\n")))
	waitFor(t, "input to reach the shell", func() bool { return got.String() == "ls\n" })

	readOnly.Store(true)
	code, reason := closeReason(t, client)
	testza.AssertEqual(t, websocket.ClosePolicyViolation, code)
	testza.AssertEqual(t, roReason, reason)
	h.waitHandled(id)
	waitClosed(t, exe.finished, "the stream")
	testza.AssertEqual(t, "ls\n", got.String())
}

// Input that arrives after the cluster turned read-only, before the next
// poll, never reaches the shell: the session ends at that input.
func TestHandleConn_GuardRefusesInput(t *testing.T) {
	h := newExecHarness(t, context.Background(), 0)
	h.m.pollInterval = time.Hour
	var readOnly atomic.Bool
	h.m.SetGuard(func(string) string {
		if readOnly.Load() {
			return roReason
		}
		return ""
	})
	var got lockedBuf
	id, client, exe := h.open(readStdin(&got))
	testza.AssertNoError(t, client.WriteMessage(websocket.BinaryMessage, []byte("a")))
	waitFor(t, "input to reach the shell", func() bool { return got.String() == "a" })

	readOnly.Store(true)
	testza.AssertNoError(t, client.WriteMessage(websocket.BinaryMessage, []byte("rm -rf /\n")))
	_, reason := closeReason(t, client)
	testza.AssertEqual(t, roReason, reason)
	h.waitHandled(id)
	waitClosed(t, exe.finished, "the stream")
	testza.AssertEqual(t, "a", got.String())
}

// A session opened while writable but attached after the cluster turned
// read-only never starts its stream, and cannot be attached again.
func TestHandleConn_GuardRefusesAttach(t *testing.T) {
	h := newExecHarness(t, context.Background(), 0)
	h.m.SetGuard(func(string) string { return roReason })
	started := make(chan struct{}, 1)
	id, client, _ := h.open(func(ctx context.Context, opts remotecommand.StreamOptions) error {
		started <- struct{}{}
		_, _ = io.Copy(io.Discard, opts.Stdin)
		return nil
	})
	_, reason := closeReason(t, client)
	testza.AssertEqual(t, roReason, reason)
	h.waitHandled(id)
	select {
	case <-started:
		t.Fatal("the stream started on a read-only cluster")
	default:
	}
	h.m.mu.Lock()
	_, still := h.m.sessions[id]
	h.m.mu.Unlock()
	testza.AssertFalse(t, still, "the session is gone: no second attach")
}

// Why a shell never began, or broke off, reaches the terminal in full.
func TestHandleConn_SaysWhyItEnded(t *testing.T) {
	why := errors.New("cannot exec in a stopped container: " + strings.Repeat("x", 300))
	message := func(client *websocket.Conn) string {
		_ = client.SetReadDeadline(time.Now().Add(10 * time.Second))
		for {
			kind, data, err := client.ReadMessage()
			testza.AssertNoError(t, err)
			if err != nil || kind == websocket.TextMessage {
				return string(data)
			}
		}
	}
	h := newExecHarness(t, context.Background(), 0)
	id, client, _ := h.open(func(_ context.Context, opts remotecommand.StreamOptions) error {
		_, _ = opts.Stdout.Write([]byte("last words"))
		return why
	})
	testza.AssertEqual(t, `{"message":"`+why.Error()+`","type":"error"}`, message(client))
	h.waitHandled(id)

	h.m.newExecutor = func(*cluster.Connection, *execSession, []string) (remotecommand.Executor, error) { return nil, why }
	id, client, _ = h.open(nil)
	testza.AssertContains(t, message(client), why.Error())
	h.waitHandled(id)
}
