package exec

import (
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/remotecommand"
)

// channels are the streams of a shell in one WebSocket, by protocol v5: every message
// begins with the number of its stream. client-go's own (NewWebSocketExecutor) does not
// tell whether the server said how the program ended, without which a connection that a
// server or a proxy closes in good order passes for a program that ended well
// (ErrBroken). Like a SPDY connection, this one just ends its streams.
type channels struct {
	ws      *websocket.Conn
	writing sync.Mutex
	// streams are all there before the first is read, which starts reading.
	streams map[byte]*channel
	reading sync.Once
	closing sync.Once
	closed  chan bool
}

var channelNumbers = map[string]byte{
	corev1.StreamTypeStdin:  remotecommand.StreamStdIn,
	corev1.StreamTypeStdout: remotecommand.StreamStdOut,
	corev1.StreamTypeStderr: remotecommand.StreamStdErr,
	corev1.StreamTypeError:  remotecommand.StreamErr,
	corev1.StreamTypeResize: remotecommand.StreamResize,
}

// pingPeriod is how often something passes, for proxies that end what is idle.
const pingPeriod = 5 * time.Second

func newChannels(ws *websocket.Conn) (httpstream.Connection, error) {
	c := &channels{ws: ws, streams: map[byte]*channel{}, closed: make(chan bool)}
	go func() {
		tick := time.NewTicker(pingPeriod)
		defer tick.Stop()
		for {
			select {
			case <-c.closed:
				return
			case <-tick.C:
				// Without a deadline: one that passes ends the connection, which has no room
				// while a program does not read what was typed.
				_ = ws.WriteControl(websocket.PingMessage, nil, time.Time{})
			}
		}
	}()
	return c, nil
}

func (c *channels) CreateStream(headers http.Header) (httpstream.Stream, error) {
	number, ok := channelNumbers[headers.Get(corev1.StreamType)]
	if !ok {
		return nil, fmt.Errorf("no such stream: %q", headers.Get(corev1.StreamType))
	}
	r, w := io.Pipe()
	s := &channel{of: c, number: number, headers: headers.Clone(), out: r, in: w}
	c.streams[number] = s
	return s, nil
}

func (c *channels) read() {
	defer func() {
		for _, s := range c.streams {
			_ = s.in.Close()
		}
		_ = c.Close()
	}()
	buf := make([]byte, 32<<10)
	for {
		_, message, err := c.ws.NextReader()
		if err != nil {
			return
		}
		if _, err := io.ReadFull(message, buf[:1]); err != nil {
			continue
		}
		switch number := buf[0]; number {
		case remotecommand.StreamStdOut, remotecommand.StreamStdErr, remotecommand.StreamErr: // it has nothing to say on the others
			if s := c.streams[number]; s != nil {
				_, _ = io.CopyBuffer(s.in, message, buf)
			}
		}
	}
}

func (c *channels) send(parts ...[]byte) error {
	c.writing.Lock()
	defer c.writing.Unlock()
	w, err := c.ws.NextWriter(websocket.BinaryMessage)
	if err != nil {
		return err
	}
	for _, part := range parts {
		if _, err := w.Write(part); err != nil {
			return err
		}
	}
	return w.Close()
}

func (c *channels) Close() (err error) {
	c.closing.Do(func() {
		close(c.closed)
		err = c.ws.Close()
	})
	return err
}

func (c *channels) CloseChan() <-chan bool             { return c.closed }
func (c *channels) SetIdleTimeout(time.Duration)       {}
func (c *channels) RemoveStreams(...httpstream.Stream) {}

type channel struct {
	of      *channels
	number  byte
	headers http.Header
	// What the server sends goes from in to out.
	in  *io.PipeWriter
	out *io.PipeReader
}

func (s *channel) Read(p []byte) (int, error) {
	s.of.reading.Do(func() { go s.of.read() })
	return s.out.Read(p)
}

func (s *channel) Write(p []byte) (int, error) {
	if err := s.of.send([]byte{s.number}, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Close tells the server that nothing more comes; what it sends is still read.
func (s *channel) Close() error { return s.of.send([]byte{remotecommand.StreamClose, s.number}) }

func (s *channel) Reset() error {
	_ = s.in.Close()
	return s.Close()
}

func (s *channel) Headers() http.Header { return s.headers }
func (s *channel) Identifier() uint32   { return uint32(s.number) }
