package exec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	"github.com/gorilla/websocket"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/Vilsol/klados/internal/cluster"
)

// fakeExecutor stands in for the SPDY executor. Like client-go's, it returns
// as soon as ctx ends without waiting for the stream goroutine, whose writes
// to Stdout must then come unstuck on their own.
type fakeExecutor struct {
	stream   func(ctx context.Context, opts remotecommand.StreamOptions) error
	finished chan struct{}
}

func (f *fakeExecutor) Stream(opts remotecommand.StreamOptions) error {
	return f.StreamWithContext(context.Background(), opts)
}

func (f *fakeExecutor) StreamWithContext(ctx context.Context, opts remotecommand.StreamOptions) error {
	errCh := make(chan error, 1)
	go func() {
		defer close(f.finished)
		errCh <- f.stream(ctx, opts)
	}()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// execHarness runs a Manager behind a real websocket server whose route
// mirrors /ws/exec/{id}: upgrade, HandleConn, close.
type execHarness struct {
	t       *testing.T
	m       *Manager
	srv     *httptest.Server
	handled chan string

	mu        sync.Mutex
	executors map[string]*fakeExecutor // by pod name
}

func newExecHarness(t *testing.T, ctx context.Context, writeTimeout time.Duration) *execHarness {
	t.Helper()
	checkNoGoroutineLeak(t)
	h := &execHarness{t: t, handled: make(chan string, 16), executors: map[string]*fakeExecutor{}}
	h.m = NewManager(&fakeProvider{conn: fakeConn()}, slox.Into(ctx, slog.Default()))
	if writeTimeout > 0 {
		h.m.writeTimeout = writeTimeout
	}
	h.m.newExecutor = func(_ *cluster.Connection, s *execSession) (remotecommand.Executor, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.executors[s.podName], nil
	}
	upgrader := websocket.Upgrader{}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		id := strings.TrimPrefix(r.URL.Path, "/")
		h.m.HandleConn(id, conn)
		h.handled <- id
	}))
	t.Cleanup(h.srv.Close)
	return h
}

// open starts a session streamed by stream and dials it.
func (h *execHarness) open(stream func(ctx context.Context, opts remotecommand.StreamOptions) error) (string, *websocket.Conn, *fakeExecutor) {
	h.t.Helper()
	exe := &fakeExecutor{stream: stream, finished: make(chan struct{})}
	h.mu.Lock()
	pod := fmt.Sprintf("pod-%d", len(h.executors))
	h.executors[pod] = exe
	h.mu.Unlock()
	id, err := h.m.OpenSession("ctx", "ns", pod, "c", "sh")
	testza.AssertNoError(h.t, err)
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(h.srv.URL, "http")+"/"+id, nil)
	testza.AssertNoError(h.t, err)
	h.t.Cleanup(func() { _ = client.Close() })
	return id, client, exe
}

func (h *execHarness) waitHandled(id string) {
	h.t.Helper()
	select {
	case got := <-h.handled:
		testza.AssertEqual(h.t, id, got)
	case <-time.After(10 * time.Second):
		h.t.Fatal("HandleConn did not return")
	}
}

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not finish", what)
	}
}

