package transport

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"time"
)

var (
	errMessageTooLarge = errors.New("websocket message exceeds guard limit")
	errSecondStream    = errors.New("websocket carries a second stream")
)

// writeTimeout drops a peer that stops reading: a Session blocked in Send
// cannot run its heartbeat check, so the write itself must give up.
var writeTimeout = 30 * time.Second

// idleTimeout is how long a socket is kept that carries no RPC: one on which
// none began yet, or one whose RPC ended and whose client does not close it.
// The library would read from it for as long as the client lets it.
const idleTimeout = 30 * time.Second

// streamProbe is the stream id plus flag that open every connect-bidi-web
// envelope.
const streamProbe = 5

// guardedWriter hands the WebSocket library a hijacked connection whose reads
// are checked frame by frame, so a client cannot make the server buffer a
// message of unbounded size (connect-bidi-web sets the read limit to
// unlimited). Compression is disabled on accept, so wire length is message
// length.
type guardedWriter struct {
	http.ResponseWriter
	limit int64
	conn  net.Conn // once it is hijacked
	begun bool
}

func (g *guardedWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, brw, err := http.NewResponseController(g.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	buffered, _ := brw.Reader.Peek(brw.Reader.Buffered())
	gc := &guardedConn{
		Conn:  conn,
		src:   io.MultiReader(bytes.NewReader(bytes.Clone(buffered)), conn),
		limit: g.limit,
	}
	g.conn = conn
	g.idle()
	return gc, bufio.NewReadWriter(bufio.NewReader(gc), brw.Writer), nil
}

func (g *guardedWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

// idle ends the reading, and the socket with it, unless an RPC begins in time.
func (g *guardedWriter) idle() { _ = g.conn.SetReadDeadline(time.Now().Add(idleTimeout)) }

// begin: an RPC runs, whose heartbeat tells whether the client is there. False
// for a second one: a socket carries one, so that a client that never closes it
// cannot keep it with others.
func (g *guardedWriter) begin() bool {
	if g.begun {
		return false
	}
	g.begun = true
	_ = g.conn.SetReadDeadline(time.Time{})
	return true
}

// guardedConn tracks client frame headers (RFC 6455 section 5.2) in the byte
// stream as it passes through, without changing it. It also unmasks the
// first bytes of every message to read connect-bidi-web's stream id: the
// library starts an RPC for every new id on a socket with no limit, and the
// clients open one Session per socket, so a second id drops the connection.
type guardedConn struct {
	net.Conn
	src   io.Reader
	limit int64

	head    []byte // header bytes of the frame being parsed
	payload int64  // payload bytes left in the current frame
	message int64  // payload bytes so far in the current data message
	err     error

	mask     [4]byte
	masked   bool
	frameOff int64  // payload offset within the current frame
	probe    []byte // first bytes of the current message, unmasked
	probing  bool
	control  bool // the current frame is a control frame, whose payload is not the message's
	stream   uint32
	streamOK bool
}

func (c *guardedConn) Write(p []byte) (int, error) {
	if err := c.Conn.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
		return 0, err
	}
	return c.Conn.Write(p)
}

func (c *guardedConn) Read(p []byte) (int, error) {
	if c.err != nil {
		return 0, c.err
	}
	n, err := c.src.Read(p)
	if scanErr := c.scan(p[:n]); scanErr != nil {
		c.err = scanErr
		_ = c.Conn.Close()
		return 0, scanErr
	}
	return n, err
}

func (c *guardedConn) scan(b []byte) error {
	for len(b) > 0 {
		if c.payload > 0 {
			skip := min(int64(len(b)), c.payload)
			if c.probing && !c.control {
				if err := c.probeBytes(b[:skip]); err != nil {
					return err
				}
			}
			c.frameOff += skip
			c.payload -= skip
			b = b[skip:]
			continue
		}
		c.head = append(c.head, b[0])
		b = b[1:]
		size, length, ok := parseHead(c.head)
		if !ok || len(c.head) < size {
			continue
		}
		opcode := c.head[0] & 0x0f
		c.masked = c.head[1]&0x80 != 0
		c.control = opcode >= 0x8
		if c.masked {
			copy(c.mask[:], c.head[size-4:size])
		}
		c.head = c.head[:0]
		c.payload = length
		c.frameOff = 0
		switch {
		case opcode >= 0x8: // control frames are at most 125 bytes
		case opcode == 0x0:
			c.message += length
		default:
			c.message = length
			c.probe = c.probe[:0]
			c.probing = true
		}
		if c.message > c.limit {
			return errMessageTooLarge
		}
	}
	return nil
}

func (c *guardedConn) probeBytes(b []byte) error {
	for i := 0; i < len(b) && len(c.probe) < streamProbe; i++ {
		v := b[i]
		if c.masked {
			v ^= c.mask[(c.frameOff+int64(i))%4]
		}
		c.probe = append(c.probe, v)
	}
	if len(c.probe) < streamProbe {
		return nil
	}
	c.probing = false
	id := binary.BigEndian.Uint32(c.probe[:4])
	if !c.streamOK {
		c.stream, c.streamOK = id, true
		return nil
	}
	if id != c.stream {
		return errSecondStream
	}
	return nil
}

// parseHead returns the full header size and payload length once enough of
// head is known to tell; ok is false until then.
func parseHead(head []byte) (size int, length int64, ok bool) {
	if len(head) < 2 {
		return 0, 0, false
	}
	size = 2
	if head[1]&0x80 != 0 {
		size += 4
	}
	switch l := head[1] & 0x7f; l {
	case 126:
		size += 2
		if len(head) < 4 {
			return size, 0, false
		}
		length = int64(binary.BigEndian.Uint16(head[2:4]))
	case 127:
		size += 8
		if len(head) < 10 {
			return size, 0, false
		}
		length = int64(binary.BigEndian.Uint64(head[2:10]) & (1<<63 - 1))
	default:
		length = int64(l)
	}
	return size, length, true
}
