package transport

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
)

var errMessageTooLarge = errors.New("websocket message exceeds guard limit")

// guardedWriter hands the WebSocket library a hijacked connection whose reads
// are checked frame by frame, so a client cannot make the server buffer a
// message of unbounded size (connect-bidi-web sets the read limit to
// unlimited). Compression is disabled on accept, so wire length is message
// length.
type guardedWriter struct {
	http.ResponseWriter
	limit int64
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
	return gc, bufio.NewReadWriter(bufio.NewReader(gc), brw.Writer), nil
}

func (g *guardedWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

// guardedConn tracks client frame headers (RFC 6455 section 5.2) in the byte
// stream as it passes through, without changing it.
type guardedConn struct {
	net.Conn
	src   io.Reader
	limit int64

	head    []byte // header bytes of the frame being parsed
	payload int64  // payload bytes left in the current frame
	message int64  // payload bytes so far in the current data message
	err     error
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
		c.head = c.head[:0]
		c.payload = length
		switch {
		case opcode >= 0x8: // control frames are at most 125 bytes
		case opcode == 0x0:
			c.message += length
		default:
			c.message = length
		}
		if c.message > c.limit {
			return errMessageTooLarge
		}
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
