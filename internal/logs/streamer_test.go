package logs

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/Vilsol/klados/internal/cluster"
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
	stream := &logStream{ctxName: "ctx1", ns: "ns", podName: "pod", cancel: func() {}, buf: make(chan []byte, logBufSize)}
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
			stream.buf <- []byte("line\n")
		}
	}()

	s.HandleConn("id", conn)

	testza.AssertEqual(t, int32(0), conn.overlaps.Load())
	testza.AssertGreater(t, conn.writes.Load(), int32(500))
}
