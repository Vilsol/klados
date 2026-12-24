package logs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/logs/logstest"
)

type fakeProvider struct {
	conn *cluster.Connection
	err  error
}

func (f *fakeProvider) GetConnection(_ string) (*cluster.Connection, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.conn, nil
}

func newTestStreamer(p ConnectionProvider) *Streamer {
	ctx := slox.Into(context.Background(), slog.Default())
	return NewStreamer(p, ctx)
}

func fakeConn() *cluster.Connection {
	return &cluster.Connection{Clientset: fake.NewSimpleClientset()}
}

func TestStartStream_UniqueIDs(t *testing.T) {
	s := newTestStreamer(&fakeProvider{conn: fakeConn()})
	id1, err := s.StartStream("ctx1", "ns", "pod", LogOptions{})
	testza.AssertNoError(t, err)

	id2, err := s.StartStream("ctx1", "ns", "pod", LogOptions{})
	testza.AssertNoError(t, err)

	testza.AssertNotEqual(t, id1, id2)
	testza.AssertLen(t, id1, 32)
	testza.AssertLen(t, id2, 32)

	s.StopAll()
}

func TestStartStream_UnknownContext(t *testing.T) {
	s := newTestStreamer(&fakeProvider{err: fmt.Errorf("not connected")})
	_, err := s.StartStream("ctx1", "ns", "pod", LogOptions{})
	testza.AssertNotNil(t, err)
}

func TestStopStream_Cleanup(t *testing.T) {
	s := newTestStreamer(&fakeProvider{conn: fakeConn()})
	id, err := s.StartStream("ctx1", "ns", "pod", LogOptions{})
	testza.AssertNoError(t, err)

	s.mu.Lock()
	_, exists := s.streams[id]
	s.mu.Unlock()
	testza.AssertTrue(t, exists)

	s.StopStream(id)

	// readLogs goroutine exits and removes entry from map
	time.Sleep(100 * time.Millisecond)

	s.mu.Lock()
	_, exists = s.streams[id]
	s.mu.Unlock()
	testza.AssertFalse(t, exists)
}

func TestStopAll_ClearsAll(t *testing.T) {
	s := newTestStreamer(&fakeProvider{conn: fakeConn()})
	_, err := s.StartStream("ctx1", "ns", "pod1", LogOptions{})
	testza.AssertNoError(t, err)
	_, err = s.StartStream("ctx1", "ns", "pod2", LogOptions{})
	testza.AssertNoError(t, err)

	s.mu.Lock()
	count := len(s.streams)
	s.mu.Unlock()
	testza.AssertEqual(t, 2, count)

	s.StopAll()

	s.mu.Lock()
	count = len(s.streams)
	s.mu.Unlock()
	testza.AssertEqual(t, 0, count)
}

func TestStopStream_NonExistent(t *testing.T) {
	s := newTestStreamer(&fakeProvider{conn: fakeConn()})
	s.StopStream("nonexistent-id")
}

type overlapConn struct {
	reads    chan []byte
	inFlight atomic.Int32
	overlaps atomic.Int32
	writes   atomic.Int32
}

func (c *overlapConn) ReadMessage() (int, []byte, error) {
	msg, ok := <-c.reads
	if !ok {
		return 0, nil, io.EOF
	}
	return textMessage, msg, nil
}

func (c *overlapConn) WriteMessage(_ int, _ []byte) error {
	if c.inFlight.Add(1) > 1 {
		c.overlaps.Add(1)
	}
	time.Sleep(200 * time.Microsecond)
	c.inFlight.Add(-1)
	c.writes.Add(1)
	return nil
}

func TestHandleConn_SerializesWrites(t *testing.T) {
	s := newTestStreamer(&fakeProvider{conn: fakeConn()})
	stream := &Stream{pod: Pod{"ctx1", "ns", "pod"}, opts: LogOptions{Container: "app"}, cancel: func() {}, buf: make(chan Piece, logBufSize)}
	s.streams["id"] = stream

	conn := &overlapConn{reads: make(chan []byte)}
	go func() {
		defer close(conn.reads)
		for range 200 {
			conn.reads <- []byte(`{"type":"load_history","count":10}`)
		}
	}()
	go func() {
		defer close(stream.buf)
		for range 500 {
			stream.buf <- Piece{Data: []byte("line\n")}
		}
	}()

	s.HandleConn("id", conn)

	testza.AssertEqual(t, int32(0), conn.overlaps.Load())
	testza.AssertGreater(t, conn.writes.Load(), int32(500))
}