// checkNoGoroutineLeak fails the test if goroutines outlive it. Registered
// first, it runs after every other cleanup has closed servers and clients.
func checkNoGoroutineLeak(t *testing.T) {
	t.Helper()
	before := runtime.NumGoroutine()
	t.Cleanup(func() {
		deadline := time.Now().Add(10 * time.Second)
		for runtime.NumGoroutine() > before {
			if time.Now().After(deadline) {
				buf := make([]byte, 1<<20)
				t.Fatalf("goroutines leaked: %d before, %d after\n%s", before, runtime.NumGoroutine(), buf[:runtime.Stack(buf, true)])
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
}

func testPayload(size int) []byte {
	p := make([]byte, size)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range p {
		p[i] = byte(r.Uint32())
	}
	return p
}

// writeAll writes payload in chunks through one reused buffer, as io.Copy does.
func writeAll(w interface{ Write([]byte) (int, error) }, payload []byte, chunk int) error {
	buf := make([]byte, chunk)
	for off := 0; off < len(payload); off += chunk {
		n := copy(buf, payload[off:])
		if _, err := w.Write(buf[:n]); err != nil {
			return err
		}
	}
	return nil
}

func readBytes(t *testing.T, client *websocket.Conn, want int) []byte {
	t.Helper()
	var got []byte
	_ = client.SetReadDeadline(time.Now().Add(30 * time.Second))
	for len(got) < want {
		mt, msg, err := client.ReadMessage()
		if err != nil {
			break
		}
		if mt == websocket.BinaryMessage {
			got = append(got, msg...)
		}
	}
	return got
}

// A client that falls behind must slow the shell down, not lose its output.
func TestHandleConn_SlowReaderGetsEveryByte(t *testing.T) {
	h := newExecHarness(t, context.Background(), 0)
	payload := testPayload(16 << 20)
	id, client, exe := h.open(func(_ context.Context, opts remotecommand.StreamOptions) error {
		return writeAll(opts.Stdout, payload, 32<<10)
	})

	time.Sleep(300 * time.Millisecond)
	got := readBytes(t, client, len(payload))

	testza.AssertEqual(t, len(payload), len(got))
	testza.AssertTrue(t, bytes.Equal(payload, got), "output arrived corrupted or out of order")
	waitClosed(t, exe.finished, "stream")
	h.waitHandled(id)
}

// flood writes to Stdout until a write fails, recording whether one is stuck.
type flood struct {
	inWrite atomic.Bool
	since   atomic.Int64
}

func (f *flood) run(_ context.Context, opts remotecommand.StreamOptions) error {
	buf := bytes.Repeat([]byte("x"), 32<<10)
	for {
		f.since.Store(time.Now().UnixNano())
		f.inWrite.Store(true)
		_, err := opts.Stdout.Write(buf)
		f.inWrite.Store(false)
		if err != nil {
			return err
		}
	}
}

// waitBlocked returns once a single Write has been stuck for a while, which
// happens only after the client stopped reading and every buffer filled.
func (f *flood) waitBlocked(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !(f.inWrite.Load() && time.Since(time.Unix(0, f.since.Load())) > 300*time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("stdout never blocked")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHandleConn_SaysWhyTheShellFailed(t *testing.T) {
	h := newExecHarness(t, t.Context(), 0)
	id, client, _ := h.open(func(context.Context, remotecommand.StreamOptions) error {
		return errors.New(`exec: "bash": executable file not found in $PATH`)
	})
	_ = client.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, data, err := client.ReadMessage()
	testza.AssertNoError(t, err)
	testza.AssertContains(t, string(data), `"bash": executable file not found`)
	h.waitHandled(id)
}

func TestHandleConn_BlockedWrite_SessionClose(t *testing.T) {
	h := newExecHarness(t, context.Background(), 0)
	f := &flood{}
	id, _, exe := h.open(f.run)
	f.waitBlocked(t)

	h.m.CloseSession(id)

	waitClosed(t, exe.finished, "stream")
	h.waitHandled(id)
}

func TestHandleConn_BlockedWrite_ClientDisconnect(t *testing.T) {
	h := newExecHarness(t, context.Background(), 0)
	f := &flood{}
	id, client, exe := h.open(f.run)
	f.waitBlocked(t)

	_ = client.Close()

	waitClosed(t, exe.finished, "stream")
	h.waitHandled(id)
}

func TestHandleConn_BlockedWrite_ContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newExecHarness(t, ctx, 0)
	f := &flood{}
	id, _, exe := h.open(f.run)
	f.waitBlocked(t)

	cancel()

	waitClosed(t, exe.finished, "stream")
	h.waitHandled(id)
}

// A client that stays connected but never reads again is given up on.
func TestHandleConn_BlockedWrite_ClientStopsReading(t *testing.T) {
	h := newExecHarness(t, context.Background(), 300*time.Millisecond)
	f := &flood{}
	id, _, exe := h.open(f.run)

	waitClosed(t, exe.finished, "stream")
	h.waitHandled(id)
}

func TestHandleConn_BlockedWrite_StdinAndResizeFlow(t *testing.T) {
	h := newExecHarness(t, context.Background(), 0)
	f := &flood{}
	stdin := make(chan string, 16)
	takeSize := make(chan struct{})
	sizes := make(chan remotecommand.TerminalSize, 16)
	id, client, exe := h.open(func(ctx context.Context, opts remotecommand.StreamOptions) error {
		go func() {
			buf := make([]byte, 64)
			for {
				n, err := opts.Stdin.Read(buf)
				if err != nil {
					return
				}
				stdin <- string(buf[:n])
			}
		}()
		go func() {
			<-takeSize
			for {
				size := opts.TerminalSizeQueue.Next()
				if size == nil {
					return
				}
				sizes <- *size
			}
		}()
		return f.run(ctx, opts)
	})
	f.waitBlocked(t)

	for i := uint16(1); i <= 20; i++ {
		testza.AssertNoError(t, client.WriteMessage(websocket.TextMessage, fmt.Appendf(nil, `{"type":"resize","cols":%d,"rows":%d}`, i, i)))
	}
	testza.AssertNoError(t, client.WriteMessage(websocket.BinaryMessage, []byte("ping")))
	select {
	case got := <-stdin:
		testza.AssertEqual(t, "ping", got)
	case <-time.After(10 * time.Second):
		t.Fatal("stdin did not reach the stream while stdout was blocked")
	}

	close(takeSize)
	select {
	case got := <-sizes:
		testza.AssertEqual(t, remotecommand.TerminalSize{Width: 20, Height: 20}, got)
	case <-time.After(10 * time.Second):
		t.Fatal("resize did not reach the stream while stdout was blocked")
	}
	select {
	case got := <-sizes:
		t.Fatalf("stale resize %v after the latest", got)
	case <-time.After(100 * time.Millisecond):
	}

	h.m.CloseSession(id)
	waitClosed(t, exe.finished, "stream")
	h.waitHandled(id)
}

func TestHandleConn_BlockedSessionDoesNotStallOthers(t *testing.T) {
	h := newExecHarness(t, context.Background(), 0)
	f := &flood{}
	blockedID, _, blockedExe := h.open(f.run)
	f.waitBlocked(t)

	payload := testPayload(4 << 20)
	id, client, exe := h.open(func(_ context.Context, opts remotecommand.StreamOptions) error {
		return writeAll(opts.Stdout, payload, 32<<10)
	})
	got := readBytes(t, client, len(payload))
	testza.AssertTrue(t, bytes.Equal(payload, got), "second session's output incomplete")
	waitClosed(t, exe.finished, "stream")
	h.waitHandled(id)

	h.m.CloseSession(blockedID)
	waitClosed(t, blockedExe.finished, "blocked stream")
	h.waitHandled(blockedID)
}

// pump hands the client's binary messages to a channel, closed on read error.
func pump(client *websocket.Conn) <-chan []byte {
	msgs := make(chan []byte, 64)
	go func() {
		defer close(msgs)
		for {
			mt, msg, err := client.ReadMessage()
			if err != nil {
				return
			}
			if mt == websocket.BinaryMessage {
				msgs <- msg
			}
		}
	}()
	return msgs
}

// startOnStdin waits for one stdin read before running next, so a control
// message the client sent first has been applied when output starts.
func startOnStdin(next func(ctx context.Context, opts remotecommand.StreamOptions) error) func(ctx context.Context, opts remotecommand.StreamOptions) error {
	return func(ctx context.Context, opts remotecommand.StreamOptions) error {
		if _, err := opts.Stdin.Read(make([]byte, 16)); err != nil {
			return err
		}
		return next(ctx, opts)
	}
}

func TestHandleConn_PauseHoldsOutputUntilResume(t *testing.T) {
	h := newExecHarness(t, context.Background(), 0)
	payload := testPayload(16 << 20)
	id, client, exe := h.open(startOnStdin(func(_ context.Context, opts remotecommand.StreamOptions) error {
		return writeAll(opts.Stdout, payload, 32<<10)
	}))
	msgs := pump(client)

	testza.AssertNoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"pause"}`)))
	testza.AssertNoError(t, client.WriteMessage(websocket.BinaryMessage, []byte("go")))
	select {
	case msg := <-msgs:
		t.Fatalf("%d bytes arrived while paused", len(msg))
	case <-time.After(500 * time.Millisecond):
	}

	testza.AssertNoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"resume"}`)))
	var got []byte
	timeout := time.After(30 * time.Second)
	for len(got) < len(payload) {
		select {
		case msg, ok := <-msgs:
			if !ok {
				t.Fatalf("connection closed after %d of %d bytes", len(got), len(payload))
			}
			got = append(got, msg...)
		case <-timeout:
			t.Fatalf("only %d of %d bytes arrived after resume", len(got), len(payload))
		}
	}
	testza.AssertTrue(t, bytes.Equal(payload, got), "output arrived corrupted or out of order")
	waitClosed(t, exe.finished, "stream")
	h.waitHandled(id)
}

func TestHandleConn_SessionCloseWhilePaused(t *testing.T) {
	h := newExecHarness(t, context.Background(), 0)
	f := &flood{}
	id, client, exe := h.open(startOnStdin(f.run))

	testza.AssertNoError(t, client.WriteMessage(websocket.TextMessage, []byte(`{"type":"pause"}`)))
	testza.AssertNoError(t, client.WriteMessage(websocket.BinaryMessage, []byte("go")))
	f.waitBlocked(t)

	h.m.CloseSession(id)

	waitClosed(t, exe.finished, "stream")
	h.waitHandled(id)
}