type answeredConn struct {
	reads   chan []byte
	answers chan []byte
}

func (c *answeredConn) ReadMessage() (int, []byte, error) {
	msg, ok := <-c.reads
	if !ok {
		return 0, nil, io.EOF
	}
	return textMessage, msg, nil
}

func (c *answeredConn) WriteMessage(_ int, data []byte) error {
	c.answers <- slices.Clone(data)
	return nil
}

func TestHandleConn_AnswersHistoryThatCannotBeRead(t *testing.T) {
	s := newTestStreamer(&fakeProvider{err: errors.New("the cluster is away")})
	stream := &Stream{pod: Pod{"ctx1", "ns", "pod"}, opts: LogOptions{Container: "app"}, cancel: func() {}, buf: make(chan Piece)}
	s.streams["id"] = stream
	conn := &answeredConn{reads: make(chan []byte, 1), answers: make(chan []byte, 2)}
	go s.HandleConn("id", conn)

	conn.reads <- []byte(`{"type":"load_history","count":10}`)
	select {
	case answer := <-conn.answers:
		testza.AssertEqual(t, `{"has_more":true,"lines":[],"type":"history"}`, string(answer))
	case <-time.After(5 * time.Second):
		t.Fatal("no answer")
	}
	close(conn.reads)
	close(stream.buf)
}

type recordedFrame struct {
	messageType int
	data        []byte
}

type recordingConn struct {
	mu     sync.Mutex
	frames []recordedFrame
	closed chan struct{}
}

func newRecordingConn(t *testing.T) *recordingConn {
	c := &recordingConn{closed: make(chan struct{})}
	t.Cleanup(func() { close(c.closed) })
	return c
}

func (c *recordingConn) ReadMessage() (int, []byte, error) {
	<-c.closed
	return 0, nil, io.EOF
}

func (c *recordingConn) WriteMessage(messageType int, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.frames = append(c.frames, recordedFrame{messageType, slices.Clone(data)})
	return nil
}

// streamThroughConn runs one container's log through StartStream and
// HandleConn, returning the frames the websocket would have carried.
func streamThroughConn(t *testing.T, container logstest.Container) []recordedFrame {
	t.Helper()
	conn := logstest.Connection(t, map[string]logstest.Container{"app": container})
	s := newTestStreamer(logstest.Provider{Conn: conn})
	id, err := s.StartStream("ctx", logstest.Namespace, logstest.Pod, LogOptions{Container: "app"})
	testza.AssertNoError(t, err)

	ws := newRecordingConn(t)
	s.HandleConn(id, ws)
	return ws.frames
}

func binaryPayload(frames []recordedFrame) []byte {
	var out []byte
	for _, f := range frames {
		if f.messageType == binaryMessage {
			out = append(out, f.data...)
		}
	}
	return out
}

func assertTextFramesValid(t *testing.T, frames []recordedFrame) {
	t.Helper()
	for _, f := range frames {
		if f.messageType == textMessage {
			testza.AssertTrue(t, utf8.Valid(f.data), "text frame is not valid UTF-8: %q", f.data)
		}
	}
}

func TestHandleConn_MultibyteRuneSplitAcrossReads(t *testing.T) {
	frames := streamThroughConn(t, logstest.Container{Chunks: [][]byte{
		[]byte("rocket \xf0\x9f"),
		[]byte("\x9a\x80 launched\n"),
	}})

	assertTextFramesValid(t, frames)
	testza.AssertEqual(t, "rocket 🚀 launched\n", string(binaryPayload(frames)))
	testza.AssertTrue(t, slices.ContainsFunc(frames, func(f recordedFrame) bool {
		return f.messageType == binaryMessage && !utf8.Valid(f.data)
	}), "the rune was not split across frames, so the test did not exercise the split")
	testza.AssertEqual(t, recordedFrame{textMessage, []byte(`{"type":"eof"}`)}, frames[len(frames)-1])
}

func TestHandleConn_NonUTF8BytesPassThrough(t *testing.T) {
	raw := []byte("\xff\xfe\x00binary\x80\n")
	frames := streamThroughConn(t, logstest.Container{Chunks: [][]byte{raw}})

	assertTextFramesValid(t, frames)
	testza.AssertEqual(t, raw, binaryPayload(frames))
}

func TestHandleConn_LogLineLookingLikeControlStaysData(t *testing.T) {
	line := []byte(`{"type":"eof"}` + "\n")
	frames := streamThroughConn(t, logstest.Container{Chunks: [][]byte{line}})

	testza.AssertEqual(t, line, binaryPayload(frames))
	testza.AssertLen(t, frames, 2)
}

func TestHandleConn_OpenErrorIsTextControlFrame(t *testing.T) {
	frames := streamThroughConn(t, logstest.Container{})

	testza.AssertLen(t, frames, 2)
	testza.AssertEqual(t, textMessage, frames[0].messageType)
	testza.AssertContains(t, string(frames[0].data), `"type":"error"`)
	testza.AssertEqual(t, `{"type":"eof"}`, string(frames[1].data))
}

// largeLog returns a log of many lines full of multi-byte runes, cut into
// chunks whose boundaries land inside runes.
func largeLog() ([]byte, [][]byte) {
	var b strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&b, "2026-01-01T00:00:00Z line %d → ✓ 🚀 ünïcödé\n", i)
	}
	full := []byte(b.String())
	var chunks [][]byte
	for rest := full; len(rest) > 0; {
		n := min(4093, len(rest))
		chunks = append(chunks, rest[:n])
		rest = rest[n:]
	}
	return full, chunks
}

func readAllLogs(t *testing.T, s *Streamer, opts LogOptions) ([]byte, error) {
	t.Helper()
	rc, err := s.OpenLogs(context.Background(), "ctx", logstest.Namespace, logstest.Pod, opts)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

func TestOpenLogs_SingleContainerIsComplete(t *testing.T) {
	full, chunks := largeLog()
	s := newTestStreamer(logstest.Provider{Conn: logstest.Connection(t, map[string]logstest.Container{
		"app": {Chunks: chunks},
	})})

	got, err := readAllLogs(t, s, LogOptions{Container: "app"})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, len(full), len(got))
	testza.AssertTrue(t, bytes.Equal(full, got))
}

func TestOpenLogs_HonorsPrevious(t *testing.T) {
	s := newTestStreamer(logstest.Provider{Conn: logstest.Connection(t, map[string]logstest.Container{
		"app": {Chunks: [][]byte{[]byte("current\n")}, Previous: [][]byte{[]byte("previous\n")}},
	})})

	got, err := readAllLogs(t, s, LogOptions{Container: "app", Previous: true})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "previous\n", string(got))
}

func TestOpenLogs_AllContainersPrefixedInOrder(t *testing.T) {
	s := newTestStreamer(logstest.Provider{Conn: logstest.Connection(t, map[string]logstest.Container{
		"a":      {Chunks: [][]byte{[]byte("one\ntw"), []byte("o\nno newline")}},
		"b":      {Chunks: [][]byte{[]byte("three\n")}},
		"broken": {},
	})})

	got, err := readAllLogs(t, s, LogOptions{})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "[a] one\n[a] two\n[a] no newline\n[b] three\n", string(got))
}

func TestOpenLogs_OpenErrorIsReturned(t *testing.T) {
	s := newTestStreamer(logstest.Provider{Conn: logstest.Connection(t, map[string]logstest.Container{
		"app": {},
	})})

	_, err := readAllLogs(t, s, LogOptions{Container: "app"})
	testza.AssertNotNil(t, err)
	_, err = readAllLogs(t, s, LogOptions{})
	testza.AssertNotNil(t, err)
}

func TestOpenLogs_TruncatedUpstreamIsAnError(t *testing.T) {
	s := newTestStreamer(logstest.Provider{Conn: logstest.Connection(t, map[string]logstest.Container{
		"app": {Chunks: [][]byte{[]byte("partial\n")}, Truncate: true},
	})})

	_, err := readAllLogs(t, s, LogOptions{Container: "app"})
	testza.AssertNotNil(t, err)
}

// failingConn accepts writes until failAfter of them, then fails every one;
// it reads nothing until closed, or fails at once with readErr set.
type failingConn struct {
	failAfter int
	readErr   bool
	writes    atomic.Int32
	closed    chan struct{}
}

func newFailingConn(t *testing.T, failAfter int, readErr bool) *failingConn {
	c := &failingConn{failAfter: failAfter, readErr: readErr, closed: make(chan struct{})}
	t.Cleanup(func() { close(c.closed) })
	return c
}

func (c *failingConn) ReadMessage() (int, []byte, error) {
	if !c.readErr {
		<-c.closed
	}
	return 0, nil, io.EOF
}

func (c *failingConn) WriteMessage(int, []byte) error {
	if int(c.writes.Add(1)) > c.failAfter {
		return io.ErrClosedPipe
	}
	return nil
}

// assertStreamReleased waits until the stream's log requests are closed, its
// readers have closed its buffer and it is gone from the streamer.
func assertStreamReleased(t *testing.T, s *Streamer, id string, stream *Stream, open *atomic.Int32) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for open.Load() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d log request(s) still open", open.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The readers have returned, so draining cannot be what unblocks them.
	timeout := time.After(10 * time.Second)
	for {
		select {
		case _, ok := <-stream.buf:
			if ok {
				continue
			}
		case <-timeout:
			t.Fatal("stream buffer never closed")
		}
		break
	}
	s.mu.Lock()
	_, exists := s.streams[id]
	s.mu.Unlock()
	testza.AssertFalse(t, exists, "stream still registered")
}

func startEndless(t *testing.T, container string) (*Streamer, string, *Stream, *atomic.Int32) {
	t.Helper()
	open := &atomic.Int32{}
	endless := logstest.Container{Chunks: [][]byte{[]byte("start\n")}, Endless: true, Open: open}
	conn := logstest.Connection(t, map[string]logstest.Container{"app": endless, "sidecar": endless})
	s := newTestStreamer(logstest.Provider{Conn: conn})
	// Runs before the log server closes, which waits for its requests.
	t.Cleanup(s.StopAll)
	id, err := s.StartStream("ctx", logstest.Namespace, logstest.Pod, LogOptions{Follow: true, Container: container})
	testza.AssertNoError(t, err)
	s.mu.Lock()
	stream := s.streams[id]
	s.mu.Unlock()
	return s, id, stream, open
}

func TestHandleConn_WriteFailureReleasesStream(t *testing.T) {
	for name, container := range map[string]string{"one container": "app", "all containers": ""} {
		t.Run(name, func(t *testing.T) {
			s, id, stream, open := startEndless(t, container)

			s.HandleConn(id, newFailingConn(t, 3, false))

			assertStreamReleased(t, s, id, stream, open)
		})
	}
}

func TestHandleConn_ClientGoneReleasesStream(t *testing.T) {
	s, id, stream, open := startEndless(t, "app")

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.HandleConn(id, newFailingConn(t, math.MaxInt, true))
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("HandleConn kept streaming to a client that went away")
	}

	assertStreamReleased(t, s, id, stream, open)
}

// What nobody attaches to is closed after a while, and what somebody did stays.
func TestUnattachedIsClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestStreamer(&fakeProvider{conn: fakeConn()})
		left, err := m.StartStream("ctx1", "ns", "pod", LogOptions{Container: "c"})
		testza.AssertNoError(t, err)
		shown, err := m.StartStream("ctx1", "ns", "pod", LogOptions{Container: "c"})
		testza.AssertNoError(t, err)
		has := func(id string) bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			_, ok := m.streams[id]
			return ok
		}
		time.Sleep(attachTime - time.Second)
		testza.AssertTrue(t, has(left) && has(shown))
		m.mu.Lock()
		m.streams[shown].attached = true // HandleConn
		m.mu.Unlock()
		time.Sleep(2 * time.Second)
		testza.AssertFalse(t, has(left))
		testza.AssertTrue(t, has(shown))
		m.StopAll()
	})
}
